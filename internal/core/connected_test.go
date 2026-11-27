// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"testing"
	"time"
	"usbsentinel/internal/rule"
)

// insertAllowed inserts a device that a rule allows and returns the effects
// of its policy event.
func insertAllowed(t *testing.T, m *Machine, id DeviceID, text string, ruleID RuleID, now time.Time) []Effect {
	t.Helper()

	m.Handle(DeviceInserted{ID: id, Rule: text}, now)
	fx := m.Handle(PolicyApplied{ID: id, Target: rule.TargetAllow, Rule: text, RuleID: ruleID}, now)
	mustHold(t, m, now)

	return fx
}

func mouseConnected() Notification {
	return Notification{Summary: "Gaming Mouse connected", Body: "Mouse", Icon: "drive-removable-media-usb", Transient: true}
}

// "Only for devices usb-sentinel doesn't know": an allowed device whose key
// is not in the history gets a short transient notice, whether or not a
// widget is attached; nothing else does.
func TestConnectedNotice(t *testing.T) {
	t.Parallel()

	posted := []Effect{Notify{Key: keyMouse, N: mouseConnected()}}

	for _, tt := range []struct {
		name    string
		notices ConnectedNotices
		cfg     func(c *Config)
		view    bool // a widget is attached
		id      DeviceID
		text    string
		ruleID  RuleID
		want    []Effect
	}{
		{"allowed, not known, widget attached", NoticesUnknown, nil, true, 30, devMouse, 8, posted},
		{"allowed, not known, no widget", NoticesUnknown, nil, false, 30, devMouse, 8, posted},
		{"allowed, known from the history", NoticesUnknown, nil, true, 28, devTether, 9, nil},
		{"setting: KDE's notices (the default)", "", nil, true, 30, devMouse, 8, nil},
		{"setting: never", NoticesNever, nil, true, 30, devMouse, 8, nil},
		{"daemon started with --notify never", NoticesUnknown, func(c *Config) { c.Notify = NotifyNever }, true, 30, devMouse, 8, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, tt.cfg)
			if tt.view {
				m.Handle(ViewAttached{Name: ":1.50"}, at(1))
			}

			setPrefs(t, m, Preferences{ConnectedNotices: tt.notices})

			got := only[Notify](insertAllowed(t, m, tt.id, tt.text, tt.ruleID, at(6)))
			sameEffects(t, "policy event", asEffects(got), tt.want)
		})
	}
}

func asEffects(ns []Notify) []Effect {
	var out []Effect
	for _, n := range ns {
		out = append(out, n)
	}

	return out
}

// A built-in device is never remembered, so it would always be unknown: it
// gets no notice.
func TestConnectedNoticeSkipsBuiltinDevices(t *testing.T) {
	t.Parallel()

	m := upWith(t, phoneHistory(), realDevices()[:4], realRules())
	setPrefs(t, m, Preferences{ConnectedNotices: NoticesUnknown})

	if got := only[Notify](insertAllowed(t, m, 5, devCamera, 5, at(6))); len(got) != 0 {
		t.Errorf("notices %v, want none for the built-in camera", got)
	}
}

// A blocked device gets the question, not a connected notice; allowing it
// later is no new connection either.
func TestBlockedDeviceGetsOnlyTheQuestion(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	setPrefs(t, m, Preferences{ConnectedNotices: NoticesUnknown})

	q := one[Notify](t, plug(t, m, 31, devDisk, at(6)))
	if q.N.Transient || !q.N.Critical || q.N.Summary != "Blocked: USB Flash Disk" {
		t.Errorf("notification %+v, want the question", q.N)
	}

	fx := m.Handle(PolicyChanged{ID: 31, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devDisk, RuleID: ImplicitID}, at(7))
	if got := only[Notify](fx); len(got) != 0 {
		t.Errorf("notices %v after the allow, want none", got)
	}
}

// Once posted, the device is in the history: plugged in again, it gets no
// notice. The server's answer for a connected notice closes nothing, and its
// buttons and closing touch no prompt.
func TestConnectedNoticeOnce(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	setPrefs(t, m, Preferences{ConnectedNotices: NoticesUnknown})

	n := one[Notify](t, insertAllowed(t, m, 30, devMouse, 8, at(6)))
	if n.ReplacesID != 0 {
		t.Errorf("replaces %d, want a new notification", n.ReplacesID)
	}

	sameEffects(t, "posted", m.Handle(NotificationPosted{Key: keyMouse, Token: n.Token, ID: 40, Owner: ":1.9"}, at(6)), nil)
	sameEffects(t, "its body clicked", m.Handle(NotificationAction{ID: 40, Action: "default"}, at(7)), nil)
	sameEffects(t, "it expired", m.Handle(NotificationClosed{ID: 40, Reason: 1}, at(8)), nil)

	gone(m, 30, at(9))

	if got := only[Notify](insertAllowed(t, m, 32, devMouse, 8, at(20))); len(got) != 0 {
		t.Errorf("notices %v on the second plug, want none", got)
	}

	mustHold(t, m, at(20))
}

// The answer to a connected notice that failed, or came from a server that
// is gone, changes nothing either.
func TestConnectedNoticeAnswers(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		ev   func(token uint64) Event
	}{
		{"failed", func(tok uint64) Event { return NotificationPosted{Key: keyMouse, Token: tok, ID: 0} }},
		{"from a server that is gone", func(tok uint64) Event {
			return NotificationPosted{Key: keyMouse, Token: tok, ID: 41, Owner: ":1.8"}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			m.Handle(NotifierRestarted{Owner: ":1.9"}, at(1))
			setPrefs(t, m, Preferences{ConnectedNotices: NoticesUnknown})

			n := one[Notify](t, insertAllowed(t, m, 30, devMouse, 8, at(6)))
			sameEffects(t, tt.name, m.Handle(tt.ev(n.Token), at(6)), nil)

			if len(m.transient) != 0 {
				t.Errorf("tokens %v still waiting", m.transient)
			}
		})
	}
}

// Devices found by a listing (startup, resync) were not just plugged in.
func TestConnectedNoticeNotForListedDevices(t *testing.T) {
	t.Parallel()

	m := New(DefaultConfig(), phoneHistory(), t0)
	if _, _, err := m.Submit(Command{Kind: CmdSetPreferences, Prefs: Preferences{ConnectedNotices: NoticesUnknown}}, t0); err != nil {
		t.Fatal(err)
	}

	devs := realDevices()[:6]
	devs = append(devs, RawDevice{ID: 30, Rule: devMouse})

	if got := only[Notify](m.Handle(UsbGuardUp{Devices: devs, Rules: realRules()}, t0)); len(got) != 0 {
		t.Errorf("notices %v at startup, want none", got)
	}

	mustHold(t, m, t0)
}
