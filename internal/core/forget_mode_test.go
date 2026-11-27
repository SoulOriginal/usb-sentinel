// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// modeRefs lists the refs of the remembered modes of key, in their order.
func modeRefs(m *Machine, key Key) []string {
	var out []string

	for _, d := range m.History().Devices {
		if d.Key == key {
			for _, md := range d.Modes {
				out = append(out, md.Ref)
			}
		}
	}

	return out
}

// cardModes lists the mode refs of key's card in the snapshot, nil when the
// device isn't listed.
func cardModes(m *Machine, key Key, now time.Time) []string {
	for _, d := range m.Snapshot(now).Devices {
		if d.Key == key {
			out := []string{}
			for _, r := range d.Modes {
				out = append(out, r.Ref)
			}

			return out
		}
	}

	return nil
}

// mtpRemembered is bare plus the phone plugged in once in file transfer and
// unplugged again: its history has tethering (rule 9) and file transfer (no rule).
func mtpRemembered(t *testing.T) *Machine {
	t.Helper()

	m := bare(t, nil)
	plug(t, m, 27, devMTP, at(1))
	gone(m, 27, at(2))
	mustHold(t, m, at(2))

	if got := modeRefs(m, keyPhone); !reflect.DeepEqual(got, []string{refTether, refMTP}) {
		t.Fatalf("history %v, want tethering and file transfer", got)
	}

	return m
}

// Forget this mode with its own rule: the rule goes (a password), then the
// mode leaves the history, so it is gone from the list; Undo puts both back.
func TestForgetModeWithItsRule(t *testing.T) {
	t.Parallel()

	m := mtpRemembered(t)

	req, fx := submitOK(t, m, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refTether}, at(3))
	if c := calls(fx); !reflect.DeepEqual(c, []Call{removeCall(9)}) || one[RunStep](t, fx).Of != 1 {
		t.Fatalf("steps = %+v, want removeRule(9) of 1", only[RunStep](fx))
	}

	if got := modeRefs(m, keyPhone); len(got) != 2 {
		t.Errorf("history %v before the password, want it unchanged", got)
	}

	fx = done(t, m, req, 0, nil, at(4))
	if len(only[SaveHistory](fx)) != 1 {
		t.Errorf("effects %v, want the history saved", fx)
	}

	if r := resultOf(t, m, req, at(4)); !r.OK || !r.Undoable || r.Steps != 1 {
		t.Errorf("result = %+v, want ok and undoable", r)
	}

	if got := modeRefs(m, keyPhone); !reflect.DeepEqual(got, []string{refMTP}) {
		t.Errorf("history %v, want only file transfer", got)
	}

	m.Handle(RulesListed{Rules: realRules()[:8]}, at(4)) // USBGuard lists it without rule 9

	if got := cardModes(m, keyPhone, at(4)); got != nil {
		t.Errorf("phone card modes %v, want the card gone (no rule, not connected)", got)
	}

	undo, fx := submitOK(t, m, Command{Kind: CmdUndo, Request: req}, at(5))
	if c := calls(fx); !reflect.DeepEqual(c, []Call{appendCall(ruleTether, 8)}) {
		t.Fatalf("undo steps = %+v, want the rule appended after rule 8", c)
	}

	done(t, m, undo, 9, nil, at(6))

	if got := modeRefs(m, keyPhone); !reflect.DeepEqual(got, []string{refTether, refMTP}) {
		t.Errorf("history after undo %v, want tethering back in its place", got)
	}
}

// Without a rule there is nothing to ask a password for: the mode leaves the
// history at once, and Undo brings it back at once.
func TestForgetModeWithoutARule(t *testing.T) {
	t.Parallel()

	m := mtpRemembered(t)

	req, fx := submitOK(t, m, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refMTP}, at(3))
	if len(only[RunStep](fx)) != 0 || len(only[SaveHistory](fx)) != 1 {
		t.Errorf("effects %v, want no step and the history saved", fx)
	}

	if f := one[EmitCommandFinished](t, fx); !f.OK || f.Request != req {
		t.Errorf("CommandFinished = %+v, want ok for %d", f, req)
	}

	if r := resultOf(t, m, req, at(3)); !r.OK || !r.Undoable || r.Steps != 0 {
		t.Errorf("result = %+v, want ok, undoable, no steps", r)
	}

	if got := cardModes(m, keyPhone, at(3)); !reflect.DeepEqual(got, []string{refTether}) {
		t.Errorf("phone card modes %v, want tethering only", got)
	}

	undo, fx := submitOK(t, m, Command{Kind: CmdUndo, Request: req}, at(4))
	if len(only[RunStep](fx)) != 0 {
		t.Errorf("undo effects %v, want no step", fx)
	}

	if r := resultOf(t, m, undo, at(4)); !r.OK || r.Undoable {
		t.Errorf("undo result = %+v, want ok, not undoable", r)
	}

	if got := cardModes(m, keyPhone, at(4)); !reflect.DeepEqual(got, []string{refTether, refMTP}) {
		t.Errorf("phone card modes %v after undo, want both", got)
	}

	if _, _, err := m.Submit(Command{Kind: CmdUndo, Request: req}, at(5)); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("second undo: %v, want ErrNothingToUndo", err)
	}
}

