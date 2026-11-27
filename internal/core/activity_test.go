// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"strings"
	"testing"
	"unicode"
	"usbsentinel/internal/rule"
)

// plugCycles plugs the gaming mouse in and out n times: two entries each.
func plugCycles(m *Machine, n int) {
	for i := range n {
		id := DeviceID(100 + i)
		m.Handle(DeviceInserted{ID: id, Rule: devMouse}, at(2*i))
		m.Handle(PolicyApplied{ID: id, Target: rule.TargetAllow, Rule: devMouse, RuleID: 8}, at(2*i))
		gone(m, id, at(2*i+1))
	}
}

func configWith(f func(c *Config)) Config {
	c := DefaultConfig()
	f(&c)

	return c
}

func TestActivityRing(t *testing.T) {
	t.Parallel()

	t.Run("limit 50, newest first, 20 in the snapshot", func(t *testing.T) {
		t.Parallel()

		m := started(t)
		plugCycles(m, 30)
		mustHold(t, m, at(60))

		if n := len(m.activity); n != 50 {
			t.Errorf("%d entries kept, want 50", n)
		}

		a := m.Snapshot(at(60)).Activity
		if len(a) != 20 {
			t.Fatalf("%d entries in the snapshot, want 20", len(a))
		}

		for i, e := range a {
			cycle := 29 - i/2
			want := ActivityEntry{At: at(2*cycle + 1).Unix(), Key: keyMouse, Kind: ActivityUnplugged, Text: "Gaming Mouse was unplugged"}

			if i%2 == 1 {
				want = ActivityEntry{At: at(2 * cycle).Unix(), Key: keyMouse, Kind: ActivityConnected, Text: "Gaming Mouse connected, allowed by your rule"}
			}

			if e != want {
				t.Errorf("entry %d = %+v, want %+v", i, e, want)
			}
		}
	})

	t.Run("snapshot never shows more than is kept", func(t *testing.T) {
		t.Parallel()

		m := New(configWith(func(c *Config) { c.ActivityLimit, c.ActivityInSnapshot = 3, 10 }), History{}, t0)
		m.Handle(UsbGuardUp{Rules: realRules()}, t0)
		plugCycles(m, 4)
		mustHold(t, m, at(8))

		if a := m.Snapshot(at(8)).Activity; len(a) != 3 || a[0].Kind != ActivityUnplugged {
			t.Errorf("activity = %+v, want the newest 3", a)
		}
	})

	t.Run("a limit of zero keeps nothing", func(t *testing.T) {
		t.Parallel()

		m := New(configWith(func(c *Config) { c.ActivityLimit = 0 }), History{}, t0)
		m.Handle(UsbGuardUp{Rules: realRules()}, t0)
		plugCycles(m, 2)

		if a := m.Snapshot(at(4)).Activity; a == nil || len(a) != 0 {
			t.Errorf("activity = %#v, want an empty list", a)
		}
	})
}

// An unplug logged when its grace period ends goes under the time it
// happened; when the ring has filled with newer entries meanwhile, it is
// already too old to keep.
func TestDeferredUnplugOlderThanTheRing(t *testing.T) {
	t.Parallel()

	m := bare(t, func(c *Config) { c.ActivityLimit = 2 })
	m.Handle(DeviceInserted{ID: 30, Rule: devMouse}, at(1))
	m.Handle(PolicyApplied{ID: 30, Target: rule.TargetAllow, Rule: devMouse, RuleID: 8}, at(1))
	grace := m.Handle(DeviceRemoved{ID: 30}, at(2))

	plug(t, m, 31, devDisk, at(3))
	m.Handle(PolicyChanged{ID: 31, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devDisk, RuleID: ImplicitID}, at(4))

	before, seq := m.Snapshot(at(4)).Activity, m.Seq()

	for _, e := range grace {
		if st, ok := e.(ScheduleTimer); ok {
			m.Handle(TimerFired{Token: st.Token}, at(6))
		}
	}

	if got := m.Snapshot(at(6)).Activity; m.Seq() != seq || len(got) != 2 || got[0] != before[0] || got[1] != before[1] {
		t.Errorf("activity %+v (seq %d -> %d), want unchanged %+v", got, seq, m.Seq(), before)
	}
}

// Device names are data: a right-to-left override or a line break in one
// must not reorder or split the activity line around it.
func TestActivityTextSanitisesNames(t *testing.T) {
	t.Parallel()

	const hostile = `name "Gaming\xe2\x80\xae Mouse\x0aX"`

	mouse := strings.Replace(devMouse, `name "Gaming Mouse"`, hostile, 1)
	mtp := strings.Replace(devMTP, `name "Nimbus Phone"`, hostile, 1)
	tether := strings.Replace(strings.Replace(devTether, `name "Nimbus Phone"`, hostile, 1), "allow", "block", 1)

	m := bare(t, nil)
	m.Handle(DeviceInserted{ID: 30, Rule: mouse}, at(1))
	m.Handle(PolicyApplied{ID: 30, Target: rule.TargetAllow, Rule: mouse, RuleID: 8}, at(1))
	m.Handle(PolicyChanged{ID: 30, Old: rule.TargetAllow, New: rule.TargetBlock, Rule: mouse, RuleID: ImplicitID}, at(2))
	gone(m, 30, at(3))

	plug(t, m, 27, mtp, at(4))
	m.Handle(DeviceRemoved{ID: 27}, at(5))
	plug(t, m, 28, tether, at(6))

	m.Handle(UsbGuardUp{Devices: append(realDevices()[:6], RawDevice{ID: 31, Rule: mouse}), Rules: realRules()}, at(7))
	m.Handle(UsbGuardUp{Devices: realDevices()[:6], Rules: realRules()}, at(8))
	mustHold(t, m, at(8))

	kinds := map[ActivityKind]bool{}

	for _, e := range m.activity {
		kinds[e.Kind] = true

		if strings.ContainsFunc(e.Text, func(r rune) bool { return unicode.Is(unicode.Bidi_Control, r) || unicode.IsControl(r) }) {
			t.Errorf("activity %s: %q keeps a control character", e.Kind, e.Text)
		}

		if e.Key != "" && !strings.HasPrefix(e.Text, "Gaming Mouse X ") {
			t.Errorf("activity %s: %q, want it to start with the cleaned name", e.Kind, e.Text)
		}
	}

	for _, k := range []ActivityKind{ActivityConnected, ActivityBlocked, ActivityUnplugged, ActivityModeSwitched} {
		if !kinds[k] {
			t.Errorf("no %s entry among %+v", k, m.activity)
		}
	}
}
