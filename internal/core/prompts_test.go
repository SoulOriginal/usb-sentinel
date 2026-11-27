// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"reflect"
	"strings"
	"testing"
	"usbsentinel/internal/rule"
)

// A phone leaving a mode that has a rule for one that has none: a new
// question, but one that says it is a mode switch (mockup b2's wording).
func TestSwitchFromAllowedModeAsks(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	m.Handle(DeviceInserted{ID: 28, Rule: devTether}, at(1))
	m.Handle(PolicyApplied{ID: 28, Target: rule.TargetAllow, Rule: devTether, RuleID: 9}, at(1))
	m.Handle(DeviceRemoved{ID: 28}, at(2))

	fx := plug(t, m, 29, devMTP, at(3))
	sameEffects(t, "policy", fx, []Effect{
		EmitAttention{Key: keyPhone},
		Notify{Key: keyPhone, N: note("Nimbus Phone switched to file transfer — blocked", labelMTP+"\nID 1a2b:0001 on port 1-3", allowActions())},
		relist,
	})

	s := m.Snapshot(at(3))
	want := []Prompt{{Key: keyPhone, DeviceID: 29, Kind: PromptQuestion, Origin: OriginInsert, PreviousMode: strPtr("USB tethering"), AttentionSeq: 1}}

	if !reflect.DeepEqual(s.Prompts, want) {
		t.Errorf("prompts = %+v, want %+v", s.Prompts, want)
	}

	if c := findDevice(t, s, keyPhone).Connected; !reflect.DeepEqual(c.PreviousMode, &PreviousMode{"USB tethering", at(3).Unix()}) {
		t.Errorf("previous mode = %+v, want USB tethering", c.PreviousMode)
	}

	checkOneSwitchEntry(t, s, "Nimbus Phone switched to file transfer, blocked")
}

func TestDismissWhileUnplugged(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		reinsert bool // the device is back, its policy event still to come
	}{
		{"in the grace period", false},
		{"between re-insert and policy event", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
			m.Handle(DeviceRemoved{ID: 27}, at(2))

			if tt.reinsert {
				m.Handle(DeviceInserted{ID: 28, Rule: devMTP}, at(3))
			}

			fx := m.Handle(NotificationAction{ID: 7, Action: "dismiss"}, at(3))
			mustHold(t, m, at(3))
			sameEffects(t, "keep blocked", fx, []Effect{CloseNotification{ID: 7}, ttl, EmitCommandFinished{Request: 1, OK: true}, relist})

			if !tt.reinsert {
				m.Handle(DeviceInserted{ID: 28, Rule: devMTP}, at(4))
			}

			// the same mode is back within grace: still kept blocked
			sameEffects(t, "policy", m.Handle(implicitBlock(28, devMTP), at(4)), []Effect{relist})
			mustHold(t, m, at(4))

			s := m.Snapshot(at(4))
			want := []Outcome{{Key: keyPhone, DeviceID: 27, Kind: OutcomeAnswered, How: HowKeptBlocked, Mode: labelMTP, Request: 1, At: at(3).Unix()}}

			if len(s.Prompts) != 0 || !reflect.DeepEqual(s.Outcomes, want) {
				t.Errorf("prompts %+v, outcomes %+v; want none, %+v", s.Prompts, s.Outcomes, want)
			}
		})
	}
}

func TestResyncWhilePromptsWait(t *testing.T) {
	t.Parallel()

	lister := func(devs ...RawDevice) UsbGuardUp {
		return UsbGuardUp{Devices: append(realDevices()[:6], devs...), Rules: realRules()}
	}

	t.Run("device back under a new id while its prompt lingers", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
		grace := one[ScheduleTimer](t, m.Handle(DeviceRemoved{ID: 27}, at(2)))

		// The listing continues the removal, as an insert would: the
		// lingering prompt goes on with the same notification (not closed
		// and posted again) and the grace timer is cancelled.
		fx := m.Handle(lister(RawDevice{28, devMTP}), at(3))
		mustHold(t, m, at(3))
		sameEffects(t, "refresh", fx, []Effect{CancelTimer{}, saveHis})

		s := m.Snapshot(at(3))
		if want := []Prompt{{Key: keyPhone, DeviceID: 28, Kind: PromptQuestion, Origin: OriginInsert, AttentionSeq: 1}}; !reflect.DeepEqual(s.Prompts, want) {
			t.Errorf("prompts = %+v, want %+v", s.Prompts, want)
		}

		if o := s.Outcomes; len(o) != 0 {
			t.Errorf("outcomes = %+v, want none: the question goes on", o)
		}

		if c := one[CloseNotification](t, m.Handle(changed(28, rule.TargetBlock, rule.TargetAllow, ImplicitID), at(4))); c.ID != 7 {
			t.Errorf("resolved: closed %d, want the notification 7 kept across the resync", c.ID)
		}

		// the cancelled grace timer firing late changes nothing
		if fx := m.Handle(TimerFired{Token: grace.Token}, at(6)); len(fx) != 0 {
			t.Errorf("grace over: effects %v, want none", fx)
		}
	})

	t.Run("device re-inserted, then missing from the listing", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
		m.Handle(DeviceRemoved{ID: 27}, at(2))
		m.Handle(DeviceInserted{ID: 28, Rule: devMTP}, at(3))

		fx := m.Handle(lister(), at(3))
		mustHold(t, m, at(3))
		sameEffects(t, "refresh", fx, []Effect{CloseNotification{ID: 7}, ttl})

		if s := m.Snapshot(at(3)); len(s.Prompts) != 0 || s.Outcomes[0].Kind != OutcomeUnplugged {
			t.Errorf("prompts %+v, outcomes %+v; want none, unplugged", s.Prompts, s.Outcomes)
		}
	})

	t.Run("same insertion under a new id", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))

		if fx := m.Handle(lister(RawDevice{40, devMTP}), at(2)); hasEffect[Notify](fx) || hasEffect[CloseNotification](fx) {
			t.Errorf("refresh effects %v, want the notification left alone", fx)
		}

		mustHold(t, m, at(2))

		want := []Prompt{{Key: keyPhone, DeviceID: 40, Kind: PromptQuestion, Origin: OriginInsert, AttentionSeq: 1}}
		if got := m.Snapshot(at(2)).Prompts; !reflect.DeepEqual(got, want) {
			t.Errorf("prompts = %+v, want %+v", got, want)
		}
	})
}

