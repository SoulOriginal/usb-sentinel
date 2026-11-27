// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"slices"
	"time"
	"usbsentinel/internal/rule"
)

// prompt is a pending question about one physical device (design sections 6
// and 7.4): there is at most one per key, and they queue oldest first.
type prompt struct {
	key       Key      // the key of its device
	device    DeviceID // its device; while lingering, the unplugged one
	mode      string   // the label of that device's mode
	origin    PromptOrigin
	attention uint64 // attention sequence number
	previous  string // label of the mode it switched from, "" for none
	lingering bool   // its device is unplugged, for at most Grace
	n         notice // its desktop notification
}

// needsPrompt reports whether d waits for the user: blocked by USBGuard's
// implicit policy and not kept blocked by the user already.
func needsPrompt(d *device) bool {
	return d.target == rule.TargetBlock && d.gov.src == govImplicit && !d.dismissed
}

// promptOn returns the prompt about d, a present device.
func (m *Machine) promptOn(d *device) *prompt {
	for _, p := range m.prompts {
		if !p.lingering && p.device == d.id {
			return p
		}
	}

	return nil
}

// newPrompt asks about d. A prompt from an insert asks for attention; one
// found by a listing (startup, resync) does not.
func (m *Machine) newPrompt(d *device, origin PromptOrigin, previous string, now time.Time) {
	p := &prompt{origin: origin, attention: m.attention, previous: previous}
	m.retarget(p, d, now)
	m.prompts = append(m.prompts, p)

	if origin == OriginInsert {
		m.attend(p)
	}
}

// retarget points p at d, ending any lingering prompt still filed under d's
// key: its device did not come back, another one took the key.
func (m *Machine) retarget(p *prompt, d *device, now time.Time) {
	for _, q := range slices.Clone(m.prompts) {
		if q != p && q.lingering && q.key == d.key {
			m.resolve(q, OutcomeUnplugged, HowNone, 0, now)
		}
	}

	p.key, p.device, p.mode, p.lingering = d.key, d.id, d.mode.Label, false

	m.touch()
}

// attend bumps the attention sequence for p and asks the widget to open.
func (m *Machine) attend(p *prompt) {
	m.attention++
	p.attention = m.attention
	m.emit(EmitAttention{Key: p.key})
}

// settle decides d's prompt after a policy event (design section 7.2). A
// device blocked by the implicit policy keeps its prompt or gets one: the
// prompt it continues after a mode switch or a quick replug, or a new one.
// Anything else ends its prompt. A prompt moved to another mode is a new
// question in the same place and asks for attention again; a replug in the
// same mode changes nothing the user sees.
func (m *Machine) settle(d *device, now time.Time) {
	a := d.arrival
	d.arrival = nil
	ans, answered := m.takeAnswer(d)

	p := m.promptOn(d)
	if p == nil && a != nil {
		p = a.prompt
	}

	switch {
	case p == nil && needsPrompt(d):
		previous := ""
		if a != nil && a.switched {
			previous = a.from
		}

		m.newPrompt(d, OriginInsert, previous, now)
	case p == nil:
	case !needsPrompt(d):
		var req RequestID

		m.retarget(p, d, now)

		switched := a != nil && a.switched
		kind, how := m.policyOutcome(d, switched)

		if answered && !switched {
			kind, how, req = OutcomeAnswered, ans.how, ans.req
		}

		m.resolve(p, kind, how, req, now)
	case p.lingering:
		m.retarget(p, d, now)

		if a.switched {
			p.previous, p.origin = a.from, OriginInsert
			m.attend(p)
		}
	}
}

// policyOutcome says why a policy event ended a prompt: the decision of the
// mode a device switched to, or what was done to it outside the core.
func (m *Machine) policyOutcome(d *device, switched bool) (OutcomeKind, OutcomeHow) {
	switch {
	case !switched && d.allowed():
		return OutcomeResolvedElsewhere, HowAllowed
	case !switched:
		return OutcomeResolvedElsewhere, HowBlocked
	case !d.allowed():
		return OutcomeModeSwitched, HowAlwaysBlocked
	case m.governedBy(d).Kind == GovOnce:
		return OutcomeModeSwitched, HowAllowedOnce
	}

	return OutcomeModeSwitched, HowAlwaysAllowed
}

