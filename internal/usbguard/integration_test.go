// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package usbguard

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"usbsentinel/internal/core"
	"usbsentinel/internal/testbus"

	"github.com/godbus/dbus/v5"
)

const (
	wait = 5 * time.Second

	phone  = `allow id 1a2b:3c4d serial "N1" name "Nimbus Phone" hash "h-phone"`
	stick  = `allow id 5e6f:7a8b serial "S9" name "Comet Stick" hash "h-stick"`
	ruleOK = `allow id 1a2b:3c4d serial "N1" name "Nimbus Phone" hash "h-phone"`
)

func next(t *testing.T, ch <-chan core.Event) core.Event {
	t.Helper()

	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("event channel closed")
		}

		return ev
	case <-time.After(wait):
		t.Fatal("timed out waiting for event")
	}

	return nil
}

func expect(t *testing.T, ch <-chan core.Event, want core.Event) {
	t.Helper()

	if got := next(t, ch); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

// expectClosed waits for ch to close, discarding events still pending.
func expectClosed(t *testing.T, ch <-chan core.Event) {
	t.Helper()

	timeout := time.After(wait)

	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("channel not closed")
		}
	}
}

// leakCheck records the goroutine count now and returns a function that
// fails the test unless the count returns to it.
func leakCheck(t *testing.T) func() {
	t.Helper()

	before := runtime.NumGoroutine()

	return func() {
		t.Helper()

		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()

		timeout := time.After(wait)

		for runtime.NumGoroutine() > before {
			select {
			case <-timeout:
				t.Errorf("goroutine leak: %d now, %d before", runtime.NumGoroutine(), before)

				return
			case <-tick.C:
			}
		}
	}
}

func watch(t *testing.T, c *Client) <-chan core.Event {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	ch, err := c.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}

	return ch
}

func rawRules(rules []testbus.Rule) []core.RawRule {
	out := make([]core.RawRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, core.RawRule{ID: core.RuleID(r.ID), Rule: r.Text})
	}

	return out
}

func TestWatchSyncAndSignals(t *testing.T) {
	addr := testbus.Start(t)
	fake := testbus.NewFakeUsbGuard(t, addr)
	ruleID := fake.AddRule(ruleOK)
	id := fake.Insert(phone)
	c := New(testbus.Connect(t, addr))
	check := leakCheck(t)

	ctx, cancel := context.WithCancel(context.Background())

	ch, err := c.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}

	expect(t, ch, core.UsbGuardUp{
		Devices: []core.RawDevice{{ID: core.DeviceID(id), Rule: phone}},
		Rules:   []core.RawRule{{ID: core.RuleID(ruleID), Rule: ruleOK}},
	})

	sid := fake.Insert(stick)
	blocked := "block" + stick[len("allow"):]

	expect(t, ch, core.DeviceInserted{ID: core.DeviceID(sid), Rule: blocked})
	expect(t, ch, core.PolicyApplied{ID: core.DeviceID(sid), Target: "block", Rule: blocked, RuleID: core.ImplicitID})

	if _, err = fake.Apply(sid, testbus.TargetAllow, false); err != nil {
		t.Fatal(err)
	}

	expect(t, ch, core.PolicyChanged{ID: core.DeviceID(sid), Old: "block", New: "allow", Rule: stick, RuleID: core.ImplicitID})

	fake.Remove(sid)
	expect(t, ch, core.DeviceRemoved{ID: core.DeviceID(sid)})

	cancel()
	expectClosed(t, ch)
	check()
}

