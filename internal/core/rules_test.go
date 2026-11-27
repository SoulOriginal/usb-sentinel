// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"cmp"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// customOf returns the custom-rule entry with id, searching every device.
func customOf(s Snapshot, id RuleID) (PhysicalDevice, CustomRule, bool) {
	for _, d := range s.Devices {
		for _, r := range d.CustomRules {
			if r.ID == id {
				return d, r, true
			}
		}
	}

	return PhysicalDevice{}, CustomRule{}, false
}

func TestUnparseableRuleBecomesCustom(t *testing.T) {
	t.Parallel()

	t.Run("rules we read only partly", func(t *testing.T) {
		t.Parallel()
		checkPartlyReadRules(t)
	})

	t.Run("a rule we cannot read at all", func(t *testing.T) {
		t.Parallel()
		checkUnreadableRule(t)
	})
}

func checkPartlyReadRules(t *testing.T) {
	t.Helper()

	baseline := started(t).Snapshot(t0)
	weird := []RawRule{
		{10, `allow id 2b3c:0007 serial one-of { "A1" "A2" } label "lab"`},
		{11, `allow id 5e6f:* if !rule-applied`},
		{14, `allow name "Odd" via-port one-of { "1-1" "1-2" }`},
	}
	s := upWith(t, phoneHistory(), realDevices(), append(realRules(), weird...)).Snapshot(t0)

	// every device of the baseline is unchanged
	for _, want := range baseline.Devices {
		if got := findDevice(t, s, want.Key); !reflect.DeepEqual(got, want) {
			t.Errorf("%q changed:\n%+v\nwant\n%+v", want.Key, got, want)
		}
	}

	cards := map[RuleID]struct{ name, vendor string }{10: {"2b3c:0007", "2b3c"}, 11: {"5e6f:*", "5e6f"}, 14: {"Odd", ""}}

	for _, w := range weird {
		d, r, ok := customOf(s, w.ID)
		want := PhysicalDevice{
			Key: Key("rule\x00" + strconv.Itoa(int(w.ID))), Name: cards[w.ID].name, VendorID: cards[w.ID].vendor, Icon: "plug",
			Modes: []ModeRow{}, CustomRules: []CustomRule{{w.ID, w.Rule}},
		}

		if !ok || r.Text != w.Rule || !reflect.DeepEqual(d, want) {
			t.Errorf("rule %d on %+v (found %v), want its raw text on its own card %+v", w.ID, d, ok, want)
		}
	}
}

func checkUnreadableRule(t *testing.T) {
	t.Helper()

	const garbage = `allow id 3c4d:0102 serial "GM3EXAMPLE001" name "Gaming Mouse" with-interface { 03:01:02`

	m := upWith(t, phoneHistory(), realDevices(), append(realRules(), RawRule{13, garbage}))
	s := m.Snapshot(t0)

	d, r, ok := customOf(s, 13)
	if !ok || r.Text != garbage || d.Name != "Custom rule 13" || d.Key != "rule\x0013" {
		t.Fatalf("garbage rule listed as %+v on %+v (found %v)", r, d, ok)
	}

	// modes an earlier rule decides keep their decision ...
	if got := findMode(t, findDevice(t, s, keyRecv), "3c4d:0101:Mn34Op56"); got.Decision != DecisionAlwaysAllowed || got.RuleID != 7 {
		t.Errorf("receiver mode = %+v, want still always-allowed by 7", got)
	}

	// ... and a mode no readable rule decides may be matched by it
	if got := findMode(t, findDevice(t, s, keyPhone), "1a2b:0001:Ab12Cd34"); got.Decision != DecisionCustom || got.RuleID != 13 || got.CanSetRule {
		t.Errorf("file-transfer mode = %+v, want custom by 13", got)
	}

	mustHold(t, m, t0)
}

// decisionCase is one row of TestModeDecisionFollowsRuleOrder: device dev with
// rules, and the decision of its mode ref.
type decisionCase struct {
	name     string
	dev      string
	rules    []RawRule
	key      Key
	ref      string
	decision Decision
	ruleID   RuleID
	canSet   bool
}

// Generate-policy shape for a device without a serial: a mode rule that keeps
// via-port.
const (
	devRecvPort  = `allow id 3c4d:0101 serial "" name "Wireless Receiver" hash "` + hashRecv + `" parent-hash "` + hashUsb1 + `" via-port "1-1" with-interface { 03:01:02 03:01:01 03:00:00 } with-connect-type "hotplug"`
	ruleRecvPort = devRecvPort
	keyRecvPort  = Key("port\x00" + hashUsb1 + "\x001-1")
)

