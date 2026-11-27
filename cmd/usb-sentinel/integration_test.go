// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"usbsentinel/internal/api"
	"usbsentinel/internal/core"
	"usbsentinel/internal/history"
	"usbsentinel/internal/testbus"

	"github.com/godbus/dbus/v5"
)

const wait = 10 * time.Second

// Fictional devices (design section 13: no personal data). The phone's two
// modes share vendor and serial, so they are one physical device.
const (
	phoneMTP = `block id 1a2b:0001 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "TXRwTXRwTXRwTXRwTXRwTXRwTXRwTXRwTXRwTXRwMDA=" parent-hash "SHViSHViSHViSHViSHViSHViSHViSHViSHViSHViMDA=" via-port "1-3" with-interface { 06:01:01 } with-connect-type "hotplug"`
	keyboard = `allow id 4e5f:0101 serial "KB1EXAMPLE001" name "Desk Keyboard" hash "S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5MDA=" parent-hash "SHViSHViSHViSHViSHViSHViSHViSHViSHViSHViMDA=" via-port "1-1" with-interface { 03:01:01 } with-connect-type "hotplug"`
	kbRule   = `allow id 4e5f:0101 serial "KB1EXAMPLE001" name "Desk Keyboard" hash "S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5MDA=" with-interface { 03:01:01 }`
)

// output is a goroutine-safe writer that tests can wait on.
type output struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	changed chan struct{}
}

func newOutput() *output { return &output{changed: make(chan struct{}, 1)} }

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	select {
	case o.changed <- struct{}{}:
	default:
	}

	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.buf.String()
}

// waitFor waits until the output contains s.
func (o *output) waitFor(t *testing.T, s string) {
	t.Helper()

	timeout := time.After(wait)

	for !strings.Contains(o.String(), s) {
		select {
		case <-o.changed:
		case <-timeout:
			t.Fatalf("output never contained %q:\n%s", s, o)
		}
	}
}

// fakes says which fake services a harness starts.
type fakes uint8

const (
	withUsbGuard fakes = 1 << iota
	withNotifications
	withSystemd
	withAll = withUsbGuard | withNotifications | withSystemd
)

// harness is a private system bus and a private session bus with the fakes
// on them, a session client playing the widget, and the environment that
// points the daemon there.
type harness struct {
	sys, sess string
	usbguard  *testbus.FakeUsbGuard
	notes     *testbus.FakeNotifications
	systemd   *testbus.FakeSystemd
	sysMon    *testbus.Monitor
	sessMon   *testbus.Monitor
	client    *dbus.Conn
	env       map[string]string
}

func newHarness(t *testing.T, f fakes) *harness {
	t.Helper()

	h := &harness{sys: testbus.Start(t), sess: testbus.Start(t)}
	h.sysMon, h.sessMon = testbus.NewMonitor(t, h.sys), testbus.NewMonitor(t, h.sess)
	h.client = testbus.Connect(t, h.sess)
	h.env = map[string]string{
		"DBUS_SYSTEM_BUS_ADDRESS":  h.sys,
		"DBUS_SESSION_BUS_ADDRESS": h.sess,
		"HOME":                     t.TempDir(),
		"XDG_STATE_HOME":           t.TempDir(),
		// The daemon keeps this test process's GOMAXPROCS (TestRunLimitsProcs).
		"GOMAXPROCS": strconv.Itoa(runtime.GOMAXPROCS(0)),
	}

	if f&withUsbGuard != 0 {
		h.usbguard = testbus.NewFakeUsbGuard(t, h.sys)
	}

	if f&withNotifications != 0 {
		h.notes = testbus.NewFakeNotifications(t, h.sess)
	}

	if f&withSystemd != 0 {
		h.systemd = testbus.NewFakeSystemd(t, h.sys)
	}

	return h
}

func (h *harness) getenv(key string) string { return h.env[key] }

// environ is the whole environment of a daemon subprocess: nothing of the
// real one, so it cannot reach a real bus.
func (h *harness) environ() []string {
	out := make([]string, 0, len(h.env))
	for k, v := range h.env {
		out = append(out, k+"="+v)
	}

	return out
}

func (h *harness) historyPath() string {
	return filepath.Join(h.env["XDG_STATE_HOME"], "usb-sentinel", "devices.json")
}

// instance is a run of runContext in a goroutine.
type instance struct {
	stdout *output // stays empty: the daemon logs to stderr
	stderr *output
	code   chan int
	cancel context.CancelFunc
}

