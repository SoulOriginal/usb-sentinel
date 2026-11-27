// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package polkitcall

import (
	"context"
	"errors"
	"testing"
	"usbsentinel/internal/core"
	"usbsentinel/internal/testbus"

	"github.com/godbus/dbus/v5"
)

const (
	systemd   = "org.freedesktop.systemd1"
	path      = dbus.ObjectPath("/org/freedesktop/systemd1")
	startUnit = "org.freedesktop.systemd1.Manager.StartUnit"
)

func TestCallBuildsInteractiveMessage(t *testing.T) {
	addr := testbus.Start(t)
	mon := testbus.NewMonitor(t, addr)
	fake := testbus.NewFakeSystemd(t, addr)

	var job dbus.ObjectPath
	if err := Call(context.Background(), testbus.Connect(t, addr), systemd, path, startUnit,
		[]any{"usbguard.service", "replace"}, &job); err != nil {
		t.Fatal(err)
	}

	if job == "" || len(fake.Started()) != 1 {
		t.Fatalf("job %q, started %v", job, fake.Started())
	}

	calls := mon.WaitCalls(startUnit, 1)
	if len(calls) != 1 {
		t.Fatalf("%d calls", len(calls))
	}

	m := calls[0]
	if want := dbus.FlagNoAutoStart | dbus.FlagAllowInteractiveAuthorization; m.Flags&want != want {
		t.Errorf("flags %#x, want %#x", m.Flags, want)
	}

	headers := map[dbus.HeaderField]any{
		dbus.FieldDestination: systemd,
		dbus.FieldPath:        path,
		dbus.FieldInterface:   "org.freedesktop.systemd1.Manager",
		dbus.FieldMember:      "StartUnit",
		dbus.FieldSignature:   dbus.ParseSignatureMust("ss"),
	}
	for field, want := range headers {
		if got := m.Headers[field].Value(); got != want {
			t.Errorf("header %d = %#v, want %#v", field, got, want)
		}
	}
}

func TestCallErrors(t *testing.T) {
	t.Run("cancelled dialog", func(t *testing.T) {
		addr := testbus.Start(t)
		fake := testbus.NewFakeSystemd(t, addr)
		fake.FailNext("org.freedesktop.PolicyKit1.Error.Cancelled", "dismissed")

		var job dbus.ObjectPath

		err := Call(context.Background(), testbus.Connect(t, addr), systemd, path, startUnit, []any{"a.service", "replace"}, &job)
		if !errors.Is(err, core.ErrCancelled) {
			t.Fatalf("Call = %v, want ErrCancelled", err)
		}
	})

	t.Run("cancelled context", func(t *testing.T) {
		addr := testbus.Start(t)
		testbus.NewFakeSystemd(t, addr)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := Call(ctx, testbus.Connect(t, addr), systemd, path, startUnit, []any{"a.service", "replace"})
		if !errors.Is(err, context.Canceled) || errors.Is(err, core.ErrCancelled) {
			t.Fatalf("Call = %v, want context.Canceled only", err)
		}
	})

	t.Run("no arguments, reply mismatch", func(t *testing.T) {
		addr := testbus.Start(t)
		testbus.NewFakeSystemd(t, addr)

		// Subscribe takes no arguments and returns nothing; asking for a
		// return value is a store error, not a cancel.
		var unexpected string

		err := Call(context.Background(), testbus.Connect(t, addr), systemd, path,
			"org.freedesktop.systemd1.Manager.Subscribe", nil, &unexpected)
		if err == nil || errors.Is(err, core.ErrCancelled) {
			t.Fatalf("Call = %v", err)
		}
	})
}