func TestModeDecisionFollowsRuleOrder(t *testing.T) {
	t.Parallel()

	var (
		tetherBlocked = strings.Replace(devTether, "allow", "block", 1)
		blockMode     = strings.Replace(ruleTether, "allow", "block", 1)
		rejectMode    = strings.Replace(ruleTether, "allow", "reject", 1)
		keyboardMode  = `block id 1a2b:0005 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "S2V5Ym9hcmRQaG9uZUtleWJvYXJkUGhvbmUwMDAwMDA=" parent-hash "` +
			hashUsb1 + `" via-port "1-3" with-interface { 06:01:01 03:01:01 } with-connect-type "hotplug"`
		otherPort = strings.Replace(ruleRecvPort, `via-port "1-1"`, `via-port "1-2"`, 1)
	)

	tests := []decisionCase{
		{"device allow alone", tetherBlocked, []RawRule{{3, rulePhoneAllow}}, "", "", DecisionAlwaysAllowed, 3, false},
		{"block mode rule above a device allow", tetherBlocked, []RawRule{{2, blockMode}, {3, rulePhoneAllow}}, "", "", DecisionAlwaysBlocked, 2, false},
		{"device allow above a block mode rule", devTether, []RawRule{{3, rulePhoneAllow}, {4, blockMode}}, "", "", DecisionAlwaysAllowed, 3, false},
		{"mode allow", devTether, []RawRule{{9, ruleTether}}, "", "", DecisionAlwaysAllowed, 9, false},
		{"mode reject", tetherBlocked, []RawRule{{9, rejectMode}}, "", "", DecisionAlwaysBlocked, 9, false},
		{"condition we cannot evaluate", devTether, []RawRule{{2, `allow id 1a2b:0002 if true`}, {9, ruleTether}}, "", "", DecisionCustom, 2, false},
		{"rule we cannot parse", devTether, []RawRule{{2, `allow id 1a2b:0002 frobnicate`}, {9, ruleTether}}, "", "", DecisionCustom, 2, false},
		{"labelled copy of a mode rule", devTether, []RawRule{{2, ruleTether + ` label "work"`}}, "", "", DecisionCustom, 2, false},
		{"custom rule that matches", devTether, []RawRule{{2, `block with-interface one-of { 02:*:* }`}, {9, ruleTether}}, "", "", DecisionCustom, 2, false},
		{"custom rule that does not match", devTether, []RawRule{{2, `block with-interface one-of { 08:*:* }`}, {9, ruleTether}}, "", "", DecisionAlwaysAllowed, 9, false},
		{"partly read rule for another vendor", devTether, []RawRule{{2, `allow id 5e6f:* label "x"`}, {9, ruleTether}}, "", "", DecisionAlwaysAllowed, 9, false},
		{"controller rules are skipped", devTether, []RawRule{{1, ruleUsb1}, {9, ruleTether}}, "", "", DecisionAlwaysAllowed, 9, false},
		{"no rule, blocked", tetherBlocked, nil, "", "", DecisionAsks, 0, true},
		{"no rule, allowed", devTether, nil, "", "", DecisionAllowedOnce, 0, true},
		{"device rule skips a mode with a keyboard", keyboardMode, []RawRule{{3, rulePhoneAllow}}, "", "1a2b:0005:S2V5Ym9h", DecisionAsks, 0, true},
		{"mode rule with via-port", devRecvPort, []RawRule{{7, ruleRecvPort}}, keyRecvPort, "3c4d:0101:Mn34Op56", DecisionAlwaysAllowed, 7, false},
		{"mode rule for another port", strings.Replace(devRecvPort, "allow", "block", 1), []RawRule{{7, otherPort}}, keyRecvPort, "3c4d:0101:Mn34Op56", DecisionAsks, 0, true},
	}

	for _, tt := range tests {
		for _, variant := range []string{"in use", "remembered", "reloaded"} {
			t.Run(tt.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				checkModeDecision(t, tt, variant)
			})
		}
	}

	t.Run("an exception below the device rule is listed as a custom rule", func(t *testing.T) {
		t.Parallel()

		m := upWith(t, History{}, []RawDevice{{28, devTether}}, []RawRule{{3, rulePhoneAllow}, {4, blockMode}})
		d := findDevice(t, m.Snapshot(t0), keyPhone)

		if !reflect.DeepEqual(d.CustomRules, []CustomRule{{4, blockMode}}) || d.DeviceRule == nil || *d.DeviceRule != (RuleRef{3, "allow"}) {
			t.Errorf("deviceRule %+v customRules %+v, want {3 allow} and [4]", d.DeviceRule, d.CustomRules)
		}
	})
}

