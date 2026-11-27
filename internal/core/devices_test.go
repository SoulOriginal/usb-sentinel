// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"usbsentinel/internal/classify"
	"usbsentinel/internal/rule"
)

func TestUsbGuardUpBuildsDevices(t *testing.T) {
	t.Parallel()

	s := started(t).Snapshot(t0)
	if s.UsbGuard != ServiceUp {
		t.Fatalf("usbguard = %q, want up", s.UsbGuard)
	}

	for _, c := range []struct {
		name  string
		check func(t *testing.T, s Snapshot)
	}{
		{"controllers absent", checkNoControllers},
		{"phone blocked, file transfer asks, tethering allowed by rule 9", checkPhoneCard},
		{"receiver allowed by mode rule 7", checkReceiverCard},
		{"gaming mouse not connected with rule 8", checkMouseCard},
		{"camera and Bluetooth are built in", checkBuiltinCards},
		{"connected first, then not connected", checkCardOrder},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.check(t, s)
		})
	}
}

func checkNoControllers(t *testing.T, s Snapshot) {
	t.Helper()

	for _, d := range s.Devices {
		if d.VendorID == "1d6b" || slices.ContainsFunc(d.CustomRules, func(r CustomRule) bool { return r.ID <= 4 }) {
			t.Errorf("controller or controller rule on %+v", d)
		}
	}

	if len(s.Devices) != 5 {
		t.Errorf("%d devices, want 5 (camera, Bluetooth, receiver, phone, mouse)", len(s.Devices))
	}
}

func checkPhoneCard(t *testing.T, s Snapshot) {
	t.Helper()

	want := PhysicalDevice{
		Key: keyPhone, Name: "Nimbus Phone", VendorID: "1a2b", Serial: "NP7EXAMPLE001", Icon: "phone",
		Connected: &ConnectedDevice{
			ID: 27, ProductID: "0001", Port: "1-3", State: StateBlocked,
			GovernedBy: GovernedBy{Kind: GovImplicit}, ModeRef: "1a2b:0001:Ab12Cd34",
			ConnectedAt: t0.Unix(), Risk: Risk{Level: classify.RiskNone, Reasons: []string{}},
			CanAllowDevice: true, RuleText: devMTP,
		},
		Modes: []ModeRow{
			{Ref: "1a2b:0002:Ef56Gh78", Label: "USB tethering", Icon: "network", ProductID: "0002", Decision: DecisionAlwaysAllowed, RuleID: 9},
			{Ref: "1a2b:0001:Ab12Cd34", Label: "File transfer (MTP/PTP)", Icon: "folder", ProductID: "0001", Decision: DecisionAsks, InUse: true, CanSetRule: true},
		},
		CustomRules: []CustomRule{},
	}

	if d := findDevice(t, s, keyPhone); !reflect.DeepEqual(d, want) {
		t.Errorf("phone =\n%+v\nwant\n%+v", d, want)
	}
}

func checkReceiverCard(t *testing.T, s Snapshot) {
	t.Helper()

	d := findDevice(t, s, keyRecv)
	want := &ConnectedDevice{
		ID: 12, ProductID: "0101", Port: "1-1", State: StateAllowed, GovernedBy: GovernedBy{GovMode, 7},
		ModeRef: "3c4d:0101:Mn34Op56", ConnectedAt: t0.Unix(), Risk: Risk{Level: classify.RiskCaution, Reasons: []string{"keyboard"}},
		RuleText: devRecv,
	}

	if !reflect.DeepEqual(d.Connected, want) || d.Icon != "receiver" {
		t.Errorf("receiver = %+v / %+v, want %+v with the receiver icon", d, d.Connected, want)
	}

	m := findMode(t, d, "3c4d:0101:Mn34Op56")
	if m.Decision != DecisionAlwaysAllowed || m.RuleID != 7 || !m.InUse || m.CanSetRule {
		t.Errorf("receiver mode = %+v, want always-allowed by 7, in use", m)
	}
}

