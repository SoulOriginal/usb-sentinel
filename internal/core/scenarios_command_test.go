// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
	"usbsentinel/internal/rule"
)

// Scenarios of design section 12 for commands: S16–S21, S31–S33, S36, S37,
// S40. The fictional machine is bare's; the phone (27, file transfer) is
// plugged in blocked unless a test says otherwise.

const (
	refMTP       = "1a2b:0001:Ab12Cd34"
	refTether    = "1a2b:0002:Ef56Gh78"
	phoneBlock   = `block id 1a2b:* serial "NP7EXAMPLE001" name "Nimbus Phone"`
	msgPartial   = "Rule saved; the device stays blocked until you replug it."
	msgCancelled = "Password dialog closed. Nothing was changed."
)

var errAdapter = errors.New("org.usbguard1: operation failed") //nolint:gochecknoglobals // test sentinel

// modeRuleOf is the mode rule USBGuard writes for the device rule text dev.
func modeRuleOf(t *testing.T, dev string, target rule.Target) string {
	t.Helper()

	r, err := rule.Parse(dev)
	if err != nil {
		t.Fatalf("parse %q: %v", dev, err)
	}

	return rule.ModeRule(r, target).String()
}

// submitOK submits c and fails the test on a validation error.
func submitOK(t *testing.T, m *Machine, c Command, now time.Time) (RequestID, []Effect) {
	t.Helper()

	req, fx, err := m.Submit(c, now)
	if err != nil {
		t.Fatalf("Submit(%+v): %v", c, err)
	}

	mustHold(t, m, now)

	return req, fx
}

// done reports the end of the outstanding step of req.
func done(t *testing.T, m *Machine, req RequestID, id RuleID, err error, now time.Time) []Effect {
	t.Helper()

	fx := m.Handle(StepFinished{Request: req, Result: StepResult{RuleID: id}, Err: err}, now)
	mustHold(t, m, now)

	return fx
}

// calls lists the calls of the RunSteps in fx.
func calls(fx []Effect) []Call {
	var out []Call
	for _, s := range only[RunStep](fx) {
		out = append(out, s.Call)
	}

	return out
}

// stepCalls collects the calls of request req: those in fx, then those that
// follow as each step finishes (returning rule id id), until there are want
// of them or the request has no further step.
func stepCalls(t *testing.T, m *Machine, req RequestID, fx []Effect, id RuleID, now time.Time, want int) []Call {
	t.Helper()

	got := calls(fx)
	for len(got) < want {
		next := calls(done(t, m, req, id, nil, now))
		if len(next) == 0 {
			break
		}

		got = append(got, next...)
	}

	return got
}

func resultOf(t *testing.T, m *Machine, req RequestID, now time.Time) Result {
	t.Helper()

	for _, r := range m.Snapshot(now).Results {
		if r.Request == req {
			return r
		}
	}

	t.Fatalf("no result for request %d", req)

	return Result{}
}

func apply(id DeviceID, target rule.Target, permanent bool) Call {
	return Call{Kind: CallApply, Device: id, Target: target, Permanent: permanent}
}

func appendCall(text string, parent uint32) Call {
	return Call{Kind: CallAppend, RuleText: text, Parent: parent}
}

func removeCall(id RuleID) Call { return Call{Kind: CallRemove, Rule: id} }

// phoneUp is bare plus the phone: blocked in file transfer (27), or allowed
// by rule 9 in tethering (28).
func phoneUp(t *testing.T, tethering bool) *Machine {
	t.Helper()

	m := bare(t, nil)
	if tethering {
		m.Handle(DeviceInserted{ID: 28, Rule: devTether}, at(1))
		m.Handle(PolicyApplied{ID: 28, Target: rule.TargetAllow, Rule: devTether, RuleID: 9}, at(1))
	} else {
		plug(t, m, 27, devMTP, at(1))
	}

	mustHold(t, m, at(1))

	return m
}

// withRules lists extra rules after realRules.
func withRules(m *Machine, now time.Time, extra ...RawRule) {
	m.Handle(RulesListed{Rules: append(realRules(), extra...)}, now)
}

