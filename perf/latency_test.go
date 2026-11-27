// SPDX-License-Identifier: GPL-2.0-or-later

//go:build perf

package perf

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
	"usbsentinel/internal/core"
	"usbsentinel/internal/testbus"

	"github.com/godbus/dbus/v5"
)

// Latency budgets (docs/performance.md).
const (
	isolatedSignals = 1000
	isolatedSpacing = 100 * time.Millisecond
	maxIsolatedP50  = 3 * time.Millisecond
	maxIsolatedP99  = 10 * time.Millisecond

	bursts        = 40
	burstSignals  = 50
	burstSpacing  = 300 * time.Millisecond // quiet between bursts: several coalescing windows
	maxBurstFirst = 10 * time.Millisecond  // the first publish after a burst starts
	maxBurstLast  = 60 * time.Millisecond  // the burst's final state, after its last signal

	commands      = 500
	maxCommandP99 = 10 * time.Millisecond

	applyMember = "org.usbguard.Devices1.applyDevicePolicy"
	hubHash     = "SHViSHViSHViSHViSHViSHViSHViSHViSHViSHViMDA="
)

// latencyDevice is device i of the latency runs, a flash disk with its own
// serial (fictional, design section 13), and the rule that allows it.
func latencyDevice(i int) (device, allow string) {
	attrs := fmt.Sprintf(`id 6c61:%04x serial "LT%05d" name "Latency Disk %d" hash "TGF0ZW5jeQ%05d"`, i, i, i, i)

	return fmt.Sprintf(`block %s parent-hash %q via-port "3-%d" with-interface { 08:06:50 } with-connect-type "hotplug"`, attrs, hubHash, i%8+1),
		"allow " + attrs + " with-interface { 08:06:50 }"
}

// bench is the daemon on private buses with a widget attached that records
// every snapshot, and n devices plugged in before it started.
type bench struct {
	sys    string
	ug     *testbus.FakeUsbGuard
	sysMon *testbus.Monitor
	widget *dbus.Conn
	rec    *recorder
	d      *daemon
	ids    []uint32
}

// newBench plugs in n devices, allowed by their rules when allowed is set,
// starts the daemon and waits until it shows them all and has gone quiet.
func newBench(t *testing.T, n int, allowed bool) *bench {
	t.Helper()

	sys, sess := testbus.Start(t), testbus.Start(t)
	b := &bench{sys: sys, ug: testbus.NewFakeUsbGuard(t, sys), sysMon: testbus.NewMonitor(t, sys)}
	testbus.NewFakeNotifications(t, sess)
	b.widget = testbus.Connect(t, sess)

	for i := range n {
		device, rule := latencyDevice(i)
		if allowed {
			b.ug.AddRule(rule)
		}

		b.ids = append(b.ids, b.ug.Insert(device))
	}

	// Recording first: the match names the bus name, which the daemon
	// takes later.
	b.rec = recordSnapshots(t, b.widget)
	b.d = start(t, sys, sess)
	waitOwner(t, b.widget)
	attach(t, b.widget)

	want := core.StateBlocked
	if allowed {
		want = core.StateAllowed
	}

	if _, _, ok := b.rec.first(0, wait, func(s core.Snapshot) bool { return b.all(s, b.ids, want) }); !ok {
		t.Fatalf("the snapshot never showed the %d devices %s; output:\n%s", n, want, b.d.stderr)
	}

	b.quiet(t)

	return b
}

// all reports whether s shows every device of ids in state, and no command
// under way.
func (b *bench) all(s core.Snapshot, ids []uint32, state core.DeviceState) bool {
	st := states(s)

	for _, id := range ids {
		if st[core.DeviceID(id)] != state {
			return false
		}
	}

	return s.Busy == nil
}

// quiet waits until no PropertiesChanged came for a few coalescing windows,
// so that what follows starts from a daemon at rest.
func (b *bench) quiet(t *testing.T) {
	t.Helper()

	still := 4 * core.DefaultConfig().CoalesceDelay

	if !testbus.WaitUntil(wait, func() bool {
		seen := b.rec.from(0)

		return len(seen) > 0 && time.Since(seen[len(seen)-1].at) > still
	}) {
		t.Fatalf("PropertiesChanged never stopped; output:\n%s", b.d.stderr)
	}
}

// retarget makes the fake retarget device id, not permanently: one
// DevicePolicyChanged.
func (b *bench) retarget(t *testing.T, id uint32, state core.DeviceState) {
	t.Helper()

	target := testbus.TargetBlock
	if state == core.StateAllowed {
		target = testbus.TargetAllow
	}

	if _, err := b.ug.Apply(id, target, false); err != nil {
		t.Fatalf("Apply(%d): %v", id, err)
	}
}

