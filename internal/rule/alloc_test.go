// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import "testing"

// Budgets are the first measured value plus two (13, 12 and 8 allocations).
// Not parallel: testing.AllocsPerRun panics inside parallel tests.
func TestParseAllocs(t *testing.T) { //nolint:paralleltest // AllocsPerRun panics in parallel tests
	tests := []struct {
		name   string
		text   string
		budget float64
	}{
		{"typical", typicalRule, 15},
		{"16 interfaces", sixteenIfaces(), 14},
		{"worst escapes", worstEscapes(), 10},
	}

	for _, tt := range tests { //nolint:paralleltest // AllocsPerRun panics in parallel tests
		t.Run(tt.name, func(t *testing.T) {
			got := testing.AllocsPerRun(100, func() {
				if _, err := Parse(tt.text); err != nil {
					t.Fatal(err)
				}
			})

			t.Logf("allocs: %v", got)

			if got > tt.budget {
				t.Fatalf("Parse allocs = %v, budget %v", got, tt.budget)
			}
		})
	}
}

// The builders' checks on the snapshot and history paths: CheckWholeDeviceAllow
// allocates nothing, PortlessText no more than String (two allocations).
func TestBuilderAllocs(t *testing.T) { //nolint:paralleltest // AllocsPerRun panics in parallel tests
	dev, err := Parse(typicalRule)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		f      func()
		budget float64
	}{
		{"CheckWholeDeviceAllow", func() { _ = CheckWholeDeviceAllow(dev) }, 0},
		{"PortlessText", func() { _ = PortlessText(dev, TargetBlock) }, 2},
	}

	for _, tt := range tests { //nolint:paralleltest // AllocsPerRun panics in parallel tests
		t.Run(tt.name, func(t *testing.T) {
			got := testing.AllocsPerRun(100, tt.f)

			t.Logf("allocs: %v", got)

			if got > tt.budget {
				t.Fatalf("%s allocs = %v, budget %v", tt.name, got, tt.budget)
			}
		})
	}
}
