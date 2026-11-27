// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"usbsentinel/internal/rule"
)

// units are started in this order by StartUsbGuard.
var units = []string{"usbguard.service", "usbguard-dbus.service"} //nolint:gochecknoglobals // read-only

// plan is the steps of a command and what undoing it needs.
type plan struct {
	steps      []Call
	device     DeviceID    // the device it addresses, 0 for none
	target     rule.Target // the target it gives that device
	how        OutcomeHow  // what it answers a prompt with, HowNone for nothing
	upsert     bool        // the first step is applyDevicePolicy(permanent)
	partial    string      // the message when a later step fails after the first succeeded
	wasAllowed bool        // the device was allowed before
	restore    []savedRule // the rules it removes or rewrites, in USBGuard's order
	forget     *modeOf     // ForgetMode: the mode to take out of the history once its rules are gone
}

// modeOf names a mode of a physical device.
type modeOf struct {
	key Key
	ref string
}

// savedRule is a rule's text and the rule it follows (RootID for the first).
type savedRule struct {
	text   string
	parent uint32
}

func applyCall(id DeviceID, t rule.Target, permanent bool) Call {
	return Call{Kind: CallApply, Device: id, Target: t, Permanent: permanent}
}

// planCommand validates c against the current state and plans its steps.
func (m *Machine) planCommand(c Command) (plan, error) {
	switch {
	case c.Kind == CmdStartUsbGuard && m.service == serviceUp:
		return plan{}, ErrUsbGuardUp
	case c.Kind == CmdStartUsbGuard:
		return plan{steps: []Call{{Kind: CallStartUnits, Units: units}}}, nil
	case m.service != serviceUp:
		return plan{}, ErrUsbGuardDown
	}

	switch c.Kind {
	case CmdRemoveRule:
		return m.planRemove(c.Rule)
	case CmdForgetDevice:
		return m.planForget(c.Key)
	case CmdForgetMode:
		return m.planForgetMode(modeOf{key: c.Key, ref: c.ModeRef})
	case CmdSetModeRule:
		return m.planSetModeRule(c.ModeRef, c.Target)
	case CmdAllowMode, CmdAllowOnce, CmdAllowDevice, CmdBlockNow, CmdBlockMode, CmdBlockDevice:
		d := m.devices[c.Device]
		if d == nil {
			return plan{}, ErrDeviceGone
		}

		return m.planDevice(c.Kind, d)
	case CmdDismiss, CmdUndo, CmdStartUsbGuard, CmdRefresh, CmdSetPreferences: // not planned here
	}

	return plan{}, ErrUnknownCommand
}

// planDevice plans a command that addresses a present device.
func (m *Machine) planDevice(k CommandKind, d *device) (plan, error) {
	p := plan{device: d.id, wasAllowed: d.allowed()}

	switch k {
	case CmdAllowOnce:
		if d.allowed() {
			return plan{}, ErrNotBlocked
		}

		p.steps, p.target, p.how = []Call{applyCall(d.id, rule.TargetAllow, false)}, rule.TargetAllow, HowAllowedOnce
	case CmdBlockNow:
		if !d.allowed() {
			return plan{}, ErrNotAllowed
		}

		p.steps, p.target, p.how = []Call{applyCall(d.id, rule.TargetBlock, false)}, rule.TargetBlock, HowBlocked
	case CmdAllowMode:
		return m.modePlan(d, rule.TargetAllow, HowAlwaysAllowed)
	case CmdBlockMode:
		return m.modePlan(d, rule.TargetBlock, HowAlwaysBlocked)
	case CmdAllowDevice, CmdBlockDevice:
		return wholeDevicePlan(k, d, p)
	case CmdDismiss, CmdRemoveRule, CmdForgetDevice, CmdForgetMode, CmdSetModeRule, CmdUndo, CmdStartUsbGuard,
		CmdRefresh, CmdSetPreferences:
	}

	return p, nil
}

// wholeDevicePlan plans AllowDevice (append at the end, then allow) or
// BlockDevice (insert at the top, then block).
func wholeDevicePlan(k CommandKind, d *device, p plan) (plan, error) {
	build, parent := rule.WholeDeviceBlock, RootID
	p.target, p.how, p.partial = rule.TargetBlock, HowDeviceBlocked, msgPartialBlock

	if k == CmdAllowDevice {
		build, parent = rule.WholeDeviceAllow, LastID
		p.target, p.how, p.partial = rule.TargetAllow, HowDeviceAllowed, msgPartialAllow
	}

	r, err := build(d.parsed)
	if err != nil {
		return plan{}, wholeDeviceErr(err)
	}

	p.steps = []Call{{Kind: CallAppend, RuleText: r.String(), Parent: parent}}
	if d.target != p.target {
		p.steps = append(p.steps, applyCall(d.id, p.target, false))
	}

	return p, nil
}

// builderErrors maps the rule builder's refusals to the core's.
var builderErrors = []struct{ from, to error }{ //nolint:gochecknoglobals // read-only table
	{rule.ErrNoSerial, ErrNoSerial},
	{rule.ErrHasHID, ErrHasHID},
	{rule.ErrUnknownInterfaces, ErrUnknownInterfaces},
	{rule.ErrController, ErrControllerDevice},
}

// wholeDeviceErr is the core error for a whole-device rule the builder
// refused; one it does not know is returned as it is.
func wholeDeviceErr(err error) error {
	for _, e := range builderErrors {
		if errors.Is(err, e.from) {
			return e.to
		}
	}

	return err
}

