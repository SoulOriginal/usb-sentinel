// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package systemd

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"testing"
	"time"
	"usbsentinel/internal/core"
	"usbsentinel/internal/testbus"

	"github.com/godbus/dbus/v5"
)

var units = []string{"usbguard.service", "usbguard-dbus.service"}

// leakCheck records the goroutine count now and returns a function that
// fails the test unless the count returns to it.
func leakCheck(t *testing.T) func() {
	t.Helper()

	before := runtime.NumGoroutine()

	return func() {
		t.Helper()

		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()

		timeout := time.After(5 * time.Second)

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

func TestStartUnitsOrder(t *testing.T) {
	addr := testbus.Start(t)
	mon := testbus.NewMonitor(t, addr)
	fake := testbus.NewFakeSystemd(t, addr)
	conn := testbus.Connect(t, addr)
	check := leakCheck(t)

	if err := StartUnits(context.Background(), conn, units...); err != nil {
		t.Fatal(err)
	}

	want := []testbus.StartCall{{Unit: units[0], Mode: "replace"}, {Unit: units[1], Mode: "replace"}}
	if got := fake.Started(); !reflect.DeepEqual(got, want) {
		t.Fatalf("started %v, want %v", got, want)
	}

	calls := mon.WaitCalls("org.freedesktop.systemd1.Manager.StartUnit", 2)
	if len(calls) != 2 {
		t.Fatalf("%d StartUnit calls", len(calls))
	}

	const both = dbus.FlagNoAutoStart | dbus.FlagAllowInteractiveAuthorization
	for _, m := range calls {
		if m.Flags&both != both {
			t.Errorf("StartUnit flags %#x, want %#x", m.Flags, both)
		}

		if sig, _ := m.Headers[dbus.FieldSignature].Value().(dbus.Signature); sig.String() != "ss" {
			t.Errorf("StartUnit signature %q, want \"ss\"", sig.String())
		}
	}

	if n := len(mon.WaitCalls("org.freedesktop.systemd1.Manager.Unsubscribe", 1)); n != 1 {
		t.Errorf("%d Unsubscribe calls, want 1", n)
	}

	// The monitor sees the call before the fake has handled it.
	if !testbus.WaitUntil(5*time.Second, func() bool { return !fake.Subscribed(conn.Names()[0]) }) {
		t.Error("still subscribed after StartUnits")
	}

	check()
}

// TestStartUnitsKeepsOtherSubscription: a connection that was already
// subscribed (systemd answers AlreadySubscribed) stays subscribed.
func TestStartUnitsKeepsOtherSubscription(t *testing.T) {
	addr := testbus.Start(t)
	mon := testbus.NewMonitor(t, addr)
	fake := testbus.NewFakeSystemd(t, addr)
	conn := testbus.Connect(t, addr)

	manager := conn.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1")
	if err := manager.Call("org.freedesktop.systemd1.Manager.Subscribe", 0).Err; err != nil {
		t.Fatal(err)
	}

	if err := StartUnits(context.Background(), conn, units...); err != nil {
		t.Fatal(err)
	}

	// Subscribe twice (ours, then StartUnits'), and a GetId round trip so
	// any Unsubscribe sent before it has been seen by the monitor.
	mon.WaitCalls("org.freedesktop.systemd1.Manager.Subscribe", 2)

	if err := conn.BusObject().Call("org.freedesktop.DBus.GetId", 0).Err; err != nil {
		t.Fatal(err)
	}

	mon.WaitCalls("org.freedesktop.DBus.GetId", 1)

	if n := len(mon.Calls("org.freedesktop.systemd1.Manager.Unsubscribe")); n != 0 || !fake.Subscribed(conn.Names()[0]) {
		t.Fatalf("%d Unsubscribe calls, subscribed %v; the earlier subscription must stay", n, fake.Subscribed(conn.Names()[0]))
	}
}

func TestStartUnitsWaitsForEachJob(t *testing.T) {
	t.Run("job still running", func(t *testing.T) {
		addr := testbus.Start(t)
		mon := testbus.NewMonitor(t, addr)
		fake := testbus.NewFakeSystemd(t, addr)
		fake.SetJobResult("")
		conn := testbus.Connect(t, addr)
		check := leakCheck(t)

		ctx, cancel := context.WithCancel(context.Background())
		errc := make(chan error, 1)

		go func() { errc <- StartUnits(ctx, conn, units...) }()

		mon.WaitCalls("StartUnit", 1)
		cancel()

		if err := <-errc; !errors.Is(err, context.Canceled) {
			t.Fatalf("StartUnits = %v, want context.Canceled", err)
		}

		if got := fake.Units(); !reflect.DeepEqual(got, units[:1]) {
			t.Fatalf("started %v: the second unit must wait for the first job", got)
		}

		check()
	})

	t.Run("job failed", func(t *testing.T) {
		addr := testbus.Start(t)
		fake := testbus.NewFakeSystemd(t, addr)
		fake.SetJobResult("failed")

		err := StartUnits(context.Background(), testbus.Connect(t, addr), units...)
		if err == nil || errors.Is(err, core.ErrCancelled) {
			t.Fatalf("StartUnits = %v, want a job failure", err)
		}

		if got := fake.Units(); !reflect.DeepEqual(got, units[:1]) {
			t.Fatalf("started %v after a failed job", got)
		}
	})
}

func TestStartUnitsErrors(t *testing.T) {
	t.Run("password dialog cancelled", func(t *testing.T) {
		addr := testbus.Start(t)
		fake := testbus.NewFakeSystemd(t, addr)
		fake.FailNext("org.freedesktop.DBus.Error.AccessDenied", "Access denied")

		err := StartUnits(context.Background(), testbus.Connect(t, addr), units...)
		if !errors.Is(err, core.ErrCancelled) || len(fake.Units()) != 0 {
			t.Fatalf("StartUnits = %v, started %v; want ErrCancelled, nothing started", err, fake.Units())
		}
	})

	t.Run("systemd absent", func(t *testing.T) {
		err := StartUnits(context.Background(), testbus.Connect(t, testbus.Start(t)), units...)
		if err == nil {
			t.Fatal("want error without systemd")
		}
	})

	t.Run("owner without Manager", func(t *testing.T) {
		addr := testbus.Start(t)

		// The name has an owner, but Subscribe finds no Manager object.
		impostor := testbus.Connect(t, addr)
		if _, err := impostor.RequestName("org.freedesktop.systemd1", dbus.NameFlagDoNotQueue); err != nil {
			t.Fatal(err)
		}

		if err := StartUnits(context.Background(), testbus.Connect(t, addr), units...); err == nil {
			t.Fatal("want error")
		}
	})

	t.Run("closed connection", func(t *testing.T) {
		conn := testbus.Connect(t, testbus.Start(t))
		_ = conn.Close()

		if err := StartUnits(context.Background(), conn, units...); err == nil {
			t.Fatal("want error on closed connection")
		}
	})
}
