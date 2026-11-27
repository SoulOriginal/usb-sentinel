// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

// Package e2e runs the built usb-sentinel binary against a private system
// bus and a private session bus, with fake USBGuard, notification server
// and systemd, and plays the widget and the user.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

const wait = 10 * time.Second

// binary is the daemon under test, built once by TestMain.
var binary string

func TestMain(m *testing.M) {
	// Under the module's build/, on disk like an installed binary: on tmpfs
	// every mapped page of it would count towards the storm's RSS.
	err := os.MkdirAll(filepath.Join("..", "build"), 0o755) //nolint:gosec // the build output directory

	dir := ""
	if err == nil {
		dir, err = os.MkdirTemp(filepath.Join("..", "build"), "e2e-")
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		os.Exit(1)
	}

	binary = filepath.Join(dir, "usb-sentinel")

	code := 1

	if err = build(binary); err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
	} else {
		code = m.Run()
	}

	_ = os.RemoveAll(dir)

	os.Exit(code)
}

// build builds the daemon as a release is built.
func build(out string) error {
	cmd := exec.Command("go", "build", "-mod=vendor", "-trimpath", "-ldflags=-s -w -X main.version=e2e", "-o", out, "usbsentinel/cmd/usb-sentinel") //nolint:gosec,noctx // a fixed build command; TestMain has no context

	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")

	if msg, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build: %w\n%s", err, msg)
	}

	return nil
}

// Fictional devices (design section 13: no personal data). The phone's two
// modes share vendor and serial: one physical device.
const (
	hubHash  = "SHViSHViSHViSHViSHViSHViSHViSHViSHViSHViMDA="
	phoneMTP = `block id 1a2b:0001 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "TXRwTXRwTXRwTXRwTXRwTXRwTXRwTXRwTXRwTXRwMDA=" parent-hash "` + hubHash + `" via-port "1-3" with-interface { 06:01:01 } with-connect-type "hotplug"`
	phoneADB = `block id 1a2b:0003 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "QWRiQWRiQWRiQWRiQWRiQWRiQWRiQWRiQWRiQWRiMDA=" parent-hash "` + hubHash + `" via-port "1-3" with-interface { 06:01:01 ff:42:01 } with-connect-type "hotplug"`
	phoneKey = core.Key("1a2b\x00NP7EXAMPLE001")
	labelMTP = "File transfer (MTP/PTP)"

	notifyMember = "org.freedesktop.Notifications.Notify"
	applyMember  = "org.usbguard.Devices1.applyDevicePolicy"
)

// output is a goroutine-safe writer that tests can read while it fills.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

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

// startDaemon starts the binary on the buses at sys and sess with args.
// Its environment has nothing of the real one, so it cannot reach a real
// bus. At the end of the test it gets SIGTERM and must exit with 0.
func startDaemon(t *testing.T, sys, sess string, args ...string) *daemon {
	t.Helper()

	return startProgram(t, binary, nil, sys, sess, args...)
}

// startProgram is startDaemon for the program bin (the daemon or a test
// binary that runs it), with the variables env added to its environment.
func startProgram(t *testing.T, bin string, env []string, sys, sess string, args ...string) *daemon {
	t.Helper()

	d := &daemon{stderr: &output{}, exited: make(chan struct{})}
	d.cmd = exec.Command(bin, args...) //nolint:gosec,noctx // the binary under test; stopped by the cleanup

	d.cmd.Env = append([]string{
		"DBUS_SYSTEM_BUS_ADDRESS=" + sys, "DBUS_SESSION_BUS_ADDRESS=" + sess,
		"HOME=" + t.TempDir(), "XDG_STATE_HOME=" + t.TempDir(), "GOTRACEBACK=all",
	}, env...)
	d.cmd.Stderr = d.stderr

	if err := d.cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", bin, err)
	}

	go func() {
		d.err = d.cmd.Wait()
		close(d.exited)
	}()

	t.Cleanup(func() {
		select {
		case <-d.exited: // the test ended it
			return
		default:
		}

		if err := d.signal(syscall.SIGTERM); err != nil {
			t.Errorf("after SIGTERM: %v; output:\n%s", err, d.stderr)
		}
	})

	return d
}

