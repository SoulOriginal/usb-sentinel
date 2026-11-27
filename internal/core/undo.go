// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"slices"
	"usbsentinel/internal/rule"
)

// undoable gives a successful request its inverse (design section 7.5, Undo
// table) and an undo window. The device it changed must still be the same
// one, with the target the request left it in, when Undo is asked for.
func (m *Machine) undoable(f *finishedReq, r *request) {
	inv := inverseOf(r)
	d := m.devices[r.plan.device]

	if inv == nil && f.forgot != nil {
		inv = []Call{} // a mode forgotten without a rule: its Undo only puts it back
	}

	if inv == nil || r.plan.device != 0 && d == nil {
		return // nothing to undo, or the device it changed is gone
	}

	f.inverse, f.Undoable = inv, true

	if d != nil {
		f.device, f.key, f.target = d.id, d.key, rule.TargetBlock
		if r.plan.wasAllowed {
			f.target = rule.TargetAllow
		}

		for _, c := range r.plan.steps[:r.done] {
			if c.Kind == CallApply {
				f.target = c.Target
			}
		}
	}

	f.dismiss = len(inv) > 0 && inv[len(inv)-1].Kind == CallApply && inv[len(inv)-1].Target == rule.TargetBlock
	f.timer = m.newToken()
	m.emit(ScheduleTimer{Token: f.timer, After: m.cfg.UndoWindow})
}

// inverseOf lists the calls that undo what r did.
func inverseOf(r *request) []Call {
	p, dev := r.plan, r.plan.device

	var inv []Call

	switch r.cmd.Kind {
	case CmdAllowOnce:
		return []Call{applyCall(dev, rule.TargetBlock, false)}
	case CmdBlockNow:
		return []Call{applyCall(dev, rule.TargetAllow, false)}
	case CmdRemoveRule, CmdForgetDevice, CmdForgetMode:
		for _, s := range slices.Backward(p.restore[:r.done]) {
			inv = append(inv, Call{Kind: CallAppend, RuleText: s.text, Parent: s.parent})
		}

		return inv
	case CmdSetModeRule, CmdAllowMode, CmdBlockMode, CmdAllowDevice, CmdBlockDevice:
		return ruleInverse(r)
	case CmdDismiss, CmdUndo, CmdStartUsbGuard, CmdRefresh, CmdSetPreferences:
	}

	return nil
}

// ruleInverse undoes a command that created or rewrote a rule: remove it,
// put back the rule it rewrote, and undo what it applied to the device.
func ruleInverse(r *request) []Call {
	p, dev := r.plan, r.plan.device
	// the rewritten rule's old text goes back first, before the changed rule
	// is removed: a failed second step leaves both, never neither
	var inv []Call
	for _, s := range p.restore {
		inv = append(inv, Call{Kind: CallAppend, RuleText: s.text, Parent: s.parent})
	}

	inv = append(inv, Call{Kind: CallRemove, Rule: r.ids[0]})

	ranApply := r.done > 0 && r.plan.steps[r.done-1].Kind == CallApply

	switch {
	case (r.cmd.Kind == CmdAllowMode || r.cmd.Kind == CmdAllowDevice) && !p.wasAllowed && ranApply:
		inv = append(inv, applyCall(dev, rule.TargetBlock, false))
	case r.cmd.Kind == CmdBlockDevice && p.wasAllowed && ranApply:
		inv = append(inv, applyCall(dev, rule.TargetAllow, false))
	}

	return inv
}

// planUndo validates Undo(req): a successful request within the undo
// window whose device has not changed since. The inverse is planned once.
func (m *Machine) planUndo(r *request) error {
	if f := r.original; f != nil { // planned at submit; checked again at its turn
		if m.service != serviceUp {
			return ErrUsbGuardDown
		}

		return m.unchanged(f)
	}

	var f *finishedReq

	for _, x := range m.results {
		if x.Request == r.cmd.Request && x.inverse != nil {
			f = x
		}
	}

	switch {
	case f == nil:
		return ErrNothingToUndo
	case !f.Undoable:
		return ErrUndoExpired
	case m.service != serviceUp:
		return ErrUsbGuardDown
	}

	if err := m.unchanged(f); err != nil {
		return err
	}

	r.plan, r.original = plan{steps: f.inverse, device: f.device}, f
	if f.dismiss {
		r.plan.how = HowBlocked
	}

	return nil
}

// unchanged checks that f's device is still the one f left behind.
func (m *Machine) unchanged(f *finishedReq) error {
	if f.device == 0 {
		return nil
	}

	if d := m.devices[f.device]; d == nil || d.key != f.key || d.target != f.target {
		return ErrUndoExpired
	}

	return nil
}

// consume makes f no longer undoable while its Undo is queued; the window
// keeps running in case that Undo changes nothing.
func (m *Machine) consume(f *finishedReq) {
	f.queued, f.inverse, f.Undoable = f.inverse, nil, false
}

// undoFinished ends the Undo of f: if it changed something f is done with,
// else f is undoable again while its window lasts.
func (m *Machine) undoFinished(f *finishedReq, changed bool) {
	if !changed && f.timer != 0 {
		f.inverse, f.Undoable = f.queued, true
	} else {
		m.stopUndoTimer(f)
	}

	f.queued = nil
}

func (m *Machine) stopUndoTimer(f *finishedReq) {
	if f.timer != 0 {
		m.emit(CancelTimer{Token: f.timer})
		f.timer = 0
	}
}

// expireUndo ends the undo window whose timer is token.
func (m *Machine) expireUndo(token uint64) bool {
	for _, f := range m.results {
		if f.timer != 0 && f.timer == token {
			f.timer, f.Undoable = 0, false

			m.touch()

			return true
		}
	}

	return false
}

// dropResult forgets the oldest result.
func (m *Machine) dropResult(f *finishedReq) {
	m.stopUndoTimer(f)
	m.results = slices.DeleteFunc(m.results, func(x *finishedReq) bool { return x == f })
}
