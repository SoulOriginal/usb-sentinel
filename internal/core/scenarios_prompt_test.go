// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"usbsentinel/internal/classify"
	"usbsentinel/internal/rule"
)

// More fictional devices for the prompt scenarios. No rule of realRules
// matches them, so USBGuard blocks them by its implicit policy.
const (
	hashADB    = "QWRiQWRiQWRiQWRiQWRiQWRiQWRiQWRiQWRiQWRiMDA="
	hashKbADB  = "S2JBZGJLYkFkYktiQWRiS2JBZGJLYkFkYktiQWRiMDA="
	hashTablet = "VGFiVGFiVGFiVGFiVGFiVGFiVGFiVGFiVGFiVGFiMDA="
	hashAudio  = "QXVkQXVkQXVkQXVkQXVkQXVkQXVkQXVkQXVkQXVkMDA="
	hashBoard  = "QnJkQnJkQnJkQnJkQnJkQnJkQnJkQnJkQnJkQnJkMDA="

	// The phone in file transfer plus debugging, and in a mode that also types.
	devADB   = `block id 1a2b:0003 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashADB + `" parent-hash "` + hashUsb1 + `" via-port "1-3" with-interface { 06:01:01 ff:42:01 } with-connect-type "hotplug"`
	devKbADB = `block id 1a2b:0005 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashKbADB + `" parent-hash "` + hashUsb1 + `" via-port "1-3" with-interface { 03:01:01 ff:42:01 } with-connect-type "hotplug"`
	// A flash disk that also says it is a keyboard.
	devDisk = `block id 1234:5678 serial "FD1EXAMPLE001" name "USB Flash Disk" hash "` + hashDisk + `" parent-hash "` + hashUsb1 + `" via-port "1-4" with-interface { 08:06:50 03:01:01 } with-connect-type "hotplug"`
	// The receiver on another hub, where its rule (parent-hash) does not match.
	devRecvB = `block id 3c4d:0101 serial "WR5EXAMPLE001" name "Wireless Receiver" hash "` + hashRecv + `" parent-hash "` + hashUsb2 + `" via-port "2-1" with-interface { 03:01:02 03:01:01 03:00:00 } with-connect-type "hotplug"`
	// The Gaming Mouse on another hub: a boot mouse plus a generic HID
	// interface (for macros), which can type.
	devMouseB = `block id 3c4d:0102 serial "GM3EXAMPLE001" name "Gaming Mouse" hash "` + hashMouse + `" parent-hash "` + hashUsb2 + `" via-port "2-2" with-interface { 03:01:02 03:00:00 } with-connect-type "hotplug"`
	// A maker board in the shape DIY keystroke injectors use: a serial port
	// and a generic HID interface without the boot keyboard protocol.
	devBoard = `block id 7a7a:8036 serial "MB1EXAMPLE001" name "Maker Board" hash "` + hashBoard + `" parent-hash "` + hashUsb1 + `" via-port "1-7" with-interface { 02:02:01 0a:00:00 03:00:00 } with-connect-type "hotplug"`
	// A tablet offering USB tethering.
	devTablet = `block id 4e5f:0002 serial "ZT9EXAMPLE001" name "Zephyr Tablet" hash "` + hashTablet + `" parent-hash "` + hashUsb1 + `" via-port "1-6" with-interface { 02:0d:00 0a:00:01 0a:00:01 } with-connect-type "hotplug"`

	ruleADBBlock = `block id 1a2b:0003 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashADB + `" parent-hash "` + hashUsb1 + `" with-interface { 06:01:01 ff:42:01 } with-connect-type "hotplug"`

	keyTablet = Key("4e5f\x00ZT9EXAMPLE001")

	labelMTP = "File transfer (MTP/PTP)"
	labelADB = "File transfer (MTP/PTP) and Android debugging (ADB)"
)

// devAudio is a serial-less audio adapter on a port of the first hub.
func devAudio(port string) string {
	return `block id 5e6f:0010 serial "" name "Audio Adapter" hash "` + hashAudio + `" parent-hash "` + hashUsb1 + `" via-port "` + port + `" with-interface { 01:01:00 01:02:00 } with-connect-type "hotplug"`
}

func keyAudio(port string) Key { return Key("port\x00" + hashUsb1 + "\x00" + port) }

// bare is the fictional machine with nothing plugged in but its controllers,
// camera and Bluetooth radio; f adjusts the default config.
func bare(t *testing.T, f func(c *Config)) *Machine {
	t.Helper()

	cfg := DefaultConfig()
	if f != nil {
		f(&cfg)
	}

	m := New(cfg, phoneHistory(), t0)
	m.Handle(UsbGuardUp{Devices: realDevices()[:6], Rules: realRules()}, t0)
	mustHold(t, m, t0)

	return m
}

func implicitBlock(id DeviceID, text string) PolicyApplied {
	return PolicyApplied{ID: id, Target: rule.TargetBlock, Rule: text, RuleID: ImplicitID}
}

// plug inserts a device that USBGuard blocks by its implicit policy and
// returns the effects of the policy event.
func plug(t *testing.T, m *Machine, id DeviceID, text string, now time.Time) []Effect {
	t.Helper()

	m.Handle(DeviceInserted{ID: id, Rule: text}, now)
	fx := m.Handle(implicitBlock(id, text), now)
	mustHold(t, m, now)

	return fx
}

// posted answers the one Notify in fx with the server's id, as the shell does.
func posted(t *testing.T, m *Machine, fx []Effect, id uint32, now time.Time) {
	t.Helper()

	n := one[Notify](t, fx)
	if got := m.Handle(NotificationPosted{Key: n.Key, Token: n.Token, ID: id}, now); len(got) != 0 {
		t.Fatalf("NotificationPosted: effects %v, want none", got)
	}
}

// unplug removes a device and lets its grace period pass.
func unplug(t *testing.T, m *Machine, id DeviceID, now time.Time) []Effect {
	t.Helper()

	fx := m.Handle(DeviceRemoved{ID: id}, now)
	fx = append(fx, m.Handle(TimerFired{Token: one[ScheduleTimer](t, fx).Token}, now.Add(4*time.Second))...)
	mustHold(t, m, now.Add(4*time.Second))

	return fx
}

func only[T Effect](fx []Effect) []T {
	var out []T

	for _, e := range fx {
		if v, ok := e.(T); ok {
			out = append(out, v)
		}
	}

	return out
}

func one[T Effect](t *testing.T, fx []Effect) T {
	t.Helper()

	got := only[T](fx)
	if len(got) != 1 {
		var zero T

		t.Fatalf("effects %v: want exactly one %T", fx, zero)
	}

	return got[0]
}

// untimed blanks the timer and Notify tokens, which only need to be unique. No effects
// is nil.
func untimed(fx []Effect) []Effect {
	var out []Effect

	for _, e := range fx {
		switch v := e.(type) {
		case ScheduleTimer:
			e = ScheduleTimer{After: v.After}
		case CancelTimer:
			e = CancelTimer{}
		case Notify:
			v.Token = 0
			e = v
		}

		out = append(out, e)
	}

	return out
}