// S16.
func TestCommandOnStaleIDFails(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		c    Command
		want error
	}{
		{"allow mode", Command{Kind: CmdAllowMode, Device: 99}, ErrDeviceGone},
		{"allow once", Command{Kind: CmdAllowOnce, Device: 99}, ErrDeviceGone},
		{"allow device", Command{Kind: CmdAllowDevice, Device: 99}, ErrDeviceGone},
		{"block now", Command{Kind: CmdBlockNow, Device: 99}, ErrDeviceGone},
		{"block mode", Command{Kind: CmdBlockMode, Device: 99}, ErrDeviceGone},
		{"block device", Command{Kind: CmdBlockDevice, Device: 99}, ErrDeviceGone},
		{"dismiss", Command{Kind: CmdDismiss, Device: 99}, ErrNoPrompt},
		{"remove rule", Command{Kind: CmdRemoveRule, Rule: 99}, ErrUnknownRule},
		{"forget device", Command{Kind: CmdForgetDevice, Key: keyDisk}, ErrUnknownRule},
		{"undo", Command{Kind: CmdUndo, Request: 99}, ErrNothingToUndo},
		{"allow once on an allowed device", Command{Kind: CmdAllowOnce, Device: 5}, ErrNotBlocked},
		{"block now on a blocked device", Command{Kind: CmdBlockNow, Device: 27}, ErrNotAllowed},
		{"unknown kind", Command{Kind: "reboot"}, ErrUnknownCommand},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := phoneUp(t, false)
			before := m.Seq()

			req, fx, err := m.Submit(tt.c, at(2))
			if !errors.Is(err, tt.want) || req != 0 || fx != nil || m.Seq() != before {
				t.Errorf("Submit = %d, %v, %v; want 0, no effects, %v", req, fx, err, tt.want)
			}
		})
	}

	t.Run("usbguard down", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		m.Handle(UsbGuardDown{}, at(2))

		if _, _, err := m.Submit(Command{Kind: CmdAllowOnce, Device: 27}, at(3)); !errors.Is(err, ErrUsbGuardDown) {
			t.Errorf("Submit while down: %v, want ErrUsbGuardDown", err)
		}
	})

	t.Run("device unplugged while queued", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		first, _ := submitOK(t, m, Command{Kind: CmdBlockNow, Device: 5}, at(2))
		second, _ := submitOK(t, m, Command{Kind: CmdAllowOnce, Device: 27}, at(2))
		m.Handle(DeviceRemoved{ID: 27}, at(3))

		fx := done(t, m, first, 0, nil, at(4))
		if c := calls(fx); len(c) != 0 {
			t.Errorf("calls %v, want none for the unplugged device", c)
		}

		r := resultOf(t, m, second, at(4))
		if r.OK || r.Message != Message(ErrDeviceGone) || m.Snapshot(at(4)).Busy != nil {
			t.Errorf("result %+v, busy %v; want DeviceGone and idle", r, m.Snapshot(at(4)).Busy)
		}
	})
}

// S17.
func TestQueueLimit(t *testing.T) {
	t.Parallel()

	m := phoneUp(t, false)

	var reqs []RequestID

	for i := range 5 {
		req, fx := submitOK(t, m, Command{Kind: CmdBlockMode, Device: 27}, at(2))
		if n := len(only[RunStep](fx)); (i == 0) != (n == 1) {
			t.Fatalf("submit %d: %d RunSteps, want one only for the first", i, n)
		}

		reqs = append(reqs, req)
	}

	if _, _, err := m.Submit(Command{Kind: CmdBlockMode, Device: 27}, at(2)); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("sixth submit: %v, want ErrQueueFull", err)
	}

	if b := m.Snapshot(at(2)).Busy; b == nil || *b != (Busy{Request: reqs[0], Step: 1, Steps: 1}) {
		t.Errorf("busy = %+v, want the first request", b)
	}

	if !findDevice(t, m.Snapshot(at(2)), keyPhone).Connected.Busy {
		t.Error("the phone is not busy")
	}

	if fx := m.Handle(StepFinished{Request: reqs[1]}, at(3)); len(fx) != 0 {
		t.Errorf("a StepFinished for a waiting request: effects %v, want none", fx)
	}

	fx := done(t, m, reqs[0], 30, nil, at(3))
	if s := only[RunStep](fx); len(s) != 1 || s[0].Request != reqs[1] {
		t.Errorf("after the first: steps %+v, want one for request %d", s, reqs[1])
	}

	if _, _, err := m.Submit(Command{Kind: CmdBlockMode, Device: 27}, at(3)); err != nil {
		t.Errorf("a place is free again: %v", err)
	}
}

// S18.
func TestCommandResultsSuccessFailureCancel(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		err  error
		want Result
	}{
		{"success", nil, Result{OK: true, Undoable: true, Steps: 1, Done: 1}},
		{"failure", errAdapter, Result{Message: errAdapter.Error(), Steps: 1}},
		{"cancel", errors.Join(errAdapter, ErrCancelled), Result{Cancelled: true, Message: msgCancelled, Steps: 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := phoneUp(t, false)
			req, fx := submitOK(t, m, Command{Kind: CmdAllowOnce, Device: 27}, at(2))
			sameEffects(t, "submit", fx, []Effect{RunStep{Request: req, Step: 1, Of: 1, Call: apply(27, rule.TargetAllow, false)}})

			fx = done(t, m, req, 0, tt.err, at(3))
			if !hasEffect[RelistRules](fx) {
				t.Error("rules are not relisted")
			}

			if f := one[EmitCommandFinished](t, fx); f != (EmitCommandFinished{Request: req, OK: tt.want.OK, Message: tt.want.Message}) {
				t.Errorf("CommandFinished = %+v", f)
			}

			tt.want.Request, tt.want.At = req, at(3).Unix()
			if got := resultOf(t, m, req, at(3)); got != tt.want {
				t.Errorf("result = %+v, want %+v", got, tt.want)
			}
		})
	}

	t.Run("last five kept", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, true)
		for i := range 7 {
			req, _ := submitOK(t, m, Command{Kind: CmdBlockMode, Device: 28}, at(2+i))
			done(t, m, req, 0, errAdapter, at(2+i))
		}

		if rs := m.Snapshot(at(9)).Results; len(rs) != 5 || rs[0].Request != 3 || rs[4].Request != 7 {
			t.Errorf("results = %+v, want requests 3..7", rs)
		}
	})
}

