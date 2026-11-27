// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"testing"
)

func TestCheckInvariants(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		inject func(m *Machine)
	}{
		{"two present devices share a key", func(m *Machine) { m.devices[12].key = m.devices[27].key }},
		{"key index names a missing device", func(m *Machine) { m.keys["nobody"] = 999 }},
		{"key index lacks a device", func(m *Machine) { delete(m.keys, m.devices[27].key) }},
		{"device filed under another id", func(m *Machine) { m.devices[12].id = 13 }},
		{"controller tracked", func(m *Machine) {
			d := *m.devices[12]
			d.id, d.key, d.vendorID, d.port = 60, "1d6b\x00x", "1d6b", "usb3"
			m.devices[60], m.keys[d.key] = &d, 60
		}},
		{"history over the device limit", func(m *Machine) {
			for n := range 64 {
				m.hist.add(&histDevice{key: stickKey(n)})
			}
		}},
		{"history over the mode limit", func(m *Machine) {
			d := m.hist.byKey[keyPhone]
			for range 15 {
				d.modes = append(d.modes, &histMode{hash: "h"})
			}
		}},
		{"history key twice", func(m *Machine) { m.hist.devices = append(m.hist.devices, m.hist.devices[0]) }},
		{"history index lacks a device", func(m *Machine) { delete(m.hist.byKey, keyPhone) }},
		{"history index names another device", func(m *Machine) { m.hist.byKey[keyPhone] = &histDevice{key: keyPhone} }},
		{"history from the future", func(m *Machine) { m.hist.byKey[keyPhone].lastSeen = at(99).Unix() }},
		{"mode from the future", func(m *Machine) { m.hist.byKey[keyPhone].modes[0].lastSeen = at(99).Unix() }},
		{"built-in device in history", func(m *Machine) { m.hist.add(&histDevice{key: keyCamera}) }},
		{"activity over the limit", func(m *Machine) {
			for range 51 {
				m.activity = append(m.activity, ActivityEntry{})
			}
		}},
		{"rule index names a missing rule", func(m *Machine) { m.ruleIndex[99] = 0 }},
		{"rule index points past the rules", func(m *Machine) { m.ruleIndex[7] = 99 }},
		{"rule index lacks a rule", func(m *Machine) { delete(m.ruleIndex, 7) }},
		{"two prompts for one key", func(m *Machine) { m.prompts = append(m.prompts, &prompt{key: keyPhone, device: 27}) }},
		{"two prompts with one notification", func(m *Machine) {
			m.prompts[0].n.id = 5
			m.prompts = append(m.prompts, &prompt{key: keyRecv, device: 12, n: notice{id: 5}})
		}},
		{"lingering prompt held by nothing", func(m *Machine) { m.prompts[0].lingering = true }},
		{"prompt about an absent device", func(m *Machine) { m.prompts[0].device = 99 }},
		{"prompt under another key", func(m *Machine) { m.prompts[0].key = keyRecv }},
		{"removal holds an unqueued prompt", func(m *Machine) {
			m.removals = append(m.removals, &removal{dev: m.devices[12], prompt: &prompt{key: keyMouse}})
		}},
		{"outcomes over the limit", func(m *Machine) {
			for range 11 {
				m.outcomes = append(m.outcomes, outcome{})
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := started(t)
			tt.inject(m)

			if err := m.CheckInvariants(t0); !errors.Is(err, ErrInvariant) {
				t.Errorf("CheckInvariants = %v, want ErrInvariant", err)
			}
		})
	}
}