// start runs the daemon with args until stop or the end of the test.
func (h *harness) start(t *testing.T, args ...string) *instance {
	t.Helper()

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	d := &instance{stdout: newOutput(), stderr: newOutput(), code: make(chan int, 1), cancel: cancel}

	go func() { d.code <- runContext(ctx, args, h.getenv, d.stdout, d.stderr) }()

	t.Cleanup(func() {
		cancel()

		select {
		case <-d.code:
		case <-time.After(wait):
			t.Errorf("the daemon did not stop; output:\n%s", d.stderr)
		}
	})

	return d
}

// exit waits for the daemon to end by itself and returns its exit code.
func (d *instance) exit(t *testing.T) int {
	t.Helper()

	select {
	case code := <-d.code:
		d.code <- code // for the cleanup

		return code
	case <-time.After(wait):
		t.Fatalf("the daemon did not exit; output:\n%s", d.stderr)
	}

	return -1
}

// stop ends the daemon as SIGTERM does and returns its exit code.
func (d *instance) stop(t *testing.T) int {
	t.Helper()
	d.cancel()

	return d.exit(t)
}

func owner(conn *dbus.Conn, name string) (string, error) {
	var o string

	err := conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, name).Store(&o)

	return o, err
}

// waitOwner waits until the daemon owns its bus name and returns the owner.
func (h *harness) waitOwner(t *testing.T) string {
	t.Helper()

	var o string

	if !testbus.WaitUntil(wait, func() bool {
		got, err := owner(h.client, api.BusName)
		o = got

		return err == nil
	}) {
		t.Fatalf("%s never got an owner", api.BusName)
	}

	return o
}

// waitReleased waits until nobody owns the daemon's bus name.
func (h *harness) waitReleased(t *testing.T) {
	t.Helper()

	if !testbus.WaitUntil(wait, func() bool { _, err := owner(h.client, api.BusName); return err != nil }) {
		t.Errorf("%s still has an owner", api.BusName)
	}
}

// snapshot reads the Snapshot property; false while there is none.
func (h *harness) snapshot() (core.Snapshot, bool) {
	var (
		raw string
		s   core.Snapshot
	)

	err := h.client.Object(api.BusName, api.ObjectPath).Call("org.freedesktop.DBus.Properties.Get", 0, api.Interface, "Snapshot").Store(&raw)
	if err != nil || json.Unmarshal([]byte(raw), &s) != nil {
		return core.Snapshot{}, false
	}

	return s, true
}

// waitSnapshot waits for a snapshot that satisfies cond.
func (h *harness) waitSnapshot(t *testing.T, what string, cond func(core.Snapshot) bool) core.Snapshot {
	t.Helper()

	var s core.Snapshot

	if !testbus.WaitUntil(wait, func() bool {
		got, ok := h.snapshot()
		s = got

		return ok && cond(got)
	}) {
		t.Fatalf("no snapshot where %s; last: %+v", what, s)
	}

	return s
}

func usbguardUp(s core.Snapshot) bool { return s.UsbGuard == core.ServiceUp }

// call calls a session API method as the widget does.
func (h *harness) call(member string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	return h.client.Object(api.BusName, api.ObjectPath).CallWithContext(ctx, api.Interface+"."+member, 0, args...)
}

// killBus ends the dbus-daemon that conn is connected to: every connection
// to it is lost.
func killBus(t *testing.T, conn *dbus.Conn) {
	t.Helper()

	var pid uint32
	if err := conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, "org.freedesktop.DBus").Store(&pid); err != nil {
		t.Fatalf("bus daemon pid: %v", err)
	}

	// 0 would signal this whole process group, and the pid must be the
	// bus daemon's, never this test's.
	if pid == 0 || int(pid) == os.Getpid() {
		t.Fatalf("bus daemon pid %d: refusing to kill it", pid)
	}

	if err := syscall.Kill(int(pid), syscall.SIGKILL); err != nil {
		t.Fatalf("kill bus daemon %d: %v", pid, err)
	}
}

func TestRunNameTaken(t *testing.T) {
	t.Parallel()

	h := newHarness(t, withAll)

	other := testbus.Connect(t, h.sess)
	if reply, err := other.RequestName(api.BusName, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName: %v, %v", reply, err)
	}

	d := h.start(t)
	if code := d.exit(t); code != exitNameTaken {
		t.Errorf("exit code %d, want %d; output:\n%s", code, exitNameTaken, d.stderr)
	}

	if !strings.Contains(d.stderr.String(), "another instance owns "+api.BusName) {
		t.Errorf("output:\n%s\nwant it to name the other instance", d.stderr)
	}

	if o, _ := owner(h.client, api.BusName); o != other.Names()[0] {
		t.Errorf("owner %q, want the other instance %q", o, other.Names()[0])
	}
}