// S19.
func TestAllowDevicePartialSuccess(t *testing.T) {
	t.Parallel()

	m := phoneUp(t, false)
	req, fx := submitOK(t, m, Command{Kind: CmdAllowDevice, Device: 27}, at(2))

	if c := calls(fx); !reflect.DeepEqual(c, []Call{appendCall(rulePhoneAllow, LastID)}) {
		t.Fatalf("step 1 = %+v", c)
	}

	fx = done(t, m, req, 10, nil, at(3))
	if s := one[RunStep](t, fx); s.Step != 2 || s.Of != 2 || !reflect.DeepEqual(s.Call, apply(27, rule.TargetAllow, false)) {
		t.Fatalf("step 2 = %+v", s)
	}

	if b := m.Snapshot(at(3)).Busy; b == nil || b.Step != 2 || b.Steps != 2 {
		t.Errorf("busy = %+v, want 2 of 2", b)
	}

	done(t, m, req, 0, ErrCancelled, at(4))

	if r := resultOf(t, m, req, at(4)); !r.OK || r.Cancelled || r.Message != msgPartial || !r.Undoable || r.Steps != 2 || r.Done != 1 {
		t.Errorf("result = %+v, want a partial success", r)
	}

	if s := m.Snapshot(at(4)); len(s.Prompts) != 1 {
		t.Errorf("prompts = %+v, want the phone still waiting", s.Prompts)
	}
}

// S19: devices that get no whole-device allow rule.
func TestAllowDeviceRefused(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		dev  string
		want error
	}{
		{"keyboard", devKbADB, ErrHasHID},
		{"no serial", devAudio("1-7"), ErrNoSerial},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			plug(t, m, 40, tt.dev, at(1))

			if _, _, err := m.Submit(Command{Kind: CmdAllowDevice, Device: 40}, at(2)); !errors.Is(err, tt.want) {
				t.Errorf("Submit: %v, want %v", err, tt.want)
			}
		})
	}
}

// S20.
func TestControllerRuleRemovalRefused(t *testing.T) {
	t.Parallel()

	m := phoneUp(t, false)

	if _, _, err := m.Submit(Command{Kind: CmdRemoveRule, Rule: 1}, at(2)); !errors.Is(err, ErrControllerRule) {
		t.Errorf("remove controller rule: %v, want ErrControllerRule", err)
	}

	_, fx := submitOK(t, m, Command{Kind: CmdRemoveRule, Rule: 9}, at(2))
	if c := calls(fx); !reflect.DeepEqual(c, []Call{removeCall(9)}) {
		t.Errorf("calls = %+v, want removeRule(9)", c)
	}
}

// S21.
func TestRulesRelistedAfterEventsAndCommands(t *testing.T) {
	t.Parallel()

	m := phoneUp(t, false)

	for _, tt := range []struct {
		name string
		ev   Event
	}{
		{"insert", DeviceInserted{ID: 30, Rule: devTablet}},
		{"policy", implicitBlock(30, devTablet)},
		{"remove", DeviceRemoved{ID: 30}},
	} {
		if fx := m.Handle(tt.ev, at(2)); !hasEffect[RelistRules](fx) {
			t.Errorf("%s: rules not relisted", tt.name)
		}
	}

	for _, c := range []Command{
		{Kind: CmdBlockMode, Device: 27},
		{Kind: CmdRemoveRule, Rule: 9},
		{Kind: CmdSetModeRule, ModeRef: refMTP, Target: rule.TargetBlock},
	} {
		req, _ := submitOK(t, m, c, at(3))
		if fx := done(t, m, req, 0, errAdapter, at(3)); !hasEffect[RelistRules](fx) {
			t.Errorf("%s: rules not relisted", c.Kind)
		}
	}

	req, _ := submitOK(t, m, Command{Kind: CmdDismiss, Device: 27}, at(4))
	if r := resultOf(t, m, req, at(4)); !r.OK || r.Steps != 0 {
		t.Errorf("dismiss result = %+v, want ok without steps", r)
	}

	if _, fx := submitOK(t, m, Command{Kind: CmdRefresh}, at(4)); !reflect.DeepEqual(untimed(fx), []Effect{Resync{}, ScheduleTimer{After: resyncTimeout}}) {
		t.Errorf("refresh effects = %v, want Resync and its timeout", fx)
	}
}