// signal sends sig and waits for the process to end.
func (d *daemon) signal(sig syscall.Signal) error {
	_ = d.cmd.Process.Signal(sig)

	select {
	case <-d.exited:
		return d.err
	case <-time.After(wait):
		_ = d.cmd.Process.Kill()
		<-d.exited

		return errors.New("did not exit, killed")
	}
}

// buses is a private system bus with fake USBGuard and systemd, a private
// session bus with a fake notification server, monitors on both, and a
// session client that plays the widget.
type buses struct {
	sys, sess string
	usbguard  *testbus.FakeUsbGuard
	notes     *testbus.FakeNotifications
	sysMon    *testbus.Monitor
	sessMon   *testbus.Monitor
	client    *dbus.Conn
}

func newBuses(t *testing.T) *buses {
	t.Helper()

	b := &buses{sys: testbus.Start(t), sess: testbus.Start(t)}
	b.sysMon, b.sessMon = testbus.NewMonitor(t, b.sys), testbus.NewMonitor(t, b.sess)
	b.usbguard = testbus.NewFakeUsbGuard(t, b.sys)
	testbus.NewFakeSystemd(t, b.sys)
	b.notes = testbus.NewFakeNotifications(t, b.sess)
	b.client = testbus.Connect(t, b.sess)

	return b
}

func owner(conn *dbus.Conn, name string) (string, error) {
	var o string

	err := conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, name).Store(&o)

	return o, err
}

// snapshot reads the Snapshot property through conn; false while there is
// none.
func snapshot(conn *dbus.Conn) (core.Snapshot, bool) {
	var (
		raw string
		s   core.Snapshot
	)

	err := conn.Object(api.BusName, api.ObjectPath).Call("org.freedesktop.DBus.Properties.Get", 0, api.Interface, "Snapshot").Store(&raw)
	if err != nil || json.Unmarshal([]byte(raw), &s) != nil {
		return core.Snapshot{}, false
	}

	return s, true
}

// waitSnapshot waits for a snapshot that satisfies cond.
func (b *buses) waitSnapshot(t *testing.T, d *daemon, what string, cond func(core.Snapshot) bool) core.Snapshot {
	t.Helper()

	var s core.Snapshot

	if !testbus.WaitUntil(wait, func() bool {
		got, ok := snapshot(b.client)
		s = got

		return ok && cond(got)
	}) {
		t.Fatalf("no snapshot where %s; last: %+v\ndaemon output:\n%s", what, s, d.stderr)
	}

	return s
}

func usbguardUp(s core.Snapshot) bool { return s.UsbGuard == core.ServiceUp }

// posted waits until the fake notification server has handled n Notify
// calls; the monitor may see a call before the server does.
func (b *buses) posted(t *testing.T, n int) []testbus.Notification {
	t.Helper()

	var got []testbus.Notification

	if !testbus.WaitUntil(wait, func() bool {
		got = b.notes.Posted()

		return len(got) >= n
	}) {
		t.Fatalf("notifications posted: %+v, want %d", got, n)
	}

	return got
}

// closed waits until the fake notification server has handled n
// CloseNotification calls.
func (b *buses) closed(t *testing.T, n int) []uint32 {
	t.Helper()

	var got []uint32

	if !testbus.WaitUntil(wait, func() bool {
		got = b.notes.Closed()

		return len(got) >= n
	}) {
		t.Fatalf("notifications closed: %v, want %d", got, n)
	}

	return got
}

// call calls a session API method from conn, as the widget does.
func call(conn *dbus.Conn, member string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	return conn.Object(api.BusName, api.ObjectPath).CallWithContext(ctx, api.Interface+"."+member, 0, args...)
}

