// SPDX-License-Identifier: GPL-2.0-or-later

package core

import "usbsentinel/internal/rule"

// planForgetMode removes the mode's own rules (the mode rules listed under
// the device with the mode's ref), one password each; complete then takes
// the mode out of the history (forgetMode), so it leaves the device's mode
// table. The mode the device is plugged in with is refused: it is what the
// device is now.
func (m *Machine) planForgetMode(md modeOf) (plan, error) {
	if m.modeInUse(md) {
		return plan{}, ErrModeInUse
	}

	byHash := m.hashKeys(m.presentDevices())
	gone := make(map[RuleID]bool)

	var own []*ruleEntry

	for i := range m.rules {
		e := &m.rules[i]
		if e.kind == rule.KindMode && e.ruleKey(byHash) == md.key &&
			modeRef(e.parsed.ID.Vendor, e.parsed.ID.Product, deref(e.parsed.Hash)) == md.ref {
			own, gone[e.id] = append(own, e), true
		}
	}

	if len(own) == 0 && m.hist.modeByRef(md) == nil {
		return plan{}, ErrUnknownMode
	}

	p := plan{forget: &md}
	for _, e := range own {
		p.steps = append(p.steps, Call{Kind: CallRemove, Rule: e.id})
		p.restore = append(p.restore, m.saved(e, gone))
	}

	return p, nil
}

// modeInUse tells whether a present device is md.
func (m *Machine) modeInUse(md modeOf) bool {
	for _, d := range m.devices {
		if d.key == md.key && d.ref == md.ref {
			return true
		}
	}

	return false
}

// forgetInUse is ErrModeInUse for a ForgetMode whose mode the device was
// plugged in with while its rules were removed: the mode is what the device
// is now, so it stays remembered, and the request ends as a failure that
// says so (as if it had been refused), not as a silent success.
func (m *Machine) forgetInUse(r *request) error {
	if md := r.plan.forget; md != nil && m.modeInUse(*md) {
		return ErrModeInUse
	}

	return nil
}

// forgetMode takes the mode of a successful ForgetMode out of the history;
// f keeps it for Undo.
func (m *Machine) forgetMode(f *finishedReq, r *request) {
	md := r.plan.forget
	if md == nil {
		return
	}

	if f.forgot = m.hist.forget(*md); f.forgot != nil {
		m.saveHist = true
		m.touch()
	}
}

// unforgetMode puts back the mode o forgot, once its Undo succeeded.
func (m *Machine) unforgetMode(o *finishedReq) {
	if o.forgot != nil && m.hist.restore(o.forgot) {
		m.saveHist = true
		m.touch()
	}
}