// S31.
func TestSetModeRuleShapeAndRefusals(t *testing.T) {
	t.Parallel()

	m := phoneUp(t, false)
	unplug(t, m, 27, at(2))

	// USBGuard's own shapes: an allow names the parent hub, a block holds on
	// every port and hub.
	for _, tt := range []struct {
		name   string
		target rule.Target
		want   string
	}{
		{"allow", rule.TargetAllow, ruleMTP},
		{"block", rule.TargetBlock, `block id 1a2b:0001 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashMTP +
			`" with-interface 06:01:01 with-connect-type "hotplug"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := phoneUp(t, false)
			unplug(t, m, 27, at(2))

			_, fx := submitOK(t, m, Command{Kind: CmdSetModeRule, ModeRef: refMTP, Target: tt.target}, at(7))

			if c := calls(fx); !reflect.DeepEqual(c, []Call{appendCall(tt.want, LastID)}) {
				t.Errorf("calls = %+v, want append %q", c, tt.want)
			}
		})
	}

	for _, tt := range []struct {
		name string
		c    Command
		want error
	}{
		{"unknown mode", Command{Kind: CmdSetModeRule, ModeRef: "1a2b:0009:Zz00Zz00", Target: rule.TargetAllow}, ErrUnknownMode},
		{"decided by a rule", Command{Kind: CmdSetModeRule, ModeRef: refTether, Target: rule.TargetBlock}, ErrRuleExists},
		{"reject", Command{Kind: CmdSetModeRule, ModeRef: refMTP, Target: rule.TargetReject}, ErrBadTarget},
	} {
		if _, _, err := m.Submit(tt.c, at(7)); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
}

// S33.
func TestForgetDeviceRemovesAllRules(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	withRules(m, at(1), RawRule{ID: 10, Rule: rulePhoneAllow}, RawRule{ID: 11, Rule: ruleADBBlock}, RawRule{ID: 12, Rule: ruleDiskBlock})

	req, fx := submitOK(t, m, Command{Kind: CmdForgetDevice, Key: keyPhone}, at(2))
	if c := calls(fx); !reflect.DeepEqual(c, []Call{removeCall(9)}) || one[RunStep](t, fx).Of != 3 {
		t.Fatalf("step 1 = %+v, want removeRule(9) of 3", only[RunStep](fx))
	}

	if c := calls(done(t, m, req, 0, nil, at(3))); !reflect.DeepEqual(c, []Call{removeCall(10)}) {
		t.Fatalf("step 2 = %+v", c)
	}

	fx = done(t, m, req, 0, errAdapter, at(4))

	r := resultOf(t, m, req, at(4))
	if r.OK || r.Undoable || r.Message != "Removed 1 of 3 rules. "+errAdapter.Error()+"." {
		t.Errorf("result = %+v, want the partial failure reported", r)
	}

	if f := one[EmitCommandFinished](t, fx); f.OK || f.Message != r.Message {
		t.Errorf("CommandFinished = %+v", f)
	}
}

// S36.
func TestStartUsbGuardOnlyWhileDown(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	if _, _, err := m.Submit(Command{Kind: CmdStartUsbGuard}, at(1)); !errors.Is(err, ErrUsbGuardUp) {
		t.Errorf("while up: %v, want ErrUsbGuardUp", err)
	}

	m.Handle(UsbGuardDown{}, at(2))

	req, fx := submitOK(t, m, Command{Kind: CmdStartUsbGuard}, at(3))
	want := Call{Kind: CallStartUnits, Units: []string{"usbguard.service", "usbguard-dbus.service"}}

	if c := calls(fx); !reflect.DeepEqual(c, []Call{want}) {
		t.Errorf("calls = %+v, want %+v", c, want)
	}

	done(t, m, req, 0, nil, at(4))

	if r := resultOf(t, m, req, at(4)); !r.OK || r.Undoable {
		t.Errorf("result = %+v, want ok, not undoable", r)
	}
}