// TestPlugPromptAllowFlow: a blocked phone is plugged in, the widget asks,
// the user picks "Always allow": USBGuard gets the interactive call, the
// question ends with an outcome and the phone is allowed.
func TestPlugPromptAllowFlow(t *testing.T) {
	t.Parallel()

	b := newBuses(t)
	d := startDaemon(t, b.sys, b.sess)
	b.waitSnapshot(t, d, "USBGuard is up", usbguardUp)

	if c := call(b.client, "Attach"); c.Err != nil {
		t.Fatalf("Attach: %v", c.Err)
	}

	id := b.usbguard.Insert(phoneMTP)

	s := b.waitSnapshot(t, d, "the phone is asked about", func(s core.Snapshot) bool { return len(s.Prompts) == 1 })
	if p := s.Prompts[0]; p.DeviceID != core.DeviceID(id) || p.Key != phoneKey || p.Origin != core.OriginInsert || p.Kind != core.PromptQuestion {
		t.Errorf("prompt = %+v, want a question about the phone %d", p, id)
	}

	var req uint32
	if err := call(b.client, "AllowMode", id).Store(&req); err != nil {
		t.Fatalf("AllowMode: %v", err)
	}

	checkApply(t, b.sysMon.WaitCalls(applyMember, 1), id)

	s = b.waitSnapshot(t, d, "the question is answered", func(s core.Snapshot) bool {
		return len(s.Prompts) == 0 && len(s.Outcomes) == 1 && len(s.Results) == 1
	})
	checkAnswered(t, s, id, req)

	if rules := b.usbguard.Rules(); len(rules) != 1 || !strings.HasPrefix(rules[0].Text, "allow id 1a2b:0001") {
		t.Errorf("USBGuard rules = %+v, want the phone's mode allowed", rules)
	}

	if n := b.sessMon.Calls(notifyMember); len(n) != 0 {
		t.Errorf("%d notifications while the widget was shown, want none", len(n))
	}
}

// checkApply: the one applyDevicePolicy allows device id for good, with the
// flags every privileged USBGuard call carries.
func checkApply(t *testing.T, calls []*dbus.Message, id uint32) {
	t.Helper()

	if len(calls) != 1 {
		t.Fatalf("applyDevicePolicy calls = %d, want 1", len(calls))
	}

	const flags = dbus.FlagNoAutoStart | dbus.FlagAllowInteractiveAuthorization
	if c := calls[0]; c.Flags&flags != flags || !reflect.DeepEqual(c.Body, []any{id, testbus.TargetAllow, true}) {
		t.Errorf("applyDevicePolicy flags %v body %v; want NoAutoStart|AllowInteractiveAuthorization, (%d, allow, permanent)", c.Flags, c.Body, id)
	}
}

// checkAnswered: request req answered the question about the phone id with
// "Always allow", and the phone is allowed.
func checkAnswered(t *testing.T, s core.Snapshot, id, req uint32) {
	t.Helper()

	want := core.Outcome{
		Key: phoneKey, DeviceID: core.DeviceID(id), Kind: core.OutcomeAnswered, How: core.HowAlwaysAllowed,
		Mode: labelMTP, Request: core.RequestID(req), At: s.Outcomes[0].At,
	}
	if s.Outcomes[0] != want {
		t.Errorf("outcome = %+v, want %+v", s.Outcomes[0], want)
	}

	if r := s.Results[0]; r.Request != core.RequestID(req) || !r.OK {
		t.Errorf("result = %+v, want request %d done", r, req)
	}

	if c := s.Devices[0].Connected; c == nil || c.State != core.StateAllowed {
		t.Errorf("phone = %+v, want it allowed", s.Devices[0].Connected)
	}
}

// TestModeSwitchReplacesNotification: the phone switches to another blocked
// mode; its notification is replaced in place, not closed and re-posted.
func TestModeSwitchReplacesNotification(t *testing.T) {
	t.Parallel()

	b := newBuses(t)
	d := startDaemon(t, b.sys, b.sess)
	b.waitSnapshot(t, d, "USBGuard is up", usbguardUp)

	server, err := owner(b.client, "org.freedesktop.Notifications")
	if err != nil {
		t.Fatal(err)
	}

	first := b.usbguard.Insert(phoneMTP)
	b.sessMon.WaitCalls(notifyMember, 1)

	b.usbguard.Remove(first)
	second := b.usbguard.Insert(phoneADB)

	calls := b.sessMon.WaitCalls(notifyMember, 2)
	posted := b.posted(t, 2)

	if len(calls) != 2 || len(posted) != 2 {
		t.Fatalf("Notify calls %d, posted %+v; want 2", len(calls), posted)
	}

	checkSentTo(t, calls, server)
	checkReplaced(t, posted)

	if closed := b.notes.Closed(); len(closed) != 0 {
		t.Errorf("closed %v, want none: the question goes on", closed)
	}

	s := b.waitSnapshot(t, d, "the prompt moved to the new mode", func(s core.Snapshot) bool {
		return len(s.Prompts) == 1 && s.Prompts[0].DeviceID == core.DeviceID(second)
	})
	if p := s.Prompts[0].PreviousMode; p == nil || *p != labelMTP {
		t.Errorf("previous mode = %v, want %q", p, labelMTP)
	}
}

