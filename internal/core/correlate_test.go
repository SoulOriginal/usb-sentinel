// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"reflect"
	"testing"
	"time"
)

// Two clones unplugged together come back one by one: each re-insert takes
// the prompt of the clone on its own port, then any left.
func TestReinsertPrefersSamePort(t *testing.T) {
	t.Parallel()

	base := Key("9c9c\x00CHEAP-CLONE-7")
	m := bare(t, nil)
	plug(t, m, 40, clone("1-2"), at(1))
	plug(t, m, 41, clone("1-4"), at(2))
	m.Handle(DeviceRemoved{ID: 40}, at(3))
	m.Handle(DeviceRemoved{ID: 41}, at(3))

	plug(t, m, 42, clone("1-4"), at(4))
	plug(t, m, 43, clone("1-6"), at(4))

	want := []Prompt{
		{Key: base, DeviceID: 43, Kind: PromptQuestion, Origin: OriginInsert, AttentionSeq: 1},
		{Key: base + "\x001-4", DeviceID: 42, Kind: PromptQuestion, Origin: OriginInsert, AttentionSeq: 2},
	}

	if got := m.Snapshot(at(4)).Prompts; !reflect.DeepEqual(got, want) {
		t.Errorf("prompts =\n%+v\nwant\n%+v", got, want)
	}
}

// A device that leaves again before its policy event hands the prompt it was
// to continue to its own grace period.
func TestRemovedAgainBeforeItsPolicyEvent(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
	m.Handle(DeviceRemoved{ID: 27}, at(2))
	m.Handle(DeviceInserted{ID: 28, Rule: devMTP}, at(3))

	rm := m.Handle(DeviceRemoved{ID: 28}, at(3))
	mustHold(t, m, at(3))
	sameEffects(t, "second remove", rm, []Effect{ScheduleTimer{After: 4 * time.Second}, relist})

	if p := m.Snapshot(at(3)).Prompts; len(p) != 1 || p[0].DeviceID != 27 {
		t.Errorf("prompts = %+v, want the one lingering on 27", p)
	}

	if fx := plug(t, m, 29, devMTP, at(4)); hasEffect[Notify](fx) || hasEffect[EmitAttention](fx) {
		t.Errorf("third plug-in: effects %v, want the prompt moved quietly", fx)
	}

	if p := m.Snapshot(at(4)).Prompts; len(p) != 1 || p[0].DeviceID != 29 || p[0].AttentionSeq != 1 {
		t.Errorf("prompts = %+v, want it on 29", p)
	}
}

// A device that switched modes shows where it came from for ModeMemory, even
// across a same-mode blip. It forgets once it stays away longer than grace,
// once ModeMemory runs out while it is away, or when USBGuard stops.
func TestPreviousModeAcrossABlip(t *testing.T) {
	t.Parallel()

	fromMTP := &PreviousMode{Label: labelMTP, ChangedAt: at(3).Unix()}

	// switched sets up the phone switched from file transfer to debugging at
	// t+3 and returns its ModeMemory timer.
	switched := func(t *testing.T) (*Machine, ScheduleTimer) {
		t.Helper()

		m := bare(t, nil)
		plug(t, m, 27, devMTP, at(1))
		m.Handle(DeviceRemoved{ID: 27}, at(2))
		memory := only[ScheduleTimer](m.Handle(DeviceInserted{ID: 28, Rule: devADB}, at(3)))
		m.Handle(implicitBlock(28, devADB), at(3))

		return m, memory[0]
	}

	previous := func(m *Machine, now time.Time) *PreviousMode {
		return findDevice(t, m.Snapshot(now), keyPhone).Connected.PreviousMode
	}

	t.Run("a same-mode blip keeps it until ModeMemory", func(t *testing.T) {
		t.Parallel()

		m, memory := switched(t)
		if rm := m.Handle(DeviceRemoved{ID: 28}, at(10)); hasEffect[CancelTimer](rm) {
			t.Errorf("unplug cancelled a timer: %v", rm)
		}

		ins := m.Handle(DeviceInserted{ID: 29, Rule: devADB}, at(11))
		if len(only[CancelTimer](ins)) != 1 || hasEffect[ScheduleTimer](ins) {
			t.Errorf("re-insert effects %v, want only the grace timer cancelled", ins)
		}

		m.Handle(implicitBlock(29, devADB), at(11))
		mustHold(t, m, at(11))

		if got := previous(m, at(11)); !reflect.DeepEqual(got, fromMTP) {
			t.Errorf("previous mode after the blip = %+v, want %+v", got, fromMTP)
		}

		seq := m.Seq()
		if m.Handle(TimerFired{Token: memory.Token}, at(63)); previous(m, at(63)) != nil || m.Seq() == seq {
			t.Errorf("ModeMemory over: previous mode %+v, seq %d -> %d", previous(m, at(63)), seq, m.Seq())
		}
	})

	t.Run("away longer than grace", func(t *testing.T) {
		t.Parallel()

		m, memory := switched(t)
		grace := one[ScheduleTimer](t, m.Handle(DeviceRemoved{ID: 28}, at(10)))

		if fx := m.Handle(TimerFired{Token: grace.Token}, at(14)); !reflect.DeepEqual(only[CancelTimer](fx), []CancelTimer{{Token: memory.Token}}) {
			t.Errorf("grace over: effects %v, want the ModeMemory timer cancelled", fx)
		}

		plug(t, m, 29, devADB, at(20))

		if got := previous(m, at(20)); got != nil {
			t.Errorf("previous mode after a real replug = %+v, want none", got)
		}
	})

	t.Run("ModeMemory runs out while it is away", func(t *testing.T) {
		t.Parallel()

		m, memory := switched(t)
		m.Handle(DeviceRemoved{ID: 28}, at(62))

		seq := m.Seq()
		if fx := m.Handle(TimerFired{Token: memory.Token}, at(63)); len(fx) != 0 || m.Seq() != seq {
			t.Errorf("ModeMemory over while away: effects %v, seq %d -> %d; want nothing visible", fx, seq, m.Seq())
		}

		plug(t, m, 29, devADB, at(64))
		mustHold(t, m, at(64))

		if got := previous(m, at(64)); got != nil {
			t.Errorf("previous mode = %+v, want none", got)
		}
	})

	t.Run("USBGuard stops while it is away", func(t *testing.T) {
		t.Parallel()

		m, memory := switched(t)
		grace := one[ScheduleTimer](t, m.Handle(DeviceRemoved{ID: 28}, at(10)))

		down := only[CancelTimer](m.Handle(UsbGuardDown{}, at(11)))
		if want := []CancelTimer{{Token: grace.Token}, {Token: memory.Token}}; !reflect.DeepEqual(down, want) {
			t.Errorf("down cancelled %v, want %v", down, want)
		}
	})
}
