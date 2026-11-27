// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package e2e

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"usbsentinel/internal/api"
	"usbsentinel/internal/core"
	"usbsentinel/internal/testbus"

	"github.com/godbus/dbus/v5"
)

// Budgets of the signal storm (design section 12, load on the real wiring).
const (
	stormSignals = 10_000
	stormDevices = 200
	// The daemon opens its 50 ms coalescing window when it decides to
	// publish, before it marshals the snapshot and sends the signal, and
	// the client stamps a signal when it is delivered. Both delays vary
	// with the machine's load, so two arrivals can be less than 50 ms
	// apart and a fixed-rate bound with a few milliseconds of jitter
	// flakes. What the rule still guarantees is the count: publishes are
	// at least 50 ms apart at the decision, so a span of length L holds at
	// most L/50 ms + 1 of them (leading edge plus one per window), plus
	// the skew of the first and last signal. coalesceSlack is that skew,
	// in publishes (about 100 ms of marshal and delivery delay). Without
	// coalescing the same storm arrives as hundreds per second, so the
	// bounds still catch a regression.
	coalesceDelay = 50 * time.Millisecond
	coalesceSlack = 2
	maxWindow     = int(time.Second/coalesceDelay) + 1 + coalesceSlack // in any 1 s (both ends inclusive)
	maxRSS        = 20 << 20                                           // bytes
	goroutineTol  = 3                                                  // a method call being answered, a timer firing
	settleBudget  = time.Minute
	// quiet: once consistent, the snapshot must stay so until no
	// PropertiesChanged came for this long.
	quiet = time.Second
)

// stormDevice is storm device i: a flash disk with its own serial, so no two
// are one physical device. No rule matches any, so USBGuard blocks each by
// its implicit policy and the daemon asks about it.
func stormDevice(i int) string {
	return fmt.Sprintf(`block id 5a5a:%04x serial "LD%05d" name "Load Disk %d" hash "TG9hZA%05d" parent-hash %q via-port "2-%d" with-interface { 08:06:50 } with-connect-type "hotplug"`,
		i, i, i, i, hubHash, i%8+1)
}

// changed is one PropertiesChanged as the client received it.
type changed struct {
	at  time.Time
	raw string
}

// recorder keeps every PropertiesChanged of the Snapshot property.
type recorder struct {
	mu    sync.Mutex
	seen  []changed
	added chan struct{}
}

func record(t *testing.T, conn *dbus.Conn) *recorder {
	t.Helper()

	r := &recorder{added: make(chan struct{}, 1)}
	sigs := make(chan *dbus.Signal, 4096)
	conn.Signal(sigs)

	match := []dbus.MatchOption{
		dbus.WithMatchSender(api.BusName), dbus.WithMatchObjectPath(api.ObjectPath),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged"),
	}
	if err := conn.AddMatchSignal(match...); err != nil {
		t.Fatal(err)
	}

	stop, done := make(chan struct{}), make(chan struct{})

	go func() {
		defer close(done)

		for {
			var sig *dbus.Signal

			select {
			case <-stop:
				return
			case got, ok := <-sigs:
				if !ok {
					return
				}

				sig = got
			}

			if sig.Name != "org.freedesktop.DBus.Properties.PropertiesChanged" || len(sig.Body) != 3 {
				continue
			}

			props, _ := sig.Body[1].(map[string]dbus.Variant)
			raw, _ := props["Snapshot"].Value().(string)

			r.mu.Lock()
			r.seen = append(r.seen, changed{time.Now(), raw})
			r.mu.Unlock()

			select {
			case r.added <- struct{}{}:
			default:
			}
		}
	}()

	t.Cleanup(func() {
		conn.RemoveSignal(sigs)
		close(stop)
		<-done
	})

	return r
}

// since returns what arrived at or after from.
func (r *recorder) since(from time.Time) []changed {
	r.mu.Lock()
	defer r.mu.Unlock()

	var out []changed

	for _, c := range r.seen {
		if !c.at.Before(from) {
			out = append(out, c)
		}
	}

	return out
}

// last returns the newest snapshot received.
func (r *recorder) last() (core.Snapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var s core.Snapshot
	if len(r.seen) == 0 || json.Unmarshal([]byte(r.seen[len(r.seen)-1].raw), &s) != nil {
		return core.Snapshot{}, false
	}

	return s, true
}

// waitFor waits up to budget for a received snapshot that satisfies cond.
func (r *recorder) waitFor(budget time.Duration, cond func(core.Snapshot) bool) (core.Snapshot, bool) {
	timeout := time.After(budget)

	for {
		if s, ok := r.last(); ok && cond(s) {
			return s, true
		}

		select {
		case <-r.added:
		case <-timeout:
			s, _ := r.last()

			return s, false
		}
	}
}

