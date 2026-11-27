// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"usbsentinel/internal/rule"
)

// A device name is data: it can neither add lines to a notification nor
// reorder its text.
func TestNotificationTextIsPlain(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, escaped, summary string }{
		{"newline", `Evil\x0aDisk`, "Blocked: Evil Disk"},
		{"tab and escape", `Evil\x09Disk\x1b`, "Blocked: Evil Disk "},
		{"line separator", `Evil\xe2\x80\xa8Disk`, "Blocked: Evil Disk"},
		{"paragraph separator", `Evil\xe2\x80\xa9Disk`, "Blocked: Evil Disk"},
		{"right-to-left override", `Evil\xe2\x80\xaeexe.Disk`, "Blocked: Evilexe.Disk"},
		{"isolate", `Evil\xe2\x81\xa6Disk\xe2\x81\xa9`, "Blocked: EvilDisk"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			text := `block id 7a7a:0001 serial "EV-1" name "` + tt.escaped + `" hash "RXZpbEV2aWxFdmlsRXZpbEV2aWxFdmlsRXZpbDAwMDA=" parent-hash "` +
				hashUsb1 + `" via-port "1-7" with-interface 08:06:50 with-connect-type "hotplug"`

			m := bare(t, nil)
			n := one[Notify](t, plug(t, m, 50, text, at(1))).N

			if n.Summary != tt.summary || n.Body != "Storage\nID 7a7a:0001 on port 1-7" {
				t.Errorf("notification = %q / %q, want %q on one line", n.Summary, n.Body, tt.summary)
			}
		})
	}
}

func TestNotificationActions(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		ev   Event
		want []Effect
	}{
		{"body opens the widget", NotificationAction{ID: 7, Action: "default"}, []Effect{EmitAttention{Key: keyPhone}}},
		{"unknown action", NotificationAction{ID: 7, Action: "launch"}, nil},
		{"unknown notification", NotificationAction{ID: 99, Action: "dismiss"}, nil},
		{"no notification id", NotificationAction{ID: 0, Action: "dismiss"}, nil},
		{"closed without an id", NotificationClosed{ID: 0, Reason: 2}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
			plug(t, m, 31, devDisk, at(1)) // its notification has no id yet
			seq := m.Seq()

			sameEffects(t, tt.name, m.Handle(tt.ev, at(2)), tt.want)

			if m.Seq() != seq || len(m.Snapshot(at(2)).Prompts) != 2 {
				t.Errorf("the prompts changed")
			}
		})
	}
}

// Answers to a Notify that no longer has a prompt close what they posted;
// they never land on a later prompt of the same device.
func TestStalePostsAreClosed(t *testing.T) {
	t.Parallel()

	allow := PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: ImplicitID}

	m := bare(t, nil)
	sameEffects(t, "nothing posted", m.Handle(NotificationPosted{Key: keyPhone, ID: 4}, at(1)), []Effect{CloseNotification{ID: 4}})

	plug(t, m, 27, devMTP, at(1))
	m.Handle(allow, at(2))        // resolved while its Notify is unanswered
	plug(t, m, 27, devMTP, at(3)) // blocked again: a new prompt, a new Notify

	sameEffects(t, "the old answer", m.Handle(NotificationPosted{Key: keyPhone, Token: 1, ID: 5}, at(4)), []Effect{CloseNotification{ID: 5}})
	sameEffects(t, "the new answer", m.Handle(NotificationPosted{Key: keyPhone, Token: 2, ID: 6}, at(4)), nil)
	mustHold(t, m, at(4))

	if c := one[CloseNotification](t, m.Handle(allow, at(5))); c.ID != 6 {
		t.Errorf("closed %d, want 6", c.ID)
	}
}

// The server restarts while a post is under way: the late answer is not the
// new post's.
func TestRestartWithAPostUnderway(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	plug(t, m, 27, devMTP, at(1))

	sameEffects(t, "restart", m.Handle(NotifierRestarted{}, at(2)), []Effect{Notify{Key: keyPhone, N: phoneNote()}})
	sameEffects(t, "late answer", m.Handle(NotificationPosted{Key: keyPhone, Token: 1, ID: 40}, at(2)), []Effect{CloseNotification{ID: 40}})
	sameEffects(t, "new answer", m.Handle(NotificationPosted{Key: keyPhone, Token: 2, ID: 2}, at(2)), nil)
	mustHold(t, m, at(2))

	fx := m.Handle(PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: ImplicitID}, at(3))
	if c := one[CloseNotification](t, fx); c.ID != 2 {
		t.Errorf("closed %d, want 2", c.ID)
	}
}