func sameEffects(t *testing.T, what string, got, want []Effect) {
	t.Helper()

	if !reflect.DeepEqual(untimed(got), want) {
		t.Errorf("%s: effects\n%#v\nwant\n%#v", what, untimed(got), want)
	}
}

// allowActions are the buttons of a device that cannot type, with the
// default answer (Allow until unplugged) first.
func allowActions() []Action {
	return []Action{{"allow-once", "Until unplugged"}, {"allow-mode", "Always allow"}, {"dismiss", "Keep blocked"}, {"default", "Review…"}}
}

func reviewActions() []Action {
	return []Action{{"default", "Review…"}, {"dismiss", "Keep blocked"}}
}

func note(summary, body string, actions []Action) Notification {
	return Notification{Summary: summary, Body: body, Icon: "drive-removable-media-usb", Actions: actions, Critical: true}
}

func phoneNote() Notification {
	return note("Blocked: Nimbus Phone", labelMTP+"\nID 1a2b:0001 on port 1-3", allowActions())
}

func strPtr(s string) *string { return &s }

func promptKeys(s Snapshot) []Key {
	keys := make([]Key, 0, len(s.Prompts))
	for _, p := range s.Prompts {
		keys = append(keys, p.Key)
	}

	return keys
}

var (
	ttl     = ScheduleTimer{After: 5 * time.Minute} //nolint:gochecknoglobals // expected effect
	relist  = RelistRules{}                         //nolint:gochecknoglobals // expected effect
	saveHis = SaveHistory{}                         //nolint:gochecknoglobals // expected effect
)

// S1: a device a rule allows gets no prompt.
func TestInsertAllowedByRuleNoPrompt(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		id       DeviceID
		text     string
		ruleID   RuleID
		activity string
	}{
		{"phone in a mode with a rule", 28, devTether, 9, "Nimbus Phone connected, allowed by your rule"},
		{"mouse with a rule", 30, devMouse, 8, "Gaming Mouse connected, allowed by your rule"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			ins := m.Handle(DeviceInserted{ID: tt.id, Rule: tt.text}, at(1))
			pol := m.Handle(PolicyApplied{ID: tt.id, Target: rule.TargetAllow, Rule: tt.text, RuleID: tt.ruleID}, at(1))
			mustHold(t, m, at(1))

			sameEffects(t, "insert", ins, []Effect{saveHis, relist})
			sameEffects(t, "policy", pol, []Effect{relist})

			s := m.Snapshot(at(1))
			if len(s.Prompts) != 0 || s.Activity[0].Text != tt.activity {
				t.Errorf("prompts %+v, newest activity %q; want none, %q", s.Prompts, s.Activity[0].Text, tt.activity)
			}
		})
	}
}

// S2: a device blocked by the implicit policy gets a prompt and attention, a notification per policy.
func TestInsertBlockedImplicitPrompts(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		policy NotifyPolicy
		view   bool
		notify bool
	}{
		{"auto without a widget", NotifyAuto, false, true},
		{"auto with a widget", NotifyAuto, true, false},
		{"always with a widget", NotifyAlways, true, true},
		{"never", NotifyNever, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, func(c *Config) { c.Notify = tt.policy })
			if tt.view {
				m.Handle(ViewAttached{Name: ":1.42"}, t0)
			}

			ins := m.Handle(DeviceInserted{ID: 27, Rule: devMTP}, at(1))
			if sameEffects(t, "insert", ins, []Effect{saveHis, relist}); len(m.Snapshot(at(1)).Prompts) != 0 {
				t.Errorf("prompt before the policy event")
			}

			fx := m.Handle(implicitBlock(27, devMTP), at(1))
			mustHold(t, m, at(1))

			want := []Effect{EmitAttention{Key: keyPhone}}
			if tt.notify {
				want = append(want, Notify{Key: keyPhone, N: phoneNote()})
			}

			sameEffects(t, "policy", fx, append(want, relist))

			wantP := []Prompt{{Key: keyPhone, DeviceID: 27, Kind: PromptQuestion, Origin: OriginInsert, AttentionSeq: 1}}
			if got := m.Snapshot(at(1)).Prompts; !reflect.DeepEqual(got, wantP) {
				t.Errorf("prompts = %+v, want %+v", got, wantP)
			}
		})
	}
}

// S3: a device blocked by an explicit rule gets no prompt.
func TestExplicitBlockRuleNoPrompt(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		rules []RawRule
		ev    PolicyApplied
	}{
		{"block rule", append(realRules(), RawRule{14, ruleDiskBlock}), PolicyApplied{ID: 31, Target: rule.TargetBlock, Rule: devDisk, RuleID: 14}},
		{"rejected", realRules(), PolicyApplied{ID: 31, Target: rule.TargetReject, Rule: devDisk, RuleID: ImplicitID}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := upWith(t, History{}, realDevices()[:6], tt.rules)
			m.Handle(DeviceInserted{ID: 31, Rule: devDisk}, at(1))
			sameEffects(t, "policy", m.Handle(tt.ev, at(1)), []Effect{relist})
			mustHold(t, m, at(1))

			s := m.Snapshot(at(1))
			if len(s.Prompts) != 0 || findDevice(t, s, keyDisk).Connected.State != StateBlocked {
				t.Errorf("prompts %+v, disk %+v; want none, blocked", s.Prompts, findDevice(t, s, keyDisk).Connected)
			}
		})
	}
}

// S4: a switch to another blocked mode moves the prompt and replaces its notification.
func TestModeSwitchBlockedToBlockedMovesPrompt(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))

	rm := m.Handle(DeviceRemoved{ID: 27}, at(2))
	linger := one[ScheduleTimer](t, rm)
	sameEffects(t, "remove", rm, []Effect{ScheduleTimer{After: 4 * time.Second}, saveHis, relist})

	if p := m.Snapshot(at(2)).Prompts; len(p) != 1 || p[0].DeviceID != 27 {
		t.Fatalf("prompts while unplugged = %+v, want the lingering one", p)
	}

	ins := m.Handle(DeviceInserted{ID: 28, Rule: devADB}, at(3))
	if c := one[CancelTimer](t, ins); c.Token != linger.Token {
		t.Errorf("insert cancelled timer %d, want the grace timer %d", c.Token, linger.Token)
	}

	memory := one[ScheduleTimer](t, ins)
	sameEffects(t, "insert", ins, []Effect{CancelTimer{}, ScheduleTimer{After: time.Minute}, saveHis, relist})

	fx := m.Handle(implicitBlock(28, devADB), at(3))
	mustHold(t, m, at(3))
	sameEffects(t, "policy", fx, []Effect{
		EmitAttention{Key: keyPhone},
		Notify{Key: keyPhone, ReplacesID: 7, N: note(
			"Nimbus Phone switched to file transfer and Android debugging — blocked",
			labelADB+"\nID 1a2b:0003 on port 1-3", allowActions())},
		relist,
	})

	s := m.Snapshot(at(3))
	want := []Prompt{{Key: keyPhone, DeviceID: 28, Kind: PromptQuestion, Origin: OriginInsert, PreviousMode: strPtr(labelMTP), AttentionSeq: 2}}

	if !reflect.DeepEqual(s.Prompts, want) {
		t.Errorf("prompts = %+v, want %+v", s.Prompts, want)
	}

	if c := findDevice(t, s, keyPhone).Connected; c.ID != 28 || !reflect.DeepEqual(c.PreviousMode, &PreviousMode{labelMTP, at(3).Unix()}) {
		t.Errorf("connected = %+v, want id 28 switched from file transfer", c)
	}

	checkOneSwitchEntry(t, s, "Nimbus Phone switched to file transfer and Android debugging, blocked")

	if len(s.Outcomes) != 0 {
		t.Errorf("outcomes = %+v, want none: the question goes on", s.Outcomes)
	}

	// the replacement keeps its id; the device's previous mode fades after
	// ModeMemory, the prompt's stays
	m.Handle(NotificationPosted{Key: keyPhone, Token: 2, ID: 7}, at(3))

	seq := m.Seq()
	if fx := m.Handle(TimerFired{Token: memory.Token}, at(63)); len(fx) != 0 || m.Seq() == seq {
		t.Errorf("mode memory: effects %v, seq %d -> %d; want none, a bump", fx, seq, m.Seq())
	}

	s = m.Snapshot(at(63))
	if findDevice(t, s, keyPhone).Connected.PreviousMode != nil || s.Prompts[0].PreviousMode == nil {
		t.Errorf("after mode memory: device %+v, prompt %+v", findDevice(t, s, keyPhone).Connected.PreviousMode, s.Prompts[0])
	}
}

