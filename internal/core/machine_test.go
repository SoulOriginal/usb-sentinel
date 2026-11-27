// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
	"usbsentinel/internal/rule"
)

// Fictional machine: two xHCI controllers (four root hubs), a built-in camera
// and Bluetooth radio, a wireless receiver and a phone in file-transfer mode.
// Texts are in the shape `usbguard list-devices` / `list-rules` print.
const (
	hashPCI0   = "UGNpUm9vdDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA="
	hashPCI1   = "UGNpUm9vdDExMTExMTExMTExMTExMTExMTExMTExMTE="
	hashUsb1   = "Zm9vYmFyYmF6cXV4MTIzNDU2Nzg5MGFiY2RlZmdoaWo="
	hashUsb2   = "Qm94eEJveHhCb3h4Qm94eEJveHhCb3h4Qm94eEJveHg="
	hashUsb3   = "VXNiM1VzYjNVc2IzVXNiM1VzYjNVc2IzVXNiM1VzYjM="
	hashUsb4   = "VXNiNFVzYjRVc2I0VXNiNFVzYjRVc2I0VXNiNFVzYjQ="
	hashCamera = "Ca00Me11Ra22Ca00Me11Ra22Ca00Me11Ra22Ca00Me0="
	hashBT     = "Bt00Ra22Di33Bt00Ra22Di33Bt00Ra22Di33Bt00Ra0="
	hashRecv   = "Mn34Op56Qr78St90Uv12Wx34Yz56Ab12Cd34Ef56Gh0="
	hashMouse  = "Qr78St90Uv12Wx34Yz56Ab12Cd34Ef56Gh78Ij90Kl0="
	hashMTP    = "Ab12Cd34Ef56Gh78Ij90Kl12Mn34Op56Qr78St90Uv0="
	hashTether = "Ef56Gh78Ij90Kl12Mn34Op56Qr78St90Uv12Wx34Yz0="
	hashDisk   = "Uv12Wx34Yz56Ab12Cd34Ef56Gh78Ij90Kl12Mn34Op0="

	devUsb1 = `allow id 1d6b:0002 serial "0000:03:00.0" name "xHCI Host Controller" hash "` + hashUsb1 + `" parent-hash "` + hashPCI0 + `" via-port "usb1" with-interface 09:00:00 with-connect-type ""`
	devUsb2 = `allow id 1d6b:0003 serial "0000:03:00.0" name "xHCI Host Controller" hash "` + hashUsb2 + `" parent-hash "` + hashPCI0 + `" via-port "usb2" with-interface 09:00:00 with-connect-type ""`
	devUsb3 = `allow id 1d6b:0002 serial "0000:04:00.0" name "xHCI Host Controller" hash "` + hashUsb3 + `" parent-hash "` + hashPCI1 + `" via-port "usb3" with-interface 09:00:00 with-connect-type ""`
	devUsb4 = `allow id 1d6b:0003 serial "0000:04:00.0" name "xHCI Host Controller" hash "` + hashUsb4 + `" parent-hash "` + hashPCI1 + `" via-port "usb4" with-interface 09:00:00 with-connect-type ""`

	devCamera = `allow id 6c6d:0c01 serial "" name "Built-in Camera" hash "` + hashCamera + `" parent-hash "` + hashUsb1 + `" via-port "1-5" with-interface { 0e:01:00 0e:02:00 0e:02:00 } with-connect-type "hardwired"`
	devBT     = `allow id 6e6f:0b01 serial "" name "Built-in Bluetooth" hash "` + hashBT + `" parent-hash "` + hashUsb1 + `" via-port "1-10" with-interface e0:01:01 with-connect-type "not used"`
	devRecv   = `allow id 3c4d:0101 serial "WR5EXAMPLE001" name "Wireless Receiver" hash "` + hashRecv + `" parent-hash "` + hashUsb1 + `" via-port "1-1" with-interface { 03:01:02 03:01:01 03:00:00 } with-connect-type "hotplug"`
	devMouse  = `allow id 3c4d:0102 serial "GM3EXAMPLE001" name "Gaming Mouse" hash "` + hashMouse + `" parent-hash "` + hashUsb1 + `" via-port "1-2" with-interface { 03:01:02 03:00:00 } with-connect-type "hotplug"`
	devMTP    = `block id 1a2b:0001 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashMTP + `" parent-hash "` + hashUsb1 + `" via-port "1-3" with-interface 06:01:01 with-connect-type "hotplug"`
	devTether = `allow id 1a2b:0002 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashTether + `" parent-hash "` + hashUsb1 + `" via-port "1-3" with-interface { 02:0d:00 0a:00:01 0a:00:01 } with-connect-type "hotplug"`

	ruleUsb1   = `allow id 1d6b:0002 serial "0000:03:00.0" name "xHCI Host Controller" hash "` + hashUsb1 + `" parent-hash "` + hashPCI0 + `" with-interface 09:00:00 with-connect-type ""`
	ruleUsb2   = `allow id 1d6b:0003 serial "0000:03:00.0" name "xHCI Host Controller" hash "` + hashUsb2 + `" parent-hash "` + hashPCI0 + `" with-interface 09:00:00 with-connect-type ""`
	ruleUsb3   = `allow id 1d6b:0002 serial "0000:04:00.0" name "xHCI Host Controller" hash "` + hashUsb3 + `" parent-hash "` + hashPCI1 + `" with-interface 09:00:00 with-connect-type ""`
	ruleUsb4   = `allow id 1d6b:0003 serial "0000:04:00.0" name "xHCI Host Controller" hash "` + hashUsb4 + `" parent-hash "` + hashPCI1 + `" with-interface 09:00:00 with-connect-type ""`
	ruleCamera = `allow id 6c6d:0c01 serial "" name "Built-in Camera" hash "` + hashCamera + `" parent-hash "` + hashUsb1 + `" with-interface { 0e:01:00 0e:02:00 0e:02:00 } with-connect-type "hardwired"`
	ruleBT     = `allow id 6e6f:0b01 serial "" name "Built-in Bluetooth" hash "` + hashBT + `" parent-hash "` + hashUsb1 + `" with-interface e0:01:01 with-connect-type "not used"`
	ruleRecv   = `allow id 3c4d:0101 serial "WR5EXAMPLE001" name "Wireless Receiver" hash "` + hashRecv + `" parent-hash "` + hashUsb1 + `" with-interface { 03:01:02 03:01:01 03:00:00 } with-connect-type "hotplug"`
	ruleMouse  = `allow id 3c4d:0102 serial "GM3EXAMPLE001" name "Gaming Mouse" hash "` + hashMouse + `" parent-hash "` + hashUsb1 + `" with-interface { 03:01:02 03:00:00 } with-connect-type "hotplug"`
	ruleTether = `allow id 1a2b:0002 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashTether + `" parent-hash "` + hashUsb1 + `" with-interface { 02:0d:00 0a:00:01 0a:00:01 } with-connect-type "hotplug"`
	ruleMTP    = `allow id 1a2b:0001 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashMTP + `" parent-hash "` + hashUsb1 + `" with-interface 06:01:01 with-connect-type "hotplug"`
	ruleDisk   = `block id 1234:5678 serial "FD1EXAMPLE001" name "USB Flash Disk" hash "` + hashDisk + `" parent-hash "` + hashUsb1 + `" with-interface { 08:06:50 03:01:01 } with-connect-type "hotplug"`

	rulePhoneAllow = `allow id 1a2b:* serial "NP7EXAMPLE001" name "Nimbus Phone" with-interface none-of { 03:*:* }`
	ruleDiskBlock  = `block id 1234:* serial "FD1EXAMPLE001" name "USB Flash Disk"`

	keyPhone = Key("1a2b\x00NP7EXAMPLE001")
	keyRecv  = Key("3c4d\x00WR5EXAMPLE001")
	keyMouse = Key("3c4d\x00GM3EXAMPLE001")
	keyDisk  = Key("1234\x00FD1EXAMPLE001")

	keyCamera = Key("port\x00" + hashUsb1 + "\x001-5")
	keyBT     = Key("port\x00" + hashUsb1 + "\x001-10")
)

