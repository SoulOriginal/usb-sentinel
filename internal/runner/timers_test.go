// SPDX-License-Identifier: GPL-2.0-or-later

package runner

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"
	"usbsentinel/internal/core"
)

// received returns what is waiting on out, nil for nothing.
func received(out <-chan core.Event) core.Event {
	select {
	case ev := <-out:
		return ev
	default:
		return nil
	}
}

func TestTimersFire(t *testing.T) {
	t.Parallel()

	t.Run("the grace timer ends a lingering prompt", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			g := newRig(t, core.DefaultConfig())
			g.start()
			g.usbguard(up(phone()))
			g.usbguard(core.DeviceRemoved{ID: idPhone})
			advance(4*time.Second - time.Millisecond)

			if s := g.p.last(t); len(s.Prompts) != 1 {
				t.Fatalf("prompts = %q during the grace period, want the phone's", s.prompts())
			}

			advance(time.Millisecond)

			if s := g.p.last(t); len(s.Prompts) != 0 {
				t.Errorf("prompts = %q after the grace period, want none", s.prompts())
			}

			if _, closed := g.n.state(); !slices.Equal(closed, []uint32{1}) {
				t.Errorf("closed %v, want [1]", closed)
			}

			_ = g.stop()
		})
	})

	t.Run("a TimerFired of a cancelled timer never reaches the core", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			g := newRig(t, core.DefaultConfig())
			r, done := g.r, make(chan struct{})
			r.prepare(done) // as Run does, but nothing runs: the test is the loop

			r.handle(up(phone()))
			fx := r.m.Handle(core.DeviceRemoved{ID: idPhone}, time.Now())
			r.apply(fx) // schedules the grace timer

			grace, ok := fx[0].(core.ScheduleTimer)
			if !ok {
				t.Fatalf("effects %+v, want the grace timer first", fx)
			}

			r.timers.cancel(grace.Token) // as if it fired, then was cancelled
			r.result(core.TimerFired{Token: grace.Token})

			if p := r.m.Snapshot(time.Now()).Prompts; len(p) != 1 {
				t.Errorf("prompts = %+v, want the phone's still lingering", p)
			}

			close(done)
			r.timers.stop()
		})
	})

	for _, tt := range []struct {
		name string
		run  func(tm *timers, out <-chan core.Event) []any
		want []any
	}{
		{
			name: "a timer fires once after its delay",
			run: func(tm *timers, out <-chan core.Event) []any {
				tm.schedule(1, time.Second)
				advance(time.Second - time.Nanosecond)

				early := received(out)

				advance(time.Nanosecond)

				ev := <-out

				return []any{early, ev, tm.fired(1)}
			},
			want: []any{nil, core.TimerFired{Token: 1}, true},
		},
		{
			name: "a cancelled timer never fires",
			run: func(tm *timers, out <-chan core.Event) []any {
				tm.schedule(1, time.Second)
				tm.cancel(1)
				tm.cancel(2) // unknown: nothing happens
				advance(time.Hour)

				return []any{received(out)}
			},
			want: []any{nil},
		},
		{
			name: "a timer cancelled after it fired is dropped",
			run: func(tm *timers, out <-chan core.Event) []any {
				tm.schedule(1, time.Second)
				advance(time.Second) // fired: its event waits for the loop
				tm.cancel(1)

				ev := <-out

				return []any{ev, tm.fired(1)}
			},
			want: []any{core.TimerFired{Token: 1}, false},
		},
		{
			name: "stop cancels pending timers and waits for fired ones",
			run: func(tm *timers, _ <-chan core.Event) []any {
				tm.schedule(1, time.Second)
				tm.schedule(2, time.Hour)
				advance(time.Second) // 1 fired and waits to be received

				return nil
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				out := make(chan core.Event)
				tm := newTimers(out, ctx.Done())

				if got := tt.run(tm, out); !slices.Equal(got, tt.want) {
					t.Errorf("got %+v, want %+v", got, tt.want)
				}

				cancel()
				tm.stop() // returns only once no callback is left
			})
		})
	}
}