// checkOneSwitchEntry: the switch is one "switched to" entry, not an unplug
// and a connect.
func checkOneSwitchEntry(t *testing.T, s Snapshot, text string) {
	t.Helper()

	if a := s.Activity[0]; a.Kind != ActivityModeSwitched || a.Text != text || a.Key != keyPhone {
		t.Errorf("newest activity = %+v, want mode-switched %q", a, text)
	}

	for _, a := range s.Activity {
		if a.Kind == ActivityUnplugged {
			t.Errorf("activity has %+v during a mode switch", a)
		}
	}
}

// S5: a switch to a decided mode ends the prompt.
func TestModeSwitchToAllowedResolves(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		rules    []RawRule
		text     string
		ev       PolicyApplied
		how      OutcomeHow
		mode     string
		activity string
	}{
		{
			"to a mode allowed by a rule", realRules(), devTether,
			PolicyApplied{ID: 28, Target: rule.TargetAllow, Rule: devTether, RuleID: 9},
			HowAlwaysAllowed, "USB tethering", "Nimbus Phone switched to USB tethering, allowed by your rule",
		},
		{
			"to a mode allowed without a rule", realRules(), devADB,
			PolicyApplied{ID: 28, Target: rule.TargetAllow, Rule: devADB, RuleID: ImplicitID},
			HowAllowedOnce, labelADB, "Nimbus Phone switched to file transfer and Android debugging, allowed",
		},
		{
			"to a mode blocked by a rule", append(realRules(), RawRule{10, ruleADBBlock}), devADB,
			PolicyApplied{ID: 28, Target: rule.TargetBlock, Rule: devADB, RuleID: 10},
			HowAlwaysBlocked, labelADB, "Nimbus Phone switched to file transfer and Android debugging, blocked by your rule",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := upWith(t, phoneHistory(), realDevices()[:6], tt.rules)
			posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
			m.Handle(DeviceRemoved{ID: 27}, at(2))
			m.Handle(DeviceInserted{ID: 28, Rule: tt.text}, at(3))

			fx := m.Handle(tt.ev, at(3))
			mustHold(t, m, at(3))
			sameEffects(t, "policy", fx, []Effect{CloseNotification{ID: 7}, ttl, relist})

			s := m.Snapshot(at(3))
			want := []Outcome{{Key: keyPhone, DeviceID: 28, Kind: OutcomeModeSwitched, How: tt.how, Mode: tt.mode, At: at(3).Unix()}}

			if len(s.Prompts) != 0 || !reflect.DeepEqual(s.Outcomes, want) {
				t.Errorf("prompts %+v, outcomes %+v; want none, %+v", s.Prompts, s.Outcomes, want)
			}

			checkOneSwitchEntry(t, s, tt.activity)
		})
	}
}

// S6: an unplugged prompt lingers for the grace period, then ends.
func TestUnplugLingersThenCloses(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 31, devDisk, at(1)), 7, at(1))

	rm := m.Handle(DeviceRemoved{ID: 31}, at(2))
	if hasEffect[CloseNotification](rm) {
		t.Errorf("remove closed the notification: %v", rm)
	}

	s := m.Snapshot(at(2))
	if d := findDevice(t, s, keyDisk); len(s.Prompts) != 1 || d.Connected != nil || d.Name != "USB Flash Disk" {
		t.Errorf("while lingering: prompts %+v, card %+v; want the prompt and a not-connected card", s.Prompts, d)
	}

	if s.Activity[0].Kind == ActivityUnplugged {
		t.Errorf("unplugged logged before the grace period ended")
	}

	fx := m.Handle(TimerFired{Token: one[ScheduleTimer](t, rm).Token}, at(6))
	mustHold(t, m, at(6))
	sameEffects(t, "grace over", fx, []Effect{CloseNotification{ID: 7}, ttl})

	s = m.Snapshot(at(6))
	want := []Outcome{{Key: keyDisk, DeviceID: 31, Kind: OutcomeUnplugged, Mode: "Storage and keyboard", At: at(6).Unix()}}

	if len(s.Prompts) != 0 || !reflect.DeepEqual(s.Outcomes, want) || hasDevice(s, keyDisk) {
		t.Errorf("after grace: prompts %+v, outcomes %+v, disk listed %v", s.Prompts, s.Outcomes, hasDevice(s, keyDisk))
	}

	wantA := ActivityEntry{At: at(2).Unix(), Key: keyDisk, Kind: ActivityUnplugged, Text: "USB Flash Disk was unplugged"}
	if s.Activity[0] != wantA {
		t.Errorf("newest activity = %+v, want %+v", s.Activity[0], wantA)
	}
}

// S7: a re-insert after the grace period is a new prompt.
func TestReinsertAfterGraceIsNewPrompt(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
	unplug(t, m, 27, at(2))

	ins := m.Handle(DeviceInserted{ID: 28, Rule: devMTP}, at(7))
	sameEffects(t, "insert", ins, []Effect{saveHis, relist})

	fx := m.Handle(implicitBlock(28, devMTP), at(7))
	mustHold(t, m, at(7))
	sameEffects(t, "policy", fx, []Effect{EmitAttention{Key: keyPhone}, Notify{Key: keyPhone, N: phoneNote()}, relist})

	s := m.Snapshot(at(7))
	want := []Prompt{{Key: keyPhone, DeviceID: 28, Kind: PromptQuestion, Origin: OriginInsert, AttentionSeq: 2}}

	if !reflect.DeepEqual(s.Prompts, want) || findDevice(t, s, keyPhone).Connected.PreviousMode != nil {
		t.Errorf("prompts %+v, previous mode %+v; want a new prompt, none", s.Prompts, findDevice(t, s, keyPhone).Connected.PreviousMode)
	}

	if s.Activity[0].Kind != ActivityConnected || s.Activity[1].Kind != ActivityUnplugged {
		t.Errorf("activity = %+v, want connected after unplugged", s.Activity[:2])
	}
}