// helperEnv makes the test binary run the daemon itself (TestRunStopsOnSignal).
const helperEnv = "USB_SENTINEL_TEST_DAEMON"

// TestRunStopsOnSignal runs the daemon in a subprocess (this test binary,
// with helperEnv set) so the real signal handling is used, then stops it as
// systemd and a terminal do.
func TestRunStopsOnSignal(t *testing.T) {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(run(nil, os.Getenv, os.Stdout, os.Stderr))
	}

	t.Parallel()

	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, withAll)
			stderr := newOutput()

			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRunStopsOnSignal$") //nolint:gosec // the test binary itself

			cmd.Env = append(h.environ(), helperEnv+"=1")
			cmd.Stderr = stderr

			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}

			h.waitOwner(t)
			h.waitSnapshot(t, "USBGuard is up", usbguardUp)

			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}

			if err := cmd.Wait(); err != nil {
				t.Errorf("after %s: %v; output:\n%s", sig, err, stderr)
			}

			if !strings.Contains(stderr.String(), `level=INFO msg=stopped`) {
				t.Errorf("output:\n%s\nwant the stop logged", stderr)
			}

			h.waitReleased(t)
		})
	}
}

// TestRunStopsOnCancel: the daemon serves the snapshot, ends with 0 when its
// context ends (what SIGTERM does) and leaves no goroutine behind.
func TestRunStopsOnCancel(t *testing.T) { //nolint:paralleltest // counts goroutines
	h := newHarness(t, withAll)
	h.usbguard.AddRule(kbRule)
	kb := h.usbguard.Insert(keyboard)

	// os/signal starts its watcher goroutine on the first Notify and keeps it.
	_, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	stop()

	before := runtime.NumGoroutine()
	d := h.start(t)
	h.waitOwner(t)

	s := h.waitSnapshot(t, "the keyboard is listed", func(s core.Snapshot) bool {
		return usbguardUp(s) && len(s.Devices) == 1 && s.Devices[0].Connected != nil
	})
	if c := s.Devices[0].Connected; c.ID != core.DeviceID(kb) || c.State != core.StateAllowed || s.Devices[0].Name != "Desk Keyboard" {
		t.Errorf("device = %+v, connected %+v; want the allowed keyboard %d", s.Devices[0], c, kb)
	}

	if code := d.stop(t); code != exitOK || d.stdout.String() != "" {
		t.Errorf("exit code %d, stdout %q; want 0 and nothing on stdout; stderr:\n%s", code, d.stdout, d.stderr)
	}

	h.waitReleased(t)

	if !testbus.WaitUntil(wait, func() bool { return runtime.NumGoroutine() <= before }) {
		t.Errorf("goroutine leak: %d now, %d before", runtime.NumGoroutine(), before)
	}
}

// TestRunLimitsProcs: without GOMAXPROCS in the environment the daemon
// runs on maxProcs processors.
func TestRunLimitsProcs(t *testing.T) { //nolint:paralleltest // sets this process's GOMAXPROCS
	h := newHarness(t, withAll)
	delete(h.env, "GOMAXPROCS")

	was := runtime.GOMAXPROCS(0)

	t.Cleanup(func() { runtime.GOMAXPROCS(was) })

	d := h.start(t)
	h.waitSnapshot(t, "USBGuard is up", usbguardUp)

	if code := d.stop(t); code != exitOK || runtime.GOMAXPROCS(0) != maxProcs {
		t.Errorf("exit code %d, GOMAXPROCS %d; want 0, %d", code, runtime.GOMAXPROCS(0), maxProcs)
	}
}

// TestRunDebugStats: with --debug-stats, SIGUSR1 makes the daemon log one
// line of heap and goroutine statistics and carry on. The daemon runs in
// this process, so the signal goes to it; it listens from before it takes
// its bus name, and stops listening when it ends.
func TestRunDebugStats(t *testing.T) {
	t.Parallel()

	h := newHarness(t, withAll)
	d := h.start(t, "--debug-stats")
	h.waitOwner(t)

	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}

	d.stderr.waitFor(t, "msg=stats ")

	line := statsLine.FindStringSubmatch(d.stderr.String())
	if line == nil || line[1] == "0" || line[2] == "0" || line[3] == "0" {
		t.Errorf("output:\n%s\nwant a stats line with heap, collections and goroutines", d.stderr)
	}

	h.waitSnapshot(t, "USBGuard is up", usbguardUp)

	if code := d.stop(t); code != exitOK {
		t.Errorf("exit code %d, want 0; output:\n%s", code, d.stderr)
	}
}