func checkMouseCard(t *testing.T, s Snapshot) {
	t.Helper()

	want := PhysicalDevice{
		Key: keyMouse, Name: "Gaming Mouse", VendorID: "3c4d", Serial: "GM3EXAMPLE001", Icon: "mouse",
		Modes: []ModeRow{
			{Ref: "3c4d:0102:Qr78St90", Label: "Mouse", Icon: "mouse", ProductID: "0102", Decision: DecisionAlwaysAllowed, RuleID: 8},
		},
		CustomRules: []CustomRule{},
	}

	if d := findDevice(t, s, keyMouse); !reflect.DeepEqual(d, want) {
		t.Errorf("mouse =\n%+v\nwant\n%+v", d, want)
	}
}

func checkBuiltinCards(t *testing.T, s Snapshot) {
	t.Helper()

	for _, c := range []struct {
		key        Key
		name, icon string
		rule       RuleID
	}{
		{keyCamera, "Built-in Camera", "camera", 5},
		{keyBT, "Built-in Bluetooth", "bluetooth", 6},
	} {
		d := findDevice(t, s, c.key)
		ok := d.Builtin && d.Name == c.name && d.Icon == c.icon && d.Serial == "" &&
			d.Connected != nil && d.Connected.GovernedBy == GovernedBy{GovMode, c.rule} &&
			len(d.Modes) == 1 && d.Modes[0].Decision == DecisionAlwaysAllowed && !d.Modes[0].CanSetRule

		if !ok {
			t.Errorf("%s = %+v, want built in, icon %q, one mode allowed by %d", c.name, d, c.icon, c.rule)
		}
	}
}

func checkCardOrder(t *testing.T, s Snapshot) {
	t.Helper()

	var keys []Key
	for _, d := range s.Devices {
		keys = append(keys, d.Key)
	}

	if want := []Key{keyCamera, keyBT, keyRecv, keyPhone, keyMouse}; !reflect.DeepEqual(keys, want) {
		t.Errorf("device order = %q, want %q", keys, want)
	}
}

// clone is a cheap device sharing vendor and serial with its twin.
func clone(port string) string {
	return `block id 9c9c:0001 serial "CHEAP-CLONE-7" name "USB Disk" hash "Q2xvbmVDbG9uZUNsb25lQ2xvbmVDbG9uZUNsb25lMDA=" parent-hash "` +
		hashUsb1 + `" via-port "` + port + `" with-interface 08:06:50 with-connect-type "hotplug"`
}

func TestKeyCollisionDisambiguatesByPort(t *testing.T) {
	t.Parallel()

	const base = Key("9c9c\x00CHEAP-CLONE-7")

	t.Run("two clones in one sync", func(t *testing.T) {
		t.Parallel()

		m := upWith(t, History{}, []RawDevice{{40, clone("1-2")}, {41, clone("1-4")}}, nil)
		s := m.Snapshot(t0)

		a, b := findDevice(t, s, base), findDevice(t, s, base+"\x001-4")
		if a.Connected.ID != 40 || b.Connected.ID != 41 {
			t.Errorf("ids = %d, %d; want 40, 41", a.Connected.ID, b.Connected.ID)
		}
	})

	t.Run("second clone plugged in later", func(t *testing.T) {
		t.Parallel()

		m := upWith(t, History{}, []RawDevice{{40, clone("1-2")}}, nil)
		m.Handle(DeviceInserted{ID: 41, Rule: clone("1-4")}, at(1))
		mustHold(t, m, at(1))

		s := m.Snapshot(at(1))
		if len(s.Devices) != 2 || !hasDevice(s, base) || !hasDevice(s, base+"\x001-4") {
			t.Fatalf("devices = %+v, want two cards", s.Devices)
		}

		// the first one leaves; the second keeps its key, a new one takes the plain key
		m.Handle(DeviceRemoved{ID: 40}, at(2))
		m.Handle(DeviceInserted{ID: 42, Rule: clone("1-6")}, at(3))
		mustHold(t, m, at(3))

		s = m.Snapshot(at(3))
		if findDevice(t, s, base+"\x001-4").Connected.ID != 41 || findDevice(t, s, base).Connected.ID != 42 {
			t.Errorf("keys after replug = %+v", s.Devices)
		}
	})

	t.Run("same port reported twice", func(t *testing.T) {
		t.Parallel()

		m := upWith(t, History{}, []RawDevice{{40, clone("1-2")}, {41, clone("1-2")}, {42, clone("1-2")}}, nil)
		s := m.Snapshot(t0)

		for _, k := range []Key{base, base + "\x001-2", base + "\x001-2\x0042"} {
			if !hasDevice(s, k) {
				t.Errorf("no device with key %q", k)
			}
		}
	})
}

