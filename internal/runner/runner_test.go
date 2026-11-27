// SPDX-License-Identifier: GPL-2.0-or-later

package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"usbsentinel/internal/core"
	"usbsentinel/internal/rule"
)

func TestLoopAppliesEventsAndPublishes(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		g := newRig(t, core.DefaultConfig())
		g.ug.resynced = up(phone(), disk())
		g.start()

		loopStarts(t, g)
		loopFollowsAdapters(t, g)
		loopAnswersCommands(t, g)

		if err := g.stop(); err != nil {
			t.Errorf("Run = %v, want nil", err)
		}

		if logs := g.logs.all(); len(logs) != 0 {
			t.Errorf("logged %q, want nothing", logs)
		}
	})
}

// loopStarts: the streams and the first snapshot.
func loopStarts(t *testing.T, g *rig) {
	t.Helper()

	// The notification stream starts first: it learns the server's owner,
	// which every Notify needs.
	if got := g.watched(); !slices.Equal(got, []string{"notifications", "usbguard"}) {
		t.Errorf("streams started %q, want notifications, then usbguard", got)
	}

	// The property is "" until the first snapshot, so that goes out at once.
	if s := g.p.published(); len(s) != 1 || s[0].at != 0 || s[0].UsbGuard != "down" {
		t.Fatalf("first snapshots = %+v, want one at 0 with usbguard down", s)
	}
}

// loopFollowsAdapters: USBGuard, notification and view events.
func loopFollowsAdapters(t *testing.T, g *rig) {
	t.Helper()

	// USBGuard comes up with a blocked phone: a prompt and its notification.
	g.usbguard(up(phone()))
	advance(coalesce)

	if s := g.p.last(t); s.UsbGuard != "up" || !slices.Equal(s.prompts(), []string{keyPhone.External()}) {
		t.Errorf("snapshot after up = %+v, want usbguard up and the phone's prompt", s)
	}

	// The notification's id reached the core: a widget view attaching
	// (notify auto) closes it.
	g.view(core.ViewAttached{Name: ":1.42"})

	if posts, closed := g.n.state(); posts != 1 || !slices.Equal(closed, []uint32{1}) {
		t.Errorf("notifications: %d posted, closed %v; want 1 posted, [1] closed", posts, closed)
	}

	// A device signal: attention for the new prompt, rules re-listed.
	g.usbguard(core.DeviceInserted{ID: idDisk, Rule: devDisk},
		core.PolicyApplied{ID: idDisk, Target: rule.TargetBlock, Rule: devDisk, RuleID: core.ImplicitID})

	if attention, _ := g.p.signals(); !slices.Equal(attention, []core.Key{keyDisk}) {
		t.Errorf("attention = %q, want [%q]", attention, keyDisk)
	}

	if listed, _ := g.ug.lists(); listed == 0 {
		t.Error("rules were not re-listed after the device signals")
	}
}

// loopAnswersCommands: session API calls, their signals and a refresh.
func loopAnswersCommands(t *testing.T, g *rig) {
	t.Helper()

	// A command is answered with its request id and finishes with the
	// signal; a refused one gets its error.
	if r := g.submit(core.Command{Kind: core.CmdDismiss, Device: idPhone}); r.Err != nil || r.Request != 1 {
		t.Errorf("Dismiss reply = %+v, want request 1", r)
	}

	if r := g.submit(core.Command{Kind: core.CmdAllowOnce, Device: 99}); !errors.Is(r.Err, core.ErrDeviceGone) {
		t.Errorf("AllowOnce(99) error = %v, want ErrDeviceGone", r.Err)
	}

	if _, done := g.p.signals(); !slices.Equal(done, []finished{{1, true, ""}}) {
		t.Errorf("CommandFinished = %+v, want request 1 ok", done)
	}

	advance(coalesce)

	if s := g.p.last(t); !slices.Equal(s.prompts(), []string{keyDisk.External()}) {
		t.Errorf("prompts after Dismiss = %q, want only the disk's", s.prompts())
	}

	// Refresh: the listing reaches the core, which ends its resync. Had it
	// not, the resync timeout (60 s) would count USBGuard as down.
	if r := g.submit(core.Command{Kind: core.CmdRefresh}); r.Err != nil {
		t.Errorf("Refresh error = %v", r.Err)
	}

	advance(time.Minute + time.Second)

	if _, synced := g.ug.lists(); synced != 1 || g.p.last(t).UsbGuard != "up" {
		t.Errorf("%d resyncs, usbguard %q; want 1 and up", synced, g.p.last(t).UsbGuard)
	}
}