// TestWatchSignalsDuringSync: signals that arrive while the lists are being
// fetched are forwarded before UsbGuardUp, so the core buffers and
// deduplicates them (design section 7.1); an owner lost mid-sync drops the
// sync.
func TestWatchSignalsDuringSync(t *testing.T) {
	t.Run("forwarded before UsbGuardUp", func(t *testing.T) {
		addr := testbus.Start(t)
		fake := testbus.NewFakeUsbGuard(t, addr)
		c := New(testbus.Connect(t, addr))
		release := make(chan struct{})
		inserted := make(chan uint32, 1)

		c.resync = func(ctx context.Context) (core.Event, error) {
			inserted <- fake.Insert(phone)
			<-release

			return c.Resync(ctx)
		}

		ch := watch(t, c)
		id := core.DeviceID(<-inserted)
		blocked := "block" + phone[len("allow"):]

		expect(t, ch, core.DeviceInserted{ID: id, Rule: blocked})
		expect(t, ch, core.PolicyApplied{ID: id, Target: "block", Rule: blocked, RuleID: core.ImplicitID})
		close(release)
		expect(t, ch, core.UsbGuardUp{Devices: []core.RawDevice{{ID: id, Rule: blocked}}, Rules: []core.RawRule{}})
	})

	t.Run("owner lost mid-sync", func(t *testing.T) {
		addr := testbus.Start(t)
		fake := testbus.NewFakeUsbGuard(t, addr)
		c := New(testbus.Connect(t, addr))
		started := make(chan struct{})
		check := leakCheck(t)

		c.resync = func(ctx context.Context) (core.Event, error) {
			close(started)
			<-ctx.Done()

			return nil, ctx.Err()
		}

		ctx, cancel := context.WithCancel(context.Background())

		ch, err := c.Watch(ctx)
		if err != nil {
			t.Fatal(err)
		}

		<-started
		fake.Stop()
		expect(t, ch, core.UsbGuardDown{})
		cancel()
		expectClosed(t, ch)
		check()
	})
}

func TestWatchOwnerLossAndReturn(t *testing.T) {
	addr := testbus.Start(t)
	c := New(testbus.Connect(t, addr))
	ch := watch(t, c)

	// No owner at first.
	expect(t, ch, core.UsbGuardDown{})

	fake := testbus.NewFakeUsbGuard(t, addr)
	expect(t, ch, core.UsbGuardUp{Devices: []core.RawDevice{}, Rules: []core.RawRule{}})

	fake.Stop()
	expect(t, ch, core.UsbGuardDown{})

	// A restarted daemon with a device: full resync.
	again := testbus.NewFakeUsbGuard(t, addr)
	again.AddRule(ruleOK)

	expect(t, ch, core.UsbGuardUp{Devices: []core.RawDevice{}, Rules: rawRules(again.Rules())})

	// Signals of the new owner are accepted.
	id := again.Insert(phone)
	expect(t, ch, core.DeviceInserted{ID: core.DeviceID(id), Rule: phone})
}

// logRecorder is a Logf that tests can read while Watch writes.
type logRecorder struct {
	mu    sync.Mutex
	lines []string
}

func (l *logRecorder) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logRecorder) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return slices.Clone(l.lines)
}

// TestWatchSyncFailureRetries: a failed listing reports down once, logs the
// cause and retries while the owner stays, until the lists come.
func TestWatchSyncFailureRetries(t *testing.T) {
	for _, method := range []string{"listDevices", "listRules"} {
		t.Run(method, func(t *testing.T) {
			addr := testbus.Start(t)
			fake := testbus.NewFakeUsbGuard(t, addr)
			fake.FailNext(method, "org.freedesktop.DBus.Error.Failed", "daemon busy")
			fake.FailNext(method, "org.freedesktop.DBus.Error.Failed", "daemon busy")

			logs := &logRecorder{}
			c := New(testbus.Connect(t, addr))
			c.Logf = logs.logf
			c.retryBase = time.Millisecond
			ch := watch(t, c)

			expect(t, ch, core.UsbGuardDown{})
			expect(t, ch, core.UsbGuardUp{Devices: []core.RawDevice{}, Rules: []core.RawRule{}})

			lines := logs.all()
			if len(lines) != 2 || !strings.Contains(lines[0], "daemon busy") || !strings.Contains(lines[1], "attempt 2") {
				t.Fatalf("logs %q, want two failures with their cause", lines)
			}
		})
	}
}

func TestListCallsHaveDeadline(t *testing.T) {
	addr := testbus.Start(t)
	testbus.NewFakeUsbGuard(t, addr)
	c := New(testbus.Connect(t, addr))
	c.listTimeout = time.Nanosecond

	if _, err := c.ListRules(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ListRules = %v, want DeadlineExceeded", err)
	}

	if _, err := c.Resync(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Resync = %v, want DeadlineExceeded", err)
	}
}

