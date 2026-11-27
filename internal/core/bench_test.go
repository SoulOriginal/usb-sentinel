// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"encoding/json"
	"testing"
)

// benchMachine returns a synced machine with n connected, blocked devices
// (each with a prompt).
func benchMachine(tb testing.TB, n int) *Machine {
	tb.Helper()

	m := New(DefaultConfig(), History{}, t0)
	m.Handle(UsbGuardUp{}, t0)

	s := &soak{rules: map[soakRuleKey]string{}}
	for i := range n {
		m.Handle(DeviceInserted{ID: DeviceID(100 + i), Rule: s.deviceRule(i, i%len(soakModes), "block")}, t0)
	}

	return m
}

func BenchmarkHandleInsert(b *testing.B) {
	m := benchMachine(b, 20)
	s := &soak{rules: map[soakRuleKey]string{}}
	text := s.deviceRule(500, 0, "block")
	id := DeviceID(9000)

	for b.Loop() {
		m.Handle(DeviceInserted{ID: id, Rule: text}, t0)
		m.Handle(DeviceRemoved{ID: id}, t0)
	}
}

func BenchmarkHandleModeSwitch(b *testing.B) {
	m := benchMachine(b, 20)
	s := &soak{rules: map[soakRuleKey]string{}}
	texts := [2]string{s.deviceRule(500, 0, "block"), s.deviceRule(500, 1, "block")}
	id := DeviceID(9000)
	m.Handle(DeviceInserted{ID: id, Rule: texts[0]}, t0)

	i := 0

	for b.Loop() {
		m.Handle(DeviceRemoved{ID: id}, t0)

		id++
		i++

		m.Handle(DeviceInserted{ID: id, Rule: texts[i%2]}, t0)
	}
}

func benchSnapshot(b *testing.B, n int) {
	b.Helper()

	m := benchMachine(b, n)

	for b.Loop() {
		if _, err := json.Marshal(m.Snapshot(t0)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSnapshot10(b *testing.B) { benchSnapshot(b, 10) }

func BenchmarkSnapshot100(b *testing.B) { benchSnapshot(b, 100) }

func BenchmarkSnapshot1000(b *testing.B) { benchSnapshot(b, 1000) }