// rulesListed alternates between two rule sets, each a snapshot change.
func rulesListed(i int) core.Event {
	if i%2 == 0 {
		return core.RulesListed{Rules: append(rules(), core.RawRule{ID: 2, Rule: ruleDisk})}
	}

	return core.RulesListed{Rules: rules()}
}

// burst sends n snapshot changes, every gap, and lets the coalescing settle;
// it returns the snapshots published from the first change on.
func burst(t *testing.T, g *rig, n int, gap time.Duration) (started time.Duration, pubs []published) {
	t.Helper()

	g.usbguard(up())
	advance(time.Second)

	before, started := len(g.p.published()), g.at()

	for i := range n {
		g.usbguard(rulesListed(i))
		advance(gap)
	}

	advance(time.Second)

	return started, g.p.published()[before:]
}

func TestCoalescesSnapshots(t *testing.T) {
	t.Parallel()

	t.Run("an isolated change publishes at once", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			g := newRig(t, core.DefaultConfig())
			g.start()

			started, pubs := burst(t, g, 1, 0)
			if len(pubs) != 1 || pubs[0].at != started {
				t.Errorf("published %+v, want one at %v", pubs, started)
			}

			_ = g.stop()
		})
	})

	t.Run("100 changes in 10 ms publish once at once and once after the window", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			g := newRig(t, core.DefaultConfig())
			g.start()

			started, pubs := burst(t, g, 100, 100*time.Microsecond)
			if len(pubs) != 2 || pubs[0].at != started || pubs[1].at != started+coalesce {
				t.Fatalf("published at %v, want [%v %v]", times(pubs), started, started+coalesce)
			}

			// The trailing snapshot carries the last change.
			if pubs[1].Seq != pubs[0].Seq+99 {
				t.Errorf("trailing seq = %d, want %d", pubs[1].Seq, pubs[0].Seq+99)
			}

			_ = g.stop()
		})
	})

	t.Run("a long burst publishes at most once per window", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			g := newRig(t, core.DefaultConfig())
			g.start()

			started, pubs := burst(t, g, 500, time.Millisecond)
			if len(pubs) < 2 || pubs[0].at != started {
				t.Fatalf("published at %v, want the first at %v", times(pubs), started)
			}

			for i := 1; i < len(pubs); i++ {
				if gap := pubs[i].at - pubs[i-1].at; gap < coalesce {
					t.Errorf("publishes %d and %d are %v apart, want at least %v", i-1, i, gap, coalesce)
				}
			}

			if n := len(pubs); n > 11 || pubs[n-1].Seq != pubs[0].Seq+499 {
				t.Errorf("%d publishes ending at seq %d, want at most 11 ending at %d", n, pubs[n-1].Seq, pubs[0].Seq+499)
			}

			_ = g.stop()
		})
	})

	t.Run("an event that changes nothing publishes nothing", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			g := newRig(t, core.DefaultConfig())
			g.start()
			g.usbguard(up())
			advance(time.Second)

			before := len(g.p.published())

			g.view(core.ViewAttached{Name: ":1.42"})
			g.usbguard(core.RulesListed{Rules: rules()})
			advance(time.Second)

			if pubs := g.p.published()[before:]; len(pubs) != 0 {
				t.Errorf("published %+v, want nothing", pubs)
			}

			_ = g.stop()
		})
	})
}