// S8: serial-less twins on two ports keep separate prompts.
func TestSerialLessDevicesOnTwoPortsStaySeparate(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	plug(t, m, 40, devAudio("1-6"), at(1))
	plug(t, m, 41, devAudio("1-7"), at(2))

	s := m.Snapshot(at(2))
	if got, want := promptKeys(s), []Key{keyAudio("1-6"), keyAudio("1-7")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("prompt keys = %q, want %q", got, want)
	}

	// the first one comes back on its own port: its prompt follows, the other stays
	m.Handle(DeviceRemoved{ID: 40}, at(3))

	fx := plug(t, m, 42, devAudio("1-6"), at(3))
	if hasEffect[EmitAttention](fx) || hasEffect[Notify](fx) {
		t.Errorf("same-mode re-insert asked again: %v", fx)
	}

	s = m.Snapshot(at(3))
	if p := s.Prompts; len(p) != 2 || p[0].Key != keyAudio("1-6") || p[0].DeviceID != 42 || p[1].DeviceID != 41 || p[0].AttentionSeq != 1 {
		t.Errorf("prompts = %+v, want 1-6 on device 42, 1-7 on 41", p)
	}
}

// S9: the same serial from another vendor is another device.
func TestSameSerialOtherVendorStaysSeparate(t *testing.T) {
	t.Parallel()

	reader := func(vendor, hash, port string) string {
		return `block id ` + vendor + `:0001 serial "SN-0001" name "Card Reader" hash "` + hash + `" parent-hash "` + hashUsb1 +
			`" via-port "` + port + `" with-interface 08:06:50 with-connect-type "hotplug"`
	}
	readerA := reader("5e6f", "UmVhZGVyQVJlYWRlckFSZWFkZXJBUmVhZGVyQTAwMDA=", "1-6")
	readerB := reader("6a7b", "UmVhZGVyQlJlYWRlckJSZWFkZXJCUmVhZGVyQjAwMDA=", "1-7")

	m := bare(t, nil)
	plug(t, m, 40, readerA, at(1))
	plug(t, m, 41, readerB, at(2))

	// A leaves; another B-vendor reader arrives on A's port: A's prompt
	// lingers, the newcomer gets its own
	m.Handle(DeviceRemoved{ID: 40}, at(3))
	plug(t, m, 42, strings.Replace(readerB, `"1-7"`, `"1-6"`, 1), at(3))

	s := m.Snapshot(at(3))
	want := []Key{"5e6f\x00SN-0001", "6a7b\x00SN-0001", "6a7b\x00SN-0001\x001-6"}

	if got := promptKeys(s); !reflect.DeepEqual(got, want) {
		t.Errorf("prompt keys = %q, want %q", got, want)
	}

	if s.Prompts[0].DeviceID != 40 || s.Prompts[2].AttentionSeq != 3 {
		t.Errorf("prompts = %+v, want A lingering on 40 and a new one", s.Prompts)
	}
}

// S10: controllers never prompt.
func TestControllersIgnored(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, text string }{
		{"root hub", strings.Replace(devUsb1, "allow", "block", 1)},
		{"device on a root port", strings.Replace(devAudio("usb3"), "5e6f", "5e70", 1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			seq := m.Seq()

			for _, ev := range []Event{DeviceInserted{ID: 60, Rule: tt.text}, implicitBlock(60, tt.text), DeviceRemoved{ID: 60}} {
				if fx := m.Handle(ev, at(1)); len(fx) != 0 {
					t.Errorf("%T: effects %v, want none", ev, fx)
				}
			}

			if m.Seq() != seq || len(m.Snapshot(at(1)).Prompts) != 0 {
				t.Errorf("a controller changed the snapshot")
			}
		})
	}
}

// S11: an allow or block outside the core ends the prompt.
func TestExternalAllowResolves(t *testing.T) {
	t.Parallel()

	ruleMTPBlock := strings.Replace(ruleMTP, "allow", "block", 1)

	for _, tt := range []struct {
		name  string
		rules []RawRule
		ev    PolicyChanged
		how   OutcomeHow
	}{
		{"allowed once on the command line", nil, PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: ImplicitID}, HowAllowed},
		{"allowed by a new rule", []RawRule{{10, ruleMTP}}, PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: 10}, HowAllowed},
		{"blocked by a new rule", []RawRule{{10, ruleMTPBlock}}, PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetBlock, Rule: devMTP, RuleID: 10}, HowBlocked},
		{"rejected", nil, PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetReject, Rule: devMTP, RuleID: ImplicitID}, HowBlocked},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
			m.Handle(RulesListed{Rules: append(realRules(), tt.rules...)}, at(2))

			fx := m.Handle(tt.ev, at(2))
			mustHold(t, m, at(2))
			sameEffects(t, "policy", fx, []Effect{CloseNotification{ID: 7}, ttl, relist})

			s := m.Snapshot(at(2))
			want := []Outcome{{Key: keyPhone, DeviceID: 27, Kind: OutcomeResolvedElsewhere, How: tt.how, Mode: labelMTP, At: at(2).Unix()}}

			if len(s.Prompts) != 0 || !reflect.DeepEqual(s.Outcomes, want) {
				t.Errorf("prompts %+v, outcomes %+v; want none, %+v", s.Prompts, s.Outcomes, want)
			}
		})
	}
}

// S12: "Keep blocked" means no new prompt until the device is replugged.
func TestDismissNoRepromptUntilReplug(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))

	fx := m.Handle(NotificationAction{ID: 7, Action: "dismiss"}, at(2))
	mustHold(t, m, at(2))
	sameEffects(t, "keep blocked", fx, []Effect{CloseNotification{ID: 7}, ttl, EmitCommandFinished{Request: 1, OK: true}, relist})

	s := m.Snapshot(at(2))
	want := []Outcome{{Key: keyPhone, DeviceID: 27, Kind: OutcomeAnswered, How: HowKeptBlocked, Mode: labelMTP, Request: 1, At: at(2).Unix()}}

	if len(s.Prompts) != 0 || !reflect.DeepEqual(s.Outcomes, want) {
		t.Errorf("prompts %+v, outcomes %+v; want none, %+v", s.Prompts, s.Outcomes, want)
	}

	// USBGuard applying the implicit block again does not ask again
	again := m.Handle(PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetBlock, Rule: devMTP, RuleID: ImplicitID}, at(3))
	if len(m.Snapshot(at(3)).Prompts) != 0 || hasEffect[EmitAttention](again) {
		t.Errorf("re-applied block prompted again: %v", again)
	}

	// a replug does
	unplug(t, m, 27, at(4))

	if fx := plug(t, m, 28, devMTP, at(9)); !hasEffect[EmitAttention](fx) || len(m.Snapshot(at(9)).Prompts) != 1 {
		t.Errorf("replug: effects %v, prompts %+v; want a new prompt", fx, m.Snapshot(at(9)).Prompts)
	}
}