// S37.
func TestUpsertVersusExplicitPath(t *testing.T) {
	t.Parallel()

	custom := `allow id 1a2b:0001 label "work" if !rule-applied`
	// A rule from another hub (usb3's) that does not match here, but that
	// USBGuard's parent-insensitive upsert would rewrite.
	customHub3 := `allow id 1a2b:0001 serial "NP7EXAMPLE001" parent-hash "` + hashUsb3 + `"`
	ownHub3 := "block" + strings.TrimPrefix(strings.Replace(ruleMTP, hashUsb1, hashUsb3, 1), "allow")

	for _, tt := range []struct {
		name      string
		tethering bool
		extra     []RawRule
		kind      CommandKind
		want      func(t *testing.T) []Call
	}{
		{"implicit", false, nil, CmdAllowMode, func(*testing.T) []Call {
			return []Call{apply(27, rule.TargetAllow, true)}
		}},
		{"own mode rule", false, []RawRule{{ID: 10, Rule: "block" + strings.TrimPrefix(ruleMTP, "allow")}}, CmdAllowMode, func(*testing.T) []Call {
			return []Call{apply(27, rule.TargetAllow, true)}
		}},
		{"device rule", true, []RawRule{{ID: 10, Rule: rulePhoneAllow}}, CmdBlockMode, func(t *testing.T) []Call {
			t.Helper()

			return []Call{appendCall(modeRuleOf(t, devTether, rule.TargetBlock), RootID), apply(28, rule.TargetBlock, false)}
		}},
		{"custom rule", false, []RawRule{{ID: 10, Rule: custom}}, CmdAllowMode, func(t *testing.T) []Call {
			t.Helper()

			return []Call{appendCall(modeRuleOf(t, devMTP, rule.TargetAllow), LastID), apply(27, rule.TargetAllow, false)}
		}},
		{"custom rule on another hub", false, []RawRule{{ID: 10, Rule: customHub3}}, CmdAllowMode, func(t *testing.T) []Call {
			t.Helper()

			return []Call{appendCall(modeRuleOf(t, devMTP, rule.TargetAllow), LastID), apply(27, rule.TargetAllow, false)}
		}},
		{"own mode rule on another hub", false, []RawRule{{ID: 10, Rule: ownHub3}}, CmdBlockMode, func(*testing.T) []Call {
			return []Call{apply(27, rule.TargetBlock, true)}
		}},
		{
			"own mode rule on another hub and a device rule", false,
			[]RawRule{{ID: 10, Rule: ownHub3}, {ID: 11, Rule: rulePhoneAllow}},
			CmdBlockMode, func(t *testing.T) []Call {
				t.Helper()

				return []Call{appendCall(modeRuleOf(t, devMTP, rule.TargetBlock), RootID)}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := phoneUp(t, tt.tethering)
			withRules(m, at(1), tt.extra...)

			id := DeviceID(27)
			if tt.tethering {
				id = 28
			}

			req, fx := submitOK(t, m, Command{Kind: tt.kind, Device: id}, at(2))
			want := tt.want(t)

			got := stepCalls(t, m, req, fx, 20, at(3), len(want))
			if !reflect.DeepEqual(got, want) {
				t.Errorf("calls\n%+v\nwant\n%+v", got, want)
			}
		})
	}

	// The exception above a broader allow holds on every hub: a block mode
	// rule without parent-hash (and via-port), as USBGuard writes it.
	t.Run("block exception is port agnostic", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, true)
		withRules(m, at(1), RawRule{ID: 10, Rule: rulePhoneAllow})

		_, fx := submitOK(t, m, Command{Kind: CmdBlockMode, Device: 28}, at(2))
		want := `block id 1a2b:0002 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashTether +
			`" with-interface { 02:0d:00 0a:00:01 0a:00:01 } with-connect-type "hotplug"`

		if c := calls(fx); !reflect.DeepEqual(c, []Call{appendCall(want, RootID)}) {
			t.Errorf("calls = %+v, want append %q at the top", c, want)
		}
	})

	t.Run("multiple matching rules fall back", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		req, _ := submitOK(t, m, Command{Kind: CmdBlockMode, Device: 27}, at(2))

		fx := done(t, m, req, 0, errors.Join(errAdapter, ErrMultipleMatches), at(3))
		s := one[RunStep](t, fx)

		if s.Step != 1 || s.Of != 1 || !reflect.DeepEqual(s.Call, appendCall(modeRuleOf(t, devMTP, rule.TargetBlock), RootID)) {
			t.Errorf("fallback step = %+v", s)
		}
	})
}

// S40.
func TestBlockDeviceWithAndWithoutSerial(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		tethering bool
		id        DeviceID
		want      []Call
	}{
		{"allowed", true, 28, []Call{appendCall(phoneBlock, RootID), apply(28, rule.TargetBlock, false)}},
		{"blocked", false, 27, []Call{appendCall(phoneBlock, RootID)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := phoneUp(t, tt.tethering)
			req, fx := submitOK(t, m, Command{Kind: CmdBlockDevice, Device: tt.id}, at(2))

			got := calls(fx)
			if len(tt.want) == 2 {
				got = append(got, calls(done(t, m, req, 10, nil, at(3)))...)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("calls = %+v, want %+v", got, tt.want)
			}
		})
	}

	t.Run("no serial", func(t *testing.T) {
		t.Parallel()

		if _, _, err := bare(t, nil).Submit(Command{Kind: CmdBlockDevice, Device: 5}, at(2)); !errors.Is(err, ErrNoSerial) {
			t.Errorf("camera: %v, want ErrNoSerial", err)
		}
	})
}

// A Refresh buffers device signals until its listing is handled, as at
// startup: a device inserted after the listing was taken is not dropped as
// missing from it.
func TestRefreshBuffersDeviceEvents(t *testing.T) {
	t.Parallel()

	m := phoneUp(t, false)
	submitOK(t, m, Command{Kind: CmdRefresh}, at(2))

	for _, ev := range []Event{DeviceInserted{ID: 30, Rule: devTablet}, implicitBlock(30, devTablet)} {
		if fx := m.Handle(ev, at(2)); len(fx) != 0 {
			t.Errorf("%T during the resync: effects %v, want it buffered", ev, fx)
		}
	}

	m.Handle(UsbGuardUp{Devices: append(realDevices()[:6], RawDevice{27, devMTP}), Rules: realRules()}, at(3))
	mustHold(t, m, at(3))

	if got := promptKeys(m.Snapshot(at(3))); !reflect.DeepEqual(got, []Key{keyPhone, keyTablet}) {
		t.Errorf("prompts = %q, want the phone and the tablet inserted during the resync", got)
	}

	if fx := m.Handle(DeviceRemoved{ID: 30}, at(4)); !hasEffect[ScheduleTimer](fx) {
		t.Error("after the resync device events are applied again")
	}
}

