// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"usbsentinel/internal/classify"
	"usbsentinel/internal/rule"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata") //nolint:gochecknoglobals // test flag

// overview is the "nothing to decide" state of mockup d: the phone in
// tethering mode, the receiver, a remembered mouse and a blocked flash disk.
func overview(t *testing.T) *Machine {
	t.Helper()

	h := History{Devices: []HistDevice{
		{
			Key: keyPhone, Name: "Nimbus Phone", VendorID: "1a2b", Serial: "NP7EXAMPLE001", LastSeen: t0.Unix() - 3600,
			Modes: []HistMode{
				{
					Ref: "1a2b:0002:Ef56Gh78", ProductID: "0002", Hash: hashTether, Label: "USB tethering", DeviceRule: ruleTether,
					FirstSeen: t0.Unix() - 2*86400, LastSeen: t0.Unix() - 86400,
				},
				{
					Ref: "1a2b:0001:Ab12Cd34", ProductID: "0001", Hash: hashMTP, Label: "File transfer (MTP/PTP)",
					DeviceRule: strings.Replace(ruleMTP, "allow", "block", 1), FirstSeen: t0.Unix() - 86400, LastSeen: t0.Unix() - 3600,
				},
			},
		},
		{
			Key: keyDisk, Name: "USB Flash Disk", VendorID: "1234", Serial: "FD1EXAMPLE001", LastSeen: t0.Unix() - 7200,
			Modes: []HistMode{{
				Ref: "1234:5678:Uv12Wx34", ProductID: "5678", Hash: hashDisk, Label: "Storage and keyboard",
				DeviceRule: ruleDisk, FirstSeen: t0.Unix() - 7200, LastSeen: t0.Unix() - 7200,
			}},
		},
	}}

	devs := []RawDevice{
		{1, devUsb1},
		{2, devUsb2},
		{3, devUsb3},
		{4, devUsb4},
		{5, devCamera},
		{6, devBT},
		{12, devRecv},
		{28, devTether},
	}
	rules := []RawRule{
		{1, ruleUsb1},
		{2, ruleUsb2},
		{3, ruleUsb3},
		{4, ruleUsb4},
		{5, ruleCamera},
		{6, ruleBT},
		{9, ruleTether},
		{11, ruleRecv},
		{12, ruleMouse},
		{14, ruleDiskBlock},
	}

	m := upWith(t, h, devs, rules)
	m.Handle(DeviceInserted{ID: 30, Rule: devMouse}, at(30))
	m.Handle(PolicyApplied{ID: 30, Target: rule.TargetAllow, Rule: devMouse, RuleID: 12}, at(30))
	gone(m, 30, at(60))
	mustHold(t, m, at(60))

	return m
}

func TestSnapshotJSONSchema(t *testing.T) {
	t.Parallel()

	const path = "testdata/snapshot_basic.json"

	got, err := json.MarshalIndent(overview(t).Snapshot(at(60)), "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	got = append(got, '\n')

	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) {
		t.Errorf("snapshot differs from %s (run go test -run TestSnapshotJSONSchema -update):\n%s", path, got)
	}
}

// largeRules covers devices 0-9 by whole-device allow rules, 10-14 by
// whole-device block rules and 15-29 by mode rules; then come custom rules
// (one the parser cannot read) and rules for two devices that are not
// connected. It returns the rules and the rule of each covered device.
func largeRules(t *testing.T, s *soak) ([]RawRule, map[int]RuleID) {
	t.Helper()

	var rules []RawRule

	add := func(text string) RuleID {
		id := RuleID(u32(len(rules) + 1))
		rules = append(rules, RawRule{ID: id, Rule: text})

		return id
	}
	ruleOf := map[int]RuleID{}

	for i := range 15 {
		if i < 10 {
			ruleOf[i] = add(fmt.Sprintf(`allow id %04x:* serial "SN%03d" with-interface none-of { 03:*:* }`, 0x4000+i%7, i))
		} else {
			ruleOf[i] = add(fmt.Sprintf(`block id %04x:* serial "SN%03d"`, 0x4000+i%7, i))
		}
	}

	for i := 15; i < 30; i++ {
		dev, err := rule.Parse(s.deviceRule(i, i%len(soakModes), "allow"))
		if err != nil {
			t.Fatal(err)
		}

		ruleOf[i] = add(rule.ModeRule(dev, rule.TargetAllow).String())
	}

	add(`allow with-interface one-of { 03:*:* }`)
	add(`block via-port "1-5"`)
	add(`allow id 4003:0002 label "kept"`)
	add(`allow id 4001:* serial "SN200" with-interface none-of { 03:*:* }`)
	add(strings.Replace(s.deviceRule(201, 2, "allow"), ` via-port "1-22"`, "", 1))

	return rules, ruleOf
}