// A replacement that fails leaves the old notification shown; it is still
// closed when no longer wanted, and not replaced again.
func TestFailedReplacementKeepsTheShownOne(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
	m.Handle(DeviceRemoved{ID: 27}, at(2))

	fx := plug(t, m, 28, devADB, at(3))
	if n := one[Notify](t, fx); n.ReplacesID != 7 {
		t.Fatalf("mode switch posted %+v, want a replacement of 7", n)
	}

	sameEffects(t, "failed", m.Handle(NotificationPosted{Key: keyPhone, Token: 2, ID: 0}, at(3)), nil)
	sameEffects(t, "update", m.Handle(DeviceUpdated{ID: 28, Rule: strings.Replace(devADB, `"Nimbus Phone"`, `"Nimbus"`, 1)}, at(4)), []Effect{saveHis, relist})
	sameEffects(t, "widget", m.Handle(ViewAttached{Name: ":1.5"}, at(5)), []Effect{CloseNotification{ID: 7}})
	mustHold(t, m, at(5))
}

// Plasma closes a notification that is not resident once one of its buttons
// was pressed. That close is not the user's: the prompt is posted again if it
// is still pending, once the command the button started failed or was
// cancelled. A close that comes later is the user's.
func TestCloseAfterActionIsNotTheUsers(t *testing.T) {
	t.Parallel()

	repost := []Effect{Notify{Key: keyPhone, N: phoneNote()}}
	runMode := []Effect{RunStep{Request: 1, Step: 1, Of: 1, Call: Call{Kind: CallApply, Device: 27, Target: rule.TargetAllow, Permanent: true}}}
	runOnce := []Effect{RunStep{Request: 1, Step: 1, Of: 1, Call: Call{Kind: CallApply, Device: 27, Target: rule.TargetAllow}}}
	cancelled := []Effect{EmitCommandFinished{Request: 1, Message: Message(ErrCancelled)}, repost[0], RelistRules{}}

	for _, tt := range []struct {
		name  string
		steps []Event
		at    []int
		want  [][]Effect
	}{
		{
			"closed by the server after a button",
			[]Event{NotificationAction{ID: 7, Action: "allow-mode"}, NotificationClosed{ID: 7, Reason: 2}, StepFinished{Request: 1, Err: ErrCancelled}},
			[]int{2, 2, 3},
			[][]Effect{runMode, nil, cancelled},
		},
		{
			"closed by the server after the body was clicked",
			[]Event{NotificationAction{ID: 7, Action: "default"}, NotificationClosed{ID: 7, Reason: 2}},
			[]int{2, 3},
			[][]Effect{{EmitAttention{Key: keyPhone}}, repost},
		},
		{
			"closed by the user later",
			[]Event{NotificationAction{ID: 7, Action: "allow-once"}, NotificationClosed{ID: 7, Reason: 2}, ViewDetached{Name: ":1.1"}},
			[]int{2, 5, 6},
			[][]Effect{runOnce, nil, nil},
		},
		{
			"another notification closed in between",
			[]Event{NotificationAction{ID: 7, Action: "allow-mode"}, NotificationClosed{ID: 8, Reason: 2}, NotificationClosed{ID: 7, Reason: 2}, StepFinished{Request: 1, Err: errAdapter}},
			[]int{2, 2, 2, 3},
			[][]Effect{runMode, nil, nil, {EmitCommandFinished{Request: 1, Message: errAdapter.Error()}, repost[0], RelistRules{}}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
			posted(t, m, plug(t, m, 31, devDisk, at(1)), 8, at(1))

			for i, ev := range tt.steps {
				sameEffects(t, reflect.TypeOf(ev).Name(), m.Handle(ev, at(tt.at[i])), tt.want[i])
				mustHold(t, m, at(tt.at[i]))
			}
		})
	}
}

// Answers from a notification server that is no longer the owner come from
// one that is gone with its notifications: nothing is closed there, and the
// prompt is posted again to the current one.
func TestPostsOfAGoneServer(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	m.Handle(NotifierRestarted{Owner: ":1.9"}, at(1))

	n := one[Notify](t, plug(t, m, 27, devMTP, at(1)))
	sameEffects(t, "gone server's answer", m.Handle(NotificationPosted{Key: n.Key, Token: n.Token, ID: 3, Owner: ":1.8"}, at(2)),
		[]Effect{Notify{Key: keyPhone, N: phoneNote()}})

	m.Handle(PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: ImplicitID}, at(3))
	sameEffects(t, "orphan of a gone server", m.Handle(NotificationPosted{Key: n.Key, Token: n.Token + 1, ID: 4, Owner: ":1.8"}, at(3)), nil)
	sameEffects(t, "unknown post of a gone server", m.Handle(NotificationPosted{Key: n.Key, Token: 99, ID: 5, Owner: ":1.8"}, at(3)), nil)
	mustHold(t, m, at(3))
}