// Commands answer the prompt of their device: by the policy event they cause,
// or for a block of a blocked device when they finish. BlockNow is no
// question either.
func TestCommandsAnswerPrompts(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		tethering bool
		c         Command
		ids       []RuleID
		after     Event
		want      []Outcome
	}{
		{
			"allow mode", false,
			Command{Kind: CmdAllowMode, Device: 27},
			[]RuleID{10},
			changed(27, rule.TargetBlock, rule.TargetAllow, 10),
			[]Outcome{{Key: keyPhone, DeviceID: 27, Kind: OutcomeAnswered, How: HowAlwaysAllowed, Mode: labelMTP, Request: 1, At: at(3).Unix()}},
		},
		{
			"block device", false,
			Command{Kind: CmdBlockDevice, Device: 27},
			[]RuleID{10},
			implicitBlock(27, devMTP),
			[]Outcome{{Key: keyPhone, DeviceID: 27, Kind: OutcomeAnswered, How: HowDeviceBlocked, Mode: labelMTP, Request: 1, At: at(3).Unix()}},
		},
		{"block now", true, Command{Kind: CmdBlockNow, Device: 28}, []RuleID{0}, changed(28, rule.TargetAllow, rule.TargetBlock, ImplicitID), []Outcome{}},
		{
			"failed allow", false,
			Command{Kind: CmdAllowOnce, Device: 27},
			nil, changed(27, rule.TargetBlock, rule.TargetAllow, ImplicitID),
			[]Outcome{{Key: keyPhone, DeviceID: 27, Kind: OutcomeResolvedElsewhere, How: HowAllowed, Mode: labelMTP, At: at(3).Unix()}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := phoneUp(t, tt.tethering)
			req, _ := submitOK(t, m, tt.c, at(2))

			for _, id := range tt.ids {
				done(t, m, req, id, nil, at(3))
			}

			if tt.ids == nil {
				done(t, m, req, 0, errAdapter, at(3))
			}

			m.Handle(tt.after, at(3))
			mustHold(t, m, at(3))

			s := m.Snapshot(at(3))
			if len(s.Prompts) != 0 || !reflect.DeepEqual(s.Outcomes, tt.want) {
				t.Errorf("prompts %+v, outcomes %+v; want none, %+v", s.Prompts, s.Outcomes, tt.want)
			}
		})
	}
}

// The upsert fallback needs the device; Undo needs USBGuard.
func TestCommandEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("fallback after the device left", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		req, _ := submitOK(t, m, Command{Kind: CmdBlockMode, Device: 27}, at(2))
		m.Handle(DeviceRemoved{ID: 27}, at(2))
		done(t, m, req, 0, ErrMultipleMatches, at(3))

		if r := resultOf(t, m, req, at(3)); r.OK || r.Message != Message(ErrMultipleMatches) {
			t.Errorf("result = %+v, want the upsert error", r)
		}
	})

	t.Run("device gone before the command finished", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		req, _ := submitOK(t, m, Command{Kind: CmdAllowOnce, Device: 27}, at(2))
		m.Handle(DeviceRemoved{ID: 27}, at(2))
		done(t, m, req, 0, nil, at(3))

		if r := resultOf(t, m, req, at(3)); !r.OK || r.Undoable {
			t.Errorf("result = %+v, want ok and not undoable", r)
		}
	})

	t.Run("undo while down", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		req, _ := submitOK(t, m, Command{Kind: CmdRemoveRule, Rule: 9}, at(2))
		done(t, m, req, 0, nil, at(3))
		m.Handle(UsbGuardDown{}, at(4))

		if _, _, err := m.Submit(Command{Kind: CmdUndo, Request: req}, at(5)); !errors.Is(err, ErrUsbGuardDown) {
			t.Errorf("undo: %v, want ErrUsbGuardDown", err)
		}
	})

	t.Run("resync finds the device back in another mode", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		m.Handle(DeviceRemoved{ID: 27}, at(2))
		m.Handle(UsbGuardUp{Devices: append(realDevices()[:6], RawDevice{28, devADB}), Rules: realRules()}, at(3))
		mustHold(t, m, at(3))

		s := m.Snapshot(at(3))
		if a := s.Activity[0]; a.Kind != ActivityModeSwitched || len(s.Prompts) != 1 || s.Prompts[0].DeviceID != 28 {
			t.Errorf("activity %+v, prompts %+v; want the switch logged and the prompt moved", a, s.Prompts)
		}
	})
}