// statsLine is logStats' line: heap in use, collections and goroutines.
var statsLine = regexp.MustCompile(`level=INFO msg=stats heap_inuse=([0-9]+) heap_alloc=[0-9]+ heap_objects=[0-9]+ heap_sys=[0-9]+ stack_inuse=[0-9]+ sys=[0-9]+ gc=([0-9]+) goroutines=([0-9]+)\n`)

// TestRunLogsUsbGuardFailures pins the wiring of the USBGuard adapter's Logf
// to the runner's log: a failed listing reaches stderr, and the retry
// brings USBGuard up.
func TestRunLogsUsbGuardFailures(t *testing.T) {
	t.Parallel()

	h := newHarness(t, withAll)
	h.usbguard.FailNext("listDevices", "org.freedesktop.DBus.Error.Failed", "listing broke")

	d := h.start(t)
	d.stderr.waitFor(t, `level=WARN msg="usbguard: fetching devices and rules failed (attempt 1), retrying in 1s: usbguard: org.usbguard.Devices1.listDevices: listing broke"`)
	h.waitSnapshot(t, "USBGuard is up after the retry", usbguardUp)
}

func TestRunHistory(t *testing.T) {
	t.Parallel()

	t.Run("corrupt file starts empty", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t, withAll)
		path := h.historyPath()

		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
			t.Fatal(err)
		}

		d := h.start(t)
		h.waitSnapshot(t, "USBGuard is up", usbguardUp)

		if n := strings.Count(d.stderr.String(), "the device history file is corrupt"); n != 1 {
			t.Errorf("corrupt history logged %d times, want once; output:\n%s", n, d.stderr)
		}

		if bad, err := os.ReadFile(path + ".bad"); err != nil || string(bad) != "not json" { //nolint:gosec // in the test's temp dir
			t.Errorf(".bad copy = %q, %v; want the old file", bad, err)
		}
	})

	for _, tt := range []struct {
		name  string
		state bool // systemd's StateDirectory= is set
	}{{"saved on stop", false}, {"saved in the unit's state directory", true}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, withAll)
			path := h.historyPath()

			if tt.state {
				h.env["STATE_DIRECTORY"] = t.TempDir()
				path = filepath.Join(h.env["STATE_DIRECTORY"], "devices.json")
			}

			d := h.start(t, "--notify=never")
			h.waitSnapshot(t, "USBGuard is up", usbguardUp)
			h.usbguard.Insert(phoneMTP)
			h.waitSnapshot(t, "the phone is listed", func(s core.Snapshot) bool { return len(s.Devices) == 1 })

			if code := d.stop(t); code != exitOK {
				t.Fatalf("exit code %d; output:\n%s", code, d.stderr)
			}

			got, err := history.NewStore(path, nil).Load()
			if err != nil || len(got.Devices) != 1 || got.Devices[0].Name != "Nimbus Phone" {
				t.Errorf("history at %s = %+v, %v; want the phone", path, got, err)
			}
		})
	}
}

// TestRunExitsWhenBusLost: losing either bus ends the daemon with 1.
func TestRunExitsWhenBusLost(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		bus  func(h *harness) string
		want string
	}{
		{"system", func(h *harness) string { return h.sys }, "runner: event source closed: USBGuard"},
		{"session", func(h *harness) string { return h.sess }, "runner: event source closed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, withAll)
			d := h.start(t)
			h.waitSnapshot(t, "USBGuard is up", usbguardUp)

			killBus(t, testbus.Connect(t, tt.bus(h)))

			if code := d.exit(t); code != exitError {
				t.Errorf("exit code %d, want %d; output:\n%s", code, exitError, d.stderr)
			}

			if !strings.Contains(d.stderr.String(), tt.want) {
				t.Errorf("output:\n%s\nwant %q", d.stderr, tt.want)
			}
		})
	}
}