// update rewrites the recorded sequences in widget/tests/fixtures.
var update = flag.Bool("update", false, "rewrite the recorded sequences in widget/tests/fixtures") //nolint:gochecknoglobals // test flag

// recording is what a widget attached to the daemon receives, in order: the
// widget's tests replay it (tst_model.qml, tst_views.qml).
type recording struct {
	About string     `json:"about"`
	Steps []recorded `json:"steps"`
}

// recorded is one step of a recording: a snapshot or an AttentionRequested.
type recorded struct {
	At        int64           `json:"at"` // milliseconds since the scenario started
	Snapshot  json.RawMessage `json:"snapshot,omitempty"`
	Attention string          `json:"attention,omitempty"`
}

// TestRecordedSequences runs the loop on USBGuard's signals in the order the
// real daemon gets them (an implicitly blocked device: Insert, PolicyChanged
// from block to block, PolicyApplied; an unplug: Remove) and records what an
// attached widget receives: the snapshots as the loop publishes them (at once
// after a quiet period, coalesced within one) and AttentionRequested. The
// widget's tests replay the files; -update rewrites them.
func TestRecordedSequences(t *testing.T) {
	t.Parallel()

	blocked := []core.Event{
		core.DeviceInserted{ID: idPhone, Rule: devPhone},
		core.PolicyChanged{ID: idPhone, Old: rule.TargetBlock, New: rule.TargetBlock, Rule: devPhone, RuleID: core.ImplicitID},
		core.PolicyApplied{ID: idPhone, Target: rule.TargetBlock, Rule: devPhone, RuleID: core.ImplicitID},
	}

	tests := []struct {
		name, file string
		play       func(g *rig)
	}{
		{
			// The phone has no rule, so once its grace period ends it is not
			// listed any more: the snapshot with its outcome no longer names it.
			name: "a blocked phone unplugged while it is asked about",
			file: "unplug-sequence.json",
			play: func(g *rig) {
				g.usbguard(blocked...)
				advance(2 * time.Second)
				g.usbguard(core.DeviceRemoved{ID: idPhone})
				advance(10 * time.Second)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join("..", "..", "widget", "tests", "fixtures", tc.file)

			synctest.Test(t, func(t *testing.T) {
				g := newRig(t, core.DefaultConfig())
				g.start()
				g.view(core.ViewAttached{Name: ":1.42"})
				g.usbguard(up())
				advance(time.Second)

				from, start := len(g.p.timeline()), g.at()

				tc.play(g)

				if err := g.stop(); err != nil {
					t.Fatalf("Run = %v", err)
				}

				got := record(t, g.p.timeline()[from:], start)
				if *update {
					if err := os.WriteFile(path, got, 0o600); err != nil {
						t.Fatal(err)
					}
				}

				want, err := os.ReadFile(path) //nolint:gosec // a fixture of the test table
				if err != nil {
					t.Fatal(err)
				}

				if !bytes.Equal(got, want) {
					t.Errorf("the widget receives another sequence than %s records "+
						"(run go test ./internal/runner -run TestRecordedSequences -update):\n%s", path, got)
				}
			})
		})
	}
}

// record turns the signals since start into a recording's JSON.
func record(t *testing.T, signals []signal, start time.Duration) []byte {
	t.Helper()

	rec := recording{
		About: "Recorded by TestRecordedSequences (internal/runner): what a widget attached to the daemon receives. " +
			"go test ./internal/runner -run TestRecordedSequences -update rewrites it.",
		Steps: make([]recorded, 0, len(signals)),
	}

	for _, s := range signals {
		step := recorded{At: (s.at - start).Milliseconds()}
		if s.snapshot != "" {
			step.Snapshot = json.RawMessage(s.snapshot)
		} else {
			step.Attention = s.attention.External()
		}

		rec.Steps = append(rec.Steps, step)
	}

	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	return append(b, '\n')
}

