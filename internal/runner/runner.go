// SPDX-License-Identifier: GPL-2.0-or-later

// Package runner is the imperative shell around core.Machine (design section
// 5). One goroutine, the loop, owns the machine: it feeds it the adapters'
// events and the session API's calls, carries out the effects it returns and
// publishes its snapshot. Calls that wait on another process run on workers
// (worker.go) and the core's timers on time.AfterFunc (timers.go); both only
// post events back to the loop.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
	"usbsentinel/internal/api"
	"usbsentinel/internal/core"
)

// ErrSourceClosed is returned by Run when an event stream ends while the
// loop runs: its bus connection is gone.
var ErrSourceClosed = errors.New("runner: event source closed")

// historyDelay is how long a history change waits to be saved, and so the
// shortest time between two saves.
const historyDelay = 2 * time.Second

// Runner is the event loop. Run it once.
type Runner struct {
	cfg   core.Config
	m     *core.Machine
	ug    UsbGuard
	units StartUnits
	n     Notifier
	p     Publisher
	h     HistoryStore
	log   *slog.Logger

	// marshal encodes the snapshot; a field so tests can make it fail.
	marshal func(any) ([]byte, error)

	// The loop's state, set up by Run.
	events    chan core.Event // from the workers and the timers
	timers    *timers
	steps     *stepWorker
	lists     *lister
	notes     *notifier
	published uint64   // Seq of the last published snapshot
	window    deadline // coalescing: open for CoalesceDelay after each publish
	save      deadline // a history save is due
}

// New returns a runner for m; cfg is m's configuration (the runner uses
// CoalesceDelay). Adapter failures are logged on log.
func New(cfg core.Config, m *core.Machine, ug UsbGuard, units StartUnits, n Notifier, p Publisher, h HistoryStore, log *slog.Logger) *Runner {
	return &Runner{cfg: cfg, m: m, ug: ug, units: units, n: n, p: p, h: h, log: log, marshal: json.Marshal}
}

// LogUsbGuard is the usbguard adapter's Logf hook: what its Watch cannot
// report as an event (failed listings and their retries) goes to the log.
func (r *Runner) LogUsbGuard(format string, args ...any) {
	r.log.Warn(fmt.Sprintf(format, args...))
}

// Run starts the adapters' streams, publishes the first snapshot and runs
// the loop until ctx ends; then it saves a history change still due, closes
// the notifications it posted and returns nil once every goroutine it
// started has ended. A stream that cannot start, or ends while the loop
// runs, is returned as an error and not logged.
func (r *Runner) Run(ctx context.Context) error {
	// The adapters, workers and timers run until the loop is done, not until
	// ctx is: so a stream that closes under the loop has lost its connection.
	work, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()

	// Notifications first: their Watch learns the server's owner, which
	// every Notify goes to.
	notes, err := r.n.Watch(work)
	if err != nil {
		return fmt.Errorf("runner: watch notifications: %w", err)
	}

	devices, err := r.ug.Watch(work)
	if err != nil {
		stop()
		drain(notes)

		return fmt.Errorf("runner: watch USBGuard: %w", err)
	}

	r.prepare(work.Done())

	var workers sync.WaitGroup

	workers.Go(func() { r.steps.run(work) })
	workers.Go(func() { r.lists.run(work) })
	workers.Go(func() { r.notes.run(work) })

	r.publish() // the property is "" until the first snapshot
	err = r.loop(ctx, devices, notes)

	if r.save.stop() {
		r.saveHistory()
	}

	r.window.stop()
	stop()
	r.timers.stop()
	workers.Wait()
	drain(devices)
	drain(notes)

	return err
}

// prepare makes the loop's state: its results channel, the timers, which
// stop posting once done is closed, and the workers, not yet running.
func (r *Runner) prepare(done <-chan struct{}) {
	r.events = make(chan core.Event)
	r.timers = newTimers(r.events, done)
	r.steps = newStepWorker(r.ug, r.units, r.events)
	r.lists = newLister(r.ug, r.events, r.log)
	r.notes = newNotifier(r.n, r.events, r.log)
}