var t0 = time.Unix(1764061140, 0) //nolint:gochecknoglobals // fixed test clock

// at is the fake clock: t0 plus sec seconds.
func at(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

func realDevices() []RawDevice {
	return []RawDevice{
		{1, devUsb1},
		{2, devUsb2},
		{3, devUsb3},
		{4, devUsb4},
		{5, devCamera},
		{6, devBT},
		{12, devRecv},
		{27, devMTP},
	}
}

func realRules() []RawRule {
	return []RawRule{
		{1, ruleUsb1},
		{2, ruleUsb2},
		{3, ruleUsb3},
		{4, ruleUsb4},
		{5, ruleCamera},
		{6, ruleBT},
		{7, ruleRecv},
		{8, ruleMouse},
		{9, ruleTether},
	}
}

// phoneHistory remembers the phone's tethering mode from an earlier day.
func phoneHistory() History {
	return History{Devices: []HistDevice{{
		Key: keyPhone, Name: "Nimbus Phone", VendorID: "1a2b", Serial: "NP7EXAMPLE001",
		LastSeen: t0.Unix() - 86400,
		Modes: []HistMode{{
			Ref: "1a2b:0002:Ef56Gh78", ProductID: "0002", Hash: hashTether, Label: "USB tethering",
			DeviceRule: ruleTether, FirstSeen: t0.Unix() - 2*86400, LastSeen: t0.Unix() - 86400,
		}},
	}}}
}

// started returns a machine that has synced with the fictional machine.
func started(t *testing.T) *Machine {
	t.Helper()

	m := New(DefaultConfig(), phoneHistory(), t0)
	m.Handle(UsbGuardUp{Devices: realDevices(), Rules: realRules()}, t0)
	mustHold(t, m, t0)

	return m
}

// upWith returns a machine synced with the given devices and rules.
func upWith(t *testing.T, h History, devs []RawDevice, rules []RawRule) *Machine {
	t.Helper()

	m := New(DefaultConfig(), h, t0)
	m.Handle(UsbGuardUp{Devices: devs, Rules: rules}, t0)
	mustHold(t, m, t0)

	return m
}

// gone unplugs a device and lets its grace period pass at once, so that it
// counts as unplugged, not as about to switch modes.
func gone(m *Machine, id DeviceID, now time.Time) []Effect {
	fx := m.Handle(DeviceRemoved{ID: id}, now)
	for _, e := range fx {
		if st, ok := e.(ScheduleTimer); ok {
			fx = append(fx, m.Handle(TimerFired{Token: st.Token}, now)...)
		}
	}

	return fx
}

func mustHold(t *testing.T, m *Machine, now time.Time) {
	t.Helper()

	if err := m.CheckInvariants(now); err != nil {
		t.Fatalf("invariants: %v", err)
	}
}

func findDevice(t *testing.T, s Snapshot, key Key) PhysicalDevice {
	t.Helper()

	for _, d := range s.Devices {
		if d.Key == key {
			return d
		}
	}

	t.Fatalf("no device %q in snapshot", key)

	return PhysicalDevice{}
}

func hasDevice(s Snapshot, key Key) bool {
	return slices.ContainsFunc(s.Devices, func(d PhysicalDevice) bool { return d.Key == key })
}

func findMode(t *testing.T, d PhysicalDevice, ref string) ModeRow {
	t.Helper()

	for _, r := range d.Modes {
		if r.Ref == ref {
			return r
		}
	}

	t.Fatalf("device %q has no mode %q (modes %+v)", d.Key, ref, d.Modes)

	return ModeRow{}
}

func hasEffect[T Effect](fx []Effect) bool {
	for _, e := range fx {
		if _, ok := e.(T); ok {
			return true
		}
	}

	return false
}

// content is the snapshot JSON without the sequence number.
func content(t *testing.T, m *Machine, now time.Time) string {
	t.Helper()

	s := m.Snapshot(now)
	s.Seq = 0

	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	return string(b)
}

func TestNewStartsDown(t *testing.T) {
	t.Parallel()

	m := New(DefaultConfig(), History{}, t0)
	s := m.Snapshot(t0)

	if s.Schema != 1 || s.UsbGuard != ServiceDown || len(s.Devices) != 0 {
		t.Errorf("fresh snapshot = %+v, want schema 1, down, no devices", s)
	}

	if s.Seq != m.Seq() || m.Seq() == 0 {
		t.Errorf("snapshot seq %d, machine seq %d, want equal and non-zero", s.Seq, m.Seq())
	}

	mustHold(t, m, t0)
}

func TestSeqBumpsOnlyOnChange(t *testing.T) {
	t.Parallel()

	m := New(DefaultConfig(), phoneHistory(), t0)
	steps := []struct {
		name string
		ev   Event
		bump bool
	}{
		{"first down only confirms the initial state", UsbGuardDown{}, false},
		{"sync", UsbGuardUp{Devices: realDevices(), Rules: realRules()}, true},
		{"same sync again", UsbGuardUp{Devices: realDevices(), Rules: realRules()}, false},
		{"same rules", RulesListed{Rules: realRules()}, false},
		{"new rule", RulesListed{Rules: append(realRules(), RawRule{10, ruleMTP})}, true},
		{"rule back out", RulesListed{Rules: realRules()}, true},
		{"same device text", DeviceUpdated{ID: 27, Rule: devMTP}, false},
		{"unknown device removed", DeviceRemoved{ID: 999}, false},
		{"unknown device policy", PolicyApplied{ID: 999, Target: rule.TargetAllow, RuleID: 7}, false},
		{"same policy", PolicyApplied{ID: 27, Target: rule.TargetBlock, Rule: devMTP, RuleID: ImplicitID}, false},
		{"view attached", ViewAttached{Name: ":1.42"}, false},
		{"view detached", ViewDetached{Name: ":1.42"}, false},
		{"timer", TimerFired{Token: 77}, false},
		{"notification posted", NotificationPosted{Key: keyPhone, Token: 1, ID: 3}, false},
		{"notification action", NotificationAction{ID: 3, Action: "default"}, false},
		{"notification keep blocked", NotificationAction{ID: 3, Action: "dismiss"}, true},
		{"notification closed", NotificationClosed{ID: 3, Reason: 2}, false},
		{"notifier restarted", NotifierRestarted{}, false},
		{"step finished", StepFinished{Request: 1}, false},
		{"insert", DeviceInserted{ID: 30, Rule: devMouse}, true},
		{"policy after insert", PolicyApplied{ID: 30, Target: rule.TargetAllow, Rule: devMouse, RuleID: 8}, true},
		{"same policy again", PolicyChanged{ID: 30, Old: rule.TargetAllow, New: rule.TargetAllow, Rule: devMouse, RuleID: 8}, false},
		{"blocked now", PolicyChanged{ID: 30, Old: rule.TargetAllow, New: rule.TargetBlock, Rule: devMouse, RuleID: ImplicitID}, true},
		{"remove", DeviceRemoved{ID: 30}, true},
		{"down", UsbGuardDown{}, true},
		{"down again", UsbGuardDown{}, false},
		{"device event while down", DeviceInserted{ID: 31, Rule: devMouse}, false},
		{"rules listed while down", RulesListed{Rules: realRules()[:2]}, false},
		{"up again", UsbGuardUp{Devices: realDevices(), Rules: realRules()}, true},
	}

	prev, seq := content(t, m, t0), m.Seq()

	for i, st := range steps {
		now := at(i + 1)
		m.Handle(st.ev, now)
		mustHold(t, m, now)

		cur := content(t, m, now)
		bumped := m.Seq() != seq

		if bumped != st.bump {
			t.Errorf("%s: seq bumped = %v, want %v", st.name, bumped, st.bump)
		}

		if bumped != (cur != prev) {
			t.Errorf("%s: seq bumped = %v but content changed = %v", st.name, bumped, cur != prev)
		}

		if bumped && m.Seq() != seq+1 {
			t.Errorf("%s: seq %d -> %d, want +1", st.name, seq, m.Seq())
		}

		if got := m.Snapshot(now).Seq; got != m.Seq() {
			t.Errorf("%s: snapshot seq %d, machine seq %d", st.name, got, m.Seq())
		}

		prev, seq = cur, m.Seq()
	}
}

// TestShellEventsWithoutPromptsAreNoOps: with no prompt waiting, timers,
// views and notification events change nothing; the results of a real
// request's steps are tested with the commands (scenarios_command_test.go).
func TestShellEventsWithoutPromptsAreNoOps(t *testing.T) {
	t.Parallel()

	for _, ev := range []Event{
		TimerFired{Token: 1},
		ViewAttached{Name: "a"},
		ViewDetached{Name: "a"},
		NotificationPosted{Key: keyPhone, ID: 0},
		NotificationAction{ID: 1, Action: "default"},
		NotificationClosed{ID: 1, Reason: 1},
		NotifierRestarted{},
		StepFinished{Request: 1, Result: StepResult{RuleID: 4}, Err: errors.New("boom")},
	} {
		t.Run(fmt.Sprintf("%T", ev), func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			seq := m.Seq()

			if fx := m.Handle(ev, at(1)); len(fx) != 0 {
				t.Errorf("effects %v, want none", fx)
			}

			if m.Seq() != seq {
				t.Errorf("seq changed")
			}
		})
	}
}