// flip is the other state.
func flip(s core.DeviceState) core.DeviceState {
	if s == core.StateAllowed {
		return core.StateBlocked
	}

	return core.StateAllowed
}

// percentile is the nearest-rank p-th percentile of sorted.
func percentile(sorted []time.Duration, p float64) time.Duration {
	i := int(math.Ceil(p/100*float64(len(sorted)))) - 1

	return sorted[min(max(i, 0), len(sorted)-1)]
}

// distribution summarises latencies; it sorts a copy, so callers sort for
// themselves before reading percentiles or the maximum.
func distribution(lat []time.Duration) string {
	lat = slices.Sorted(slices.Values(lat))

	var sum time.Duration
	for _, l := range lat {
		sum += l
	}

	var b strings.Builder

	fmt.Fprintf(&b, "n=%d min=%s", len(lat), lat[0])

	for _, p := range []float64{50, 90, 95, 99, 99.9} {
		fmt.Fprintf(&b, " p%g=%s", p, percentile(lat, p))
	}

	fmt.Fprintf(&b, " max=%s mean=%s", lat[len(lat)-1], sum/time.Duration(len(lat)))

	return b.String()
}

// TestSignalToPropertiesChangedLatency times the built daemon on its way
// from a USBGuard signal to the widget's PropertiesChanged, alone and in
// bursts, and from a widget's AllowOnce to USBGuard's applyDevicePolicy
// (docs/performance.md). Every percentile goes to the log, with
// the load average: on a busy machine the times grow.
func TestSignalToPropertiesChangedLatency(t *testing.T) { //nolint:paralleltest // measures one process at a time
	t.Run("isolated signals", isolatedLatency) //nolint:paralleltest // likewise
	t.Run("bursts", burstLatency)              //nolint:paralleltest // likewise
	t.Run("AllowOnce", commandLatency)         //nolint:paralleltest // likewise
}

// isolatedLatency: one signal every isolatedSpacing, each the first change
// after a quiet period, so published at once (leading edge). Timed from just
// before the fake emits it to the first PropertiesChanged that shows it.
// For comparison, a plain client on the system bus times the same signal:
// that one bus hop is about when the daemon has it.
func isolatedLatency(t *testing.T) {
	const devices = 10

	b := newBench(t, devices, true)
	hop := record(t, testbus.Connect(t, b.sys), "org.usbguard.Devices1.DevicePolicyChanged",
		dbus.WithMatchSender("org.usbguard1"), dbus.WithMatchInterface("org.usbguard.Devices1"), dbus.WithMatchMember("DevicePolicyChanged"))
	state := map[uint32]core.DeviceState{}

	for _, id := range b.ids {
		state[id] = core.StateAllowed
	}

	load := loadAvg()
	lat := make([]time.Duration, 0, isolatedSignals)
	bus := make([]time.Duration, 0, isolatedSignals)  // the fake to a client on the system bus
	rest := make([]time.Duration, 0, isolatedSignals) // from there to PropertiesChanged
	tick := time.NewTicker(isolatedSpacing)

	defer tick.Stop()

	for i := range isolatedSignals {
		<-tick.C

		id := b.ids[i%devices]
		state[id] = flip(state[id])
		from, hopFrom := b.rec.count(), hop.count()
		sent := time.Now()

		b.retarget(t, id, state[id])

		got, _, ok := b.rec.first(from, wait, func(s core.Snapshot) bool { return states(s)[core.DeviceID(id)] == state[id] })
		if !ok {
			t.Fatalf("signal %d: no PropertiesChanged showed device %d %s; output:\n%s", i, id, state[id], b.d.stderr)
		}

		if !testbus.WaitUntil(wait, func() bool { return hop.count() > hopFrom }) {
			t.Fatalf("signal %d never reached the system bus client", i)
		}

		reached := hop.from(hopFrom)[0].at
		lat, bus, rest = append(lat, got.at.Sub(sent)), append(bus, reached.Sub(sent)), append(rest, got.at.Sub(reached))
	}

	t.Logf("isolated signal -> PropertiesChanged: %s (load average %s before, %s after)", distribution(lat), load, loadAvg())
	t.Logf("of which the fake -> a client on the system bus: %s", distribution(bus))
	t.Logf("and from there -> PropertiesChanged (the daemon, the session bus): %s", distribution(rest))

	slices.Sort(lat)

	if p50, p99 := percentile(lat, 50), percentile(lat, 99); p50 > maxIsolatedP50 || p99 > maxIsolatedP99 {
		t.Errorf("p50 %s, p99 %s; want at most %s and %s", p50, p99, maxIsolatedP50, maxIsolatedP99)
	}
}

