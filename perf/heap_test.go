// SPDX-License-Identifier: GPL-2.0-or-later

//go:build perf

package perf

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"usbsentinel/internal/core"
	"usbsentinel/internal/testbus"
)

// Heap budget under a long run of events (docs/performance.md).
const (
	soakPhase   = 50_000 // signals per phase: measured after 50 000 and after 100 000
	soakDevices = 200
	maxGrowth   = 0.10 // of HeapInuse from the first point to the second
	settleSoak  = 2 * time.Minute
	quietSoak   = time.Second
)

// soakDevice is device i of the soak: a flash disk with its own serial
// (fictional, design section 13). No rule matches it, so USBGuard blocks it
// and the daemon asks about it.
func soakDevice(i int) string {
	return fmt.Sprintf(`block id 5b5b:%04x serial "SK%05d" name "Soak Disk %d" hash "U29haw%05d" parent-hash %q via-port "4-%d" with-interface { 08:06:50 } with-connect-type "hotplug"`,
		i, i, i, i, hubHash, i%8+1)
}

// soaker plugs, unplugs and retargets the soak devices at random, as
// e2e's signal storm does, and remembers what is plugged in.
type soaker struct {
	ug      *testbus.FakeUsbGuard
	rng     *rand.Rand
	present map[int]uint32 // soak device → USBGuard id
	target  map[int]uint32
}

func newSoaker(ug *testbus.FakeUsbGuard) *soaker {
	return &soaker{ug: ug, rng: rand.New(rand.NewPCG(19, 2026)), present: map[int]uint32{}, target: map[int]uint32{}} //nolint:gosec // a reproducible soak, not security
}

// run sends at least n signals as fast as the fake sends them: Insert sends
// two, Remove and Apply one each.
func (s *soaker) run(t *testing.T, n int) {
	t.Helper()

	for sent := 0; sent < n; {
		i := s.rng.IntN(soakDevices)
		id, ok := s.present[i]

		switch {
		case !ok:
			s.present[i], s.target[i] = s.ug.Insert(soakDevice(i)), testbus.TargetBlock
			sent += 2
		case s.rng.IntN(2) == 0:
			s.ug.Remove(id)
			delete(s.present, i)

			sent++
		default:
			s.target[i] = 1 - s.target[i] // allow <-> block
			if _, err := s.ug.Apply(id, s.target[i], false); err != nil {
				t.Fatalf("Apply(%d): %v", id, err)
			}

			sent++
		}
	}
}

// unplugAll removes every device, so each measurement starts from the same
// state: nothing plugged in, every bounded list (activity, outcomes,
// history) full.
func (s *soaker) unplugAll() {
	for i, id := range s.present {
		s.ug.Remove(id)
		delete(s.present, i)
	}
}

// stats is one line of the daemon's --debug-stats output.
type stats struct {
	heapInuse, heapObjects, goroutines uint64
	line                               string
}

var statsRe = regexp.MustCompile(`msg=stats heap_inuse=([0-9]+) heap_alloc=[0-9]+ heap_objects=([0-9]+) .* goroutines=([0-9]+)`)

// dumpStats sends SIGUSR1 and waits for the stats line it makes the daemon
// log (--debug-stats: it collects garbage first).
func (d *daemon) dumpStats(t *testing.T) stats {
	t.Helper()

	before := len(statsRe.FindAllString(d.stderr.String(), -1))

	if err := d.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}

	timeout := time.After(wait)

	for {
		if all := statsRe.FindAllStringSubmatch(d.stderr.String(), -1); len(all) > before {
			m := all[before]
			s := stats{line: strings.TrimSpace(m[0])}
			s.heapInuse, _ = strconv.ParseUint(m[1], 10, 64)
			s.heapObjects, _ = strconv.ParseUint(m[2], 10, 64)
			s.goroutines, _ = strconv.ParseUint(m[3], 10, 64)

			return s
		}

		select {
		case <-d.stderr.changed:
		case <-timeout:
			t.Fatalf("no stats line after SIGUSR1; output:\n%s", d.stderr)
		}
	}
}

// TestHeapStableUnderSoak runs 50 000 and then another 50 000 USBGuard
// signals through the built daemon, unplugs everything after each run and
// waits until it is at rest. HeapInuse after a collection may grow by less
// than maxGrowth from the first point to the second, and the goroutine
// count must not change. The statistics come from the daemon's own
// --debug-stats line on SIGUSR1: no listener, nothing but the log.
func TestHeapStableUnderSoak(t *testing.T) { //nolint:paralleltest // measures one process alone
	sys, sess := testbus.Start(t), testbus.Start(t)
	ug := testbus.NewFakeUsbGuard(t, sys)
	testbus.NewFakeNotifications(t, sess)
	client := testbus.Connect(t, sess)
	rec := recordSnapshots(t, client)
	d := start(t, sys, sess, "--debug-stats")
	waitOwner(t, client)

	if _, _, ok := rec.first(0, wait, func(s core.Snapshot) bool { return s.UsbGuard == core.ServiceUp }); !ok {
		t.Fatalf("USBGuard never showed up; output:\n%s", d.stderr)
	}

	soak := newSoaker(ug)

	var points []stats

	for phase := 1; phase <= 2; phase++ {
		began := time.Now()

		soak.run(t, soakPhase)
		soak.unplugAll()

		from := rec.count()

		// The questions about unplugged devices linger for the grace period.
		if _, _, ok := rec.first(from, settleSoak, func(s core.Snapshot) bool {
			return len(states(s)) == 0 && len(s.Prompts) == 0 && s.Busy == nil
		}); !ok {
			t.Fatalf("phase %d: the daemon never showed nothing plugged in; output:\n%s", phase, d.stderr)
		}

		if !testbus.WaitUntil(settleSoak, func() bool {
			seen := rec.from(0)

			return time.Since(seen[len(seen)-1].at) > quietSoak
		}) {
			t.Fatalf("phase %d: PropertiesChanged never stopped", phase)
		}

		s := d.dumpStats(t)
		rss := status(t, fmt.Sprintf("/proc/%d/status", d.cmd.Process.Pid))

		points = append(points, s)

		t.Logf("after %d signals (phase %d took %s, load average %s): %s; RSS %.1f MB, peak %.1f MB",
			phase*soakPhase, phase, time.Since(began).Round(time.Millisecond), loadAvg(), s.line,
			mb(rss["VmRSS"]<<10), mb(rss["VmHWM"]<<10))
	}

	first, second := points[0], points[1]
	growth := (float64(second.heapInuse) - float64(first.heapInuse)) / float64(first.heapInuse)

	t.Logf("HeapInuse %d -> %d bytes (%+.1f %%), heap objects %d -> %d, goroutines %d -> %d",
		first.heapInuse, second.heapInuse, 100*growth, first.heapObjects, second.heapObjects, first.goroutines, second.goroutines)

	if growth >= maxGrowth {
		t.Errorf("HeapInuse grew %.1f %% from %d to %d signals, want less than %.0f %%", 100*growth, soakPhase, 2*soakPhase, 100*maxGrowth)
	}

	if second.goroutines != first.goroutines {
		t.Errorf("goroutines %d after %d signals, %d after %d; want no change", first.goroutines, soakPhase, second.goroutines, 2*soakPhase)
	}
}