// TestRunSessionBusUnreachable: a session bus that cannot be reached ends
// the daemon with 1 before it takes its name.
func TestRunSessionBusUnreachable(t *testing.T) {
	t.Parallel()

	h := newHarness(t, withAll)
	h.env["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=" + filepath.Join(t.TempDir(), "none")

	d := h.start(t)
	if code := d.exit(t); code != exitError || !strings.Contains(d.stderr.String(), `level=ERROR msg="connecting to the session bus failed"`) {
		t.Errorf("exit code %d, want %d; output:\n%s", code, exitError, d.stderr)
	}
}

// TestRunStartsUsbGuard: StartUsbGuard goes to systemd on the system bus
// connection, with interactive authorization.
func TestRunStartsUsbGuard(t *testing.T) {
	t.Parallel()

	h := newHarness(t, withNotifications|withSystemd)
	h.start(t)
	h.waitSnapshot(t, "USBGuard is down", func(s core.Snapshot) bool { return s.UsbGuard == core.ServiceDown })

	if c := h.call("StartUsbGuard"); c.Err != nil {
		t.Fatalf("StartUsbGuard: %v", c.Err)
	}

	calls := h.sysMon.WaitCalls("org.freedesktop.systemd1.Manager.StartUnit", 2)
	if len(calls) != 2 {
		t.Fatalf("StartUnit calls = %d, want 2", len(calls))
	}

	for _, c := range calls {
		if c.Flags&dbus.FlagAllowInteractiveAuthorization == 0 {
			t.Errorf("StartUnit %v without interactive authorization", c.Body)
		}
	}

	want := []string{"usbguard.service", "usbguard-dbus.service"}

	// The monitor may see a call before the fake has handled it.
	if !testbus.WaitUntil(wait, func() bool { return slices.Equal(h.systemd.Units(), want) }) {
		t.Errorf("started %q, want %q", h.systemd.Units(), want)
	}
}

// TestRunFlagsReachCore: --notify and --grace configure the core.
func TestRunFlagsReachCore(t *testing.T) {
	t.Parallel()

	h := newHarness(t, withAll)
	h.start(t, "--notify=always", "--grace=50ms", "--mode-memory=1m", "--log-level=debug")
	h.waitSnapshot(t, "USBGuard is up", usbguardUp)

	if c := h.call("Attach"); c.Err != nil {
		t.Fatalf("Attach: %v", c.Err)
	}

	id := h.usbguard.Insert(phoneMTP)
	h.waitSnapshot(t, "the phone is asked about", func(s core.Snapshot) bool { return len(s.Prompts) == 1 })

	// always: a notification although a widget is attached
	if n := h.sessMon.WaitCalls("org.freedesktop.Notifications.Notify", 1); len(n) != 1 {
		t.Errorf("Notify calls = %d, want 1 with --notify=always", len(n))
	}

	// a 50 ms grace: the unplugged phone's prompt goes away at once
	h.usbguard.Remove(id)
	h.waitSnapshot(t, "the prompt ended after the grace", func(s core.Snapshot) bool {
		return len(s.Prompts) == 0 && len(s.Outcomes) == 1 && s.Outcomes[0].Kind == core.OutcomeUnplugged
	})
}

// TestRunDetachRestoresNotifications: plasmashell keeps its connection when
// a widget is removed, so Detach, not the name leaving the bus, is what
// brings the notification back under the default --notify=auto.
func TestRunDetachRestoresNotifications(t *testing.T) {
	t.Parallel()

	h := newHarness(t, withAll)
	h.start(t)
	h.waitSnapshot(t, "USBGuard is up", usbguardUp)

	for _, m := range []string{"Attach", "Attach", "Detach"} { // two applets, one removed
		if c := h.call(m); c.Err != nil {
			t.Fatalf("%s: %v", m, c.Err)
		}
	}

	h.usbguard.Insert(phoneMTP)
	h.waitSnapshot(t, "the phone is asked about", func(s core.Snapshot) bool { return len(s.Prompts) == 1 })

	if n := h.sessMon.Calls("org.freedesktop.Notifications.Notify"); len(n) != 0 {
		t.Fatalf("Notify calls = %d with a view still attached; want 0", len(n))
	}

	if c := h.call("Detach"); c.Err != nil { // the last applet is removed
		t.Fatalf("Detach: %v", c.Err)
	}

	if n := h.sessMon.WaitCalls("org.freedesktop.Notifications.Notify", 1); len(n) != 1 {
		t.Errorf("Notify calls = %d after the last Detach, want 1", len(n))
	}
}

// polkitBus, polkitObj and polkitAuth name polkit's authority for the fake
// below.
const (
	polkitBus  = "org.freedesktop.PolicyKit1"
	polkitObj  = dbus.ObjectPath("/org/freedesktop/PolicyKit1/Authority")
	polkitAuth = "org.freedesktop.PolicyKit1.Authority"
)

// fakePolkit answers EnumerateActions with a fixed list.
type fakePolkit struct{ actions []polkitAction }

func (f fakePolkit) EnumerateActions(string) ([]polkitAction, *dbus.Error) { return f.actions, nil }

func newFakePolkit(t *testing.T, addr string, actions []polkitAction) {
	t.Helper()

	conn := testbus.Connect(t, addr)
	if err := conn.Export(fakePolkit{actions}, polkitObj, polkitAuth); err != nil {
		t.Fatal(err)
	}

	if reply, err := conn.RequestName(polkitBus, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName %s: %v, %v", polkitBus, reply, err)
	}
}

// usbguardActions are USBGuard's polkit actions with the given implicit
// authorization for active sessions; drop leaves one out.
func usbguardActions(active uint32, drop string) []polkitAction {
	var out []polkitAction

	for _, id := range []string{
		"org.usbguard.Policy1.listRules", "org.usbguard.Policy1.appendRule", "org.usbguard.Policy1.removeRule",
		"org.usbguard.Devices1.applyDevicePolicy", "org.usbguard.Devices1.listDevices",
	} {
		if id != drop {
			out = append(out, polkitAction{ID: id, Description: "d", ImplicitActive: active, Annotations: map[string]string{}})
		}
	}

	return out
}

// writeWidget installs a widget metadata.json with content under dataDir.
func writeWidget(t *testing.T, dataDir, content string) {
	t.Helper()

	dir := filepath.Join(dataDir, "plasma", "plasmoids", api.PlasmoidID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func widgetMetadata(id string) string {
	return fmt.Sprintf(`{"KPlugin": {"Id": %q, "Version": "1.0.0"}}`, id)
}

// exportAPI plays the running daemon's session API with the given snapshot;
// bare only takes the name.
func exportAPI(t *testing.T, addr, snapshot string, bare bool) {
	t.Helper()

	conn := testbus.Connect(t, addr)

	if bare {
		if _, err := conn.RequestName(api.BusName, dbus.NameFlagDoNotQueue); err != nil {
			t.Fatal(err)
		}

		return
	}

	svc, err := api.Export(conn)
	if err != nil {
		t.Fatal(err)
	}

	svc.SetSnapshot(snapshot)
}

// setup is what a self-check case finds installed and running.
type setup struct {
	fakes    fakes
	polkit   []polkitAction // nil: no polkit
	api      string         // the snapshot; "-": no API
	bareAPI  bool
	widget   string // metadata.json in XDG_DATA_HOME; "dir": a directory instead
	widgetIn string // "dirs": in XDG_DATA_DIRS instead
	unit     unitState
	noBuses  bool
}

// unitState is what the fake user service manager says about
// usb-sentinel.service.
type unitState uint8

const (
	noManager     unitState = iota // no service manager on the session bus
	unitNotLoaded                  // GetUnit fails with NoSuchUnit
	unitInactive                   // loaded, not active
	unitThis                       // active, MainPID this test process (which owns the API)
	unitOther                      // active, MainPID another process
	unitNoState                    // ActiveState unreadable
	unitNoPID                      // active, MainPID unreadable
)

// fakeManager answers GetUnit like systemd's user manager; props are the
// unit object's properties, "<interface>.<name>".
type (
	fakeManager struct{ units map[string]dbus.ObjectPath }
	fakeProps   map[string]dbus.Variant
)

func (f fakeManager) GetUnit(name string) (dbus.ObjectPath, *dbus.Error) {
	if path, ok := f.units[name]; ok {
		return path, nil
	}

	return "", dbus.NewError("org.freedesktop.systemd1.NoSuchUnit", []any{"Unit " + name + " not loaded."})
}

func (p fakeProps) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	if v, ok := p[iface+"."+name]; ok {
		return v, nil
	}

	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{"no " + name})
}

// newFakeManager plays the user service manager on the session bus at addr.
func newFakeManager(t *testing.T, addr string, state unitState) {
	t.Helper()

	const unitPath = dbus.ObjectPath("/org/freedesktop/systemd1/unit/usb_2dsentinel_2eservice")

	props := fakeProps{
		"org.freedesktop.systemd1.Unit.ActiveState": dbus.MakeVariant("active"),
		"org.freedesktop.systemd1.Service.MainPID":  dbus.MakeVariant(uint32(os.Getpid())), //nolint:gosec // a pid fits
	}

	switch state {
	case unitInactive:
		props["org.freedesktop.systemd1.Unit.ActiveState"] = dbus.MakeVariant("inactive")
	case unitOther:
		props["org.freedesktop.systemd1.Service.MainPID"] = dbus.MakeVariant(uint32(1))
	case unitNoState:
		delete(props, "org.freedesktop.systemd1.Unit.ActiveState")
	case unitNoPID:
		delete(props, "org.freedesktop.systemd1.Service.MainPID")
	case noManager, unitNotLoaded, unitThis:
	}

	units := map[string]dbus.ObjectPath{"usb-sentinel.service": unitPath}
	if state == unitNotLoaded {
		units = nil
	}

	conn := testbus.Connect(t, addr)

	err := errors.Join(
		conn.Export(fakeManager{units}, "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager"),
		conn.Export(props, unitPath, "org.freedesktop.DBus.Properties"),
	)
	if err != nil {
		t.Fatal(err)
	}

	if reply, err := conn.RequestName("org.freedesktop.systemd1", dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName org.freedesktop.systemd1: %v, %v", reply, err)
	}
}

// harness starts the buses and fakes of s and installs its widget.
func (s setup) harness(t *testing.T) *harness {
	t.Helper()

	h := newHarness(t, s.fakes)
	if h.usbguard != nil {
		h.usbguard.AddRule(kbRule)
	}

	if s.polkit != nil {
		newFakePolkit(t, h.sys, s.polkit)
	}

	if s.api != "-" || s.bareAPI {
		exportAPI(t, h.sess, s.api, s.bareAPI)
	}

	if s.unit != noManager {
		newFakeManager(t, h.sess, s.unit)
	}

	dataHome, dataDirs := t.TempDir(), t.TempDir()
	h.env["XDG_DATA_HOME"], h.env["XDG_DATA_DIRS"] = dataHome, dataDirs

	widgetDir := dataHome
	if s.widgetIn == "dirs" {
		widgetDir = dataDirs
	}

	switch s.widget {
	case "":
	case "dir":
		writeWidget(t, widgetDir, "")
		path := filepath.Join(widgetDir, "plasma", "plasmoids", api.PlasmoidID, "metadata.json")

		if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
			t.Fatal(err)
		}
	default:
		writeWidget(t, widgetDir, s.widget)
	}

	if s.noBuses {
		h.env["DBUS_SYSTEM_BUS_ADDRESS"] = "unix:path=" + filepath.Join(t.TempDir(), "none")
		h.env["DBUS_SESSION_BUS_ADDRESS"] = "" // and no XDG_RUNTIME_DIR
	}

	return h
}