func TestUpdateMovesPromptWithItsKey(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	plug(t, m, 27, devMTP, at(1))

	reserialed := strings.Replace(devMTP, "NP7EXAMPLE001", "NP7EXAMPLE002", 1)
	m.Handle(DeviceUpdated{ID: 27, Rule: reserialed}, at(2))
	mustHold(t, m, at(2))

	if p := m.Snapshot(at(2)).Prompts; len(p) != 1 || p[0].Key != "1a2b\x00NP7EXAMPLE002" || p[0].DeviceID != 27 {
		t.Errorf("prompts = %+v, want the prompt under the new key", p)
	}
}

// A twin's card exists only under its port-qualified key, not in history:
// while its prompt lingers the card is drawn from the unplugged device.
func TestLingeringPromptKeepsItsCard(t *testing.T) {
	t.Parallel()

	base := Key("9c9c\x00CHEAP-CLONE-7")
	m := bare(t, nil)
	plug(t, m, 40, clone("1-2"), at(1))
	plug(t, m, 41, clone("1-4"), at(2))
	m.Handle(DeviceRemoved{ID: 41}, at(3))
	mustHold(t, m, at(3))

	s := m.Snapshot(at(3))
	if d := findDevice(t, s, base+"\x001-4"); d.Name != "USB Disk" || d.Connected != nil || d.Serial != "CHEAP-CLONE-7" {
		t.Errorf("lingering card = %+v, want the unplugged USB Disk", d)
	}

	if got, want := promptKeys(s), []Key{base, base + "\x001-4"}; !reflect.DeepEqual(got, want) {
		t.Errorf("prompt keys = %q, want %q", got, want)
	}
}

// A startup prompt that moves to another mode is a new question and asks for
// attention like one from an insert; a same-mode move keeps it quiet.
func TestMovedStartupPrompt(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		text      string
		origin    PromptOrigin
		attention uint64
	}{
		{"to another mode", devADB, OriginInsert, 1},
		{"in the same mode", devMTP, OriginStartup, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := started(t)
			m.Handle(DeviceRemoved{ID: 27}, at(1))

			fx := plug(t, m, 28, tt.text, at(2))
			if asked := hasEffect[EmitAttention](fx); asked != (tt.attention > 0) {
				t.Errorf("EmitAttention = %v, want %v", asked, tt.attention > 0)
			}

			if p := m.Snapshot(at(2)).Prompts; len(p) != 1 || p[0].DeviceID != 28 || p[0].Origin != tt.origin || p[0].AttentionSeq != tt.attention {
				t.Errorf("prompts = %+v, want origin %q, attention %d", p, tt.origin, tt.attention)
			}
		})
	}
}

// A prompt that moves to a device ends any other lingering prompt with the
// device's key: one question per key.
func TestRetargetEndsLingeringPromptOfSameKey(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	plug(t, m, 27, devMTP, at(1))

	p := m.prompts[0]
	other := &prompt{key: p.key, device: 26, mode: labelMTP, lingering: true}
	m.prompts = append(m.prompts, other)

	m.retarget(p, m.devices[27], at(2))

	if s := m.Snapshot(at(2)); len(s.Prompts) != 1 || len(s.Outcomes) != 1 || s.Outcomes[0].DeviceID != 26 {
		t.Errorf("prompts %+v, outcomes %+v; want the other one ended as unplugged", s.Prompts, s.Outcomes)
	}
}
