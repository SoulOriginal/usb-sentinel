// SPDX-License-Identifier: GPL-2.0-or-later

package classify

import "testing"

func BenchmarkClassify(b *testing.B) {
	ifaces := ifs("08:06:50", "06:01:01", "02:06:00", "0a:00:00", "03:01:01", "03:01:02")

	b.ReportAllocs()

	for b.Loop() {
		_ = Classify(ifaces)
	}
}

// Budgets are the first measured value plus two (5, 10 and 15 allocations).
// Not parallel: testing.AllocsPerRun panics inside parallel tests.
func TestClassifyAllocs(t *testing.T) { //nolint:paralleltest // AllocsPerRun panics in parallel tests
	tests := []struct {
		name   string
		codes  []string
		budget float64
	}{
		{"nimbus tethering", []string{"02:0d:00", "0a:00:01", "0a:00:01"}, 7},
		{"receiver", []string{"03:01:02", "03:01:01", "03:00:00"}, 12},
		{"six interfaces", []string{"08:06:50", "06:01:01", "02:06:00", "0a:00:00", "03:01:01", "03:01:02"}, 17},
	}

	for _, tt := range tests { //nolint:paralleltest // AllocsPerRun panics in parallel tests
		t.Run(tt.name, func(t *testing.T) {
			ifaces := ifs(tt.codes...)
			got := testing.AllocsPerRun(100, func() { _ = Classify(ifaces) })

			t.Logf("allocs: %v", got)

			if got > tt.budget {
				t.Fatalf("Classify allocs = %v, budget %v", got, tt.budget)
			}
		})
	}
}
