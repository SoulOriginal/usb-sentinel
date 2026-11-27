// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"slices"
	"strconv"
	"strings"
	"usbsentinel/internal/rule"
)

// ruleEntry is one rule of USBGuard's rule set. The raw text is kept because
// parsing drops the values of keywords the parser does not model; custom rules
// are shown and re-appended from raw, never from parsed.String().
type ruleEntry struct {
	id         RuleID
	raw        string
	ok         bool      // raw parsed
	parsed     rule.Rule // zero when !ok
	modelled   rule.Rule // parsed without its unsupported keywords
	onlyLabels bool      // the unsupported keywords are labels, which never affect matching
	kind       rule.Kind // custom when !ok
}

const syntheticKeyPrefix = "rule\x00"

func parseRule(r RawRule) ruleEntry {
	e := ruleEntry{id: r.ID, raw: r.Rule, kind: rule.KindCustom}

	p, err := rule.Parse(r.Rule)
	if err != nil {
		return e
	}

	e.ok, e.parsed, e.kind = true, p, p.Kind()
	e.modelled = p
	e.modelled.Unsupported = nil
	e.onlyLabels = !slices.ContainsFunc(p.Unsupported, func(k string) bool { return k != "label" })

	return e
}

// coverage refines rule.Evaluate with what the core can know for sure: the
// keywords the parser does not model only narrow a rule, so a rule whose
// modelled part does not match cannot match; and label takes no part in
// matching at all. A rule that cannot be parsed might match anything.
func (e *ruleEntry) coverage(dev rule.Rule) rule.Coverage { return e.cover(dev, false) }

// cover is coverage; with anyParent set the rule's parent-hash and via-port
// are not checked, as in USBGuard's upsert (RulePrivate::appliesTo with
// parent_insensitive).
func (e *ruleEntry) cover(dev rule.Rule, anyParent bool) rule.Coverage {
	if !e.ok {
		return rule.CoverUnknown
	}

	r := e.modelled
	if anyParent {
		r.ParentHash, r.ViaPort = nil, nil
	}

	c := rule.Evaluate(r, dev)
	if c == rule.CoverYes && !e.onlyLabels {
		return rule.CoverUnknown
	}

	return c
}

// setRules replaces the rule set with a listRules result.
func (m *Machine) setRules(raw []RawRule) {
	same := slices.EqualFunc(m.rules, raw, func(e ruleEntry, r RawRule) bool { return e.id == r.ID && e.raw == r.Rule })
	if same {
		return
	}

	m.rules = make([]ruleEntry, 0, len(raw))
	m.ruleIndex = make(map[RuleID]int, len(raw))

	for i, r := range raw {
		m.rules = append(m.rules, parseRule(r))
		if _, dup := m.ruleIndex[r.ID]; !dup {
			m.ruleIndex[r.ID] = i
		}
	}

	m.touch()
}

// firstMatch returns the first rule in USBGuard's order that matches the
// device described by dev, or may match it (rule.CoverUnknown). Controller
// rules count: `allow id 1d6b:*` also matches a Linux USB gadget.
func (m *Machine) firstMatch(dev rule.Rule) (*ruleEntry, rule.Coverage) {
	for i := range m.rules {
		e := &m.rules[i]
		if c := e.coverage(dev); c != rule.CoverNo {
			return e, c
		}
	}

	return nil, rule.CoverNo
}

// decide is a mode's decision: the first matching rule's target, "custom"
// when that rule is a custom or controller rule (hidden, never removed) or
// may match, "allowed-once" for the connected mode allowed without a rule,
// "asks" otherwise.
func (m *Machine) decide(dev rule.Rule, allowedNow bool) (Decision, RuleID) {
	e, c := m.firstMatch(dev)

	switch {
	case e == nil && allowedNow:
		return DecisionAllowedOnce, 0
	case e == nil:
		return DecisionAsks, 0
	case c == rule.CoverUnknown || e.kind == rule.KindCustom || e.kind == rule.KindController:
		return DecisionCustom, e.id
	case e.parsed.Target == rule.TargetAllow:
		return DecisionAlwaysAllowed, e.id
	}

	return DecisionAlwaysBlocked, e.id
}

// syncGovernance works out what governs d when no rule id is known (startup,
// resync, insert before its policy event): the first matching rule if its
// target agrees with the device's, else a one-off decision; no rule at all
// means the implicit policy for a blocked device. A rule the core cannot
// evaluate is passed over when its target is the other one: matching or
// not, it did not give the device the target it has.
func (m *Machine) syncGovernance(d *device) governance {
	for i := range m.rules {
		e := &m.rules[i]

		c := e.coverage(d.parsed)
		if c == rule.CoverNo {
			continue
		}

		t := e.target()
		agrees := (t == rule.TargetAllow) == d.allowed()

		switch {
		case c == rule.CoverUnknown && t != "" && !agrees:
			continue
		case c == rule.CoverUnknown:
			return governance{src: govUnknown}
		case agrees:
			return governance{src: govRule, rule: e.id}
		}

		return governance{src: govOnce}
	}

	if d.allowed() {
		return governance{src: govOnce}
	}

	return governance{src: govImplicit}
}

// target is the rule's target; for a rule the parser cannot read, the word
// its text starts with when that is a target, else "".
func (e *ruleEntry) target() rule.Target {
	if e.ok {
		return e.parsed.Target
	}

	w, _, _ := strings.Cut(e.raw, " ")

	switch t := rule.Target(w); t {
	case rule.TargetAllow, rule.TargetBlock, rule.TargetReject:
		return t
	}

	return ""
}

// governedBy resolves a device's governance against the current rule set: a
// rule that is gone leaves the device allowed or blocked once.
func (m *Machine) governedBy(d *device) GovernedBy {
	switch d.gov.src {
	case govImplicit:
		return GovernedBy{Kind: GovImplicit}
	case govUnknown:
		return GovernedBy{Kind: GovUnknown}
	case govRule:
		if i, ok := m.ruleIndex[d.gov.rule]; ok {
			return GovernedBy{Kind: governanceKind(m.rules[i].kind), RuleID: d.gov.rule}
		}
	case govOnce:
	}

	return GovernedBy{Kind: GovOnce}
}

func governanceKind(k rule.Kind) GovernanceKind {
	switch k {
	case rule.KindMode:
		return GovMode
	case rule.KindDevice:
		return GovDevice
	case rule.KindController, rule.KindCustom:
	}

	return GovCustom
}

// ruleKey is the physical device a rule is listed under: the vendor and serial
// it names; for a serial-less mode rule the present or remembered device with
// that hash; otherwise a card of its own.
func (e *ruleEntry) ruleKey(byHash map[string]Key) Key {
	p := e.parsed

	switch {
	case !e.ok:
	case e.kind == rule.KindMode && deref(p.Serial) == "":
		if k, ok := byHash[deref(p.Hash)]; ok {
			return k
		}
	case p.ID != nil && p.ID.Vendor != anyField && deref(p.Serial) != "":
		return physicalKey(p.ID.Vendor, *p.Serial, "", "")
	}

	return Key(syntheticKeyPrefix + strconv.FormatUint(uint64(e.id), 10))
}