// checkModeDecision checks a decision case for the connected mode ("in use"),
// the same mode after unplug ("remembered") and after a restart that loaded
// the history ("reloaded"). A mode without a rule shows no card once unplugged;
// allowed-once becomes asks.
func checkModeDecision(t *testing.T, tt decisionCase, variant string) {
	t.Helper()

	key, ref := cmp.Or(tt.key, keyPhone), cmp.Or(tt.ref, "1a2b:0002:Ef56Gh78")
	want := ModeRow{Ref: ref, Decision: tt.decision, RuleID: tt.ruleID, CanSetRule: tt.canSet, InUse: variant == "in use"}

	m := upWith(t, History{}, []RawDevice{{28, tt.dev}}, tt.rules)
	if variant != "in use" {
		gone(m, 28, at(1))

		if want.Decision == DecisionAllowedOnce {
			want.Decision = DecisionAsks
		}
	}

	if variant == "reloaded" {
		m = upWith(t, m.History(), nil, tt.rules)
	}

	s := m.Snapshot(at(1))
	if len(tt.rules) == 0 && variant != "in use" {
		if hasDevice(s, key) {
			t.Errorf("card %q shown without a rule or a connection", key)
		}

		return
	}

	d := findDevice(t, s, key)
	got := findMode(t, d, ref)
	got.Label, got.Icon, got.ProductID = "", "", ""

	if got != want || slices.ContainsFunc(d.CustomRules, func(r CustomRule) bool { return r.ID == tt.ruleID }) {
		t.Errorf("mode = %+v, want %+v (deciding rule not among the custom rules %+v)", got, want, d.CustomRules)
	}
}

// Rules of TestRuleAttachment: where each one is listed.
const (
	hashHub  = "SHViSHViSHViSHViSHViSHViSHViSHViSHViSHViMDA="
	hashLamp = "TGFtcExhbXBMYW1wTGFtcExhbXBMYW1wTGFtcDAwMDA="
	ruleHub  = `allow id 5e6f:0001 serial "" name "Desk Hub" hash "` + hashHub + `" parent-hash "` + hashUsb1 + `" with-interface 09:00:00 with-connect-type "hotplug"`
	ruleLamp = `allow id 7a7a:0003 serial "" name "Desk Lamp" hash "` + hashLamp + `" parent-hash "` + hashUsb1 + `" with-interface ff:00:00 with-connect-type "hotplug"`
	keyHub   = Key("port\x00" + hashUsb1 + "\x001-7")
)

func attachmentMachine(t *testing.T) *Machine {
	t.Helper()

	disk := HistDevice{
		Key: keyDisk, Name: "USB Flash Disk", VendorID: "1234", Serial: "FD1EXAMPLE001", LastSeen: t0.Unix() - 3600,
		Modes: []HistMode{{
			Ref: "1234:5678:Uv12Wx34", ProductID: "5678", Hash: hashDisk, Label: "Storage and keyboard",
			DeviceRule: ruleDisk, FirstSeen: t0.Unix() - 7200, LastSeen: t0.Unix() - 3600,
		}},
	}
	hub := HistDevice{
		Key: keyHub, Name: "Desk Hub", VendorID: "5e6f", LastSeen: t0.Unix() - 60,
		Modes: []HistMode{{
			Ref: "5e6f:0001:SHViSHVi", ProductID: "0001", Hash: hashHub, Label: "Hub",
			DeviceRule: ruleHub, FirstSeen: t0.Unix() - 60, LastSeen: t0.Unix() - 60,
		}},
	}
	rules := []RawRule{
		{1, ruleUsb1},
		{14, ruleDiskBlock},
		{15, `allow id 1a2b:* serial "NP7EXAMPLE001" with-interface one-of { 06:*:* }`},
		{16, `allow with-interface one-of { 08:*:* }`},
		{17, ruleHub},
		{18, ruleLamp},
		{19, ruleMouse},
		{20, ruleMouse},
		{21, strings.Replace(ruleDiskBlock, "block", "allow", 1)},
		{22, `allow id 5e6f:* serial ""`},
	}

	return upWith(t, History{Devices: []HistDevice{disk, hub}}, nil, rules)
}

// placement says how card d lists rule id: "device", "mode" or "custom".
func placement(d PhysicalDevice, id RuleID) string {
	switch {
	case d.DeviceRule != nil && d.DeviceRule.ID == id:
		return "device"
	case slices.ContainsFunc(d.Modes, func(m ModeRow) bool { return m.RuleID == id }):
		return "mode"
	case slices.ContainsFunc(d.CustomRules, func(r CustomRule) bool { return r.ID == id }):
		return "custom"
	}

	return ""
}