func TestDeviceLifecycle(t *testing.T) {
	t.Parallel()

	m := started(t)
	checkInsert(t, m)
	checkPolicySteps(t, m)
	checkUpdateAndRemove(t, m)
	mustHold(t, m, at(21))
}

func checkInsert(t *testing.T, m *Machine) {
	t.Helper()

	fx := m.Handle(DeviceInserted{ID: 30, Rule: devMouse}, at(1))
	if !hasEffect[RelistRules](fx) || !hasEffect[SaveHistory](fx) {
		t.Errorf("insert effects = %v, want RelistRules and SaveHistory", fx)
	}

	s := m.Snapshot(at(1))
	if c := findDevice(t, s, keyMouse).Connected; c == nil || c.ID != 30 || c.ConnectedAt != at(1).Unix() {
		t.Fatalf("mouse connected = %+v, want id 30 at t+1", c)
	}

	if len(s.Activity) != 0 {
		t.Errorf("activity before the policy event = %+v, want none", s.Activity)
	}
}

func checkPolicySteps(t *testing.T, m *Machine) {
	t.Helper()

	steps := []struct {
		name string
		ev   Event
		gov  GovernedBy
		text string // newest activity text, "" for none new
	}{
		{"applied by rule", PolicyApplied{ID: 30, Target: rule.TargetAllow, Rule: devMouse, RuleID: 8}, GovernedBy{GovMode, 8}, "Gaming Mouse connected, allowed by your rule"},
		{"blocked once", PolicyChanged{ID: 30, Old: rule.TargetAllow, New: rule.TargetBlock, Rule: devMouse, RuleID: 0}, GovernedBy{Kind: GovOnce}, "Gaming Mouse blocked"},
		{"allowed implicitly", PolicyChanged{ID: 30, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMouse, RuleID: ImplicitID}, GovernedBy{Kind: GovOnce}, "Gaming Mouse allowed"},
		{"blocked implicitly", PolicyChanged{ID: 30, Old: rule.TargetAllow, New: rule.TargetBlock, Rule: devMouse, RuleID: ImplicitID}, GovernedBy{Kind: GovImplicit}, "Gaming Mouse blocked"},
		{"blocked by a rule", PolicyChanged{ID: 30, Old: rule.TargetBlock, New: rule.TargetReject, Rule: devMouse, RuleID: 8}, GovernedBy{GovMode, 8}, ""},
		{"rule not listed yet", PolicyChanged{ID: 30, Old: rule.TargetBlock, New: rule.TargetAllow, Rule: devMouse, RuleID: 99}, GovernedBy{Kind: GovOnce}, "Gaming Mouse allowed"},
	}

	for i, st := range steps {
		now := at(2 + i)
		before := len(m.Snapshot(now).Activity)

		if fx := m.Handle(st.ev, now); !hasEffect[RelistRules](fx) {
			t.Errorf("%s: effects %v, want RelistRules", st.name, fx)
		}

		mustHold(t, m, now)

		s := m.Snapshot(now)
		if got := findDevice(t, s, keyMouse).Connected.GovernedBy; got != st.gov {
			t.Errorf("%s: governedBy %+v, want %+v", st.name, got, st.gov)
		}

		var newest string
		if len(s.Activity) > before {
			newest = s.Activity[0].Text
		}

		if newest != st.text {
			t.Errorf("%s: new activity %q, want %q", st.name, newest, st.text)
		}
	}
}

