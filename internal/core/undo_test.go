// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"usbsentinel/internal/rule"
)

// changed reports a policy change of id by a rule (or ImplicitID).
func changed(id DeviceID, from, to rule.Target, ruleID RuleID) PolicyChanged {
	return PolicyChanged{ID: id, Old: from, New: to, RuleID: ruleID}
}

// S32: one subtest per row of the Undo table, plus the refusals.
func TestUndoEveryCommand(t *testing.T) {
	t.Parallel()

	blockMTP := "block" + strings.TrimPrefix(ruleMTP, "allow")
	// The mode's own rules from another hub (usb3's): an allow in USBGuard's
	// shape, and a block in the shape earlier builds wrote, with parent-hash.
	allowMTPHub3 := strings.Replace(ruleMTP, hashUsb1, hashUsb3, 1)
	blockMTPHub3 := "block" + strings.TrimPrefix(allowMTPHub3, "allow")
	allow, block := rule.TargetAllow, rule.TargetBlock

	for _, tt := range []struct {
		name      string
		tethering bool
		extra     []RawRule
		c         Command
		ids       []RuleID // rule id each step returns
		after     []Event  // what USBGuard reports after the command
		want      []Call
	}{
		{
			"allow once", false, nil,
			Command{Kind: CmdAllowOnce, Device: 27},
			[]RuleID{0},
			[]Event{changed(27, block, allow, 0)},
			[]Call{apply(27, block, false)},
		},
		{
			"allow mode", false, nil,
			Command{Kind: CmdAllowMode, Device: 27},
			[]RuleID{10},
			[]Event{changed(27, block, allow, 10)},
			[]Call{removeCall(10), apply(27, block, false)},
		},
		{
			"allow mode over its own rule", false,
			[]RawRule{{ID: 10, Rule: blockMTP}},
			Command{Kind: CmdAllowMode, Device: 27},
			[]RuleID{10},
			[]Event{changed(27, block, allow, 10)},
			[]Call{appendCall(blockMTP, 9), removeCall(10), apply(27, block, false)},
		},
		{
			// USBGuard's upsert ignores parent-hash and via-port: it rewrites
			// the rule from the other hub, which Undo puts back.
			"allow mode over its own rule from another hub", false,
			[]RawRule{{ID: 10, Rule: allowMTPHub3}},
			Command{Kind: CmdAllowMode, Device: 27},
			[]RuleID{10},
			[]Event{changed(27, block, allow, 10)},
			[]Call{appendCall(allowMTPHub3, 9), removeCall(10), apply(27, block, false)},
		},
		{
			"block mode over its own old-shape rule from another hub", false,
			[]RawRule{{ID: 10, Rule: blockMTPHub3}},
			Command{Kind: CmdBlockMode, Device: 27},
			[]RuleID{10},
			nil,
			[]Call{appendCall(blockMTPHub3, 9), removeCall(10)},
		},
		{
			"allow device", false, nil,
			Command{Kind: CmdAllowDevice, Device: 27},
			[]RuleID{10, 0},
			[]Event{changed(27, block, allow, 10)},
			[]Call{removeCall(10), apply(27, block, false)},
		},
		{
			"block mode", true, nil,
			Command{Kind: CmdBlockMode, Device: 28},
			[]RuleID{9},
			[]Event{changed(28, allow, block, 9)},
			[]Call{appendCall(ruleTether, 8), removeCall(9)},
		},
		{
			"block now", true, nil,
			Command{Kind: CmdBlockNow, Device: 28},
			[]RuleID{0},
			[]Event{changed(28, allow, block, 0)},
			[]Call{apply(28, allow, false)},
		},
		{
			"block device", true, nil,
			Command{Kind: CmdBlockDevice, Device: 28},
			[]RuleID{10, 0},
			[]Event{changed(28, allow, block, 10)},
			[]Call{removeCall(10), apply(28, allow, false)},
		},
		{
			"remove rule", true, nil,
			Command{Kind: CmdRemoveRule, Rule: 9},
			[]RuleID{0},
			nil,
			[]Call{appendCall(ruleTether, 8)},
		},
		{
			"forget device", false,
			[]RawRule{{ID: 10, Rule: rulePhoneAllow}},
			Command{Kind: CmdForgetDevice, Key: keyPhone},
			[]RuleID{0, 0},
			nil,
			[]Call{appendCall(rulePhoneAllow, 8), appendCall(ruleTether, 8)},
		},
		{
			"set mode rule", false, nil,
			Command{Kind: CmdSetModeRule, ModeRef: refMTP, Target: block},
			[]RuleID{10},
			nil,
			[]Call{removeCall(10)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := phoneUp(t, tt.tethering)
			if tt.c.Kind == CmdSetModeRule {
				unplug(t, m, 27, at(1))
			}

			withRules(m, at(1), tt.extra...)

			req, _ := submitOK(t, m, tt.c, at(2))
			for _, id := range tt.ids {
				done(t, m, req, id, nil, at(3))
			}

			for _, ev := range tt.after {
				m.Handle(ev, at(3))
			}

			undo, fx := submitOK(t, m, Command{Kind: CmdUndo, Request: req}, at(10))

			got := stepCalls(t, m, undo, fx, 30, at(11), len(tt.want))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("undo calls\n%+v\nwant\n%+v", got, tt.want)
			}

			if _, _, err := m.Submit(Command{Kind: CmdUndo, Request: req}, at(12)); !errors.Is(err, ErrNothingToUndo) {
				t.Errorf("second undo: %v, want ErrNothingToUndo", err)
			}
		})
	}

	t.Run("refused", func(t *testing.T) {
		t.Parallel()

		for _, tt := range []struct {
			name   string
			change func(m *Machine, timer uint64)
			want   error
		}{
			{"after the undo window", func(m *Machine, timer uint64) { m.Handle(TimerFired{Token: timer}, at(63)) }, ErrUndoExpired},
			{"after the device was unplugged", func(m *Machine, _ uint64) { m.Handle(DeviceRemoved{ID: 27}, at(4)) }, ErrUndoExpired},
			{"after the device was blocked again", func(m *Machine, _ uint64) { m.Handle(changed(27, allow, block, 0), at(4)) }, ErrUndoExpired},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				m := phoneUp(t, false)
				req, _ := submitOK(t, m, Command{Kind: CmdAllowOnce, Device: 27}, at(2))
				fx := done(t, m, req, 0, nil, at(3))
				m.Handle(changed(27, block, allow, 0), at(3))

				tt.change(m, one[ScheduleTimer](t, fx).Token)

				if _, _, err := m.Submit(Command{Kind: CmdUndo, Request: req}, at(5)); !errors.Is(err, tt.want) {
					t.Errorf("undo: %v, want %v", err, tt.want)
				}

				if tt.name == "after the undo window" && resultOf(t, m, req, at(5)).Undoable {
					t.Error("result still undoable")
				}
			})
		}
	})

	t.Run("nothing to undo", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		dismissed, _ := submitOK(t, m, Command{Kind: CmdDismiss, Device: 27}, at(2))
		failed, _ := submitOK(t, m, Command{Kind: CmdBlockMode, Device: 27}, at(2))
		done(t, m, failed, 0, errAdapter, at(3))

		for _, req := range []RequestID{dismissed, failed, 0} {
			if _, _, err := m.Submit(Command{Kind: CmdUndo, Request: req}, at(4)); !errors.Is(err, ErrNothingToUndo) {
				t.Errorf("undo %d: %v, want ErrNothingToUndo", req, err)
			}
		}
	})
}