func times(pubs []published) []time.Duration {
	var out []time.Duration
	for _, p := range pubs {
		out = append(out, p.at)
	}

	return out
}

func TestHistorySaveDebounced(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		g := newRig(t, core.DefaultConfig())
		g.start()

		// The phone is new to the history: saved 2 s later, not at once.
		g.usbguard(up(phone()))
		advance(2*time.Second - time.Millisecond)

		if s := g.h.saved(); len(s) != 0 {
			t.Fatalf("saved at %v, want nothing before 2 s", s[0].at)
		}

		advance(time.Millisecond)

		s := g.h.saved()
		if len(s) != 1 || s[0].at != 2*time.Second || !remembers(s[0].h, keyPhone) {
			t.Fatalf("saves = %+v, want one at 2s with the phone", s)
		}

		// More changes soon after: one save, 2 s after the first of them.
		advance(500 * time.Millisecond)
		g.usbguard(core.DeviceInserted{ID: idDisk, Rule: devDisk})
		advance(time.Second)
		g.usbguard(core.DeviceRemoved{ID: idDisk}, core.DeviceInserted{ID: 29, Rule: devDisk})
		advance(2 * time.Second)

		s = g.h.saved()
		if len(s) != 2 || s[1].at != 4500*time.Millisecond || !remembers(s[1].h, keyDisk) {
			t.Fatalf("saves at %v, want [2s 4.5s], the second with the disk", savedAt(s))
		}

		// A save still due at shutdown is written then.
		g.usbguard(core.DeviceRemoved{ID: 29}, core.DeviceInserted{ID: 30, Rule: devDisk})
		advance(time.Second)

		stopped := g.at() // one second before the save would be due
		if err := g.stop(); err != nil {
			t.Errorf("Run = %v, want nil", err)
		}

		if s = g.h.saved(); len(s) != 3 || s[2].at != stopped {
			t.Errorf("saves at %v, want a third at shutdown (%v)", savedAt(s), stopped)
		}
	})
}

func remembers(h core.History, k core.Key) bool {
	return slices.ContainsFunc(h.Devices, func(d core.HistDevice) bool { return d.Key == k })
}

func savedAt(s []saved) []time.Duration {
	var out []time.Duration
	for _, v := range s {
		out = append(out, v.at)
	}

	return out
}

// unknownEffect stands for an effect type the core may add later.
type unknownEffect struct{ core.Effect }

func TestApplyHandlesEveryEffect(t *testing.T) {
	t.Parallel()

	known := []core.Effect{
		core.ScheduleTimer{Token: 1, After: time.Hour},
		core.CancelTimer{Token: 1},
		core.RunStep{},
		core.RelistRules{},
		core.Resync{},
		core.Notify{},
		core.CloseNotification{},
		core.EmitAttention{},
		core.EmitCommandFinished{},
		core.SaveHistory{},
	}

	// A new effect type in the core fails here until it is added above.
	if got, want := typeNames(known), coreEffects(t); !slices.Equal(got, want) {
		t.Fatalf("effects tried %q, the core's effect types %q", got, want)
	}

	synctest.Test(t, func(t *testing.T) {
		g := newRig(t, core.DefaultConfig())
		done := make(chan struct{})
		g.r.prepare(done) // as Run does, but nothing runs: the test is the loop

		g.r.apply(known)

		if logs := g.logs.all(); len(logs) != 0 {
			t.Errorf("logged %q for the known effects, want nothing", logs)
		}

		g.r.apply([]core.Effect{unknownEffect{}})

		want := []string{"ERROR dropped an unknown core effect type=runner.unknownEffect"}
		if logs := g.logs.all(); !slices.Equal(logs, want) {
			t.Errorf("logged %q, want %q", logs, want)
		}

		g.r.save.stop()
		close(done)
		g.r.timers.stop()
	})
}