func checkUpdateAndRemove(t *testing.T, m *Machine) {
	t.Helper()

	m.Handle(DeviceUpdated{ID: 30, Rule: strings.Replace(devMouse, `"Gaming Mouse"`, `"Gaming Mouse Pro"`, 1)}, at(20))

	if d := findDevice(t, m.Snapshot(at(20)), keyMouse); d.Name != "Gaming Mouse Pro" || d.Connected.ID != 30 {
		t.Errorf("after update: %+v, want renamed, same id", d)
	}

	fx := gone(m, 30, at(21))
	if !hasEffect[RelistRules](fx) || !hasEffect[SaveHistory](fx) {
		t.Errorf("remove effects = %v, want RelistRules and SaveHistory", fx)
	}

	s := m.Snapshot(at(21))
	want := ActivityEntry{At: at(21).Unix(), Key: keyMouse, Kind: ActivityUnplugged, Text: "Gaming Mouse Pro was unplugged"}

	if d := findDevice(t, s, keyMouse); d.Connected != nil || s.Activity[0] != want {
		t.Errorf("after removal: connected %+v, newest activity %+v; want not connected, %+v", d.Connected, s.Activity[0], want)
	}
}

func TestConnectedBlockedByRule(t *testing.T) {
	t.Parallel()

	m := upWith(t, History{}, nil, []RawRule{{3, strings.Replace(ruleMouse, "allow", "block", 1)}})
	m.Handle(DeviceInserted{ID: 30, Rule: devMouse}, at(1))
	m.Handle(PolicyApplied{ID: 30, Target: rule.TargetBlock, Rule: devMouse, RuleID: 3}, at(1))

	want := []ActivityEntry{{At: at(1).Unix(), Key: keyMouse, Kind: ActivityConnected, Text: "Gaming Mouse connected, blocked by your rule"}}
	if a := m.Snapshot(at(1)).Activity; !reflect.DeepEqual(a, want) {
		t.Errorf("activity = %+v, want %+v", a, want)
	}
}

func TestInsertOfKnownIDUpdates(t *testing.T) {
	t.Parallel()

	m := started(t)
	m.Handle(DeviceInserted{ID: 27, Rule: strings.Replace(devMTP, "block", "allow", 1)}, at(1))
	mustHold(t, m, at(1))

	c := findDevice(t, m.Snapshot(at(1)), keyPhone).Connected
	if c.ID != 27 || c.State != StateAllowed || c.ConnectedAt != t0.Unix() {
		t.Errorf("phone = %+v, want id 27 allowed, connected at t0", c)
	}
}

func TestUpdateMovesKeyWhenSerialChanges(t *testing.T) {
	t.Parallel()

	m := started(t)
	m.Handle(DeviceUpdated{ID: 27, Rule: strings.ReplaceAll(devMTP, "NP7EXAMPLE001", "NP7EXAMPLE002")}, at(1))
	mustHold(t, m, at(1))

	s := m.Snapshot(at(1))
	if d := findDevice(t, s, "1a2b\x00NP7EXAMPLE002"); d.Connected == nil || d.Connected.ID != 27 {
		t.Errorf("updated phone = %+v, want id 27 under the new key", d)
	}

	if d := findDevice(t, s, keyPhone); d.Connected != nil {
		t.Errorf("old key still connected: %+v", d.Connected)
	}
}