// largeMachine is a hundred devices in every state the snapshot shows: the
// rules of largeRules, announced devices governed by a rule or by none,
// devices in their grace period, mode switches with a previous mode,
// unplugged devices kept by their rules, and two answered prompts, one that
// worked and one that failed.
func largeMachine(t *testing.T) *Machine {
	t.Helper()

	s := &soak{rules: map[soakRuleKey]string{}}
	target := func(i int) rule.Target {
		if i%4 == 0 {
			return rule.TargetAllow
		}

		return rule.TargetBlock
	}
	devs := make([]RawDevice, 0, 100)

	for i := range 100 {
		devs = append(devs, RawDevice{ID: DeviceID(100 + i), Rule: s.deviceRule(i, i%len(soakModes), string(target(i)))})
	}

	rules, ruleOf := largeRules(t, s)
	m := upWith(t, History{}, devs, rules)

	for i := range 50 {
		id, ok := ruleOf[i]
		if !ok {
			id = ImplicitID
		}

		m.Handle(PolicyApplied{ID: DeviceID(100 + i), Target: target(i), Rule: devs[i].Rule, RuleID: id}, at(1))
	}

	for i := 60; i < 70; i++ {
		m.Handle(DeviceRemoved{ID: DeviceID(100 + i)}, at(2))
	}

	for i := 60; i < 65; i++ {
		m.Handle(DeviceInserted{ID: DeviceID(300 + i), Rule: s.deviceRule(i, (i+1)%len(soakModes), "block")}, at(3))
		m.Handle(PolicyApplied{ID: DeviceID(300 + i), Target: rule.TargetBlock, RuleID: ImplicitID}, at(3))
	}

	for i := 70; i < 75; i++ {
		gone(m, DeviceID(100+i), at(3))
	}

	prompts := m.Snapshot(at(4)).Prompts
	if len(prompts) < 2 {
		t.Fatalf("%d prompts, want two to answer", len(prompts))
	}

	allowOnce(t, m, prompts[0].DeviceID, nil, 4)
	allowOnce(t, m, prompts[1].DeviceID, errors.New("org.usbguard.Error: denied"), 6)
	mustHold(t, m, at(8))

	return m
}

// allowOnce answers dev's prompt with AllowOnce at second now; the step ends a
// second later with err, and without one the device is allowed.
func allowOnce(t *testing.T, m *Machine, dev DeviceID, err error, now int) {
	t.Helper()

	req, fx, serr := m.Submit(Command{Kind: CmdAllowOnce, Device: dev}, at(now))
	if serr != nil || len(fx) == 0 {
		t.Fatalf("AllowOnce(%d): %v, %v", dev, serr, fx)
	}

	m.Handle(StepFinished{Request: req, Err: err}, at(now+1))

	if err == nil {
		m.Handle(PolicyChanged{ID: dev, Old: rule.TargetBlock, New: rule.TargetAllow, RuleID: ImplicitID}, at(now+1))
	}
}

// The large golden pins the JSON of every field at scale; the small one above
// stays readable.
func TestSnapshotJSONLarge(t *testing.T) {
	t.Parallel()

	const path = "testdata/snapshot_large.json"

	snap := largeMachine(t).Snapshot(at(8))

	got, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	got = append(got, '\n')

	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) {
		t.Errorf("snapshot differs from %s (run go test -run TestSnapshotJSONLarge -update)", path)
	}
}