// checkSentTo: every call went to the server's unique name, with
// NoAutoStart.
func checkSentTo(t *testing.T, calls []*dbus.Message, server string) {
	t.Helper()

	for i, c := range calls {
		if dest, _ := c.Headers[dbus.FieldDestination].Value().(string); dest != server || c.Flags&dbus.FlagNoAutoStart == 0 {
			t.Errorf("call %d to %q with flags %v; want the server's unique name %q with NoAutoStart", i+1, dest, c.Flags, server)
		}
	}
}

// checkReplaced: the second notification replaced the first in place.
func checkReplaced(t *testing.T, posted []testbus.Notification) {
	t.Helper()

	if posted[0].Summary != "Blocked: Nimbus Phone" || posted[0].ReplacesID != 0 {
		t.Errorf("first notification = %+v", posted[0])
	}

	const summary = "Nimbus Phone switched to file transfer and Android debugging — blocked"
	if posted[1].ReplacesID != posted[0].ID || posted[1].ID != posted[0].ID || posted[1].Summary != summary {
		t.Errorf("second notification = %+v; want %q replacing %d", posted[1], summary, posted[0].ID)
	}
}

// TestWidgetAbsentNotifies: with no widget shown a blocked device gets a
// notification; it closes when a widget attaches and comes back when the
// widget goes away (plasmashell restarting).
func TestWidgetAbsentNotifies(t *testing.T) {
	t.Parallel()

	b := newBuses(t)
	d := startDaemon(t, b.sys, b.sess)
	b.waitSnapshot(t, d, "USBGuard is up", usbguardUp)

	b.usbguard.Insert(phoneMTP)

	if calls := b.sessMon.WaitCalls(notifyMember, 1); len(calls) != 1 || calls[0].Flags&dbus.FlagNoAutoStart == 0 {
		t.Fatalf("Notify calls = %v, want one with NoAutoStart", calls)
	}

	n := b.posted(t, 1)[0]
	// the default answer (Allow until unplugged) first, until a widget says otherwise
	actions := []string{"allow-once", "Until unplugged", "allow-mode", "Always allow", "dismiss", "Keep blocked", "default", "Review…"}

	if n.AppName != "USB Guard" || n.Summary != "Blocked: Nimbus Phone" || !reflect.DeepEqual(n.Actions, actions) {
		t.Errorf("notification = %+v; want the phone's question with its four actions", n)
	}

	if r, _ := n.Hints["resident"].Value().(bool); !r || n.TimeoutMs != 0 {
		t.Errorf("hints %v, timeout %d; want resident and no expiry", n.Hints, n.TimeoutMs)
	}

	widget := testbus.Connect(t, b.sess)
	if c := call(widget, "Attach"); c.Err != nil {
		t.Fatalf("Attach: %v", c.Err)
	}

	if closed := b.closed(t, 1); !reflect.DeepEqual(closed, []uint32{n.ID}) {
		t.Errorf("closed %v once the widget attached, want [%d]", closed, n.ID)
	}

	_ = widget.Close()

	if calls := b.sessMon.WaitCalls(notifyMember, 2); len(calls) != 2 {
		t.Fatalf("Notify calls = %d after the widget went away, want 2", len(calls))
	}

	if again := b.posted(t, 2)[1]; again.Summary != n.Summary || again.ReplacesID != 0 {
		t.Errorf("notification after the widget left = %+v, want the question posted anew", again)
	}
}