func TestForgetModeRefused(t *testing.T) {
	t.Parallel()

	plugged := []Event{DeviceInserted{ID: 29, Rule: devMTP}, implicitBlock(29, devMTP)}

	for _, tt := range []struct {
		name string
		prep []Event
		c    Command
		want error
	}{
		{"the mode in use", plugged, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refMTP}, ErrModeInUse},
		{"an unknown mode", nil, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: "1a2b:0009:Zz99Zz99"}, ErrUnknownMode},
		{"another device's mode", nil, Command{Kind: CmdForgetMode, Key: keyMouse, ModeRef: refMTP}, ErrUnknownMode},
		{"USBGuard down", []Event{UsbGuardDown{}}, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refMTP}, ErrUsbGuardDown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := mtpRemembered(t)
			for _, ev := range tt.prep {
				m.Handle(ev, at(3))
			}

			if _, _, err := m.Submit(tt.c, at(4)); !errors.Is(err, tt.want) {
				t.Errorf("Submit = %v, want %v", err, tt.want)
			}

			if got := modeRefs(m, keyPhone); len(got) != 2 {
				t.Errorf("history %v, want it unchanged", got)
			}
		})
	}
}

// The phone is plugged in with the mode while the password dialog is open:
// the rule goes, but the mode is what the device is now, so it stays in the
// history, and the result says so, as a ForgetMode refused for that reason
// would, instead of a silent OK.
func TestForgetModePluggedInMeanwhile(t *testing.T) {
	t.Parallel()

	m := mtpRemembered(t)

	req, _ := submitOK(t, m, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refTether}, at(3))
	insertAllowed(t, m, 28, devTether, 9, at(4))

	fx := done(t, m, req, 0, nil, at(5))
	want := "Removed 1 of 1 rules. " + Message(ErrModeInUse) + "."

	if f := one[EmitCommandFinished](t, fx); f.OK || f.Message != want {
		t.Errorf("CommandFinished = %+v, want not ok with %q", f, want)
	}

	if r := resultOf(t, m, req, at(5)); r.OK || r.Cancelled || r.Undoable || r.Message != want || r.Done != 1 || r.Steps != 1 {
		t.Errorf("result = %+v, want a failure saying the mode is in use, its one step done", r)
	}

	if got := modeRefs(m, keyPhone); !reflect.DeepEqual(got, []string{refTether, refMTP}) {
		t.Errorf("history %v, want tethering still remembered", got)
	}

	if len(only[SaveHistory](fx)) != 0 {
		t.Errorf("effects %v, want the history not saved", fx)
	}
}

// A cancelled password changes nothing: the mode stays remembered.
func TestForgetModeCancelled(t *testing.T) {
	t.Parallel()

	m := mtpRemembered(t)

	req, _ := submitOK(t, m, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refTether}, at(3))
	done(t, m, req, 0, ErrCancelled, at(4))

	if r := resultOf(t, m, req, at(4)); r.OK || !r.Cancelled || r.Undoable {
		t.Errorf("result = %+v, want cancelled", r)
	}

	if got := modeRefs(m, keyPhone); len(got) != 2 {
		t.Errorf("history %v, want it unchanged", got)
	}
}

// A mode known only from its mode rule (never plugged in here) is forgotten
// by removing the rule; all of a mode's own rules go, and a failure halfway
// says how far it got.
func TestForgetModeKnownFromRules(t *testing.T) {
	t.Parallel()

	refADB := modeRef("1a2b", "0003", hashADB)
	dup := RawRule{ID: 12, Rule: ruleADBBlock}

	m := bare(t, nil)
	withRules(m, at(1), RawRule{ID: 11, Rule: ruleADBBlock}, dup)

	if got := cardModes(m, keyPhone, at(1)); !reflect.DeepEqual(got, []string{refTether, refADB}) {
		t.Fatalf("phone card modes %v, want tethering and the ADB mode", got)
	}

	req, fx := submitOK(t, m, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refADB}, at(2))
	if c := calls(fx); !reflect.DeepEqual(c, []Call{removeCall(11)}) || one[RunStep](t, fx).Of != 2 {
		t.Fatalf("step 1 = %+v, want removeRule(11) of 2", only[RunStep](fx))
	}

	done(t, m, req, 0, errAdapter, at(3))

	if r := resultOf(t, m, req, at(3)); r.OK || r.Undoable || r.Message != errAdapter.Error() {
		t.Errorf("result = %+v", r)
	}

	req, _ = submitOK(t, m, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refADB}, at(4))
	done(t, m, req, 0, nil, at(5))
	done(t, m, req, 0, errAdapter, at(6))

	if r := resultOf(t, m, req, at(6)); r.OK || r.Message != "Removed 1 of 2 rules. "+errAdapter.Error()+"." || r.Done != 1 || r.Steps != 2 {
		t.Errorf("result = %+v, want the partial failure reported, 1 of 2 steps done", r)
	}

	// both rules go: nothing was remembered of it, so the history stays as it was
	withRules(m, at(7), dup)

	req, _ = submitOK(t, m, Command{Kind: CmdForgetMode, Key: keyPhone, ModeRef: refADB}, at(8))
	fx = done(t, m, req, 0, nil, at(9))

	if r := resultOf(t, m, req, at(9)); !r.OK || !r.Undoable || len(only[SaveHistory](fx)) != 0 {
		t.Errorf("result = %+v, effects %v; want ok, undoable, the history untouched", r, fx)
	}
}