// sendDirected delivers a signal straight to dest: the bus routes it there
// whatever the match rules say, so only the adapter's own checks stop it.
func sendDirected(t *testing.T, from *dbus.Conn, dest string, path dbus.ObjectPath, name string, body ...any) {
	t.Helper()

	i := strings.LastIndex(name, ".")
	iface, member := name[:i], name[i+1:]
	msg := &dbus.Message{
		Type: dbus.TypeSignal,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldPath:        dbus.MakeVariant(path),
			dbus.FieldInterface:   dbus.MakeVariant(iface),
			dbus.FieldMember:      dbus.MakeVariant(member),
			dbus.FieldDestination: dbus.MakeVariant(dest),
			dbus.FieldSignature:   dbus.MakeVariant(dbus.SignatureOf(body...)),
		},
		Body: body,
	}

	if call := from.Send(msg, nil); call.Err != nil {
		t.Fatal(call.Err)
	}
}

func TestForgedSignalsNeverReachCore(t *testing.T) {
	addr := testbus.Start(t)
	fake := testbus.NewFakeUsbGuard(t, addr)
	conn := testbus.Connect(t, addr)
	ch := watch(t, New(conn))
	expect(t, ch, core.UsbGuardUp{Devices: []core.RawDevice{}, Rules: []core.RawRule{}})

	forger := testbus.Connect(t, addr)
	me := conn.Names()[0]
	attrs := map[string]string{"id": "1a2b:3c4d"}
	forged := uint32(66)

	// Broadcast forgeries (filtered by the bus) and directed ones (reach our
	// connection; the adapter must drop them): a fake allow, a fake insert,
	// and a fake owner change claiming org.usbguard1 for the forger.
	for _, dest := range []string{"", me} {
		emit := func(path dbus.ObjectPath, name string, body ...any) {
			if dest == "" {
				if err := forger.Emit(path, name, body...); err != nil {
					t.Fatal(err)
				}

				return
			}

			sendDirected(t, forger, dest, path, name, body...)
		}

		emit(devicesPath, policyApplied, forged, uint32(0), phone, uint32(1), attrs)
		emit(devicesPath, presenceChanged, forged, uint32(1), uint32(0), phone, attrs)
		emit(dbusPath, ownerChanged, busName, "", forger.Names()[0])
		emit(devicesPath, policyApplied, forged, uint32(0), phone, uint32(1), attrs)
	}

	// A round trip on the forger's connection: the bus has routed all of its
	// signals before the genuine ones below.
	if err := forger.BusObject().Call("org.freedesktop.DBus.GetId", 0).Err; err != nil {
		t.Fatal(err)
	}

	id := fake.Insert(phone)
	blocked := "block" + phone[len("allow"):]

	expect(t, ch, core.DeviceInserted{ID: core.DeviceID(id), Rule: blocked})
	expect(t, ch, core.PolicyApplied{ID: core.DeviceID(id), Target: "block", Rule: blocked, RuleID: core.ImplicitID})
}