// A post that fails after the server answered before is a failure, whatever
// owner it names (with no owner known the adapter names none): nothing is
// posted again until the server restarts. Taken for a gone server's answer,
// it was posted again at once, for ever.
func TestFailedPostWaitsForRestart(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, owner string }{
		{"no owner known", ""},
		{"the same server", ":1.7"},
		{"another server", ":1.8"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			n := one[Notify](t, plug(t, m, 27, devMTP, at(1)))
			m.Handle(NotificationPosted{Key: n.Key, Token: n.Token, ID: 7, Owner: ":1.7"}, at(1))
			sameEffects(t, "widget", m.Handle(ViewAttached{Name: ":1.5"}, at(2)), []Effect{CloseNotification{ID: 7}})

			n = one[Notify](t, m.Handle(ViewDetached{Name: ":1.5"}, at(3)))
			sameEffects(t, "failed", m.Handle(NotificationPosted{Key: n.Key, Token: n.Token, ID: 0, Owner: tt.owner}, at(3)), nil)
			sameEffects(t, "widget again", m.Handle(ViewAttached{Name: ":1.5"}, at(4)), nil)
			sameEffects(t, "widget gone again", m.Handle(ViewDetached{Name: ":1.5"}, at(5)), nil)
			mustHold(t, m, at(5))

			if n := one[Notify](t, m.Handle(NotifierRestarted{Owner: ":1.9"}, at(6))); n.ReplacesID != 0 {
				t.Errorf("re-post %+v replaces a dead id", n)
			}
		})
	}
}

// Review fix 1 and 5: a button acts on what its notification showed. After a
// switch to a danger mode the old "Always allow" never allows the new mode,
// whether the replacement is under way, failed, or shown without the
// button; and a second click while its command runs does nothing.
func TestNotificationButtonsActOnWhatWasShown(t *testing.T) {
	t.Parallel()

	attention := []Effect{EmitAttention{Key: keyPhone}}

	for _, tt := range []struct {
		name   string
		answer func(m *Machine, n Notify)
	}{
		{"replacement under way", func(*Machine, Notify) {}},
		{"replacement failed", func(m *Machine, n Notify) {
			m.Handle(NotificationPosted{Key: n.Key, Token: n.Token}, at(2))
		}},
		{"replacement shown", func(m *Machine, n Notify) {
			m.Handle(NotificationPosted{Key: n.Key, Token: n.Token, ID: 7}, at(2))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
			m.Handle(DeviceRemoved{ID: 27}, at(2))

			n := one[Notify](t, plug(t, m, 28, devKbADB, at(2)))
			tt.answer(m, n)

			sameEffects(t, "old allow", m.Handle(NotificationAction{ID: 7, Action: "allow-mode"}, at(3)), attention)
			mustHold(t, m, at(3))
		})
	}

	t.Run("second click while the command runs", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))

		if fx := m.Handle(NotificationAction{ID: 7, Action: "allow-mode"}, at(2)); len(only[RunStep](fx)) != 1 {
			t.Fatalf("first click: effects %v, want a RunStep", fx)
		}

		for _, action := range []string{"allow-mode", "allow-once", "dismiss"} {
			sameEffects(t, action, m.Handle(NotificationAction{ID: 7, Action: action}, at(2)), nil)
		}

		// nothing was queued behind the first command
		fx := m.Handle(StepFinished{Request: 1}, at(3))
		if s := m.Snapshot(at(3)); len(only[RunStep](fx)) != 0 || s.Busy != nil || len(s.Results) != 1 {
			t.Errorf("after the first: steps %v, busy %+v, results %+v; want none queued", only[RunStep](fx), s.Busy, s.Results)
		}
	})
}

// Follow-up b and j: allow buttons wait inputGuard after a replacement that
// keeps them, and a refused command opens the widget.
func TestAllowButtonsGuardAndRefusal(t *testing.T) {
	t.Parallel()

	devNet := "block" + strings.TrimPrefix(strings.Replace(strings.Replace(devTether, hashTether, hashTablet, 1), "1a2b:0002", "1a2b:0004", 1), "allow")

	for _, tt := range []struct {
		name    string
		after   time.Duration
		running bool
	}{
		{"click within the guard", 300 * time.Millisecond, false},
		{"click after the guard", 400 * time.Millisecond, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
			m.Handle(DeviceRemoved{ID: 27}, at(2))
			posted(t, m, plug(t, m, 28, devNet, at(2)), 7, at(2))

			fx := m.Handle(NotificationAction{ID: 7, Action: "allow-mode"}, at(2).Add(tt.after))
			if got := len(only[RunStep](fx)) == 1; got != tt.running || got == hasEffect[EmitAttention](fx) {
				t.Errorf("effects %v, want a RunStep %v (else EmitAttention)", fx, tt.running)
			}
		})
	}

	t.Run("refused command", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
		m.Handle(RulesListed{Rules: append(realRules(), RawRule{ID: 10, Rule: phoneBlock})}, at(1))

		sameEffects(t, "shadowed allow", m.Handle(NotificationAction{ID: 7, Action: "allow-mode"}, at(2)), []Effect{EmitAttention{Key: keyPhone}})
	})
}
