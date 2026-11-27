// SPDX-License-Identifier: GPL-2.0-or-later

package runner

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"usbsentinel/internal/core"
)

// The workers run the adapter calls that wait on another process, so the
// loop never does: privileged steps (a password dialog can take minutes),
// USBGuard listings and notifications (notifier.go). Each is one goroutine
// running its calls one at a time, in order. They hand results back to the
// loop as events and never touch the machine.

// mailbox passes work from the loop to one worker without blocking the loop.
type mailbox[T any] struct {
	mu    sync.Mutex
	queue []T
	wake  chan struct{} // holds a token while queue may have items
}

func newMailbox[T any]() *mailbox[T] {
	return &mailbox[T]{wake: make(chan struct{}, 1)}
}

func (b *mailbox[T]) put(v T) {
	b.mu.Lock()
	b.queue = append(b.queue, v)
	b.mu.Unlock()

	select {
	case b.wake <- struct{}{}:
	default: // a token is waiting already
	}
}

// take returns everything put since the last take, waiting for at least one
// item. Once ctx is done it returns what is left, and false.
func (b *mailbox[T]) take(ctx context.Context) ([]T, bool) {
	for {
		if ctx.Err() != nil {
			return b.drain(), false
		}

		if q := b.drain(); len(q) > 0 {
			return q, true
		}

		select {
		case <-b.wake:
		case <-ctx.Done():
		}
	}
}

func (b *mailbox[T]) drain() []T {
	b.mu.Lock()
	defer b.mu.Unlock()

	q := b.queue
	b.queue = nil

	return q
}

// send hands ev to the loop, or drops it once ctx is done.
func send(ctx context.Context, out chan<- core.Event, ev core.Event) {
	select {
	case out <- ev:
	case <-ctx.Done():
	}
}

// stepWorker runs the privileged steps: start-units through systemd, every
// other call through USBGuard. Each step's end goes back as StepFinished;
// its error is the core's to report, not the log's.
type stepWorker struct {
	ug    UsbGuard
	units StartUnits
	out   chan<- core.Event
	box   *mailbox[core.RunStep]
}

func newStepWorker(ug UsbGuard, units StartUnits, out chan<- core.Event) *stepWorker {
	return &stepWorker{ug: ug, units: units, out: out, box: newMailbox[core.RunStep]()}
}

func (w *stepWorker) put(s core.RunStep) { w.box.put(s) }

// run works until ctx ends; a step under way then sees ctx cancelled.
func (w *stepWorker) run(ctx context.Context) {
	for {
		steps, live := w.box.take(ctx)
		if !live {
			return
		}

		for _, s := range steps {
			if ctx.Err() != nil {
				return // steps still queued are not started
			}

			send(ctx, w.out, w.step(ctx, s))
		}
	}
}

func (w *stepWorker) step(ctx context.Context, s core.RunStep) core.Event {
	if s.Call.Kind == core.CallStartUnits {
		return core.StepFinished{Request: s.Request, Err: w.units(ctx, s.Call.Units...)}
	}

	res, err := w.ug.Run(ctx, s.Call)

	return core.StepFinished{Request: s.Request, Result: res, Err: err}
}

// lister answers RelistRules with RulesListed and Resync with UsbGuardUp.
// What is asked while a call runs is answered by one call after it; a
// resync also answers a relisting asked with it.
type lister struct {
	ug  UsbGuard
	out chan<- core.Event
	log *slog.Logger
	box *mailbox[core.Effect] // RelistRules or Resync
}

func newLister(ug UsbGuard, out chan<- core.Event, log *slog.Logger) *lister {
	return &lister{ug: ug, out: out, log: log, box: newMailbox[core.Effect]()}
}

func (l *lister) put(e core.Effect) { l.box.put(e) }

func (l *lister) run(ctx context.Context) {
	for {
		asked, live := l.box.take(ctx)
		if !live {
			return
		}

		if ev := l.fetch(ctx, slices.Contains(asked, core.Effect(core.Resync{}))); ev != nil {
			send(ctx, l.out, ev)
		}
	}
}

// fetch lists the rules, or with resync the devices and the rules. A failed
// resync leaves the core without USBGuard: it gets UsbGuardDown. A failed
// listing is only logged; the next event lists again. A call cut short by
// ctx is no failure.
func (l *lister) fetch(ctx context.Context, resync bool) core.Event {
	if resync {
		ev, err := l.ug.Resync(ctx)
		if err != nil {
			if ctx.Err() == nil {
				l.log.Warn("re-reading devices and rules failed; USBGuard counts as down", "err", err)
			}

			return core.UsbGuardDown{}
		}

		return ev
	}

	rules, err := l.ug.ListRules(ctx)
	if err != nil {
		if ctx.Err() == nil {
			l.log.Warn("listing rules failed", "err", err)
		}

		return nil
	}

	return core.RulesListed{Rules: rules}
}
