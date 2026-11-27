// SPDX-License-Identifier: GPL-2.0-or-later

//go:build perf

// Package perf measures the built daemon as a process (docs/performance.md):
// what it costs the system while nothing happens (design section 12,
// "doesn't burden the system"), how fast it passes a USBGuard signal on to
// the widget and a command on to USBGuard, and whether its heap stays put
// over a long run of events. The tests wait in real time: they measure a
// real process on private buses.
package perf

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// wait bounds every wait for the daemon that is not itself a measurement.
const wait = 10 * time.Second

// binary is the daemon under test, built once by TestMain.
var binary string

func TestMain(m *testing.M) {
	// Under the module's build/, on disk like an installed binary: on tmpfs
	// (where a temporary directory often is) every page of the binary that
	// is mapped would count towards the RSS as shared memory.
	err := os.MkdirAll(filepath.Join("..", "build"), 0o755) //nolint:gosec // the build output directory

	dir := ""
	if err == nil {
		dir, err = os.MkdirTemp(filepath.Join("..", "build"), "perf-")
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "perf:", err)
		os.Exit(1)
	}

	binary = filepath.Join(dir, "usb-sentinel")

	code := 1

	if err = build(binary); err != nil {
		fmt.Fprintln(os.Stderr, "perf:", err)
	} else {
		code = m.Run()
	}

	_ = os.RemoveAll(dir)

	os.Exit(code)
}

// build builds the daemon with the release flags.
func build(out string) error {
	cmd := exec.Command("go", "build", "-mod=vendor", "-trimpath", "-ldflags=-s -w -X main.version=perf", "-o", out, "usbsentinel/cmd/usb-sentinel") //nolint:gosec,noctx // a fixed build command; TestMain has no context

	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")

	if msg, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build: %w\n%s", err, msg)
	}

	return nil
}

// output is a goroutine-safe writer that tests can wait on.
type output struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	changed chan struct{}
}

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

// daemon is a usb-sentinel process.
type daemon struct {
	cmd    *exec.Cmd
	stderr *output
	exited chan struct{} // closed once the process has ended
	err    error         // of Wait, valid once exited is closed
}

// unitFile is the systemd user unit that install.sh installs.
const unitFile = "../packaging/systemd/usb-sentinel.service"

// unitEnv is what the unit's Environment= lines set, so the daemon here runs
// as installed. Only plain KEY=VALUE assignments are understood (several to
// a line); quotes, escapes or specifiers fail the test instead of being
// misread.
func unitEnv(t *testing.T) []string {
	t.Helper()

	data, err := os.ReadFile(unitFile)
	if err != nil {
		t.Fatal(err)
	}

	var env []string

	for line := range strings.Lines(string(data)) {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "Environment=")
		if !ok {
			continue
		}

		for kv := range strings.FieldsSeq(value) {
			if strings.ContainsAny(kv, `"'\$%`) || !strings.Contains(kv, "=") {
				t.Fatalf("%s: Environment=%s: only plain KEY=VALUE assignments are understood here", unitFile, value)
			}

			env = append(env, kv)
		}
	}

	return env
}

// start starts the binary with args on the buses at sys and sess. Its
// environment has nothing of the real one, so it cannot reach a real bus:
// only the bus addresses, the home and state directories and what the unit
// sets (unitEnv). No GOMAXPROCS: the daemon picks its own, as when
// installed. At the end of the test it gets SIGTERM and must exit with 0.
func start(t *testing.T, sys, sess string, args ...string) *daemon {
	t.Helper()

	d := &daemon{stderr: &output{changed: make(chan struct{}, 1)}, exited: make(chan struct{})}
	d.cmd = exec.Command(binary, args...) //nolint:gosec,noctx // the binary under test; stopped by the cleanup

	d.cmd.Env = append([]string{"DBUS_SYSTEM_BUS_ADDRESS=" + sys, "DBUS_SESSION_BUS_ADDRESS=" + sess, "HOME=" + t.TempDir(), "XDG_STATE_HOME=" + t.TempDir()},
		unitEnv(t)...)
	d.cmd.Stderr = d.stderr

	if err := d.cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", binary, err)
	}

	go func() {
		d.err = d.cmd.Wait()
		close(d.exited)
	}()

	t.Cleanup(func() {
		if err := d.stop(); err != nil {
			t.Errorf("after SIGTERM: %v; output:\n%s", err, d.stderr)
		}
	})

	return d
}