func TestSnapshotListsAreNeverNull(t *testing.T) {
	t.Parallel()

	b, err := json.Marshal(New(DefaultConfig(), History{}, t0).Snapshot(t0))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{`"prompts":[]`, `"devices":[]`, `"activity":[]`, `"results":[]`, `"busy":null`, `"outcomes":[]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s lacks %s", b, want)
		}
	}

	// a device without risk reasons: the phone in file transfer
	m := upWith(t, History{}, []RawDevice{{27, devMTP}}, nil)

	b, err = json.Marshal(m.Snapshot(t0))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{`"customRules":[]`, `"deviceRule":null`, `"reasons":[]`, `"previousMode":null`, `"busy":false`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s lacks %s", b, want)
		}
	}
}

func TestSnapshotDeviceNames(t *testing.T) {
	t.Parallel()

	nameless := strings.Replace(devMouse, `name "Gaming Mouse"`, `name ""`, 1)
	m := upWith(t, History{}, []RawDevice{{30, nameless}}, nil)
	m.Handle(PolicyApplied{ID: 30, Target: rule.TargetBlock, RuleID: ImplicitID}, at(1))

	s := m.Snapshot(at(1))
	if d := findDevice(t, s, keyMouse); d.Name != "3c4d:0102" {
		t.Errorf("name = %q, want the vendor:product fallback", d.Name)
	}

	if a := s.Activity[0]; a.Text != "3c4d:0102 blocked" {
		t.Errorf("activity = %q", a.Text)
	}
}

func TestSnapshotNotConnectedOrder(t *testing.T) {
	t.Parallel()

	h := History{Devices: []HistDevice{
		{Key: stickKey(1), Name: "Stick B", LastSeen: 10},
		{Key: stickKey(2), Name: "Stick C", LastSeen: 30},
		{Key: stickKey(3), Name: "stick a", LastSeen: 10},
	}}
	rules := []RawRule{
		{1, `block id 5e6f:* serial "SER-01"`},
		{2, `block id 5e6f:* serial "SER-02"`},
		{3, `block id 5e6f:* serial "SER-03"`},
		{4, `block id 5e6f:* serial "SER-04" name "Stick D"`},
	}

	var keys []Key
	for _, d := range upWith(t, h, nil, rules).Snapshot(t0).Devices {
		keys = append(keys, d.Key)
	}

	// most recently seen first, then by name; never seen last
	want := []Key{stickKey(2), stickKey(3), stickKey(1), stickKey(4)}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("order = %q, want %q", keys, want)
	}
}

func TestRiskReasons(t *testing.T) {
	t.Parallel()

	f := func(fs ...classify.Function) []classify.Function { return fs }

	tests := []struct {
		name  string
		level classify.RiskLevel
		funcs []classify.Function
		want  []string
	}{
		{"none", classify.RiskNone, f(classify.FuncMTP), []string{}},
		{"tethering", classify.RiskInfo, f(classify.FuncTethering), []string{"tethering"}},
		{"modem", classify.RiskInfo, f(classify.FuncSerial, classify.FuncTethering), []string{"serial", "tethering"}},
		{"keyboard", classify.RiskCaution, f(classify.FuncMouse, classify.FuncKeyboard, classify.FuncHID), []string{"keyboard"}},
		{"storage and keyboard", classify.RiskDanger, f(classify.FuncStorage, classify.FuncKeyboard), []string{"storage", "keyboard"}},
		{"keyboard first", classify.RiskDanger, f(classify.FuncKeyboard, classify.FuncMTP), []string{"mtp", "keyboard"}},
		{"debugging counts as vendor", classify.RiskDanger, f(classify.FuncADB, classify.FuncVendor, classify.FuncKeyboard), []string{"vendor", "keyboard"}},
		{
			"everything", classify.RiskDanger, f(classify.FuncStorage, classify.FuncMTP, classify.FuncTethering, classify.FuncSerial, classify.FuncVendor, classify.FuncMouse, classify.FuncKeyboard),
			[]string{"storage", "mtp", "tethering", "serial", "vendor", "keyboard"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := riskOf(classify.Mode{Functions: tt.funcs, Risk: classify.Risk{Level: tt.level}})
			if got.Level != tt.level || !reflect.DeepEqual(got.Reasons, tt.want) {
				t.Errorf("risk = %+v, want %s %q", got, tt.level, tt.want)
			}
		})
	}

	t.Run("from interfaces", func(t *testing.T) {
		t.Parallel()

		disk := `block id 1234:5678 serial "FD1EXAMPLE001" name "USB Flash Disk" hash "` + hashDisk + `" parent-hash "` + hashUsb1 +
			`" via-port "1-2" with-interface { 08:06:50 03:01:01 } with-connect-type "hotplug"`
		m := upWith(t, History{}, []RawDevice{{31, disk}}, nil)
		c := findDevice(t, m.Snapshot(t0), keyDisk).Connected

		if want := (Risk{Level: classify.RiskDanger, Reasons: []string{"storage", "keyboard"}}); !reflect.DeepEqual(c.Risk, want) {
			t.Errorf("risk = %+v, want %+v", c.Risk, want)
		}
	})
}
