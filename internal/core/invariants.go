// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"fmt"
	"slices"
	"time"
	"usbsentinel/internal/rule"
)

// ErrInvariant marks a broken internal invariant found by CheckInvariants.
var ErrInvariant = errors.New("core invariant violated")

func violation(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvariant, fmt.Sprintf(format, args...))
}

// CheckInvariants verifies the machine's internal consistency at time now. It
// is for tests (the soak test calls it after every event); the errors wrap
// ErrInvariant.
func (m *Machine) CheckInvariants(now time.Time) error {
	return errors.Join(m.checkDevices(), m.checkRules(), m.checkHistory(now.Unix()), m.checkActivity(), m.checkPrompts())
}

// checkDevices: every present device is filed under its own id and a key no
// other present device has; controllers are never tracked.
func (m *Machine) checkDevices() error {
	if len(m.keys) != len(m.devices) {
		return violation("%d keys for %d devices", len(m.keys), len(m.devices))
	}

	for id, d := range m.devices {
		k, ok := m.keys[d.key]

		switch {
		case d.id != id:
			return violation("device %d filed under id %d", d.id, id)
		case !ok || k != id:
			return violation("key %q of device %d indexed as %d", d.key, id, k)
		case rule.IsRootPort(d.port):
			return violation("controller %d tracked", id)
		}
	}

	return nil
}

// checkRules: the rule index names each listed rule id's first position.
func (m *Machine) checkRules() error {
	for id, i := range m.ruleIndex {
		if i < 0 || i >= len(m.rules) || m.rules[i].id != id {
			return violation("rule index maps %d to position %d", id, i)
		}
	}

	for i, e := range m.rules {
		if j, ok := m.ruleIndex[e.id]; !ok || j > i {
			return violation("rule %d at %d not indexed", e.id, i)
		}
	}

	return nil
}

// checkHistory: within its bounds, indexed, nothing seen after now, no
// built-in device.
func (m *Machine) checkHistory(now int64) error {
	h := &m.hist
	if len(h.devices) > max(h.maxDevices, 0) || len(h.byKey) != len(h.devices) {
		return violation("history holds %d devices, %d indexed, limit %d", len(h.devices), len(h.byKey), h.maxDevices)
	}

	for _, d := range h.devices {
		id, present := m.keys[d.key]

		switch {
		case h.byKey[d.key] != d:
			return violation("history device %q not indexed", d.key)
		case len(d.modes) > h.maxModes:
			return violation("history device %q has %d modes, limit %d", d.key, len(d.modes), h.maxModes)
		case d.lastSeen > now:
			return violation("history device %q seen after now", d.key)
		case present && m.devices[id].builtin:
			return violation("built-in device %q in history", d.key)
		}

		for _, md := range d.modes {
			if md.lastSeen > now {
				return violation("mode %q of %q seen after now", md.ref, d.key)
			}
		}
	}

	return nil
}

// checkActivity: no more entries than ActivityLimit.
func (m *Machine) checkActivity() error {
	if len(m.activity) > max(m.cfg.ActivityLimit, 0) {
		return violation("%d activity entries, limit %d", len(m.activity), m.cfg.ActivityLimit)
	}

	return nil
}

// checkPrompts: one prompt per key; a pending prompt's device is present
// under the prompt's key; a lingering prompt is held by a removal or an
// arrival; every removal's prompt is queued; no two notifications share an id;
// no more outcomes than OutcomesLimit.
func (m *Machine) checkPrompts() error {
	keys := make(map[Key]bool, len(m.prompts))
	ids := make(map[uint32]bool, len(m.prompts))

	for _, p := range m.prompts {
		d := m.devices[p.device]

		switch {
		case keys[p.key]:
			return violation("two prompts for key %q", p.key)
		case p.n.id != 0 && ids[p.n.id]:
			return violation("two prompts with notification %d", p.n.id)
		case p.lingering && m.holderOf(p) == nil:
			return violation("lingering prompt %q held by nothing", p.key)
		case !p.lingering && (d == nil || d.key != p.key):
			return violation("prompt %q about device %d, which is not present under that key", p.key, p.device)
		}

		keys[p.key], ids[p.n.id] = true, p.n.id != 0
	}

	for _, r := range m.removals {
		if r.prompt != nil && !slices.Contains(m.prompts, r.prompt) {
			return violation("removal of %q holds a prompt that is not queued", r.dev.key)
		}
	}

	if len(m.outcomes) > max(m.cfg.OutcomesLimit, 0) {
		return violation("%d outcomes, limit %d", len(m.outcomes), m.cfg.OutcomesLimit)
	}

	return nil
}
