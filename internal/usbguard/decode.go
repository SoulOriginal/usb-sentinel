// SPDX-License-Identifier: GPL-2.0-or-later

package usbguard

import (
	"slices"
	"usbsentinel/internal/core"
	"usbsentinel/internal/rule"

	"github.com/godbus/dbus/v5"
)

// USBGuard presence events (design section 3).
const (
	eventPresent uint32 = iota
	eventInsert
	eventUpdate
	eventRemove
)

// targets maps USBGuard's target numbers (Allow 0, Block 1, Reject 2).
var targets = [...]rule.Target{rule.TargetAllow, rule.TargetBlock, rule.TargetReject}

// nTargets is a constant: len of an array.
const nTargets = uint32(len(targets))

// Decode turns one of USBGuard's three device signals into a core event. It
// returns false for other signals, bodies of another shape, unknown targets
// or events, and for event Present: devices present at a (re)start are
// covered by listDevices. Decode looks at the signal alone; the caller checks
// that the sender is the current owner of org.usbguard1.
func Decode(sig *dbus.Signal) (core.Event, bool) {
	if sig.Path != devicesPath {
		return nil, false
	}

	b := body{vals: sig.Body, ok: true}

	switch sig.Name {
	case presenceChanged: // uuusa{ss}
		id, event, _, text := b.u(), b.u(), b.u(), b.s()
		if b.attributes(); !b.done() {
			return nil, false
		}

		return presence(id, event, text)
	case policyApplied: // uusua{ss}
		id, target, text, ruleID := b.u(), b.u(), b.s(), b.u()
		if b.attributes(); !b.done() || target >= nTargets {
			return nil, false
		}

		return core.PolicyApplied{ID: core.DeviceID(id), Target: targets[target], Rule: text, RuleID: core.RuleID(ruleID)}, true
	case policyChanged: // uuusua{ss}
		id, old, target, text, ruleID := b.u(), b.u(), b.u(), b.s(), b.u()
		if b.attributes(); !b.done() || old >= nTargets || target >= nTargets {
			return nil, false
		}

		return core.PolicyChanged{
			ID: core.DeviceID(id), Old: targets[old], New: targets[target], Rule: text, RuleID: core.RuleID(ruleID),
		}, true
	}

	return nil, false
}

// body reads a signal body value by value. godbus decodes each D-Bus type
// to one Go type (u to uint32, s to string, a{ss} to map[string]string), so
// a body read to its end with every type assertion holding has exactly the
// signature read: a uint32 where a string belongs fails, as does an a{sv}.
// This replaces dbus.SignatureOf plus dbus.Store, whose reflection made 33
// allocations (3.2 µs) per signal of the signal storm (docs/performance.md).
type body struct {
	vals []any
	ok   bool // every value read so far had the type read
}

func (b *body) next() any {
	if len(b.vals) == 0 {
		b.ok = false

		return nil
	}

	v := b.vals[0]
	b.vals = b.vals[1:]

	return v
}

func (b *body) u() uint32 {
	v, ok := b.next().(uint32)
	b.ok = b.ok && ok

	return v
}

func (b *body) s() string {
	v, ok := b.next().(string)
	b.ok = b.ok && ok

	return v
}

// attributes reads the device attributes, an a{ss}. Decode does not need
// their values: the rule text carries the same.
func (b *body) attributes() {
	_, ok := b.next().(map[string]string)
	b.ok = b.ok && ok
}

// done reports whether the whole body was read and had the types read.
func (b *body) done() bool { return b.ok && len(b.vals) == 0 }

// presence maps DevicePresenceChanged's event to a core event.
func presence(id, event uint32, text string) (core.Event, bool) {
	switch event {
	case eventInsert:
		return core.DeviceInserted{ID: core.DeviceID(id), Rule: text}, true
	case eventUpdate:
		return core.DeviceUpdated{ID: core.DeviceID(id), Rule: text}, true
	case eventRemove:
		return core.DeviceRemoved{ID: core.DeviceID(id)}, true
	}

	return nil, false
}

// targetCode is the USBGuard number of t.
func targetCode(t rule.Target) (uint32, bool) {
	i := slices.Index(targets[:], t)

	return uint32(i), i >= 0 //nolint:gosec // index of a 3-element slice or -1, checked
}
