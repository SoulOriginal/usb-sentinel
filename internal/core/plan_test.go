// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"usbsentinel/internal/rule"
)

// Review fix 6: every refusal of the rule builder keeps its own meaning.
func TestWholeDeviceErr(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		from, to error
	}{
		{"no serial", rule.ErrNoSerial, ErrNoSerial},
		{"hid", fmt.Errorf("build: %w", rule.ErrHasHID), ErrHasHID},
		{"unknown interfaces", rule.ErrUnknownInterfaces, ErrUnknownInterfaces},
		{"controller", rule.ErrController, ErrControllerDevice},
		{"other", rule.ErrSyntax, rule.ErrSyntax},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := wholeDeviceErr(tt.from); !errors.Is(got, tt.to) {
				t.Errorf("wholeDeviceErr(%v) = %v, want %v", tt.from, got, tt.to)
			}
		})
	}
}

// A block mode rule that an earlier build wrote names the parent hub it was
// set on (parent-hash). It is still the mode's own rule, and the core says
// what USBGuard does with it: it holds on that hub only. Setting the mode
// again from another hub rewrites it in place, in USBGuard's port-agnostic
// shape; Undo puts the old text back (TestUndoEveryCommand).
func TestBlockModeRuleFromAnEarlierBuild(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		check func(t *testing.T)
	}{
		{"still a mode rule", checkOldBlockIsModeRule},
		{"holds on its hub", checkOldBlockHoldsOnItsHub},
		{"not on another hub, until set again", checkOldBlockUpgraded},
		{"under a broader allow", checkOldBlockUnderBroaderAllow},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t)
		})
	}
}

// oldBlockMTP is the phone's file-transfer block rule as an earlier build
// wrote it on hub usb3: with parent-hash; devHub3 is the phone on usb3.
func oldBlockMTP() (text, devHub3 string) {
	return "block" + strings.TrimPrefix(strings.Replace(ruleMTP, hashUsb1, hashUsb3, 1), "allow"),
		strings.Replace(strings.Replace(devMTP, hashUsb1, hashUsb3, 1), `"1-3"`, `"3-1"`, 1)
}

func mtpRow(t *testing.T, m *Machine, now time.Time) ModeRow {
	t.Helper()

	return findMode(t, findDevice(t, m.Snapshot(now), keyPhone), refMTP)
}

func checkOldBlockIsModeRule(t *testing.T) {
	t.Helper()

	old, _ := oldBlockMTP()
	if r, err := rule.Parse(old); err != nil || r.Kind() != rule.KindMode {
		t.Fatalf("Parse(%q) = %v, kind %q; want a mode rule", old, err, r.Kind())
	}
}

func checkOldBlockHoldsOnItsHub(t *testing.T) {
	t.Helper()

	old, dev := oldBlockMTP()
	m := bare(t, nil)
	withRules(m, at(1), RawRule{ID: 10, Rule: old})
	m.Handle(DeviceInserted{ID: 27, Rule: dev}, at(2))
	m.Handle(PolicyApplied{ID: 27, Target: rule.TargetBlock, Rule: dev, RuleID: 10}, at(2))
	mustHold(t, m, at(2))

	if row := mtpRow(t, m, at(2)); row.Decision != DecisionAlwaysBlocked || row.RuleID != 10 {
		t.Errorf("mode row = %+v, want always-blocked by rule 10", row)
	}

	if p := m.Snapshot(at(2)).Prompts; len(p) != 0 {
		t.Errorf("prompts = %+v, want none", p)
	}
}

func checkOldBlockUpgraded(t *testing.T) {
	t.Helper()

	old, devHub3 := oldBlockMTP()
	m := bare(t, nil)
	withRules(m, at(1), RawRule{ID: 10, Rule: old})
	plug(t, m, 27, devMTP, at(2))

	if row := mtpRow(t, m, at(2)); row.Decision != DecisionAsks || len(m.Snapshot(at(2)).Prompts) != 1 {
		t.Fatalf("mode row = %+v, prompts %+v; want asks, one prompt", row, m.Snapshot(at(2)).Prompts)
	}

	req, fx := submitOK(t, m, Command{Kind: CmdBlockMode, Device: 27}, at(3))
	if c := calls(fx); !reflect.DeepEqual(c, []Call{apply(27, rule.TargetBlock, true)}) {
		t.Fatalf("calls = %+v, want the upsert that rewrites rule 10", c)
	}

	done(t, m, req, 10, nil, at(4))
	withRules(m, at(4), RawRule{ID: 10, Rule: modeRuleOf(t, devMTP, rule.TargetBlock)})
	unplug(t, m, 27, at(4))
	m.Handle(DeviceInserted{ID: 29, Rule: devHub3}, at(9))

	if row := mtpRow(t, m, at(9)); row.Decision != DecisionAlwaysBlocked || row.RuleID != 10 {
		t.Errorf("after the upgrade, on the old hub: mode row = %+v, want always-blocked by rule 10", row)
	}
}

func checkOldBlockUnderBroaderAllow(t *testing.T) {
	t.Helper()

	old, _ := oldBlockMTP()
	m := bare(t, nil)
	withRules(m, at(1), RawRule{ID: 10, Rule: old}, RawRule{ID: 11, Rule: rulePhoneAllow})
	m.Handle(DeviceInserted{ID: 27, Rule: devMTP}, at(2))
	m.Handle(PolicyApplied{ID: 27, Target: rule.TargetAllow, Rule: devMTP, RuleID: 11}, at(2))

	if row := mtpRow(t, m, at(2)); row.Decision != DecisionAlwaysAllowed || row.RuleID != 11 {
		t.Fatalf("mode row = %+v, want always-allowed by the device rule here", row)
	}

	req, fx := submitOK(t, m, Command{Kind: CmdBlockMode, Device: 27}, at(3))
	want := []Call{appendCall(modeRuleOf(t, devMTP, rule.TargetBlock), RootID), apply(27, rule.TargetBlock, false)}

	if got := stepCalls(t, m, req, fx, 12, at(3), len(want)); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}

	done(t, m, req, 0, nil, at(3))

	// Both block rules are the mode's own: Forget this mode removes both.
	withRules(m, at(4), RawRule{ID: 12, Rule: modeRuleOf(t, devMTP, rule.TargetBlock)},
		RawRule{ID: 10, Rule: old}, RawRule{ID: 11, Rule: rulePhoneAllow})
	unplug(t, m, 27, at(4))

	_, fx = submitOK(t, m, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refMTP}, at(9))
	if s := one[RunStep](t, fx); s.Of != 2 || !reflect.DeepEqual(s.Call, removeCall(12)) {
		t.Errorf("forget mode step = %+v, want removeRule(12) of 2", s)
	}
}