// S13: USBGuard going away ends every prompt and closes the notifications.
func TestUsbGuardDownClosesPrompts(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
	plug(t, m, 31, devDisk, at(2)) // its notification is still being posted
	posted(t, m, plug(t, m, 34, devTablet, at(3)), 9, at(3))

	linger := one[ScheduleTimer](t, m.Handle(DeviceRemoved{ID: 34}, at(4)))

	fx := m.Handle(UsbGuardDown{}, at(5))
	mustHold(t, m, at(5))

	if c := one[CancelTimer](t, fx); c.Token != linger.Token {
		t.Errorf("cancelled %d, want the grace timer %d", c.Token, linger.Token)
	}

	sameEffects(t, "down", fx, []Effect{CancelTimer{}, CloseNotification{ID: 7}, CloseNotification{ID: 9}})

	s := m.Snapshot(at(5))
	if s.UsbGuard != ServiceDown || len(s.Prompts) != 0 || len(s.Outcomes) != 0 {
		t.Errorf("down: usbguard %q, prompts %+v, outcomes %+v; want down, none, none", s.UsbGuard, s.Prompts, s.Outcomes)
	}

	if s.Activity[0].Kind != ActivityUsbGuardDown || s.Activity[1].Text != "Zephyr Tablet was unplugged" {
		t.Errorf("activity = %+v, want the unplug before the stop", s.Activity[:2])
	}

	// the late answer for the disk closes its notification; the closed
	// phone notification can no longer act
	sameEffects(t, "late post", m.Handle(NotificationPosted{Key: keyDisk, ID: 8}, at(6)), []Effect{CloseNotification{ID: 8}})
	sameEffects(t, "action", m.Handle(NotificationAction{ID: 7, Action: "dismiss"}, at(6)), nil)
}

// S14: a resync after a USBGuard restart, and a refresh, reconcile the prompts.
func TestResyncReconciles(t *testing.T) {
	t.Parallel()

	m := New(DefaultConfig(), phoneHistory(), t0)
	posted(t, m, m.Handle(UsbGuardUp{Devices: realDevices(), Rules: realRules()}, t0), 7, t0)
	m.Handle(UsbGuardDown{}, at(10))

	// USBGuard is back with new ids: the phone is still blocked, the
	// receiver is gone, a flash disk arrived meanwhile
	fx := m.Handle(UsbGuardUp{Devices: append(realDevices()[:6], RawDevice{7, devMTP}, RawDevice{31, devDisk}), Rules: realRules()}, at(20))
	mustHold(t, m, at(20))

	if hasEffect[EmitAttention](fx) || len(only[Notify](fx)) != 2 {
		t.Errorf("resync effects %v, want two notifications and no attention", fx)
	}

	s := m.Snapshot(at(20))
	want := []Prompt{
		{Key: keyPhone, DeviceID: 7, Kind: PromptQuestion, Origin: OriginStartup},
		{Key: keyDisk, DeviceID: 31, Kind: PromptQuestion, Origin: OriginStartup},
	}

	if !reflect.DeepEqual(s.Prompts, want) {
		t.Errorf("prompts = %+v, want %+v", s.Prompts, want)
	}

	// a refresh while up: the phone was allowed meanwhile, the disk is gone
	for i, n := range only[Notify](fx) {
		m.Handle(NotificationPosted{Key: n.Key, Token: n.Token, ID: uint32(8 + i)}, at(20))
	}

	allowed := strings.Replace(devMTP, "block", "allow", 1)
	fx = m.Handle(UsbGuardUp{Devices: append(realDevices()[:6], RawDevice{7, allowed}), Rules: realRules()}, at(30))
	mustHold(t, m, at(30))
	sameEffects(t, "refresh", fx, []Effect{CloseNotification{ID: 8}, ttl, CloseNotification{ID: 9}, ttl, saveHis})

	s = m.Snapshot(at(30))
	wantO := []Outcome{
		{Key: keyPhone, DeviceID: 7, Kind: OutcomeResolvedElsewhere, How: HowAllowed, Mode: labelMTP, At: at(30).Unix()},
		{Key: keyDisk, DeviceID: 31, Kind: OutcomeUnplugged, Mode: "Storage and keyboard", At: at(30).Unix()},
	}

	if len(s.Prompts) != 0 || !reflect.DeepEqual(s.Outcomes, wantO) {
		t.Errorf("prompts %+v, outcomes %+v; want none, %+v", s.Prompts, s.Outcomes, wantO)
	}
}

// S15: a device blocked at startup gets a prompt without attention.
func TestStartupBlockedNoAttention(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		policy NotifyPolicy
		want   []Effect
	}{
		{"notify auto", NotifyAuto, []Effect{Notify{Key: keyPhone, N: phoneNote()}, saveHis}},
		{"notify never", NotifyNever, []Effect{saveHis}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := New(configWith(func(c *Config) { c.Notify = tt.policy }), phoneHistory(), t0)
			fx := m.Handle(UsbGuardUp{Devices: realDevices(), Rules: realRules()}, t0)
			mustHold(t, m, t0)
			sameEffects(t, "startup", fx, tt.want)

			want := []Prompt{{Key: keyPhone, DeviceID: 27, Kind: PromptQuestion, Origin: OriginStartup}}
			if got := m.Snapshot(t0).Prompts; !reflect.DeepEqual(got, want) {
				t.Errorf("prompts = %+v, want %+v", got, want)
			}
		})
	}
}

// S22: with notify auto, notifications follow the widget views.
func TestNotifyAutoFollowsViewAttachment(t *testing.T) {
	t.Parallel()

	type step struct {
		name string
		ev   Event
		want []Effect
	}

	posting := Notify{Key: keyPhone, N: phoneNote()}

	for _, tt := range []struct {
		name   string
		policy NotifyPolicy
		steps  []step
	}{
		{"auto", NotifyAuto, []step{
			{"first view", ViewAttached{Name: ":1.1"}, []Effect{CloseNotification{ID: 7}}},
			{"second view", ViewAttached{Name: ":1.2"}, nil},
			{"same view again", ViewAttached{Name: ":1.2"}, nil},
			{"one view leaves", ViewDetached{Name: ":1.1"}, nil},
			{"last view leaves", ViewDetached{Name: ":1.2"}, []Effect{posting}},
			{"posted", NotificationPosted{Key: keyPhone, Token: 2, ID: 8}, nil},
			{"unknown view leaves", ViewDetached{Name: ":1.9"}, nil},
		}},
		{"always", NotifyAlways, []step{
			{"view", ViewAttached{Name: ":1.1"}, nil},
			{"view leaves", ViewDetached{Name: ":1.1"}, nil},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, func(c *Config) { c.Notify = tt.policy })
			posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))

			for i, st := range tt.steps {
				sameEffects(t, st.name, m.Handle(st.ev, at(2+i)), st.want)
				mustHold(t, m, at(2+i))
			}
		})
	}

	t.Run("never", func(t *testing.T) {
		t.Parallel()

		m := bare(t, func(c *Config) { c.Notify = NotifyNever })
		plug(t, m, 27, devMTP, at(1))

		for _, ev := range []Event{ViewAttached{Name: ":1.1"}, ViewDetached{Name: ":1.1"}} {
			sameEffects(t, "view", m.Handle(ev, at(2)), nil)
		}
	})
}