// resolve ends p: its notification is closed and the outcome recorded.
func (m *Machine) resolve(p *prompt, kind OutcomeKind, how OutcomeHow, req RequestID, now time.Time) {
	m.drop(p)
	m.addOutcome(Outcome{Key: p.key, DeviceID: p.device, Kind: kind, How: how, Mode: p.mode, Request: req, At: now.Unix()})
}

// drop removes p from the queue and from whatever holds it, and closes its
// notification.
func (m *Machine) drop(p *prompt) {
	m.prompts = slices.DeleteFunc(m.prompts, func(q *prompt) bool { return q == p })

	for _, r := range m.removals {
		if r.prompt == p {
			r.prompt = nil
		}
	}

	for _, d := range m.devices {
		if a := d.arrival; a != nil && a.prompt == p {
			a.prompt = nil
		}
	}

	m.dropNotice(p)
	m.touch()
}

// dismiss ends p as kept blocked: its device gets no prompt until it is
// replugged, and a re-insert in the same mode within Grace is no replug.
func (m *Machine) dismiss(p *prompt, req RequestID, now time.Time) {
	if d := m.promptDevice(p); d != nil {
		d.dismissed = true
	}

	m.resolve(p, OutcomeAnswered, HowKeptBlocked, req, now)
}

// promptDevice is the device p is about: the present one, or while p
// lingers the one it waits with.
func (m *Machine) promptDevice(p *prompt) *device {
	if !p.lingering {
		return m.devices[p.device]
	}

	return m.holderOf(p)
}

// holderOf returns the device a lingering prompt waits with: the unplugged
// one in its grace period, or the one inserted to continue it that has not
// had its policy event yet. nil when nothing holds p.
func (m *Machine) holderOf(p *prompt) *device {
	for _, r := range m.removals {
		if r.prompt == p {
			return r.dev
		}
	}

	for _, d := range m.devices {
		if a := d.arrival; a != nil && a.prompt == p {
			return d
		}
	}

	return nil
}

// syncPrompts reconciles the prompts with a full device listing: a prompt
// whose device is gone ends as unplugged, one whose device needs no decision
// any more as resolved elsewhere. Every device that needs a decision and has
// no prompt gets one without asking for attention (origin startup); devices
// still waiting for their first policy event are left to it.
func (m *Machine) syncPrompts(now time.Time) {
	for _, p := range slices.Clone(m.prompts) {
		id, present := m.keys[p.key]

		switch {
		case p.lingering && m.holderOf(p) != nil:
		case p.lingering || !present:
			m.resolve(p, OutcomeUnplugged, HowNone, 0, now)
		case !needsPrompt(m.devices[id]):
			d := m.devices[id]
			m.retarget(p, d, now)

			kind, how := m.policyOutcome(d, false)
			m.resolve(p, kind, how, 0, now)
		case p.device != id || p.mode != m.devices[id].mode.Label:
			m.retarget(p, m.devices[id], now)
		}
	}

	for _, d := range m.presentDevices() {
		if d.arrival == nil && needsPrompt(d) && m.promptOn(d) == nil {
			m.newPrompt(d, OriginStartup, "", now)
		}
	}
}

// dropPrompts ends every prompt without an outcome: USBGuard went away, and
// the widget shows that instead.
func (m *Machine) dropPrompts() {
	for _, p := range slices.Clone(m.prompts) {
		m.drop(p)
	}

	for _, d := range m.presentDevices() {
		d.arrival = nil
		m.forgetPrevious(d)
	}
}

// snapshotPrompts lists the prompts, oldest first.
func (m *Machine) snapshotPrompts() []Prompt {
	out := make([]Prompt, 0, len(m.prompts))

	for _, p := range m.prompts {
		s := Prompt{Key: p.key, DeviceID: p.device, Kind: PromptQuestion, Origin: p.origin, AttentionSeq: p.attention}
		if p.previous != "" {
			previous := p.previous
			s.PreviousMode = &previous
		}

		out = append(out, s)
	}

	return out
}