// upSnapshot is the snapshot of a running daemon, as far as the self-check
// reads it.
const upSnapshot = `{"schema": 1, "usbguard": "up"}`

// unitSetup is an installation where everything else passes and the user
// service manager reports state.
func unitSetup(state unitState) setup {
	return setup{
		fakes: withUsbGuard | withNotifications, polkit: usbguardActions(2, ""), api: upSnapshot,
		widget: widgetMetadata(api.PlasmoidID), unit: state,
	}
}

// unitLines are the report of unitSetup with the session api line given.
func unitLines(sessionAPI string) []string {
	return []string{"ok    usbguard: ", "ok    polkit: ", sessionAPI, "ok    widget: ", "ok    notifications: "}
}

func TestSelfCheck(t *testing.T) {
	t.Parallel()

	pid := strconv.Itoa(os.Getpid()) // the API is exported by this process

	for _, tt := range []struct {
		name string
		s    setup
		code int
		want []string
	}{
		{"all present", setup{
			fakes: withUsbGuard | withNotifications, polkit: usbguardActions(2, ""), api: upSnapshot,
			widget: widgetMetadata(api.PlasmoidID), unit: unitThis,
		}, exitOK, []string{
			"ok    usbguard: reachable, 1 rule readable",
			"ok    polkit: applyDevicePolicy auth_admin, appendRule auth_admin, removeRule auth_admin",
			"ok    session api: " + api.BusName + " owned by usb-sentinel.service (pid " + pid + "), USBGuard up",
			"ok    widget: " + api.PlasmoidID + " 1.0.0 in ",
			"ok    notifications: fake-notifications 1.0 (usb-sentinel-tests)",
		}},
		{"nothing running", setup{api: "-"}, exitError, []string{
			"FAIL  usbguard: listing the rules: usbguard: org.usbguard.Policy1.listRules: ",
			"FAIL  polkit: EnumerateActions: ",
			"FAIL  session api: " + api.BusName + " has no owner: is usb-sentinel.service running?",
			"FAIL  widget: " + api.PlasmoidID + " is not installed (looked in ",
			"FAIL  notifications: GetServerInformation: ",
		}},
		{"action missing, no snapshot yet, widget system-wide", setup{
			fakes: withUsbGuard | withNotifications, polkit: usbguardActions(2, "org.usbguard.Policy1.removeRule"), api: "",
			widget: widgetMetadata(api.PlasmoidID), widgetIn: "dirs",
		}, exitError, []string{
			"ok    usbguard: ",
			"FAIL  polkit: action org.usbguard.Policy1.removeRule is missing: is USBGuard's D-Bus service installed?",
			"FAIL  session api: " + api.BusName + " published no schema 1 snapshot (yet)",
			"ok    widget: " + api.PlasmoidID + " 1.0.0 in ",
			"ok    notifications: ",
		}},
		{"never authorized, bare owner, widget broken", setup{
			fakes: withUsbGuard | withNotifications, polkit: usbguardActions(0, ""), api: "-", bareAPI: true,
			widget: "{",
		}, exitError, []string{
			"ok    usbguard: ",
			"FAIL  polkit: action org.usbguard.Devices1.applyDevicePolicy is never allowed in an active session",
			"FAIL  session api: reading the Snapshot of " + api.BusName + ": ",
			"FAIL  widget: ",
			"ok    notifications: ",
		}},
		{"unknown authorization, old schema, other widget", setup{
			fakes: withUsbGuard | withNotifications, polkit: usbguardActions(9, ""), api: `{"schema": 2}`,
			widget: widgetMetadata("org.example.other"),
		}, exitError, []string{
			"ok    usbguard: ",
			"ok    polkit: applyDevicePolicy 9, appendRule 9, removeRule 9",
			"FAIL  session api: " + api.BusName + " published no schema 1 snapshot (yet)",
			`FAIL  widget: found "org.example.other" instead of ` + api.PlasmoidID + ` in `,
			"ok    notifications: ",
		}},
		{"widget unreadable, no service manager", setup{
			fakes: withUsbGuard | withNotifications, polkit: usbguardActions(2, ""), api: upSnapshot, widget: "dir",
		}, exitError, []string{
			"ok    usbguard: ",
			"ok    polkit: ",
			"ok    session api: " + api.BusName + " owned by pid " + pid + ", not usb-sentinel.service (no user service manager: ",
			"FAIL  widget: ",
			"ok    notifications: ",
		}},
		{"unit not loaded", unitSetup(unitNotLoaded), exitOK, unitLines("ok    session api: " + api.BusName + " owned by pid " + pid +
			", not usb-sentinel.service (Unit usb-sentinel.service not loaded.), USBGuard up")},
		{"unit stopped", unitSetup(unitInactive), exitOK, unitLines("ok    session api: " + api.BusName + " owned by pid " + pid +
			", not usb-sentinel.service (usb-sentinel.service is inactive), USBGuard up")},
		{"unit state unreadable", unitSetup(unitNoState), exitOK, unitLines("ok    session api: " + api.BusName + " owned by pid " + pid +
			", not usb-sentinel.service (ActiveState of usb-sentinel.service: no ActiveState), USBGuard up")},
		{"unit pid unreadable", unitSetup(unitNoPID), exitOK, unitLines("ok    session api: " + api.BusName + " owned by pid " + pid +
			", not usb-sentinel.service (MainPID of usb-sentinel.service: no MainPID), USBGuard up")},
		{"owned by another process", unitSetup(unitOther), exitError, unitLines("FAIL  session api: " + api.BusName + " is owned by pid " + pid +
			", not by usb-sentinel.service (pid 1)")},
		{"buses unreachable", setup{noBuses: true, widget: widgetMetadata(api.PlasmoidID)}, exitError, []string{
			"FAIL  usbguard: system bus: ",
			"FAIL  polkit: system bus: ",
			"FAIL  session api: session bus: no session bus address",
			"ok    widget: ",
			"FAIL  notifications: session bus: no session bus address",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := tt.s.harness(t)
			out, errs := newOutput(), newOutput()
			code := runContext(t.Context(), []string{"--self-check"}, h.getenv, out, errs)

			lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			if code != tt.code || len(lines) != len(tt.want) || errs.String() != "" {
				t.Fatalf("self-check = %d, want %d; stdout:\n%s\nstderr (want none):\n%s", code, tt.code, out, errs)
			}

			for i, want := range tt.want {
				if !strings.HasPrefix(lines[i], want) {
					t.Errorf("line %d = %q, want it to start with %q", i+1, lines[i], want)
				}
			}

			// it starts no daemon
			if o, err := owner(h.client, api.BusName); tt.s.api == "-" && !tt.s.bareAPI && err == nil {
				t.Errorf("%s owned by %s after the self-check", api.BusName, o)
			}
		})
	}
}