// Review fix 2: "nothing was changed" only when nothing was; an Undo that
// changed nothing leaves the original undoable.
func TestFailureAfterAStepSaysWhatWasApplied(t *testing.T) {
	t.Parallel()

	allowed := func(t *testing.T) (*Machine, RequestID) {
		t.Helper()

		m := phoneUp(t, false)
		req, _ := submitOK(t, m, Command{Kind: CmdAllowMode, Device: 27}, at(2))
		done(t, m, req, 10, nil, at(3))
		m.Handle(changed(27, rule.TargetBlock, rule.TargetAllow, 10), at(3))

		return m, req
	}

	t.Run("undo cancelled at its second step", func(t *testing.T) {
		t.Parallel()

		m, req := allowed(t)
		undo, _ := submitOK(t, m, Command{Kind: CmdUndo, Request: req}, at(4))
		done(t, m, undo, 0, nil, at(5))
		done(t, m, undo, 0, ErrCancelled, at(6))

		want := "Step 2 of 2 failed: Password dialog closed. The steps before it were applied."
		if r := resultOf(t, m, undo, at(6)); r.OK || r.Cancelled || r.Message != want {
			t.Errorf("result = %+v, want %q", r, want)
		}

		if _, _, err := m.Submit(Command{Kind: CmdUndo, Request: req}, at(7)); !errors.Is(err, ErrNothingToUndo) {
			t.Errorf("undo again: %v, want ErrNothingToUndo", err)
		}
	})

	t.Run("undo cancelled at its first step", func(t *testing.T) {
		t.Parallel()

		m, req := allowed(t)
		undo, _ := submitOK(t, m, Command{Kind: CmdUndo, Request: req}, at(4))
		done(t, m, undo, 0, ErrCancelled, at(5))

		if r := resultOf(t, m, undo, at(5)); !r.Cancelled || r.Message != msgCancelled || !resultOf(t, m, req, at(5)).Undoable {
			t.Errorf("result = %+v, want cancelled and the original undoable again", r)
		}

		submitOK(t, m, Command{Kind: CmdUndo, Request: req}, at(6))
	})

	t.Run("forget cancelled at its second step", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		withRules(m, at(1), RawRule{ID: 10, Rule: rulePhoneAllow})
		req, _ := submitOK(t, m, Command{Kind: CmdForgetDevice, Key: keyPhone}, at(2))
		done(t, m, req, 0, nil, at(3))
		done(t, m, req, 0, ErrCancelled, at(4))

		if r := resultOf(t, m, req, at(4)); r.Cancelled || r.Message != "Removed 1 of 2 rules. Password dialog closed." {
			t.Errorf("result = %+v", r)
		}
	})
}

// Review fix 3: a Resync without an answer ends as if USBGuard went down.
func TestResyncTimeout(t *testing.T) {
	t.Parallel()

	m := phoneUp(t, false)
	_, fx := submitOK(t, m, Command{Kind: CmdRefresh}, at(2))
	timer := one[ScheduleTimer](t, fx)

	m.Handle(DeviceInserted{ID: 30, Rule: devTablet}, at(3))

	m.Handle(TimerFired{Token: timer.Token}, at(62))
	mustHold(t, m, at(62))

	if s := m.Snapshot(at(62)); s.UsbGuard != ServiceDown || len(s.Prompts) != 0 {
		t.Errorf("usbguard %q, prompts %+v; want down, none", s.UsbGuard, s.Prompts)
	}

	m.Handle(UsbGuardUp{Devices: realDevices()[:6], Rules: realRules()}, at(63))

	_, fx = submitOK(t, m, Command{Kind: CmdRefresh}, at(64))
	if c := one[CancelTimer](t, m.Handle(UsbGuardUp{Devices: realDevices()[:6], Rules: realRules()}, at(65))); c.Token != one[ScheduleTimer](t, fx).Token {
		t.Errorf("answered: cancelled %d, want the timeout", c.Token)
	}
}

// Review fixes 4, 7, 9.
func TestQueuedAndPartialCommands(t *testing.T) {
	t.Parallel()

	t.Run("undo checked again at its turn", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		req, _ := submitOK(t, m, Command{Kind: CmdAllowOnce, Device: 27}, at(2))
		done(t, m, req, 0, nil, at(3))
		m.Handle(changed(27, rule.TargetBlock, rule.TargetAllow, 0), at(3))

		running, _ := submitOK(t, m, Command{Kind: CmdRemoveRule, Rule: 9}, at(4))
		undo, _ := submitOK(t, m, Command{Kind: CmdUndo, Request: req}, at(4))
		m.Handle(changed(27, rule.TargetAllow, rule.TargetBlock, 0), at(5))

		if c := calls(done(t, m, running, 0, nil, at(6))); len(c) != 0 {
			t.Errorf("calls %+v, want none: the device changed", c)
		}

		if r := resultOf(t, m, undo, at(6)); r.Message != Message(ErrUndoExpired) {
			t.Errorf("undo result = %+v, want UndoExpired", r)
		}
	})

	t.Run("no answer after a partial result", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		req, _ := submitOK(t, m, Command{Kind: CmdAllowDevice, Device: 27}, at(2))
		done(t, m, req, 10, nil, at(3))
		done(t, m, req, 0, ErrCancelled, at(4))
		m.Handle(changed(27, rule.TargetBlock, rule.TargetAllow, ImplicitID), at(5))

		if o := m.Snapshot(at(5)).Outcomes; len(o) != 1 || o[0].Kind != OutcomeResolvedElsewhere {
			t.Errorf("outcomes = %+v, want resolved elsewhere", o)
		}
	})

	for _, tt := range []struct {
		name        string
		err         error
		eventFirst  bool
		wantPrompts int
	}{
		{"block now failed", errAdapter, false, 1},
		{"block now, event before the result", nil, true, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := phoneUp(t, true)
			req, _ := submitOK(t, m, Command{Kind: CmdBlockNow, Device: 28}, at(2))
			block := changed(28, rule.TargetAllow, rule.TargetBlock, ImplicitID)

			if tt.eventFirst {
				m.Handle(block, at(3))
			}

			done(t, m, req, 0, tt.err, at(3))

			if !tt.eventFirst {
				m.Handle(block, at(4))
			}

			mustHold(t, m, at(4))

			if p := m.Snapshot(at(4)).Prompts; len(p) != tt.wantPrompts {
				t.Errorf("prompts = %+v, want %d", p, tt.wantPrompts)
			}
		})
	}
}