func typeNames(fx []core.Effect) []string {
	var names []string
	for _, e := range fx {
		names = append(names, reflect.TypeOf(e).Name())
	}

	slices.Sort(names)

	return names
}

// coreEffects lists the types of package core with an effect method: every
// core.Effect.
func coreEffects(t *testing.T) []string {
	t.Helper()

	files, err := filepath.Glob(filepath.Join("..", "core", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("core sources: %v, %v", files, err)
	}

	var names []string

	fset := token.NewFileSet()

	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}

		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}

		for _, d := range file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv != nil && fn.Name.Name == "effect" {
				if id, ok := fn.Recv.List[0].Type.(*ast.Ident); ok {
					names = append(names, id.Name)
				}
			}
		}
	}

	slices.Sort(names)

	return names
}

// bubbleGoroutines counts the goroutines of the calling goroutine's synctest
// bubble. runtime.NumGoroutine counts the whole process, so a goroutine of a
// test running beside this one (a parked t.Parallel test starting, a finished
// test's tRunner still returning) moves it in either direction; a bubble's
// goroutines are only ever the test's own.
func bubbleGoroutines(t *testing.T) int {
	t.Helper()

	var buf [1 << 20]byte

	stacks := string(buf[:runtime.Stack(buf[:], true)])
	own := bubbleOf(strings.SplitN(string(buf[:runtime.Stack(buf[:], false)]), "\n", 2)[0])

	if own == "" {
		t.Fatal("bubbleGoroutines called outside a synctest bubble")
	}

	n := 0

	for block := range strings.SplitSeq(stacks, "\n\n") {
		if bubbleOf(strings.SplitN(block, "\n", 2)[0]) == own {
			n++
		}
	}

	return n
}

// bubbleOf returns the bubble marker ("synctest bubble 12") of a goroutine
// header such as "goroutine 7 [chan receive, synctest bubble 12]:", or "".
func bubbleOf(header string) string {
	_, rest, ok := strings.Cut(header, "synctest bubble ")
	if !ok {
		return ""
	}

	id, _, _ := strings.Cut(rest, "]")

	return id
}

// TestNoGoroutineLeak checks that Run stops everything it started, counting
// only the goroutines of the test's own synctest bubble (see bubbleGoroutines);
// a goroutine left blocked also fails synctest itself when the bubble ends.
//
//nolint:paralleltest // synctest bubble, one rig per case
func TestNoGoroutineLeak(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setup func(g *rig)
		end   func(g *rig) error
	}{
		{
			name: "stopped with a step, a timer and a list call under way",
			setup: func(g *rig) {
				g.ug.gate, g.ug.listGate = make(chan struct{}), make(chan struct{})
			},
			end: func(g *rig) error {
				g.usbguard(up(phone(), disk()))
				g.submit(core.Command{Kind: core.CmdAllowOnce, Device: idPhone})
				g.usbguard(core.DeviceRemoved{ID: idDisk})
				advance(time.Second)

				return g.stop()
			},
		},
		{
			name:  "stopped with a hung notification server",
			setup: func(*rig) {},
			end: func(g *rig) error {
				g.usbguard(up(phone(), disk()))
				g.n.change(func(f *fakeNotifier) { f.hangNotify, f.hangClose = true, true })
				g.notifier(core.NotifierRestarted{Owner: ownerA}) // re-posts: the first Notify hangs

				return g.stop()
			},
		},
		{
			name:  "an event stream closed",
			setup: func(*rig) {},
			end: func(g *rig) error {
				close(g.ug.in)

				if err := <-g.done; !errors.Is(err, ErrSourceClosed) {
					return fmt.Errorf("Run = %w, want ErrSourceClosed", err)
				}

				return nil
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				before := bubbleGoroutines(t)

				g := newRig(t, core.DefaultConfig())
				tt.setup(g)
				g.start()

				if err := tt.end(g); err != nil {
					t.Error(err)
				}

				synctest.Wait()

				if after := bubbleGoroutines(t); after > before {
					t.Errorf("%d goroutines after Run, %d before", after, before)
				}
			})
		})
	}
}

