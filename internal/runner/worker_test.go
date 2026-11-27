// SPDX-License-Identifier: GPL-2.0-or-later

package runner

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"usbsentinel/internal/core"
	"usbsentinel/internal/rule"
)

// allowOnce is the call of AllowOnce on device id.
func allowOnce(id core.DeviceID) core.Call {
	return core.Call{Kind: core.CallApply, Device: id, Target: rule.TargetAllow}
}

func TestWorkerSerializesSteps(t *testing.T) {
	t.Parallel()

	t.Run("commands run one step at a time, in order", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			g := newRig(t, core.DefaultConfig())
			g.ug.gate = make(chan struct{})
			g.start()
			g.usbguard(up(phone(), disk()))
			g.submit(core.Command{Kind: core.CmdAllowOnce, Device: idPhone})
			g.submit(core.Command{Kind: core.CmdAllowOnce, Device: idDisk})

			if calls, _ := g.ug.runs(); !reflect.DeepEqual(calls, []core.Call{allowOnce(idPhone)}) {
				t.Fatalf("calls while the first runs = %+v, want only the phone's", calls)
			}

			g.ug.gate <- struct{}{}

			synctest.Wait()

			if calls, _ := g.ug.runs(); !reflect.DeepEqual(calls, []core.Call{allowOnce(idPhone), allowOnce(idDisk)}) {
				t.Fatalf("calls after the first = %+v, want the phone's then the disk's", calls)
			}

			g.ug.gate <- struct{}{}

			synctest.Wait()

			if _, done := g.p.signals(); !slices.Equal(done, []finished{{1, true, ""}, {2, true, ""}}) {
				t.Errorf("CommandFinished = %+v, want 1 and 2 ok", done)
			}

			if _, most := g.ug.runs(); most != 1 {
				t.Errorf("%d calls ran at once, want 1", most)
			}

			_ = g.stop()
		})
	})

	t.Run("start-units steps go to systemd", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			g := newRig(t, core.DefaultConfig())
			g.start()
			g.usbguard(core.UsbGuardDown{})
			g.submit(core.Command{Kind: core.CmdStartUsbGuard})

			want := [][]string{{"usbguard.service", "usbguard-dbus.service"}}
			if got := g.units.calls(); !reflect.DeepEqual(got, want) {
				t.Errorf("started %v, want %v", got, want)
			}

			if calls, _ := g.ug.runs(); len(calls) != 0 {
				t.Errorf("USBGuard calls %+v, want none", calls)
			}

			if _, done := g.p.signals(); !slices.Equal(done, []finished{{1, true, ""}}) {
				t.Errorf("CommandFinished = %+v, want 1 ok", done)
			}

			_ = g.stop()
		})
	})

	t.Run("steps still queued when stopping are not started", stepsQueuedAtStopNotStarted)
	t.Run("queued steps run one at a time, in order", stepsQueuedRunInOrder)
}

func stepsQueuedAtStopNotStarted(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ug := &fakeUsbGuard{gate: make(chan struct{})}
		w := newStepWorker(ug, (&fakeUnits{}).start, make(chan core.Event))
		w.put(core.RunStep{Request: 1, Step: 1, Of: 1, Call: allowOnce(1)})
		w.put(core.RunStep{Request: 2, Step: 1, Of: 1, Call: allowOnce(2)})

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})

		go func() {
			w.run(ctx)
			close(done)
		}()

		synctest.Wait() // the first step waits at the gate, the second behind it
		cancel()
		<-done

		if calls, _ := ug.runs(); len(calls) != 1 {
			t.Errorf("calls %+v, want only the first", calls)
		}
	})
}

func stepsQueuedRunInOrder(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ug, units := &fakeUsbGuard{gate: make(chan struct{})}, &fakeUnits{}
		out := make(chan core.Event)
		w := newStepWorker(ug, units.start, out)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})

		go func() {
			w.run(ctx)
			close(done)
		}()

		for i := range core.RequestID(3) {
			w.put(core.RunStep{Request: i + 1, Step: 1, Of: 1, Call: allowOnce(core.DeviceID(i + 1))})
		}

		w.put(core.RunStep{Request: 4, Step: 1, Of: 1, Call: core.Call{Kind: core.CallStartUnits, Units: []string{"a.service"}}})

		for i := range core.RequestID(3) {
			synctest.Wait()

			if calls, most := ug.runs(); len(calls) != int(i)+1 || most != 1 {
				t.Fatalf("step %d: %d calls, %d at once; want %d, 1", i+1, len(calls), most, i+1)
			}

			ug.gate <- struct{}{}

			if ev := <-out; ev != (core.StepFinished{Request: i + 1}) {
				t.Fatalf("event %+v, want StepFinished for %d", ev, i+1)
			}
		}

		if ev := <-out; ev != (core.StepFinished{Request: 4}) {
			t.Fatalf("event %+v, want StepFinished for 4", ev)
		}

		if got := units.calls(); !reflect.DeepEqual(got, [][]string{{"a.service"}}) {
			t.Errorf("started %v, want [[a.service]]", got)
		}

		cancel()
		<-done
	})
}

func TestListerCoalesces(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		asks   []core.Effect // while the first relisting runs
		listed int
		synced int
		want   []core.Event // after the first RulesListed
	}{
		{
			name:   "relistings asked during a call make one call after it",
			asks:   []core.Effect{core.RelistRules{}, core.RelistRules{}, core.RelistRules{}},
			listed: 2,
			want:   []core.Event{core.RulesListed{Rules: rules()}},
		},
		{
			name:   "a resync also answers the relistings asked with it",
			asks:   []core.Effect{core.RelistRules{}, core.Resync{}, core.RelistRules{}},
			listed: 1,
			synced: 1,
			want:   []core.Event{up()},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				ug := &fakeUsbGuard{listGate: make(chan struct{}), listing: rules(), resynced: up()}
				out := make(chan core.Event)
				l := newLister(ug, out, nil)

				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})

				go func() {
					l.run(ctx)
					close(done)
				}()

				l.put(core.RelistRules{})
				synctest.Wait() // the first call waits at the gate

				for _, a := range tt.asks {
					l.put(a)
				}

				ug.listGate <- struct{}{}

				if ev := <-out; !reflect.DeepEqual(ev, core.RulesListed{Rules: rules()}) {
					t.Fatalf("first answer %+v, want RulesListed", ev)
				}

				var got []core.Event

				for range tt.want {
					ug.listGate <- struct{}{}

					got = append(got, <-out)
				}

				synctest.Wait()

				if !reflect.DeepEqual(got, tt.want) || received(out) != nil {
					t.Errorf("answers %+v, want %+v and nothing more", got, tt.want)
				}

				if listed, synced := ug.lists(); listed != tt.listed || synced != tt.synced {
					t.Errorf("%d listings, %d resyncs; want %d, %d", listed, synced, tt.listed, tt.synced)
				}

				cancel()
				<-done
			})
		})
	}
}
