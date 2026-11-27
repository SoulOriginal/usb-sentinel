// SPDX-License-Identifier: GPL-2.0-or-later

package runner

import (
	"sync"
	"time"
	"usbsentinel/internal/core"
)

// timers runs the core's timers: ScheduleTimer becomes a time.AfterFunc that
// posts TimerFired to the loop. Only the loop calls its methods; the
// callbacks touch nothing but out.
type timers struct {
	out     chan<- core.Event
	done    <-chan struct{} // closed when the loop's results are no longer taken
	byToken map[uint64]*time.Timer
	pending sync.WaitGroup // callbacks that may still run
}

func newTimers(out chan<- core.Event, done <-chan struct{}) *timers {
	return &timers{out: out, done: done, byToken: make(map[uint64]*time.Timer)}
}

// schedule posts TimerFired{token} after the delay, unless cancelled first
// or done.
func (t *timers) schedule(token uint64, after time.Duration) {
	t.cancel(token)
	t.pending.Add(1)
	t.byToken[token] = time.AfterFunc(after, func() {
		defer t.pending.Done()

		select {
		case t.out <- core.TimerFired{Token: token}:
		case <-t.done:
		}
	})
}

// cancel drops the timer of token. If it already fired, its TimerFired is
// still on the way; fired then reports it as unwanted.
func (t *timers) cancel(token uint64) {
	tm, ok := t.byToken[token]
	if !ok {
		return
	}

	delete(t.byToken, token)

	if tm.Stop() {
		t.pending.Done()
	}
}

// fired takes the TimerFired of token and reports whether the core still
// wants it: false when the timer was cancelled after it fired.
func (t *timers) fired(token uint64) bool {
	_, ok := t.byToken[token]
	delete(t.byToken, token)

	return ok
}

// stop cancels every timer and waits for the callbacks already running,
// which end once done is closed.
func (t *timers) stop() {
	for token := range t.byToken {
		t.cancel(token)
	}

	t.pending.Wait()
}

// deadline is a timer the loop selects on: its channel is nil while it is
// not armed.
type deadline struct {
	t     *time.Timer
	armed bool
}

func (d *deadline) C() <-chan time.Time {
	if !d.armed {
		return nil
	}

	return d.t.C
}

// arm sets the deadline to after from now.
func (d *deadline) arm(after time.Duration) {
	d.armed = true

	if d.t == nil {
		d.t = time.NewTimer(after)

		return
	}

	d.t.Reset(after)
}

// expired marks the deadline as received from C.
func (d *deadline) expired() { d.armed = false }

// stop disarms the deadline and reports whether it was armed.
func (d *deadline) stop() bool {
	was := d.armed
	d.armed = false

	if d.t != nil {
		d.t.Stop()
	}

	return was
}