func TestAdapterErrorsLoggedOnce(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		setup func(g *rig)
		act   func(g *rig)
		want  []string
	}{
		{
			name:  "Notify",
			setup: func(g *rig) { g.n.notifyErr = errBoom },
			act:   func(g *rig) { g.usbguard(up(phone())) },
			want:  []string{"WARN posting a notification failed key=1a2b%00NP7EXAMPLE001 err=boom"},
		},
		{
			name:  "Notify after a success, the server gone",
			setup: func(*rig) {},
			act: func(g *rig) {
				g.usbguard(up(phone()))                  // posted as 1
				g.view(core.ViewAttached{Name: ":1.42"}) // and closed
				g.n.change(func(f *fakeNotifier) { f.owner, f.notifyErr = "", errBoom })
				g.view(core.ViewDetached{Name: ":1.42"}) // posting again fails
				g.view(core.ViewAttached{Name: ":1.42"})
				g.view(core.ViewDetached{Name: ":1.42"}) // not tried again
				advance(time.Minute)

				if posts, _ := g.n.state(); posts != 2 {
					g.t.Errorf("%d Notify calls, want 2: the post and one failure", posts)
				}
			},
			want: []string{"WARN posting a notification failed key=1a2b%00NP7EXAMPLE001 err=boom"},
		},
		{
			name:  "CloseNotification",
			setup: func(g *rig) { g.n.closeErr = errBoom },
			act: func(g *rig) {
				g.usbguard(up(phone()))
				g.submit(core.Command{Kind: core.CmdDismiss, Device: idPhone})
			},
			want: []string{"WARN closing a notification failed id=1 err=boom"},
		},
		{
			name:  "Close at shutdown",
			setup: func(g *rig) { g.n.closeErr = errBoom },
			act:   func(g *rig) { g.usbguard(up(phone())) },
			want:  []string{"WARN closing a notification failed id=1 err=boom"},
		},
		{
			name:  "AttentionRequested",
			setup: func(g *rig) { g.p.attentionErr = errBoom },
			act: func(g *rig) {
				g.usbguard(up(), core.DeviceInserted{ID: idDisk, Rule: devDisk},
					core.PolicyApplied{ID: idDisk, Target: rule.TargetBlock, Rule: devDisk, RuleID: core.ImplicitID})
			},
			want: []string{"WARN emitting AttentionRequested failed key=1234%00FD1EXAMPLE001 err=boom"},
		},
		{
			name:  "CommandFinished",
			setup: func(g *rig) { g.p.doneErr = errBoom },
			act: func(g *rig) {
				g.usbguard(up(phone()))
				g.submit(core.Command{Kind: core.CmdDismiss, Device: idPhone})
			},
			want: []string{"WARN emitting CommandFinished failed request=1 err=boom"},
		},
		{
			name:  "history save",
			setup: func(g *rig) { g.h.err = errBoom },
			act: func(g *rig) {
				g.usbguard(up(phone()))
				advance(2 * time.Second)
			},
			want: []string{"ERROR saving the device history failed err=boom"},
		},
		{
			name:  "listRules",
			setup: func(g *rig) { g.ug.listErr = errBoom },
			act:   func(g *rig) { g.usbguard(up(), core.DeviceInserted{ID: idDisk, Rule: devDisk}) },
			want:  []string{"WARN listing rules failed err=boom"},
		},
		{
			name:  "resync",
			setup: func(g *rig) { g.ug.syncErr = errBoom },
			act: func(g *rig) {
				g.usbguard(up())
				g.submit(core.Command{Kind: core.CmdRefresh})
				advance(coalesce)

				if s := g.p.last(g.t); s.UsbGuard != "down" {
					g.t.Errorf("usbguard = %q after a failed resync, want down", s.UsbGuard)
				}
			},
			want: []string{"WARN re-reading devices and rules failed; USBGuard counts as down err=boom"},
		},
		{
			name:  "snapshot encoding",
			setup: func(g *rig) { g.r.marshal = func(any) ([]byte, error) { return nil, errBoom } },
			act:   func(*rig) {},
			want:  []string{"ERROR encoding the snapshot failed seq=1 err=boom"},
		},
		{
			name:  "usbguard's Logf hook",
			setup: func(*rig) {},
			act: func(g *rig) {
				g.r.LogUsbGuard("usbguard: fetching devices and rules failed (attempt %d), retrying in %s: %v", 1, time.Second, errBoom)
			},
			want: []string{"WARN usbguard: fetching devices and rules failed (attempt 1), retrying in 1s: boom"},
		},
		{
			name:  "list calls cut short by shutdown",
			setup: func(g *rig) { g.ug.listGate = make(chan struct{}) },
			act: func(g *rig) {
				g.usbguard(up(), core.DeviceInserted{ID: idDisk, Rule: devDisk})
				g.submit(core.Command{Kind: core.CmdRefresh})
			},
		},
		{
			name:  "a resync cut short by shutdown",
			setup: func(g *rig) { g.ug.listGate = make(chan struct{}) },
			act: func(g *rig) {
				g.usbguard(up())
				g.submit(core.Command{Kind: core.CmdRefresh})
			},
		},
		{
			name:  "a failed step goes to the core, not the log",
			setup: func(g *rig) { g.ug.runErr = fmt.Errorf("usbguard: %w", core.ErrCancelled) },
			act: func(g *rig) {
				g.usbguard(up(phone()))
				g.submit(core.Command{Kind: core.CmdAllowOnce, Device: idPhone})

				want := []finished{{1, false, core.Message(core.ErrCancelled)}}
				if _, done := g.p.signals(); !slices.Equal(done, want) {
					g.t.Errorf("CommandFinished = %+v, want %+v", done, want)
				}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				g := newRig(t, core.DefaultConfig())
				tt.setup(g)
				g.start()
				tt.act(g)

				if err := g.stop(); err != nil {
					t.Errorf("Run = %v, want nil", err)
				}

				if logs := g.logs.all(); !slices.Equal(logs, tt.want) {
					t.Errorf("logged %q, want %q", logs, tt.want)
				}
			})
		})
	}
}

