// SPDX-License-Identifier: GPL-2.0-or-later

package runner

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"
	"usbsentinel/internal/core"
)

func TestShutdownClosesNotifications(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		act  func(g *rig)
		want []uint32 // every Close, in order
	}{
		{
			name: "open notifications are closed",
			act:  func(*rig) {},
			want: []uint32{1, 2},
		},
		{
			name: "notifications closed before are not closed again",
			act: func(g *rig) {
				g.submit(core.Command{Kind: core.CmdDismiss, Device: idPhone}) // the core closes 1
				g.notifier(core.NotificationClosed{ID: 2, Reason: 2})          // the user closed 2
			},
			want: []uint32{1},
		},
		{
			name: "a restarted server's notifications are left alone",
			act: func(g *rig) {
				g.n.change(func(f *fakeNotifier) { f.owner = ownerB })
				g.notifier(core.NotifierRestarted{Owner: ownerB}) // the core posts 3 and 4
			},
			want: []uint32{3, 4},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				g := newRig(t, core.DefaultConfig())
				g.start()
				g.usbguard(up(phone(), disk()))
				tt.act(g)

				if err := g.stop(); err != nil {
					t.Errorf("Run = %v, want nil", err)
				}

				if _, closed := g.n.state(); !slices.Equal(closed, tt.want) {
					t.Errorf("closed %v, want %v", closed, tt.want)
				}
			})
		})
	}

	t.Run("a notification posted while stopping is closed, a queued one never posted", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			g := newRig(t, core.DefaultConfig())
			g.n.gate = make(chan struct{})
			g.start()
			g.usbguard(up(phone(), disk())) // the phone's Notify waits at the gate, the disk's behind it

			g.cancel()
			synctest.Wait()

			g.n.gate <- struct{}{}

			if err := <-g.done; err != nil {
				t.Errorf("Run = %v, want nil", err)
			}

			if posts, closed := g.n.state(); posts != 1 || !slices.Equal(closed, []uint32{1}) {
				t.Errorf("%d posted, closed %v; want 1 posted and [1] closed", posts, closed)
			}
		})
	})

	for _, tt := range []struct {
		name   string
		act    func(g *rig) // what is open or under way when stopping
		closed []uint32
		logs   []string
	}{
		{
			name: "a hung Close holds stopping for the budget, no longer",
			act: func(g *rig) {
				g.usbguard(up(phone(), disk())) // 1 and 2 open
				g.n.change(func(f *fakeNotifier) { f.hangClose = true })
			},
			closed: []uint32{1},
			logs: []string{
				"WARN closing a notification failed id=1 err=fake: context canceled",
				"WARN notifications left open: the notification server did not answer in time ids=[2]",
			},
		},
		{
			name: "a hung Notify under way is cut at the budget",
			act: func(g *rig) {
				g.n.change(func(f *fakeNotifier) { f.hangNotify = true })
				g.usbguard(up(phone()))
			},
			logs: []string{"WARN posting a notification failed key=1a2b%00NP7EXAMPLE001 err=fake: context canceled"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				g := newRig(t, core.DefaultConfig())
				g.start()
				tt.act(g)

				began := time.Now()

				if err := g.stop(); err != nil {
					t.Errorf("Run = %v, want nil", err)
				}

				if took := time.Since(began); took != closeBudget {
					t.Errorf("stopping took %v, want the budget %v", took, closeBudget)
				}

				if _, closed := g.n.state(); !slices.Equal(closed, tt.closed) {
					t.Errorf("closed %v, want %v", closed, tt.closed)
				}

				if logs := g.logs.all(); !slices.Equal(logs, tt.logs) {
					t.Errorf("logged %q, want %q", logs, tt.logs)
				}
			})
		})
	}
}

func TestNotificationCallsAreBounded(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		act   func(g *rig) // starts the hung call
		posts int
		logs  []string
	}{
		{
			name: "a hung Notify fails after 25 s and is not tried again",
			act: func(g *rig) {
				g.n.change(func(f *fakeNotifier) { f.hangNotify = true })
				g.usbguard(up(phone()))
			},
			posts: 1,
			logs:  []string{"WARN posting a notification failed key=1a2b%00NP7EXAMPLE001 err=fake: context deadline exceeded"},
		},
		{
			name: "a hung Close fails after 25 s",
			act: func(g *rig) {
				g.usbguard(up(phone())) // posted as 1
				g.n.change(func(f *fakeNotifier) { f.hangClose = true })
				g.submit(core.Command{Kind: core.CmdDismiss, Device: idPhone})
			},
			posts: 1,
			logs:  []string{"WARN closing a notification failed id=1 err=fake: context deadline exceeded"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				g := newRig(t, core.DefaultConfig())
				g.start()
				tt.act(g)
				advance(callTimeout - time.Millisecond)

				if logs := g.logs.all(); len(logs) != 0 {
					t.Fatalf("logged %q before the bound", logs)
				}

				advance(time.Millisecond)

				// The widget comes and goes: a failed post is not tried again.
				g.view(core.ViewAttached{Name: ":1.42"})
				g.view(core.ViewDetached{Name: ":1.42"})
				advance(time.Minute)

				if posts, _ := g.n.state(); posts != tt.posts {
					t.Errorf("%d Notify calls, want %d", posts, tt.posts)
				}

				if logs := g.logs.all(); !slices.Equal(logs, tt.logs) {
					t.Errorf("logged %q, want %q", logs, tt.logs)
				}

				_ = g.stop()
			})
		})
	}
}

// The answer to a Notify names the server: the one that answered, the one
// tried when the call failed, or with no owner known the one last seen.
func TestNotifierEchoesTheOwner(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		n := &fakeNotifier{owner: ownerA}
		out := make(chan core.Event)
		w := newNotifier(n, out, slog.New(&recorder{}))

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})

		go func() {
			w.run(ctx)
			close(done)
		}()

		post := func(token uint64) core.Event {
			w.put(core.Notify{Key: keyPhone, Token: token})

			return <-out
		}

		want := []core.Event{
			core.NotificationPosted{Key: keyPhone, Token: 1, ID: 1, Owner: ownerA},
			core.NotificationPosted{Key: keyPhone, Token: 2, ID: 0, Owner: ownerB},
			core.NotificationPosted{Key: keyPhone, Token: 3, ID: 0, Owner: ownerA},
		}
		got := []core.Event{post(1)}

		n.change(func(f *fakeNotifier) { f.owner, f.notifyErr = ownerB, errBoom }) // fails, owner tried

		got = append(got, post(2))

		n.change(func(f *fakeNotifier) { f.owner = "" }) // fails, no owner known

		got = append(got, post(3))

		if !slices.Equal(got, want) {
			t.Errorf("answers %+v, want %+v", got, want)
		}

		cancel()
		<-done
	})
}