// S23: a notification button runs the same command as the widget.
func TestNotificationActionBecomesCommand(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ action, command string }{
		{"allow-mode", "allow-mode"},
		{"allow-once", "allow-once"},
		{"dismiss", "dismiss"},
	} {
		t.Run(tt.action, func(t *testing.T) {
			t.Parallel()

			viaNotification, viaSubmit := bare(t, nil), bare(t, nil)
			posted(t, viaNotification, plug(t, viaNotification, 27, devMTP, at(1)), 7, at(1))
			posted(t, viaSubmit, plug(t, viaSubmit, 27, devMTP, at(1)), 7, at(1))

			got := viaNotification.Handle(NotificationAction{ID: 7, Action: tt.action}, at(2))
			want := submit(t, viaSubmit, tt.command, 27, at(2))

			if !reflect.DeepEqual(untimed(got), untimed(want)) {
				t.Errorf("action %q: effects %v, want those of Submit %v", tt.action, got, want)
			}
		})
	}
}

// submit is m.Submit(Command{Kind: kind, Device: id}, now), returning its
// effects. It goes through reflection only because Submit and Command were
// added after this test was written; the call is the same.
func submit(t *testing.T, m *Machine, kind string, id DeviceID, now time.Time) []Effect {
	t.Helper()

	fn := reflect.ValueOf(m).MethodByName("Submit")
	if !fn.IsValid() || fn.Type().NumIn() != 2 || fn.Type().NumOut() != 3 {
		t.Fatalf("no Machine.Submit(Command, time.Time) (RequestID, []Effect, error)")
	}

	cmd := reflect.New(fn.Type().In(0)).Elem()
	cmd.FieldByName("Kind").SetString(kind)
	cmd.FieldByName("Device").SetUint(uint64(id))

	out := fn.Call([]reflect.Value{cmd, reflect.ValueOf(now)})
	if err, _ := reflect.TypeAssert[error](out[2]); err != nil {
		t.Fatalf("Submit(%s, %d): %v", kind, id, err)
	}

	fx, _ := reflect.TypeAssert[[]Effect](out[1])

	return fx
}

// S24: a notification the user closed is not posted again.
func TestUserClosedNotificationKeepsPrompt(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))

	for i, ev := range []Event{
		NotificationClosed{ID: 7, Reason: 2},
		ViewAttached{Name: ":1.1"},
		ViewDetached{Name: ":1.1"},
		NotifierRestarted{},
		NotificationAction{ID: 7, Action: "dismiss"},
	} {
		if fx := m.Handle(ev, at(2+i)); len(fx) != 0 {
			t.Errorf("%T: effects %v, want none", ev, fx)
		}
	}

	// even a mode switch does not post it again
	m.Handle(DeviceRemoved{ID: 27}, at(8))

	if fx := plug(t, m, 28, devADB, at(9)); hasEffect[Notify](fx) {
		t.Errorf("mode switch re-posted: %v", fx)
	}

	if p := m.Snapshot(at(9)).Prompts; len(p) != 1 || p[0].DeviceID != 28 {
		t.Errorf("prompts = %+v, want the moved prompt", p)
	}
}

// S25: a restarted notification server gets every pending prompt again, under new ids.
func TestNotifierRestartReposts(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
	posted(t, m, plug(t, m, 31, devDisk, at(2)), 8, at(2))
	m.Handle(NotificationPosted{Key: keyTablet, ID: 0}, at(3)) // nothing in flight for it yet: ignored
	posted(t, m, plug(t, m, 34, devTablet, at(3)), 0, at(3))   // the post failed

	if fx := m.Handle(ViewDetached{Name: ":1.1"}, at(4)); len(fx) != 0 {
		t.Errorf("a failed post was retried before the server restarted: %v", fx)
	}

	fx := m.Handle(NotifierRestarted{}, at(5))
	mustHold(t, m, at(5))

	notes := only[Notify](fx)
	if len(fx) != 3 || len(notes) != 3 || notes[0].Key != keyPhone || notes[1].Key != keyDisk || notes[2].Key != keyTablet {
		t.Fatalf("restart effects %v, want three posts in queue order", fx)
	}

	for i, n := range notes {
		if n.ReplacesID != 0 {
			t.Errorf("post %d replaces dead id %d", i, n.ReplacesID)
		}

		m.Handle(NotificationPosted{Key: n.Key, Token: n.Token, ID: uint32(11 + i)}, at(5))
	}

	fx = m.Handle(PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: ImplicitID}, at(6))
	if c := one[CloseNotification](t, fx); c.ID != 11 {
		t.Errorf("closed %d, want the new id 11", c.ID)
	}
}

// S26: signals during a sync are applied after it, deduplicated.
func TestEventsDuringSyncBufferedAndDeduped(t *testing.T) {
	t.Parallel()

	renamed := strings.Replace(devMTP, `"Nimbus Phone"`, `"Nimbus Phone 7"`, 1)
	m := New(DefaultConfig(), phoneHistory(), t0)
	seq := m.Seq()

	// signals that arrive while the first listing is under way
	for _, ev := range []Event{
		DeviceInserted{ID: 30, Rule: devMouse},
		PolicyApplied{ID: 30, Target: rule.TargetBlock, Rule: devMouse, RuleID: ImplicitID},
		DeviceInserted{ID: 31, Rule: devDisk}, // came and went
		implicitBlock(31, devDisk),
		DeviceRemoved{ID: 31},
		DeviceInserted{ID: 27, Rule: devMTP}, // already in the listing
		DeviceUpdated{ID: 27, Rule: renamed},
		implicitBlock(27, devMTP),
		PolicyChanged{ID: 30, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMouse, RuleID: 8},
		DeviceUpdated{ID: 44, Rule: devTablet}, // never inserted
		DeviceRemoved{ID: 45},
	} {
		if fx := m.Handle(ev, t0); len(fx) != 0 {
			t.Errorf("%T while syncing: effects %v, want none", ev, fx)
		}
	}

	if m.Seq() != seq {
		t.Errorf("buffered events changed the snapshot")
	}

	fx := m.Handle(UsbGuardUp{Devices: realDevices(), Rules: realRules()}, at(1))
	mustHold(t, m, at(1))

	if hasEffect[EmitAttention](fx) || hasEffect[ScheduleTimer](fx) || len(only[Notify](fx)) != 1 {
		t.Errorf("effects %v, want one notification, no attention, no timers", fx)
	}

	s := m.Snapshot(at(1))
	want := []Prompt{{Key: keyPhone, DeviceID: 27, Kind: PromptQuestion, Origin: OriginStartup}}

	if !reflect.DeepEqual(s.Prompts, want) || one[Notify](t, fx).N.Summary != "Blocked: Nimbus Phone 7" {
		t.Errorf("prompts %+v, notification %+v; want the phone's startup prompt, renamed", s.Prompts, one[Notify](t, fx).N)
	}

	wantA := []ActivityEntry{{At: at(1).Unix(), Key: keyMouse, Kind: ActivityConnected, Text: "Gaming Mouse connected, allowed by your rule"}}
	if !reflect.DeepEqual(s.Activity, wantA) || hasDevice(s, keyDisk) || hasDevice(s, keyTablet) {
		t.Errorf("activity %+v, disk %v, tablet %v; want only the mouse", s.Activity, hasDevice(s, keyDisk), hasDevice(s, keyTablet))
	}

	// USBGuard goes away during the next sync: what was buffered for it is dropped
	m.Handle(UsbGuardDown{}, at(2))
	m.Handle(DeviceInserted{ID: 34, Rule: devTablet}, at(3))
	m.Handle(UsbGuardDown{}, at(4))
	m.Handle(UsbGuardUp{Devices: realDevices(), Rules: realRules()}, at(5))

	if hasDevice(m.Snapshot(at(5)), keyTablet) {
		t.Errorf("an event of the previous USBGuard was applied")
	}
}