// Review fix 8: an allow that an earlier block rule would override is refused.
func TestAllowShadowedByBlockRule(t *testing.T) {
	t.Parallel()

	for _, first := range []string{phoneBlock, "reject" + strings.TrimPrefix(phoneBlock, "block")} {
		m := phoneUp(t, false)
		withRules(m, at(1), RawRule{ID: 10, Rule: first})

		if _, _, err := m.Submit(Command{Kind: CmdAllowMode, Device: 27}, at(2)); !errors.Is(err, ErrShadowed) {
			t.Errorf("allow mode under %q: %v, want ErrShadowed", first, err)
		}
	}

	m := phoneUp(t, false)
	withRules(m, at(1), RawRule{ID: 10, Rule: phoneBlock})

	submitOK(t, m, Command{Kind: CmdBlockMode, Device: 27}, at(2))
	unplug(t, m, 27, at(3))

	for _, tt := range []struct {
		target rule.Target
		want   error
	}{
		{rule.TargetAllow, ErrShadowed},
		{rule.TargetBlock, ErrRuleExists},
	} {
		if _, _, err := m.Submit(Command{Kind: CmdSetModeRule, ModeRef: refMTP, Target: tt.target}, at(8)); !errors.Is(err, tt.want) {
			t.Errorf("set mode rule %v: %v, want %v", tt.target, err, tt.want)
		}
	}
}

// sentenceError is an adapter error whose text is a whole sentence.
type sentenceError struct{}

func (sentenceError) Error() string { return "Device is busy." }

// Follow-ups c, f, g, h, i.
func TestResyncAndQueueFollowUps(t *testing.T) {
	t.Parallel()

	t.Run("token 0 is no resync timeout", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		m.Handle(TimerFired{}, at(1))

		if s := m.Snapshot(at(1)); s.UsbGuard != ServiceUp {
			t.Errorf("usbguard = %q, want up", s.UsbGuard)
		}
	})

	t.Run("a second refresh keeps the pending resync", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		submitOK(t, m, Command{Kind: CmdRefresh}, at(1))

		if _, fx := submitOK(t, m, Command{Kind: CmdRefresh}, at(2)); len(fx) != 0 {
			t.Errorf("second refresh: effects %v, want none", fx)
		}
	})

	t.Run("usbguard started: resync", func(t *testing.T) {
		t.Parallel()

		m := bare(t, nil)
		m.Handle(UsbGuardDown{}, at(1))
		req, _ := submitOK(t, m, Command{Kind: CmdStartUsbGuard}, at(2))

		fx := done(t, m, req, 0, nil, at(3))
		if !hasEffect[Resync](fx) || one[ScheduleTimer](t, fx).After != resyncTimeout {
			t.Errorf("effects %v, want Resync and its timeout", fx)
		}
	})

	t.Run("queued undo refused while down", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		req, _ := submitOK(t, m, Command{Kind: CmdAllowOnce, Device: 27}, at(2))
		done(t, m, req, 0, nil, at(3))
		m.Handle(changed(27, rule.TargetBlock, rule.TargetAllow, 0), at(3))

		running, _ := submitOK(t, m, Command{Kind: CmdRemoveRule, Rule: 9}, at(4))
		undo, _ := submitOK(t, m, Command{Kind: CmdUndo, Request: req}, at(4))
		m.Handle(UsbGuardDown{}, at(5))

		if c := calls(done(t, m, running, 0, nil, at(6))); len(c) != 0 {
			t.Errorf("calls %+v, want none while down", c)
		}

		if r := resultOf(t, m, undo, at(6)); r.Message != Message(ErrUsbGuardDown) {
			t.Errorf("undo result = %+v, want UsbGuardDown", r)
		}
	})

	t.Run("an adapter message ending in a period", func(t *testing.T) {
		t.Parallel()

		m := phoneUp(t, false)
		req, _ := submitOK(t, m, Command{Kind: CmdAllowMode, Device: 27}, at(2))
		done(t, m, req, 10, nil, at(3))
		m.Handle(changed(27, rule.TargetBlock, rule.TargetAllow, 10), at(3))

		undo, _ := submitOK(t, m, Command{Kind: CmdUndo, Request: req}, at(4))
		done(t, m, undo, 0, nil, at(5))
		done(t, m, undo, 0, sentenceError{}, at(6))

		if want := "Step 2 of 2 failed: Device is busy. The steps before it were applied."; resultOf(t, m, undo, at(6)).Message != want {
			t.Errorf("message = %q, want %q", resultOf(t, m, undo, at(6)).Message, want)
		}
	})
}