// states maps connected devices to "allowed" or "blocked".
func states(s core.Snapshot) map[core.DeviceID]core.DeviceState {
	out := map[core.DeviceID]core.DeviceState{}

	for _, d := range s.Devices {
		if d.Connected != nil {
			out[d.Connected.ID] = d.Connected.State
		}
	}

	return out
}

// truth is the fake's devices as the snapshot should show them.
func truth(devices []testbus.Device) map[core.DeviceID]core.DeviceState {
	out := map[core.DeviceID]core.DeviceState{}

	for _, d := range devices {
		state := core.StateBlocked
		if d.Target == testbus.TargetAllow {
			state = core.StateAllowed
		}

		out[core.DeviceID(d.ID)] = state
	}

	return out
}

// storm plugs, unplugs and retargets the storm devices until n signals went
// out, as fast as the fake can send them: Insert sends two, Remove and Apply
// one each.
func storm(t *testing.T, ug *testbus.FakeUsbGuard, n int) {
	t.Helper()

	rng := rand.New(rand.NewPCG(13, 2026)) //nolint:gosec // a reproducible storm, not security
	present := map[int]uint32{}
	target := map[int]uint32{}

	for sent := 0; sent < n; {
		i := rng.IntN(stormDevices)
		id, ok := present[i]

		switch {
		case !ok:
			present[i], target[i] = ug.Insert(stormDevice(i)), testbus.TargetBlock
			sent += 2
		case rng.IntN(2) == 0:
			ug.Remove(id)
			delete(present, i)

			sent++
		default:
			target[i] = 1 - target[i] // allow <-> block
			if _, err := ug.Apply(id, target[i], false); err != nil {
				t.Fatalf("Apply(%d): %v", id, err)
			}

			sent++
		}
	}
}

// consistent: the snapshot shows every device as the fake has it and asks
// about exactly the blocked ones. No rule matches a storm device, so each
// blocked one needs a decision, whether USBGuard's implicit policy blocked
// it on insert or a retarget did later (design section 7.2).
func consistent(s core.Snapshot, devices map[core.DeviceID]core.DeviceState) bool {
	prompts := make(map[core.DeviceID]bool, len(s.Prompts))
	for _, p := range s.Prompts {
		prompts[p.DeviceID] = true
	}

	blocked := map[core.DeviceID]bool{}

	for id, state := range devices {
		if state == core.StateBlocked {
			blocked[id] = true
		}
	}

	return maps.Equal(states(s), devices) && maps.Equal(prompts, blocked)
}

// busyCount is how many arrivals there are in seen up to until, and how many
// the rule allows for the span between the first and the last of them.
func busyCount(seen []changed, until time.Time) (got, allowed int) {
	var busy []changed

	for _, c := range seen {
		if !c.at.After(until) {
			busy = append(busy, c)
		}
	}

	if len(busy) == 0 {
		return 0, 0
	}

	span := busy[len(busy)-1].at.Sub(busy[0].at)

	return len(busy), int(span/coalesceDelay) + 1 + coalesceSlack
}

// stays waits until no PropertiesChanged came for quiet (up to budget) and
// reports whether every snapshot that arrived after from, and the property
// read at the end, satisfied cond.
func (r *recorder) stays(t *testing.T, conn *dbus.Conn, from time.Time, cond func(core.Snapshot) bool) bool {
	t.Helper()

	timeout := time.After(settleBudget)

	for len(r.since(time.Now().Add(-quiet))) > 0 {
		select {
		case <-time.After(quiet / 10):
		case <-timeout:
			t.Fatal("PropertiesChanged never stopped")
		}
	}

	for _, c := range r.since(from) {
		var s core.Snapshot
		if json.Unmarshal([]byte(c.raw), &s) != nil || !cond(s) {
			return false
		}
	}

	s, ok := snapshot(conn)

	return ok && cond(s)
}

// maxPerSecond is the most arrivals within any one second (both ends inclusive).
func maxPerSecond(seen []changed) int {
	most := 0

	for i := range seen {
		n := 0
		for j := i; j < len(seen) && seen[j].at.Sub(seen[i].at) <= time.Second; j++ {
			n++
		}

		most = max(most, n)
	}

	return most
}