// S28: devices that can type get no allow buttons in notifications.
func TestRiskyDevicesGetNoAllowActions(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, text, summary, body string
		id                        DeviceID
		actions                   []Action
	}{
		{
			"storage that types", devDisk, "Blocked: USB Flash Disk",
			"Storage and keyboard\nID 1234:5678 on port 1-4\nIt says it’s also a keyboard.", 31, reviewActions(),
		},
		{
			"phone debugging that types", devKbADB, "Blocked: Nimbus Phone",
			"Keyboard and Android debugging (ADB)\nID 1a2b:0005 on port 1-3\nIt says it’s also a keyboard.", 29, reviewActions(),
		},
		{
			"receiver", devRecvB, "Blocked: Wireless Receiver",
			"Mouse and keyboard\nID 3c4d:0101 on port 2-1\nIt can type. Mice and receivers often do, for macros. Allow it only if it’s yours.",
			33, reviewActions(),
		},
		{
			"gaming mouse", devMouseB, "Blocked: Gaming Mouse",
			"Mouse\nID 3c4d:0102 on port 2-2\nIt can type. Mice and receivers often do, for macros. Allow it only if it’s yours.",
			35, reviewActions(),
		},
		{
			"board with a serial port that types", devBoard, "Blocked: Maker Board",
			"Modem / serial port and input device\nID 7a7a:8036 on port 1-7\nIt says it’s also a keyboard.", 36, reviewActions(),
		},
		{
			"tethering", devTablet, "Blocked: Zephyr Tablet",
			"USB tethering\nID 4e5f:0002 on port 1-6\nIt can route your traffic.", 34, allowActions(),
		},
		{"file transfer", devMTP, "Blocked: Nimbus Phone", labelMTP + "\nID 1a2b:0001 on port 1-3", 27, allowActions()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			if got, want := one[Notify](t, plug(t, m, tt.id, tt.text, at(1))).N, note(tt.summary, tt.body, tt.actions); !reflect.DeepEqual(got, want) {
				t.Errorf("notification =\n%#v\nwant\n%#v", got, want)
			}
		})
	}
}

// S39: the risk levels of blocked devices, the user's receiver and Gaming
// Mouse among them (caution, not danger).
func TestRiskLevelsOfBlockedDevices(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		text string
		id   DeviceID
		key  Key
		want Risk
	}{
		{"receiver", devRecvB, 33, keyRecv, Risk{Level: classify.RiskCaution, Reasons: []string{"keyboard"}}},
		{"gaming mouse", devMouseB, 35, keyMouse, Risk{Level: classify.RiskCaution, Reasons: []string{"keyboard"}}},
		{"storage that types", devDisk, 31, keyDisk, Risk{Level: classify.RiskDanger, Reasons: []string{"storage", "keyboard"}}},
		{
			"board with a serial port that types", devBoard, 36, Key("7a7a\x00MB1EXAMPLE001"),
			Risk{Level: classify.RiskDanger, Reasons: []string{"serial", "keyboard"}},
		},
		{"tethering", devTablet, 34, keyTablet, Risk{Level: classify.RiskInfo, Reasons: []string{"tethering"}}},
		{"file transfer", devMTP, 27, keyPhone, Risk{Level: classify.RiskNone, Reasons: []string{}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			plug(t, m, tt.id, tt.text, at(1))

			if got := findDevice(t, m.Snapshot(at(1)), tt.key).Connected.Risk; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("risk = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// S35: prompts queue oldest first.
func TestPromptQueueOldestFirst(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	plug(t, m, 27, devMTP, at(1))
	plug(t, m, 31, devDisk, at(2))
	plug(t, m, 33, devRecvB, at(3))

	check := func(now time.Time, want ...Key) {
		t.Helper()

		if got := promptKeys(m.Snapshot(now)); !reflect.DeepEqual(got, want) {
			t.Errorf("at %d: prompt keys %q, want %q", now.Unix()-t0.Unix(), got, want)
		}
	}

	check(at(3), keyPhone, keyDisk, keyRecv)

	// a mode switch keeps the phone's place
	m.Handle(DeviceRemoved{ID: 27}, at(4))
	plug(t, m, 28, devADB, at(4))
	check(at(4), keyPhone, keyDisk, keyRecv)

	if p := m.Snapshot(at(4)).Prompts[0]; p.DeviceID != 28 || p.AttentionSeq != 4 {
		t.Errorf("moved prompt = %+v, want device 28, attention 4", p)
	}

	m.Handle(PolicyChanged{ID: 31, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devDisk, RuleID: ImplicitID}, at(5))
	check(at(5), keyPhone, keyRecv)

	plug(t, m, 34, devTablet, at(6))
	check(at(6), keyPhone, keyRecv, keyTablet)
}

// S41: outcomes: every reason, their lifetime and their limit.
func TestOutcomesReasonsTTLAndLimit(t *testing.T) {
	t.Parallel()

	t.Run("every reason, oldest first", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
		m.Handle(NotificationAction{ID: 7, Action: "dismiss"}, at(2))

		plug(t, m, 31, devDisk, at(3))
		m.Handle(PolicyChanged{ID: 31, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devDisk, RuleID: ImplicitID}, at(4))

		plug(t, m, 34, devTablet, at(5))
		m.Handle(PolicyChanged{ID: 34, Old: rule.TargetBlock, New: rule.TargetReject, Rule: devTablet, RuleID: ImplicitID}, at(6))

		unplug(t, m, 27, at(7))
		plug(t, m, 28, devMTP, at(12))
		m.Handle(DeviceRemoved{ID: 28}, at(13))
		m.Handle(DeviceInserted{ID: 29, Rule: devTether}, at(13))
		m.Handle(PolicyApplied{ID: 29, Target: rule.TargetAllow, Rule: devTether, RuleID: 9}, at(13))

		plug(t, m, 33, devRecvB, at(14))
		unplug(t, m, 33, at(15))
		mustHold(t, m, at(19))

		want := []Outcome{
			{Key: keyPhone, DeviceID: 27, Kind: OutcomeAnswered, How: HowKeptBlocked, Mode: labelMTP, Request: 1, At: at(2).Unix()},
			{Key: keyDisk, DeviceID: 31, Kind: OutcomeResolvedElsewhere, How: HowAllowed, Mode: "Storage and keyboard", At: at(4).Unix()},
			{Key: keyTablet, DeviceID: 34, Kind: OutcomeResolvedElsewhere, How: HowBlocked, Mode: "USB tethering", At: at(6).Unix()},
			{Key: keyPhone, DeviceID: 29, Kind: OutcomeModeSwitched, How: HowAlwaysAllowed, Mode: "USB tethering", At: at(13).Unix()},
			{Key: keyRecv, DeviceID: 33, Kind: OutcomeUnplugged, Mode: "Mouse and keyboard", At: at(19).Unix()},
		}

		if got := m.Snapshot(at(19)).Outcomes; !reflect.DeepEqual(got, want) {
			t.Errorf("outcomes =\n%+v\nwant\n%+v", got, want)
		}
	})

	t.Run("dropped after the TTL", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		plug(t, m, 27, devMTP, at(1))
		timer := one[ScheduleTimer](t, m.Handle(PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: ImplicitID}, at(2)))

		seq := m.Seq()
		if fx := m.Handle(TimerFired{Token: timer.Token}, at(302)); len(fx) != 0 || m.Seq() != seq+1 || len(m.Snapshot(at(302)).Outcomes) != 0 {
			t.Errorf("TTL: effects %v, seq %d -> %d, outcomes %+v", fx, seq, m.Seq(), m.Snapshot(at(302)).Outcomes)
		}

		if fx := m.Handle(TimerFired{Token: timer.Token}, at(303)); len(fx) != 0 || m.Seq() != seq+1 {
			t.Errorf("a fired timer fired again")
		}
	})

	t.Run("only the newest ten", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		m.Handle(DeviceInserted{ID: 27, Rule: devMTP}, at(1))

		var timers []ScheduleTimer

		for i := range 11 {
			m.Handle(implicitBlock(27, devMTP), at(2+i))
			fx := m.Handle(PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: ImplicitID}, at(2+i))
			timers = append(timers, one[ScheduleTimer](t, fx))

			if i == 10 {
				if c := one[CancelTimer](t, fx); c.Token != timers[0].Token {
					t.Errorf("cancelled %d, want the oldest outcome's timer %d", c.Token, timers[0].Token)
				}
			}
		}

		mustHold(t, m, at(12))

		if o := m.Snapshot(at(12)).Outcomes; len(o) != 10 || o[0].At != at(3).Unix() || o[9].At != at(12).Unix() {
			t.Errorf("outcomes = %+v, want the newest ten", o)
		}
	})

	t.Run("a limit of zero keeps none", func(t *testing.T) {
		t.Parallel()

		m := bare(t, func(c *Config) { c.OutcomesLimit = 0 })
		plug(t, m, 27, devMTP, at(1))
		fx := m.Handle(PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: ImplicitID}, at(2))

		if hasEffect[ScheduleTimer](fx) || len(m.Snapshot(at(2)).Outcomes) != 0 {
			t.Errorf("effects %v, outcomes %+v; want no timer, none", fx, m.Snapshot(at(2)).Outcomes)
		}
	})
}