func TestRuleAttachment(t *testing.T) {
	t.Parallel()

	s := attachmentMachine(t).Snapshot(t0)

	tests := []struct {
		name string
		rule RuleID
		key  Key
		as   string
	}{
		{"device rule", 14, keyDisk, "device"},
		{"second device rule", 21, keyDisk, "custom"},
		{"custom rule with a serial joins its device", 15, keyPhone, "custom"},
		{"custom rule without a serial gets its own card", 16, "rule\x0016", "custom"},
		{"serial-less mode rule joins the remembered device by hash", 17, keyHub, "mode"},
		{"serial-less mode rule of an unknown device gets its own card", 18, "rule\x0018", "mode"},
		{"mode rule", 19, keyMouse, "mode"},
		{"duplicate mode rule", 20, keyMouse, "custom"},
		{"device rule with an empty serial gets its own card", 22, "rule\x0022", "custom"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := placement(findDevice(t, s, tt.key), tt.rule); got != tt.as {
				t.Errorf("rule %d on %q listed as %q, want %q", tt.rule, tt.key, got, tt.as)
			}
		})
	}

	t.Run("controller rule hidden", func(t *testing.T) {
		t.Parallel()

		for _, d := range s.Devices {
			if placement(d, 1) != "" || d.VendorID == "1d6b" {
				t.Errorf("controller rule on %+v", d)
			}
		}
	})
}

func TestRuleOnlyCards(t *testing.T) {
	t.Parallel()

	s := attachmentMachine(t).Snapshot(t0)

	disk := PhysicalDevice{
		Key: keyDisk, Name: "USB Flash Disk", VendorID: "1234", Serial: "FD1EXAMPLE001", Icon: "keyboard",
		Modes: []ModeRow{{
			Ref: "1234:5678:Uv12Wx34", Label: "Storage and keyboard", Icon: "keyboard", ProductID: "5678",
			Decision: DecisionAlwaysBlocked, RuleID: 14,
		}},
		DeviceRule:  &RuleRef{14, "block"},
		CustomRules: []CustomRule{{21, strings.Replace(ruleDiskBlock, "block", "allow", 1)}},
	}

	tests := []struct {
		name                     string
		key                      Key
		cardName, vendor, serial string
	}{
		{"named by its rule's vendor and product", keyPhone, "1a2b:*", "1a2b", "NP7EXAMPLE001"},
		{"named Custom rule", "rule\x0016", "Custom rule 16", "", ""},
		{"named from history", keyHub, "Desk Hub", "5e6f", ""},
		{"named by its rule", "rule\x0018", "Desk Lamp", "7a7a", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if d := findDevice(t, s, tt.key); d.Name != tt.cardName || d.VendorID != tt.vendor || d.Serial != tt.serial || d.Connected != nil {
				t.Errorf("card = %+v, want name %q, vendor %q, serial %q", d, tt.cardName, tt.vendor, tt.serial)
			}
		})
	}

	t.Run("device rule and remembered mode", func(t *testing.T) {
		t.Parallel()

		if got := findDevice(t, s, keyDisk); !reflect.DeepEqual(got, disk) {
			t.Errorf("disk =\n%+v\nwant\n%+v", got, disk)
		}
	})
}

// TestStartupGovernance: a device blocked at startup gets its prompt unless a
// rule may have blocked it. A rule that cannot match it the way USBGuard
// matches, or that allows, did not.
func TestStartupGovernance(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		before string // a rule listed before the others
		prompt bool
	}{
		{"no rule", "", true},
		{"equals with more items than interfaces", `allow id 1a2b:0001 with-interface { 06:*:* 06:*:* }`, true},
		{"a block rule for it", `block id 1a2b:0001`, false},
		// Rules the core cannot evaluate: one that would have allowed the
		// device did not decide it; one that blocks may have.
		{"an unreadable allow rule", `allow id 1a2b:0001 with-interface { 06:01:01`, true},
		{"an unreadable block rule", `block id 1a2b:0001 with-interface { 06:01:01`, false},
		{"an unreadable rule without a target", `permit id 1a2b:0001`, false},
		{"an allow rule with a condition", `allow id 1a2b:0001 if !rule-applied`, true},
		{"a block rule with a condition", `block id 1a2b:0001 if true`, false},
		{"an allow rule with a set of ids", `allow id one-of { 1a2b:0001 1a2b:0002 }`, true},
		{"a reject rule with a condition", `reject id 1a2b:0001 if true`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var rules []RawRule
			if tt.before != "" {
				rules = append(rules, RawRule{ID: 20, Rule: tt.before})
			}

			m := upWith(t, phoneHistory(), realDevices(), append(rules, realRules()...))
			if got := len(m.Snapshot(t0).Prompts) == 1; got != tt.prompt {
				t.Errorf("startup prompt = %v, want %v (prompts %+v)", got, tt.prompt, m.Snapshot(t0).Prompts)
			}
		})
	}
}