// shadowed tells whether an allow would never take effect: the first rule
// that matches (a device rule, a custom rule, a mode rule) blocks or rejects, and it is
// not the mode's own rule that the upsert rewrites (upsert set).
func shadowed(ms []*ruleEntry, upsert bool) bool {
	return len(ms) > 0 && ms[0].ok && ms[0].parsed.Target != rule.TargetAllow && !upsert
}

// modePlan plans AllowMode or BlockMode: USBGuard's upsert when it would
// rewrite no rule or only the mode's own mode rule, else the explicit path.
// The upsert matches rules whatever their parent-hash and via-port say, so a
// rule from another hub counts: the mode's own one is rewritten in place (in
// the shape of ModeRule; Undo puts the old text back), any other must not
// be.
func (m *Machine) modePlan(d *device, t rule.Target, how OutcomeHow) (plan, error) {
	ms := m.matching(d.parsed, false)
	ups := m.matching(d.parsed, true)
	own := len(ups) == 1 && ups[0].kind == rule.KindMode && deref(ups[0].parsed.Hash) == d.hash

	switch {
	case t == rule.TargetAllow && shadowed(ms, own):
		return plan{}, ErrShadowed
	case len(ups) > 0 && !own:
		return m.explicitPlan(d, t, how), nil
	}

	p := plan{
		steps: []Call{applyCall(d.id, t, true)}, device: d.id, target: t, how: how,
		upsert: true, wasAllowed: d.allowed(),
	}
	if own {
		p.restore = []savedRule{m.saved(ups[0], nil)}
	}

	return p, nil
}

// explicitPlan appends the mode rule in the shape USBGuard writes, at the top
// for a block (the exception wins over a broader allow) and at the end for
// an allow, then applies the target if the device's differs.
func (m *Machine) explicitPlan(d *device, t rule.Target, how OutcomeHow) plan {
	p := plan{device: d.id, target: t, how: how, wasAllowed: d.allowed(), partial: msgPartialAllow}

	parent := LastID
	if t == rule.TargetBlock {
		parent, p.partial = RootID, msgPartialBlock
	}

	p.steps = []Call{{Kind: CallAppend, RuleText: rule.ModeRule(d.parsed, t).String(), Parent: parent}}
	if d.target != t {
		p.steps = append(p.steps, applyCall(d.id, t, false))
	}

	return p
}

// matching lists the rules that match the device described by dev or may
// match it, controller rules included (`allow id 1d6b:*` matches a Linux
// gadget, and an upsert must never rewrite it); with anyParent, whatever
// their parent-hash and via-port say (the rules USBGuard's upsert considers).
func (m *Machine) matching(dev rule.Rule, anyParent bool) []*ruleEntry {
	var out []*ruleEntry

	for i := range m.rules {
		if e := &m.rules[i]; e.cover(dev, anyParent) != rule.CoverNo {
			out = append(out, e)
		}
	}

	return out
}

// saved keeps e's text and the nearest earlier rule not in gone.
func (m *Machine) saved(e *ruleEntry, gone map[RuleID]bool) savedRule {
	parent := RootID

	for i := range m.rules[:m.ruleIndex[e.id]] {
		if id := m.rules[i].id; !gone[id] {
			parent = uint32(id)
		}
	}

	return savedRule{text: e.raw, parent: parent}
}

func (m *Machine) planRemove(id RuleID) (plan, error) {
	i, ok := m.ruleIndex[id]

	switch {
	case !ok:
		return plan{}, ErrUnknownRule
	case m.rules[i].kind == rule.KindController:
		return plan{}, ErrControllerRule
	}

	return plan{steps: []Call{{Kind: CallRemove, Rule: id}}, restore: []savedRule{m.saved(&m.rules[i], nil)}}, nil
}

// planForget removes every mode and device rule of the physical device key.
func (m *Machine) planForget(key Key) (plan, error) {
	byHash := m.hashKeys(m.presentDevices())
	gone := make(map[RuleID]bool)

	var mine []*ruleEntry

	for i := range m.rules {
		e := &m.rules[i]
		if (e.kind == rule.KindMode || e.kind == rule.KindDevice) && e.ruleKey(byHash) == key {
			mine, gone[e.id] = append(mine, e), true
		}
	}

	if len(mine) == 0 {
		return plan{}, ErrUnknownRule
	}

	var p plan
	for _, e := range mine {
		p.steps = append(p.steps, Call{Kind: CallRemove, Rule: e.id})
		p.restore = append(p.restore, m.saved(e, gone))
	}

	return p, nil
}

// planSetModeRule appends a rule for a remembered mode that no rule decides
// yet, built from its remembered device rule with the target replaced.
func (m *Machine) planSetModeRule(ref string, t rule.Target) (plan, error) {
	if t != rule.TargetAllow && t != rule.TargetBlock {
		return plan{}, ErrBadTarget
	}

	var found *histMode

	for _, hd := range m.hist.devices {
		for _, hm := range hd.modes {
			if hm.ref == ref && hm.ok {
				found = hm
			}
		}
	}

	if found == nil {
		return plan{}, ErrUnknownMode
	}

	switch d, _ := m.decide(found.dev, false); {
	case d == DecisionAsks:
	case t == rule.TargetAllow && shadowed(m.matching(found.dev, false), false):
		return plan{}, ErrShadowed
	default:
		return plan{}, ErrRuleExists
	}

	return plan{steps: []Call{{Kind: CallAppend, RuleText: rule.ModeRule(found.dev, t).String(), Parent: LastID}}}, nil
}