// procStatus reads the numeric fields of /proc/PID/status (kB for sizes).
func procStatus(t *testing.T, pid int) map[string]int64 {
	t.Helper()

	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]int64{}

	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(line, ":")
		if fields := strings.Fields(value); len(fields) > 0 {
			if v, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
				out[key] = v
			}
		}
	}

	return out
}

var goroutineHeader = regexp.MustCompile(`^goroutine ([0-9]+) `)

// goroutines ends the daemon with SIGQUIT and counts the goroutines in the
// stack dump it prints: the program's own, not the runtime's (its GC
// workers start with the first collection).
func (d *daemon) goroutines(t *testing.T) int {
	t.Helper()

	_ = d.signal(syscall.SIGQUIT) // exits with status 2 by design

	n := 0

	for block := range strings.SplitSeq(d.stderr.String(), "\n\n") {
		block = strings.TrimSpace(block)

		m := goroutineHeader.FindStringSubmatch(block)
		if m == nil || m[1] == "0" || strings.Contains(block, "\ncreated by runtime.") {
			continue
		}

		n++
	}

	if n == 0 {
		t.Fatalf("no goroutine dump after SIGQUIT:\n%s", d.stderr)
	}

	return n
}

// TestSignalStorm10k: 10 000 USBGuard signals as fast as the fake sends them.
// The daemon ends up showing exactly the fake's devices, coalesces its
// snapshot signals to at most 20 a second, stays under 20 MB and keeps its
// goroutine count.
func TestSignalStorm10k(t *testing.T) { //nolint:paralleltest // measures one process at a time
	b := newBuses(t)

	// The goroutines of an idle daemon, for comparison.
	idle := startDaemon(t, b.sys, b.sess)
	b.waitSnapshot(t, idle, "USBGuard is up", usbguardUp)
	baseline := idle.goroutines(t)

	d := startDaemon(t, b.sys, b.sess)
	b.waitSnapshot(t, d, "USBGuard is up", usbguardUp)

	rec := record(t, b.client)
	start := time.Now()

	storm(t, b.usbguard, stormSignals)

	sent := time.Since(start)
	want := truth(b.usbguard.Devices())

	// The devices catch up first; the questions about unplugged devices
	// linger for the 4 s grace before they end.
	if _, ok := rec.waitFor(settleBudget, func(s core.Snapshot) bool { return maps.Equal(states(s), want) }); !ok {
		t.Fatalf("the snapshot never showed the fake's %d devices; output:\n%s", len(want), d.stderr)
	}

	caughtUp := time.Now()

	final, ok := rec.waitFor(settleBudget, func(s core.Snapshot) bool { return consistent(s, want) })
	settled := time.Since(start)

	if !ok {
		t.Fatalf("after %s the snapshot shows %d devices and %d prompts, the fake %d devices; output:\n%s",
			settled, len(states(final)), len(final.Prompts), len(want), d.stderr)
	}

	if !rec.stays(t, b.client, start.Add(settled), func(s core.Snapshot) bool { return consistent(s, want) }) {
		t.Errorf("a later snapshot is no longer consistent with the fake")
	}

	seen := rec.since(start)
	busy, allowed := busyCount(seen, caughtUp)
	window := maxPerSecond(seen)
	status := procStatus(t, d.cmd.Process.Pid)
	rss, peak := status["VmRSS"]<<10, status["VmHWM"]<<10
	after := d.goroutines(t)

	t.Logf("storm: %d signals sent in %s; devices caught up after %s; consistent after %s with %d devices, %d prompts",
		stormSignals, sent.Round(time.Millisecond), caughtUp.Sub(start).Round(time.Millisecond), settled.Round(time.Millisecond), len(want), len(final.Prompts))
	t.Logf("PropertiesChanged: %d in all, %d until the devices caught up (at most %d allowed), at most %d in one second", len(seen), busy, allowed, window)
	t.Logf("RSS: %.1f MB now, %.1f MB peak; goroutines: %d idle, %d after the storm", float64(rss)/(1<<20), float64(peak)/(1<<20), baseline, after)

	if busy > allowed || window > maxWindow {
		t.Errorf("PropertiesChanged: %d until the devices caught up, at most %d allowed; %d in one second, at most %d allowed", busy, allowed, window, maxWindow)
	}

	if rss >= maxRSS || peak >= maxRSS {
		t.Errorf("RSS %d bytes, peak %d; want both under %d", rss, peak, maxRSS)
	}

	if after > baseline+goroutineTol {
		t.Errorf("goroutines: %d after the storm, %d idle; want no growth", after, baseline)
	}

	if strings.Contains(d.stderr.String(), "level=ERROR") {
		t.Errorf("errors logged during the storm:\n%s", d.stderr)
	}
}