// stop sends SIGTERM unless the process has ended, and waits for it to end.
func (d *daemon) stop() error {
	select {
	case <-d.exited:
		return d.err
	default:
	}

	_ = d.cmd.Process.Signal(syscall.SIGTERM)

	select {
	case <-d.exited:
		return d.err
	case <-time.After(wait):
		_ = d.cmd.Process.Kill()
		<-d.exited

		return errors.New("did not exit, killed")
	}
}

// waitOwner waits until the daemon owns its bus name.
func waitOwner(t *testing.T, conn *dbus.Conn) {
	t.Helper()

	if !testbus.WaitUntil(wait, func() bool {
		var owner string

		return conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, api.BusName).Store(&owner) == nil
	}) {
		t.Fatalf("%s never got an owner", api.BusName)
	}
}

// call calls a session API method from conn, as the widget does.
func call(conn *dbus.Conn, member string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	return conn.Object(api.BusName, api.ObjectPath).CallWithContext(ctx, api.Interface+"."+member, 0, args...)
}

// attach makes conn a widget view, as a shown tray widget is.
func attach(t *testing.T, conn *dbus.Conn) {
	t.Helper()

	if c := call(conn, "Attach"); c.Err != nil {
		t.Fatalf("Attach: %v", c.Err)
	}
}

// arrival is one signal as the client received it.
type arrival struct {
	at  time.Time
	sig *dbus.Signal
}

// snapshot is the Snapshot property a PropertiesChanged carries.
func (a arrival) snapshot() (core.Snapshot, bool) {
	var s core.Snapshot

	if len(a.sig.Body) != 3 {
		return s, false
	}

	props, _ := a.sig.Body[1].(map[string]dbus.Variant)
	raw, _ := props["Snapshot"].Value().(string)

	return s, json.Unmarshal([]byte(raw), &s) == nil
}

// recorder keeps every signal of one name that a match lets through, with
// the time it arrived. Each arrival is timed as godbus hands it over, before
// anything else is done with it.
type recorder struct {
	mu    sync.Mutex
	seen  []arrival
	added chan struct{}
}

// recordSnapshots records the daemon's PropertiesChanged.
func recordSnapshots(t *testing.T, conn *dbus.Conn) *recorder {
	t.Helper()

	return record(t, conn, "org.freedesktop.DBus.Properties.PropertiesChanged",
		dbus.WithMatchSender(api.BusName), dbus.WithMatchObjectPath(api.ObjectPath),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged"))
}

// record records the signals named name (interface and member) that match
// lets through to conn.
func record(t *testing.T, conn *dbus.Conn, name string, match ...dbus.MatchOption) *recorder {
	t.Helper()

	r := &recorder{added: make(chan struct{}, 1)}
	sigs := make(chan *dbus.Signal, 4096)
	conn.Signal(sigs)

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

			at := time.Now()

			if sig.Name != name {
				continue
			}

			r.mu.Lock()
			r.seen = append(r.seen, arrival{at, sig})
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

// count is the number of arrivals so far.
func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return len(r.seen)
}

// from returns the arrivals from index i on.
func (r *recorder) from(i int) []arrival {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]arrival(nil), r.seen[min(i, len(r.seen)):]...)
}

// first waits up to budget for the first PropertiesChanged from index i on
// whose snapshot satisfies cond, and returns it with its index.
func (r *recorder) first(i int, budget time.Duration, cond func(core.Snapshot) bool) (arrival, int, bool) {
	timeout := time.After(budget)

	for {
		for _, a := range r.from(i) {
			if s, ok := a.snapshot(); ok && cond(s) {
				return a, i, true
			}

			i++
		}

		select {
		case <-r.added:
		case <-timeout:
			return arrival{}, i, false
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

// loadAvg is /proc/loadavg's first three fields, for the log: the numbers
// measured here depend on how busy the machine is.
func loadAvg() string {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "unknown"
	}

	if f := strings.Fields(string(b)); len(f) >= 3 {
		return strings.Join(f[:3], " ")
	}

	return "unknown"
}