// burstLatency: bursts of burstSignals signals as fast as the fake sends
// them, each retargeting another device. The first publish is timed from the
// burst's first signal, the publish of its final state from its last one.
func burstLatency(t *testing.T) {
	b := newBench(t, burstSignals, true)
	state := core.StateAllowed
	load := loadAvg()

	var first, last, length []time.Duration

	tick := time.NewTicker(burstSpacing)

	defer tick.Stop()

	for i := range bursts {
		<-tick.C

		state = flip(state)
		from := b.rec.count()
		began := time.Now()

		for _, id := range b.ids {
			b.retarget(t, id, state)
		}

		ended := time.Now()

		got, at, ok := b.rec.first(from, wait, func(s core.Snapshot) bool { return states(s)[core.DeviceID(b.ids[0])] == state })
		if !ok {
			t.Fatalf("burst %d: no PropertiesChanged after its first signal; output:\n%s", i, b.d.stderr)
		}

		final, _, ok := b.rec.first(at, wait, func(s core.Snapshot) bool {
			st := states(s)

			for _, id := range b.ids {
				if st[core.DeviceID(id)] != state {
					return false
				}
			}

			return true
		})
		if !ok {
			t.Fatalf("burst %d: no PropertiesChanged showed its final state; output:\n%s", i, b.d.stderr)
		}

		first, last, length = append(first, got.at.Sub(began)), append(last, final.at.Sub(ended)), append(length, ended.Sub(began))
	}

	t.Logf("burst of %d: sent in %s", burstSignals, distribution(length))
	t.Logf("burst of %d: first signal -> first PropertiesChanged: %s", burstSignals, distribution(first))
	t.Logf("burst of %d: last signal -> PropertiesChanged of the final state: %s (load average %s before, %s after)",
		burstSignals, distribution(last), load, loadAvg())

	slices.Sort(first)
	slices.Sort(last)

	if worst := first[len(first)-1]; worst > maxBurstFirst {
		t.Errorf("first publish up to %s after a burst began, want at most %s", worst, maxBurstFirst)
	}

	if worst := last[len(last)-1]; worst > maxBurstLast {
		t.Errorf("final state published up to %s after a burst ended, want at most %s", worst, maxBurstLast)
	}
}

// commandLatency: the widget calls AllowOnce for a blocked device; timed
// from just before the call to the moment the bus routes applyDevicePolicy
// to the fake (testbus.Monitor.CallTimes). Each call starts with the device
// blocked again and the daemon idle.
func commandLatency(t *testing.T) {
	const devices = 4

	b := newBench(t, devices, false)
	load := loadAvg()
	lat := make([]time.Duration, 0, commands)

	for i := range commands {
		id := b.ids[i%devices]
		n := len(b.sysMon.Calls(applyMember))
		from := b.rec.count()
		sent := time.Now()

		var req uint32
		if err := call(b.widget, "AllowOnce", id).Store(&req); err != nil {
			t.Fatalf("AllowOnce(%d): %v", id, err)
		}

		if len(b.sysMon.WaitCalls(applyMember, n+1)) != n+1 {
			t.Fatalf("command %d: applyDevicePolicy never reached the fake; output:\n%s", i, b.d.stderr)
		}

		lat = append(lat, b.sysMon.CallTimes(applyMember)[n].Sub(sent))

		if _, _, ok := b.rec.first(from, wait, func(s core.Snapshot) bool {
			return b.all(s, []uint32{id}, core.StateAllowed) && slices.ContainsFunc(s.Results, func(r core.Result) bool { return r.Request == core.RequestID(req) })
		}); !ok {
			t.Fatalf("command %d: device %d never showed allowed with the request done; output:\n%s", i, id, b.d.stderr)
		}

		from = b.rec.count()
		b.retarget(t, id, core.StateBlocked)

		if _, _, ok := b.rec.first(from, wait, func(s core.Snapshot) bool { return b.all(s, []uint32{id}, core.StateBlocked) }); !ok {
			t.Fatalf("command %d: device %d never showed blocked again; output:\n%s", i, id, b.d.stderr)
		}
	}

	t.Logf("AllowOnce -> applyDevicePolicy: %s (load average %s before, %s after)", distribution(lat), load, loadAvg())

	slices.Sort(lat)

	if p99 := percentile(lat, 99); p99 > maxCommandP99 {
		t.Errorf("p99 %s, want at most %s", p99, maxCommandP99)
	}
}