func TestUsbGuardDownHidesDevicesAndLogs(t *testing.T) {
	t.Parallel()

	m := started(t)
	m.Handle(UsbGuardDown{}, at(5))

	s := m.Snapshot(at(5))
	if s.UsbGuard != ServiceDown || len(s.Devices) != 0 {
		t.Fatalf("down snapshot: usbguard %q, %d devices; want down, none", s.UsbGuard, len(s.Devices))
	}

	want := ActivityEntry{At: at(5).Unix(), Kind: ActivityUsbGuardDown, Text: "USBGuard stopped"}
	if len(s.Activity) != 1 || s.Activity[0] != want {
		t.Errorf("activity = %+v, want [%+v]", s.Activity, want)
	}

	if fx := m.Handle(DeviceInserted{ID: 40, Rule: devMouse}, at(6)); len(fx) != 0 {
		t.Errorf("device event while down: effects %v, want none", fx)
	}

	m.Handle(UsbGuardUp{Devices: realDevices(), Rules: realRules()}, at(7))
	s = m.Snapshot(at(7))

	if s.UsbGuard != ServiceUp || !hasDevice(s, keyPhone) {
		t.Fatalf("after up: usbguard %q, phone present %v", s.UsbGuard, hasDevice(s, keyPhone))
	}

	if s.Activity[0].Kind != ActivityUsbGuardUp || s.Activity[0].Text != "USBGuard started" {
		t.Errorf("newest activity = %+v, want usbguard-up", s.Activity[0])
	}

	mustHold(t, m, at(7))
}

func TestFirstSyncLogsNothing(t *testing.T) {
	t.Parallel()

	m := started(t)
	if a := m.Snapshot(t0).Activity; len(a) != 0 {
		t.Errorf("activity after the first sync = %+v, want none", a)
	}
}
