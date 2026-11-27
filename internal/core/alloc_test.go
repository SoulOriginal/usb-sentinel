// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"encoding/json"
	"testing"
)

// Allocation budgets: the measurement after the profiling pass (2026-11-25,
// go 1.27; before it 45, 157 and 1471, docs/performance.md) plus 20 %.
// testing.AllocsPerRun counts allocations, not time, so the numbers do not
// depend on machine load. Race builds allocate differently and are skipped.
const (
	allocBaseInsertRemove = 26
	allocBaseSnapshot10   = 52
	allocBaseSnapshot100  = 385
)

func budget(base float64) float64 { return base * 1.2 }

// AllocsPerRun must not run beside parallel tests, so these are serial.
func TestHandleAllocs(t *testing.T) { //nolint:paralleltest // AllocsPerRun
	if raceEnabled {
		t.Skip("allocation counts differ under the race detector")
	}

	m := benchMachine(t, 20)
	s := &soak{rules: map[soakRuleKey]string{}}
	text := s.deviceRule(500, 0, "block")

	got := testing.AllocsPerRun(200, func() {
		m.Handle(DeviceInserted{ID: 9000, Rule: text}, t0)
		m.Handle(DeviceRemoved{ID: 9000}, t0)
	})

	t.Logf("insert+remove: %v allocs", got)

	if got > budget(allocBaseInsertRemove) {
		t.Fatalf("insert+remove: %v allocs, budget %v", got, budget(allocBaseInsertRemove))
	}
}

func TestSnapshotAllocs(t *testing.T) { //nolint:paralleltest // AllocsPerRun
	if raceEnabled {
		t.Skip("allocation counts differ under the race detector")
	}

	for _, tc := range []struct { //nolint:paralleltest // AllocsPerRun
		name string
		n    int
		base float64
	}{
		{"10 devices", 10, allocBaseSnapshot10},
		{"100 devices", 100, allocBaseSnapshot100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := benchMachine(t, tc.n)

			got := testing.AllocsPerRun(20, func() {
				if _, err := json.Marshal(m.Snapshot(t0)); err != nil {
					t.Fatal(err)
				}
			})

			t.Logf("%v allocs", got)

			if got > budget(tc.base) {
				t.Fatalf("%v allocs, budget %v", got, budget(tc.base))
			}
		})
	}
}