func TestRunReturnsSourceErrors(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		setup func(g *rig)
		end   func(g *rig)
		want  error
	}{
		{
			name:  "notification Watch fails",
			setup: func(g *rig) { g.n.watchErr = errBoom },
			end:   func(*rig) {},
			want:  errBoom,
		},
		{
			name:  "USBGuard Watch fails",
			setup: func(g *rig) { g.ug.watchErr = errBoom },
			end:   func(*rig) {},
			want:  errBoom,
		},
		{
			name:  "the USBGuard stream ends",
			setup: func(*rig) {},
			end:   func(g *rig) { close(g.ug.in) },
			want:  ErrSourceClosed,
		},
		{
			name:  "the notification stream ends",
			setup: func(*rig) {},
			end:   func(g *rig) { close(g.n.in) },
			want:  ErrSourceClosed,
		},
		{
			name:  "the session API ends",
			setup: func(*rig) {},
			end:   func(g *rig) { close(g.p.views) },
			want:  ErrSourceClosed,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				g := newRig(t, core.DefaultConfig())
				tt.setup(g)
				g.start()
				tt.end(g)

				if err := <-g.done; !errors.Is(err, tt.want) {
					t.Errorf("Run = %v, want %v", err, tt.want)
				}

				g.cancel()

				if logs := g.logs.all(); len(logs) != 0 {
					t.Errorf("logged %q, want nothing: the error is returned", logs)
				}
			})
		})
	}
}