// drain waits for an adapter's stream to close, as it does once its ctx is
// done.
func drain(stream <-chan core.Event) {
	for range stream {
	}
}

// loop is the goroutine that owns the machine.
func (r *Runner) loop(ctx context.Context, devices, notes <-chan core.Event) error {
	requests, views := r.p.Requests(), r.p.Attachments()

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-devices:
			if !ok {
				return fmt.Errorf("%w: USBGuard", ErrSourceClosed)
			}

			r.handle(ev)
		case ev, ok := <-notes:
			if !ok {
				return fmt.Errorf("%w: notifications", ErrSourceClosed)
			}

			r.notes.put(ev) // the notifier follows closes and owner changes
			r.handle(ev)
		case ev, ok := <-views:
			if !ok {
				return fmt.Errorf("%w: session API", ErrSourceClosed)
			}

			r.handle(ev)
		case req := <-requests:
			r.submit(req)
		case ev := <-r.events:
			r.result(ev)
		case <-r.window.C():
			r.window.expired()
		case <-r.save.C():
			r.save.expired()
			r.saveHistory()
		}

		r.changed()
	}
}

func (r *Runner) handle(ev core.Event) {
	r.apply(r.m.Handle(ev, time.Now()))
}

// result takes an event of a worker or a timer. A TimerFired that the core
// cancelled while it was on the way is dropped.
func (r *Runner) result(ev core.Event) {
	if tf, ok := ev.(core.TimerFired); ok && !r.timers.fired(tf.Token) {
		return
	}

	r.handle(ev)
}

// submit hands a session API call to the core and answers it before the
// call's effects run.
func (r *Runner) submit(req api.Request) {
	id, fx, err := r.m.Submit(req.Cmd, time.Now())

	select {
	case req.Reply <- api.Reply{Request: id, Err: err}:
	default: // Reply is buffered and answered once, so this never happens
	}

	r.apply(fx)
}

// apply carries out effects in order. Signals go out at once; calls that
// wait on another process go to their worker.
func (r *Runner) apply(fx []core.Effect) {
	for _, e := range fx {
		switch e := e.(type) {
		case core.ScheduleTimer:
			r.timers.schedule(e.Token, e.After)
		case core.CancelTimer:
			r.timers.cancel(e.Token)
		case core.RunStep:
			r.steps.put(e)
		case core.RelistRules, core.Resync:
			r.lists.put(e)
		case core.Notify, core.CloseNotification:
			r.notes.put(e)
		case core.EmitAttention:
			if err := r.p.EmitAttention(e.Key); err != nil {
				r.log.Warn("emitting AttentionRequested failed", "key", e.Key.External(), "err", err)
			}
		case core.EmitCommandFinished:
			if err := r.p.EmitCommandFinished(e.Request, e.OK, e.Message); err != nil {
				r.log.Warn("emitting CommandFinished failed", "request", e.Request, "err", err)
			}
		case core.SaveHistory:
			if !r.save.armed {
				r.save.arm(historyDelay)
			}
		default: // a core effect this runner does not know yet
			r.log.Error("dropped an unknown core effect", "type", fmt.Sprintf("%T", e))
		}
	}
}

// changed publishes the snapshot when its content changed: at once after a
// quiet period, else when the coalescing window closes.
func (r *Runner) changed() {
	if r.m.Seq() != r.published && !r.window.armed {
		r.publish()
	}
}

// publish sets the Snapshot property and opens a coalescing window: what
// changes until it closes is published together then.
func (r *Runner) publish() {
	r.published = r.m.Seq()
	r.window.arm(r.cfg.CoalesceDelay)

	b, err := r.marshal(r.m.Snapshot(time.Now()))
	if err != nil {
		r.log.Error("encoding the snapshot failed", "seq", r.published, "err", err)

		return
	}

	r.p.SetSnapshot(string(b))
}

func (r *Runner) saveHistory() {
	if err := r.h.Save(r.m.History()); err != nil {
		r.log.Error("saving the device history failed", "err", err)
	}
}