// Review Focus 4: suspend/resume re-enumerates everything within a second.
func TestResumeKeepsDismissal(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))
	m.Handle(NotificationAction{ID: 7, Action: "dismiss"}, at(2))
	posted(t, m, plug(t, m, 31, devDisk, at(3)), 8, at(3))
	m.Handle(DeviceInserted{ID: 30, Rule: devMouse}, at(3))
	m.Handle(PolicyApplied{ID: 30, Target: rule.TargetAllow, Rule: devMouse, RuleID: 8}, at(3))

	var fx []Effect

	for _, id := range []DeviceID{27, 31, 30} {
		fx = append(fx, m.Handle(DeviceRemoved{ID: id}, at(10))...)
	}

	for _, d := range []struct {
		id     DeviceID
		text   string
		target rule.Target
		rule   RuleID
	}{
		{40, devMTP, rule.TargetBlock, ImplicitID},
		{41, devDisk, rule.TargetBlock, ImplicitID},
		{42, devMouse, rule.TargetAllow, 8},
	} {
		fx = append(fx, m.Handle(DeviceInserted{ID: d.id, Rule: d.text}, at(11))...)
		fx = append(fx, m.Handle(PolicyApplied{ID: d.id, Target: d.target, Rule: d.text, RuleID: d.rule}, at(11))...)
	}

	mustHold(t, m, at(11))

	for _, e := range fx {
		switch e.(type) {
		case EmitAttention, Notify, CloseNotification:
			t.Errorf("resume caused %#v", e)
		}
	}

	s := m.Snapshot(at(11))
	want := []Prompt{{Key: keyDisk, DeviceID: 41, Kind: PromptQuestion, Origin: OriginInsert, AttentionSeq: 2}}

	if !reflect.DeepEqual(s.Prompts, want) || len(s.Outcomes) != 1 {
		t.Errorf("prompts %+v, outcomes %+v; want only the disk's, the one answer", s.Prompts, s.Outcomes)
	}

	// a real replug asks about the phone again
	unplug(t, m, 40, at(20))

	if fx := plug(t, m, 43, devMTP, at(25)); !hasEffect[EmitAttention](fx) {
		t.Errorf("replug after resume: effects %v, want a new prompt", fx)
	}
}

// Review Focus 5: plasmashell restarts while a question waits.
func TestViewDetachPostsPendingNotifications(t *testing.T) {
	t.Parallel()

	allow := PolicyChanged{ID: 27, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMTP, RuleID: ImplicitID}
	posting := Notify{Key: keyPhone, N: phoneNote()}

	for _, tt := range []struct {
		name  string
		steps []Event
		want  [][]Effect
	}{
		{
			"widget comes back, then the prompt resolves",
			[]Event{ViewDetached{Name: ":1.42"}, NotificationPosted{Key: keyPhone, Token: 1, ID: 9}, ViewAttached{Name: ":1.77"}, allow},
			[][]Effect{{posting}, nil, {CloseNotification{ID: 9}}, {ttl, relist}},
		},
		{
			"the prompt resolves while the widget is away",
			[]Event{ViewDetached{Name: ":1.42"}, NotificationPosted{Key: keyPhone, Token: 1, ID: 9}, allow},
			[][]Effect{{posting}, nil, {CloseNotification{ID: 9}, ttl, relist}},
		},
		{
			"widget comes back before the post is confirmed",
			[]Event{ViewDetached{Name: ":1.42"}, ViewAttached{Name: ":1.77"}, NotificationPosted{Key: keyPhone, Token: 1, ID: 9}},
			[][]Effect{{posting}, nil, {CloseNotification{ID: 9}}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			m.Handle(ViewAttached{Name: ":1.42"}, t0)

			if fx := plug(t, m, 27, devMTP, at(1)); hasEffect[Notify](fx) {
				t.Fatalf("posted while the widget is attached: %v", fx)
			}

			for i, ev := range tt.steps {
				sameEffects(t, reflect.TypeOf(ev).Name(), m.Handle(ev, at(2+i)), tt.want[i])
				mustHold(t, m, at(2+i))
			}
		})
	}
}