func TestSyncGovernance(t *testing.T) {
	t.Parallel()

	const custom = `allow with-interface one-of { 03:*:* }`

	tests := []struct {
		name  string
		dev   string
		rules []RawRule
		want  GovernedBy
	}{
		{"blocked, no rule", devMTP, nil, GovernedBy{Kind: GovImplicit}},
		{"allowed, no rule", devMouse, nil, GovernedBy{Kind: GovOnce}},
		{"allowed by mode rule", devMouse, []RawRule{{8, ruleMouse}}, GovernedBy{GovMode, 8}},
		{"blocked by device rule", strings.Replace(devTether, "allow", "block", 1), []RawRule{{3, strings.Replace(rulePhoneAllow, "allow", "block", 1)}}, GovernedBy{GovDevice, 3}},
		{"allowed against a block rule", devMouse, []RawRule{{8, strings.Replace(ruleMouse, "allow", "block", 1)}}, GovernedBy{Kind: GovOnce}},
		{"custom rule", devMouse, []RawRule{{2, custom}}, GovernedBy{GovCustom, 2}},
		{"labelled rule", devMouse, []RawRule{{2, `allow id 3c4d:0102 label "mice"`}, {8, ruleMouse}}, GovernedBy{GovCustom, 2}},
		{"condition we cannot evaluate", devMouse, []RawRule{{2, `allow id 3c4d:0102 if true`}, {8, ruleMouse}}, GovernedBy{Kind: GovUnknown}},
		{"rule we cannot parse", devMouse, []RawRule{{2, `allow frobnicate`}, {8, ruleMouse}}, GovernedBy{Kind: GovUnknown}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := upWith(t, History{}, []RawDevice{{30, tt.dev}}, tt.rules)

			s := m.Snapshot(t0)
			if len(s.Devices) == 0 || s.Devices[0].Connected == nil {
				t.Fatalf("no connected device: %+v", s.Devices)
			}

			if got := s.Devices[0].Connected.GovernedBy; got != tt.want {
				t.Errorf("governedBy = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestIgnoredDevices(t *testing.T) {
	t.Parallel()

	portController := `allow id 6a6b:0100 serial "" name "Port Controller" hash "VGJ0VGJ0VGJ0VGJ0VGJ0VGJ0VGJ0VGJ0VGJ0VGJ0MDA=" parent-hash "` + hashPCI0 + `" via-port "usb5" with-interface 09:00:00 with-connect-type ""`

	for _, tt := range []struct{ name, text string }{
		{"root hub", devUsb1},
		{"another controller on a root port", portController},
		{"unparseable", `allow id 3c4d:0102 serial "GM3`},
		{"no device id", `allow serial "GM3EXAMPLE001" name "Gaming Mouse" via-port "1-2"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := upWith(t, History{}, []RawDevice{{50, tt.text}}, nil)
			if d := m.Snapshot(t0).Devices; len(d) != 0 {
				t.Errorf("sync: devices %+v, want none", d)
			}

			seq := m.Seq()
			for _, ev := range []Event{
				DeviceInserted{ID: 51, Rule: tt.text},
				DeviceUpdated{ID: 51, Rule: tt.text},
				PolicyApplied{ID: 51, Target: rule.TargetAllow, RuleID: 1},
				DeviceRemoved{ID: 51},
			} {
				if fx := m.Handle(ev, at(1)); len(fx) != 0 {
					t.Errorf("%T: effects %v, want none", ev, fx)
				}
			}

			if m.Seq() != seq || len(m.Snapshot(at(1)).Devices) != 0 {
				t.Errorf("ignored device changed the snapshot")
			}
		})
	}

	t.Run("update to an unparseable text keeps the device", func(t *testing.T) {
		t.Parallel()

		m := started(t)
		seq := m.Seq()

		m.Handle(DeviceUpdated{ID: 27, Rule: "allow id"}, at(1))

		if m.Seq() != seq || findDevice(t, m.Snapshot(at(1)), keyPhone).Connected.ID != 27 {
			t.Errorf("unparseable update changed the phone")
		}
	})
}

func TestResyncReconcilesDevices(t *testing.T) {
	t.Parallel()

	m := started(t)
	m.Handle(UsbGuardDown{}, at(10))

	// USBGuard restarted: ids are new, the receiver is gone, the mouse is new,
	// camera and phone swapped ids.
	m.Handle(UsbGuardUp{Devices: []RawDevice{
		{1, devUsb1},
		{2, devUsb2},
		{3, devUsb3},
		{4, devUsb4},
		{27, devCamera},
		{6, devBT},
		{5, devMTP},
		{8, devMouse},
	}, Rules: realRules()}, at(20))
	mustHold(t, m, at(20))

	s := m.Snapshot(at(20))

	if c := findDevice(t, s, keyCamera).Connected; c.ID != 27 || c.ConnectedAt != t0.Unix() {
		t.Errorf("camera = %+v, want id 27, still connected since t0", c)
	}

	if c := findDevice(t, s, keyPhone).Connected; c.ID != 5 || c.ConnectedAt != t0.Unix() {
		t.Errorf("phone = %+v, want id 5, still connected since t0", c)
	}

	if c := findDevice(t, s, keyMouse).Connected; c == nil || c.ID != 8 || c.ConnectedAt != at(20).Unix() {
		t.Errorf("mouse = %+v, want new id 8 at t+20", c)
	}

	if hasDevice(s, keyRecv) && findDevice(t, s, keyRecv).Connected != nil {
		t.Errorf("receiver still connected")
	}

	var kinds []ActivityKind
	for _, a := range s.Activity {
		kinds = append(kinds, a.Kind)
	}

	want := []ActivityKind{ActivityConnected, ActivityUnplugged, ActivityUsbGuardUp, ActivityUsbGuardDown}
	if !reflect.DeepEqual(kinds, want) {
		t.Errorf("activity kinds = %v, want %v", kinds, want)
	}

	if s.Activity[0].Text != "Gaming Mouse connected, allowed by your rule" || s.Activity[1].Text != "Wireless Receiver was unplugged" {
		t.Errorf("activity texts = %+v", s.Activity[:2])
	}
}

func TestDeviceWithoutInterfaces(t *testing.T) {
	t.Parallel()

	bare := `block id 5e6f:0009 serial "NI-1" name "Bare Gadget" hash "QmFyZUJhcmVCYXJlQmFyZUJhcmVCYXJlQmFyZTAwMDA=" parent-hash "` +
		hashUsb1 + `" via-port "2-3" with-connect-type "hotplug"`
	m := upWith(t, History{}, []RawDevice{{33, bare}}, nil)
	d := findDevice(t, m.Snapshot(t0), "5e6f\x00NI-1")

	want := []ModeRow{{Ref: "5e6f:0009:QmFyZUJh", Label: "Unknown device", Icon: "plug", ProductID: "0009", Decision: DecisionAsks, InUse: true, CanSetRule: true}}
	if !reflect.DeepEqual(d.Modes, want) || d.Icon != "plug" || d.Connected.Risk.Level != classify.RiskNone {
		t.Errorf("bare device = %+v, want one unknown mode", d)
	}
}

func TestSyncCountsAnIDOnce(t *testing.T) {
	t.Parallel()

	m := upWith(t, History{}, []RawDevice{{30, devMouse}, {30, devRecv}}, nil)
	s := m.Snapshot(t0)

	if len(s.Devices) != 1 || s.Devices[0].Key != keyMouse {
		t.Errorf("devices = %+v, want only the first entry for id 30", s.Devices)
	}
}

func TestResyncKeepsPolicyGovernance(t *testing.T) {
	t.Parallel()

	// rule 2 may match (a condition), so a resync alone cannot tell rule 9
	// applied; only the policy signal says so. Neither allow rule blocked the
	// device once its target changed: it is blocked without a rule.
	rules := []RawRule{{2, `allow id 1a2b:0002 if true`}, {9, ruleTether}}
	blocked := strings.Replace(devTether, "allow", "block", 1)

	tests := []struct {
		name string
		list []RawDevice
		want GovernedBy
	}{
		{"same id and target keep the rule link", []RawDevice{{28, devTether}}, GovernedBy{GovMode, 9}},
		{"a changed target is worked out again", []RawDevice{{28, blocked}}, GovernedBy{Kind: GovOnce}},
		{"a new id is worked out again", []RawDevice{{29, devTether}}, GovernedBy{Kind: GovUnknown}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := upWith(t, History{}, []RawDevice{{28, blocked}}, rules)
			m.Handle(PolicyChanged{ID: 28, Old: "block", New: "allow", Rule: devTether, RuleID: 9}, at(1))

			if got := findDevice(t, m.Snapshot(at(1)), keyPhone).Connected.GovernedBy; got != (GovernedBy{GovMode, 9}) {
				t.Fatalf("after the policy signal: %+v, want mode rule 9", got)
			}

			m.Handle(UsbGuardUp{Devices: tt.list, Rules: rules}, at(2))
			mustHold(t, m, at(2))

			if got := findDevice(t, m.Snapshot(at(2)), keyPhone).Connected.GovernedBy; got != tt.want {
				t.Errorf("after resync: %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestPolicyEventKeepsDeviceTextInStep(t *testing.T) {
	t.Parallel()

	allowed := strings.Replace(devMTP, "block", "allow", 1)
	listing := realDevices()
	listing[7] = RawDevice{27, allowed}

	for _, tt := range []struct {
		name string
		text string // rule text carried by the signal
	}{
		{"signal with the device rule", allowed},
		{"signal without it", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := started(t)
			m.Handle(PolicyChanged{ID: 27, Old: "block", New: "allow", Rule: tt.text, RuleID: ImplicitID}, at(1))

			seq, before := m.Seq(), content(t, m, at(1))

			m.Handle(UsbGuardUp{Devices: listing, Rules: realRules()}, at(2))
			m.Handle(DeviceUpdated{ID: 27, Rule: allowed}, at(3))

			if m.Seq() != seq || content(t, m, at(3)) != before {
				t.Errorf("resync and update with the same state changed the snapshot (seq %d -> %d)", seq, m.Seq())
			}
		})
	}
}

func TestPolicyGovernance(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		target rule.Target
		id     RuleID
		want   governance
	}{
		{"once id allow", rule.TargetAllow, OnceID, governance{src: govOnce}},
		{"once id block", rule.TargetBlock, OnceID, governance{src: govOnce}},
		{"implicit id block", rule.TargetBlock, ImplicitID, governance{src: govImplicit}},
		{"implicit id allow", rule.TargetAllow, ImplicitID, governance{src: govOnce}},
		{"root id", rule.TargetAllow, RuleID(RootID), governance{src: govOnce}},
		{"existing rule", rule.TargetAllow, 7, governance{src: govRule, rule: 7}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := policyGovernance(tc.target, tc.id); got != tc.want {
				t.Errorf("policyGovernance(%q, %d) = %+v, want %+v", tc.target, tc.id, got, tc.want)
			}
		})
	}
}

// A Linux USB gadget shares the root hubs' vendor id (1d6b) but sits on an
// ordinary port: it is a device like any other.
const (
	hashGadget = "R2FkR2FkR2FkR2FkR2FkR2FkR2FkR2FkR2FkR2FkMDA="
	devGadget  = `block id 1d6b:0104 serial "GD1EXAMPLE001" name "Composite Gadget" hash "` + hashGadget + `" parent-hash "` + hashUsb1 + `" via-port "1-4" with-interface { 02:02:01 0a:00:00 08:06:50 } with-connect-type "hotplug"`
	keyGadget  = Key("1d6b\x00GD1EXAMPLE001")
	refGadget  = "1d6b:0104:R2FkR2Fk"
)

func TestLinuxGadgetIsADevice(t *testing.T) {
	t.Parallel()

	t.Run("prompt, card and history", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		plug(t, m, 60, devGadget, at(1))

		s := m.Snapshot(at(1))
		if got := promptKeys(s); !reflect.DeepEqual(got, []Key{keyGadget}) {
			t.Errorf("prompts = %q, want the gadget's", got)
		}

		if d := findDevice(t, s, keyGadget); d.Connected == nil || !d.Connected.CanAllowDevice {
			t.Errorf("card = %+v, want it connected, with a whole-device allow", d)
		}

		if _, ok := histEntry(m.History(), keyGadget); !ok {
			t.Error("gadget not remembered")
		}
	})

	t.Run("its rules are listed and removable", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		withRules(m, at(1), RawRule{ID: 10, Rule: modeRuleOf(t, devGadget, rule.TargetBlock)})
		m.Handle(DeviceInserted{ID: 60, Rule: devGadget}, at(2))
		m.Handle(PolicyApplied{ID: 60, Target: rule.TargetBlock, Rule: devGadget, RuleID: 10}, at(2))

		if row := findMode(t, findDevice(t, m.Snapshot(at(2)), keyGadget), refGadget); row.Decision != DecisionAlwaysBlocked || row.RuleID != 10 {
			t.Errorf("mode row = %+v, want always-blocked by rule 10", row)
		}

		if _, fx := submitOK(t, m, Command{Kind: CmdRemoveRule, Rule: 10}, at(3)); !reflect.DeepEqual(calls(fx), []Call{removeCall(10)}) {
			t.Errorf("remove rule: calls %+v", calls(fx))
		}
	})

	t.Run("always allow every mode", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		plug(t, m, 60, devGadget, at(1))

		_, fx := submitOK(t, m, Command{Kind: CmdAllowDevice, Device: 60}, at(2))
		want := appendCall(`allow id 1d6b:* serial "GD1EXAMPLE001" name "Composite Gadget" with-interface none-of { 03:*:* }`, LastID)

		if got := calls(fx); !reflect.DeepEqual(got, []Call{want}) {
			t.Errorf("calls = %+v, want %+v", got, want)
		}
	})

	// `allow id 1d6b:*` is a root-hub rule (hidden, never removed) that also
	// allows the gadget. The upsert would rewrite it into the gadget's mode
	// rule and leave the root hubs to the implicit block at the next boot.
	t.Run("under a root-hub wildcard rule", func(t *testing.T) {
		t.Parallel()

		m := upWith(t, phoneHistory(), realDevices()[:6], append([]RawRule{{ID: 20, Rule: "allow id 1d6b:*"}}, realRules()...))
		m.Handle(DeviceInserted{ID: 60, Rule: strings.Replace(devGadget, "block", "allow", 1)}, at(1))
		mustHold(t, m, at(1))

		d := findDevice(t, m.Snapshot(at(1)), keyGadget)
		if row := findMode(t, d, refGadget); row.Decision != DecisionCustom || row.RuleID != 20 {
			t.Errorf("mode row = %+v, want decided by rule 20 (custom)", row)
		}

		if d.Connected.GovernedBy != (GovernedBy{Kind: GovCustom, RuleID: 20}) {
			t.Errorf("governed by %+v, want rule 20", d.Connected.GovernedBy)
		}

		_, fx := submitOK(t, m, Command{Kind: CmdBlockMode, Device: 60}, at(2))
		if c := calls(fx); len(c) != 1 || c[0].Kind != CallAppend || c[0].Parent != RootID {
			t.Errorf("block mode calls = %+v, want the explicit path, never the upsert", c)
		}
	})
}