func TestWatchErrorsAndShutdown(t *testing.T) {
	t.Run("closed connection", func(t *testing.T) {
		conn := testbus.Connect(t, testbus.Start(t))
		_ = conn.Close()

		if _, err := New(conn).Watch(context.Background()); err == nil {
			t.Fatal("want error on closed connection")
		}
	})

	t.Run("owner lookup failure", func(t *testing.T) {
		c := New(testbus.Connect(t, testbus.Start(t)))
		c.nameOwner = func(context.Context) (string, error) { return "", errors.New("bus refused") }

		if _, err := c.Watch(context.Background()); err == nil {
			t.Fatal("want error")
		}
	})

	t.Run("owner lookup error from the bus", func(t *testing.T) {
		conn := testbus.Connect(t, testbus.Start(t))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if _, err := New(conn).busNameOwner(ctx); err == nil {
			t.Fatal("want error for a cancelled lookup")
		}
	})

	t.Run("connection lost closes channel", func(t *testing.T) {
		conn := testbus.Connect(t, testbus.Start(t))
		check := leakCheck(t)

		ch, err := New(conn).Watch(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		_ = conn.Close()
		expectClosed(t, ch)
		check()
	})

	t.Run("cancel with an event pending", func(t *testing.T) {
		addr := testbus.Start(t)
		fake := testbus.NewFakeUsbGuard(t, addr)
		c := New(testbus.Connect(t, addr))
		check := leakCheck(t)

		ctx, cancel := context.WithCancel(context.Background())

		ch, err := c.Watch(ctx)
		if err != nil {
			t.Fatal(err)
		}

		// Read nothing; insert and cancel: the pending send must not block exit.
		fake.Insert(phone)
		cancel()
		expectClosed(t, ch)
		check()
	})
}

func TestListRulesAndResync(t *testing.T) {
	addr := testbus.Start(t)
	fake := testbus.NewFakeUsbGuard(t, addr)
	fake.AddRule(ruleOK)
	fake.AddRule(`block id 5e6f:*`)
	id := fake.Insert(stick)
	c := New(testbus.Connect(t, addr))

	rules, err := c.ListRules(context.Background())
	if err != nil || !reflect.DeepEqual(rules, rawRules(fake.Rules())) {
		t.Fatalf("ListRules = %#v, %v", rules, err)
	}

	ev, err := c.Resync(context.Background())

	want := core.UsbGuardUp{
		Devices: []core.RawDevice{{ID: core.DeviceID(id), Rule: "block" + stick[len("allow"):]}},
		Rules:   rawRules(fake.Rules()),
	}
	if err != nil || !reflect.DeepEqual(ev, core.Event(want)) {
		t.Fatalf("Resync = %#v, %v", ev, err)
	}

	fake.FailNext("listRules", "org.freedesktop.DBus.Error.Failed", "daemon busy")

	if _, err = c.ListRules(context.Background()); err == nil {
		t.Fatal("ListRules: want error")
	}
}

func TestRunSetsInteractiveAndNoAutoStartFlags(t *testing.T) {
	addr := testbus.Start(t)
	mon := testbus.NewMonitor(t, addr)
	fake := testbus.NewFakeUsbGuard(t, addr)
	id := fake.Insert(phone)
	c := New(testbus.Connect(t, addr))
	ctx := context.Background()

	applied, err := c.Run(ctx, core.Call{Kind: core.CallApply, Device: core.DeviceID(id), Target: "allow", Permanent: true})
	if err != nil {
		t.Fatal(err)
	}

	rules := fake.Rules()
	if len(rules) != 1 || applied.RuleID != core.RuleID(rules[0].ID) || fake.Devices()[0].Target != testbus.TargetAllow {
		t.Fatalf("apply: result %v, rules %v, devices %v", applied, rules, fake.Devices())
	}

	appended, err := c.Run(ctx, core.Call{Kind: core.CallAppend, RuleText: `block id 0000:0001`, Parent: core.RootID})
	if err != nil {
		t.Fatal(err)
	}

	if rules = fake.Rules(); rules[0].ID != uint32(appended.RuleID) || rules[0].Text != `block id 0000:0001` {
		t.Fatalf("append at RootID: result %v, rules %v", appended, rules)
	}

	removed, err := c.Run(ctx, core.Call{Kind: core.CallRemove, Rule: appended.RuleID})
	if err != nil || removed != (core.StepResult{}) || len(fake.Rules()) != 1 {
		t.Fatalf("remove: %v, %v, rules %v", removed, err, fake.Rules())
	}

	if _, err = c.ListRules(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err = c.Resync(ctx); err != nil {
		t.Fatal(err)
	}

	const both = dbus.FlagNoAutoStart | dbus.FlagAllowInteractiveAuthorization

	tests := []struct {
		member string
		want   dbus.Flags
		mask   dbus.Flags
		n      int
		sig    string // wire signature (design section 3)
	}{
		{"org.usbguard.Devices1.applyDevicePolicy", both, both, 1, "uub"},
		{"org.usbguard.Policy1.appendRule", both, both, 1, "sub"},
		{"org.usbguard.Policy1.removeRule", both, both, 1, "u"},
		// Listing needs no password: no interactive flag.
		{"org.usbguard.Policy1.listRules", dbus.FlagNoAutoStart, both, 2, "s"},
		{"org.usbguard.Devices1.listDevices", dbus.FlagNoAutoStart, both, 1, "s"},
	}

	for _, tt := range tests {
		t.Run(tt.member, func(t *testing.T) {
			calls := mon.WaitCalls(tt.member, tt.n)
			if len(calls) != tt.n {
				t.Fatalf("%d calls, want %d", len(calls), tt.n)
			}

			for _, m := range calls {
				if m.Flags&tt.mask != tt.want {
					t.Errorf("flags %#x, want %#x", m.Flags&tt.mask, tt.want)
				}

				if dest, _ := m.Headers[dbus.FieldDestination].Value().(string); dest != busName {
					t.Errorf("destination %q", dest)
				}

				if sig, _ := m.Headers[dbus.FieldSignature].Value().(dbus.Signature); sig.String() != tt.sig {
					t.Errorf("signature %q, want %q", sig.String(), tt.sig)
				}
			}
		})
	}
}

func TestRunMapsCancel(t *testing.T) {
	calls := map[string]core.Call{
		"applyDevicePolicy": {Kind: core.CallApply, Target: "allow", Permanent: true},
		"appendRule":        {Kind: core.CallAppend, RuleText: `block id 0000:0001`, Parent: core.LastID},
		"removeRule":        {Kind: core.CallRemove, Rule: 1},
	}

	tests := []struct {
		name      string
		errName   string
		msg       string
		cancelled bool
	}{
		{"polkit cancelled", "org.freedesktop.PolicyKit1.Error.Cancelled", "Authentication dialog was dismissed", true},
		{"polkit not authorized", "org.freedesktop.PolicyKit1.Error.NotAuthorized", "denied", true},
		{"access denied", "org.freedesktop.DBus.Error.AccessDenied", "Access denied", true},
		{"failed, not authorized", "org.freedesktop.DBus.Error.Failed", "Not authorized", true},
		{"genuine failure", "org.freedesktop.DBus.Error.Failed", "rule syntax error", false},
	}

	for _, tt := range tests {
		for method, call := range calls {
			t.Run(tt.name+"/"+method, func(t *testing.T) {
				addr := testbus.Start(t)
				fake := testbus.NewFakeUsbGuard(t, addr)
				call.Device = core.DeviceID(fake.Insert(phone))
				fake.FailNext(method, tt.errName, tt.msg)

				res, err := New(testbus.Connect(t, addr)).Run(context.Background(), call)
				if err == nil || errors.Is(err, core.ErrCancelled) != tt.cancelled || res != (core.StepResult{}) {
					t.Fatalf("Run = %v, %v; cancelled want %v", res, err, tt.cancelled)
				}

				var derr dbus.Error
				if !errors.As(err, &derr) || derr.Name != tt.errName {
					t.Fatalf("D-Bus error name lost: %v", err)
				}
			})
		}
	}

	t.Run("multiple matching rules", func(t *testing.T) {
		addr := testbus.Start(t)
		fake := testbus.NewFakeUsbGuard(t, addr)
		fake.AddRule(ruleOK)
		fake.AddRule(`block` + ruleOK[len("allow"):])
		id := fake.Insert(phone)

		_, err := New(testbus.Connect(t, addr)).Run(context.Background(),
			core.Call{Kind: core.CallApply, Device: core.DeviceID(id), Target: "block", Permanent: true})
		if !errors.Is(err, core.ErrMultipleMatches) || errors.Is(err, core.ErrCancelled) {
			t.Fatalf("Run = %v; want ErrMultipleMatches", err)
		}
	})

	t.Run("cancelled context", func(t *testing.T) {
		addr := testbus.Start(t)
		testbus.NewFakeUsbGuard(t, addr)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := New(testbus.Connect(t, addr)).Run(ctx, core.Call{Kind: core.CallRemove, Rule: 1})
		if !errors.Is(err, context.Canceled) || errors.Is(err, core.ErrCancelled) {
			t.Fatalf("Run = %v; want context.Canceled, not a polkit cancel", err)
		}
	})

	t.Run("daemon down", func(t *testing.T) {
		addr := testbus.Start(t)
		testbus.NewFakeUsbGuard(t, addr).Stop()

		// NoAutoStart: a stopped USBGuard stays stopped and the call fails.
		if _, err := New(testbus.Connect(t, addr)).Run(context.Background(), core.Call{Kind: core.CallRemove, Rule: 1}); err == nil {
			t.Fatal("want error with USBGuard down")
		}
	})
}
