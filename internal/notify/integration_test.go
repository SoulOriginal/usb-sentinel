// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package notify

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

const wait = 5 * time.Second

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

// expectClosed waits for ch to close, discarding events that were already
// pending when the watcher was cancelled.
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

// watched starts Watch on c and returns the event channel; the watcher stops
// with the test.
func watched(t *testing.T, c *Client) <-chan core.Event {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	ch, err := c.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}

	return ch
}

func TestNotifyReplaceClose(t *testing.T) {
	addr := testbus.Start(t)
	fake := testbus.NewFakeNotifications(t, addr)
	c := New(testbus.Connect(t, addr))
	watched(t, c)

	id, _, err := c.Notify(t.Context(), 0, core.Notification{
		Summary: "Keyboard <new>", Body: `a & "b" <i>`, Icon: "input-keyboard",
		Actions:  []core.Action{{Key: "allow", Label: "Allow"}, {Key: "block", Label: "Block"}},
		Critical: true,
	})
	if err != nil || id == 0 {
		t.Fatalf("Notify = %d, %v", id, err)
	}

	id2, _, err := c.Notify(t.Context(), id, core.Notification{Summary: "s", Body: "b"})
	if err != nil || id2 != id {
		t.Fatalf("replace = %d, %v; want %d", id2, err, id)
	}

	// a connected notice: transient, so it stays out of the notification history
	if _, _, err = c.Notify(t.Context(), 0, core.Notification{Summary: "Gaming Mouse connected", Body: "Mouse", Transient: true}); err != nil {
		t.Fatalf("transient Notify: %v", err)
	}

	posted := fake.Posted()
	if len(posted) != 3 {
		t.Fatalf("posted %d, want 3", len(posted))
	}

	crit, plain, transient := posted[0], posted[1], posted[2]

	if tr := transient.Hints["transient"].Value(); tr != true || transient.TimeoutMs != -1 || transient.ReplacesID != 0 {
		t.Errorf("transient hint %v timeout %d replaces %d; want true, -1, 0", tr, transient.TimeoutMs, transient.ReplacesID)
	}

	if _, ok := transient.Hints["resident"]; ok {
		t.Error("transient notification is resident")
	}

	if _, ok := plain.Hints["transient"]; ok {
		t.Error("a plain notification is transient")
	}

	if crit.AppName != "USB Guard" || crit.Icon != "input-keyboard" || crit.Summary != "Keyboard <new>" {
		t.Errorf("critical header = %+v", crit)
	}

	if crit.Body != "a &amp; &quot;b&quot; &lt;i&gt;" {
		t.Errorf("body = %q", crit.Body)
	}

	if !reflect.DeepEqual(crit.Actions, []string{"allow", "Allow", "block", "Block"}) {
		t.Errorf("actions = %v", crit.Actions)
	}

	if u := crit.Hints["urgency"].Value(); u != byte(2) || crit.TimeoutMs != 0 {
		t.Errorf("critical urgency %v timeout %d", u, crit.TimeoutMs)
	}

	if r := crit.Hints["resident"].Value(); r != true {
		t.Errorf("critical resident = %v, want true", r)
	}

	if _, ok := plain.Hints["resident"]; ok {
		t.Error("non-critical notification is resident")
	}

	if u := plain.Hints["urgency"].Value(); u != byte(1) || plain.TimeoutMs != -1 || plain.ReplacesID != id {
		t.Errorf("normal urgency %v timeout %d replaces %d", u, plain.TimeoutMs, plain.ReplacesID)
	}

	if err = c.Close(t.Context(), id); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if got := fake.Closed(); !reflect.DeepEqual(got, []uint32{id}) {
		t.Errorf("closed = %v", got)
	}
}

func TestOwnerTargeting(t *testing.T) {
	t.Run("calls go to the unique name with NoAutoStart", func(t *testing.T) {
		addr := testbus.Start(t)
		testbus.NewFakeNotifications(t, addr)
		mon := testbus.NewMonitor(t, addr)
		c := New(testbus.Connect(t, addr))
		watched(t, c)

		id, owner, err := c.Notify(t.Context(), 0, core.Notification{Summary: "s"})
		if err != nil {
			t.Fatal(err)
		}

		if err = c.Close(t.Context(), id); err != nil {
			t.Fatal(err)
		}

		if owner == "" || owner == busName || owner[0] != ':' {
			t.Fatalf("owner = %q, want a unique name", owner)
		}

		for _, member := range []string{"Notify", "CloseNotification"} {
			calls := mon.WaitCalls(member, 1)
			dest, _ := calls[0].Headers[dbus.FieldDestination].Value().(string)

			if dest != owner {
				t.Errorf("%s destination = %q, want %q", member, dest, owner)
			}

			if calls[0].Flags&dbus.FlagNoAutoStart == 0 {
				t.Errorf("%s lacks NoAutoStart", member)
			}
		}
	})

	t.Run("no owner known", func(t *testing.T) {
		addr := testbus.Start(t)
		mon := testbus.NewMonitor(t, addr)
		c := New(testbus.Connect(t, addr))

		if id, owner, err := c.Notify(t.Context(), 0, core.Notification{}); !errors.Is(err, errNoOwner) || id != 0 || owner != "" {
			t.Fatalf("Notify = %d, %q, %v; want errNoOwner", id, owner, err)
		}

		if err := c.Close(t.Context(), 1); err != nil {
			t.Fatalf("Close = %v, want nil", err)
		}

		// A later call proves the earlier ones, had they been sent, were seen.
		_ = c.conn.BusObject().Call("org.freedesktop.DBus.GetId", 0)

		if n := len(mon.Calls("Notify")) + len(mon.Calls("CloseNotification")); n != 0 {
			t.Errorf("%d calls sent without an owner", n)
		}
	})

	t.Run("owner gone", func(t *testing.T) {
		addr := testbus.Start(t)
		c := New(testbus.Connect(t, addr))
		c.setOwner(":1.999") // stale: nobody holds it

		tests := []struct {
			name string
			call func() error
		}{
			{"notify", func() error {
				// A failed post still names the owner it went to.
				_, owner, err := c.Notify(t.Context(), 0, core.Notification{})
				if owner != ":1.999" {
					t.Errorf("owner = %q, want the one tried", owner)
				}

				return err
			}},
			{"close", func() error { return c.Close(t.Context(), 1) }},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var derr dbus.Error
				if err := tt.call(); !errors.As(err, &derr) {
					t.Fatalf("err = %v, want a D-Bus error", err)
				}
			})
		}
	})

	t.Run("ctx bounds the calls", func(t *testing.T) {
		addr := testbus.Start(t)
		fake := testbus.NewFakeNotifications(t, addr)
		c := New(testbus.Connect(t, addr))
		watched(t, c)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		if _, owner, err := c.Notify(ctx, 0, core.Notification{Summary: "s"}); !errors.Is(err, context.Canceled) || owner == "" {
			t.Errorf("Notify = %q, %v; want the owner and context.Canceled", owner, err)
		}

		if err := c.Close(ctx, 1); !errors.Is(err, context.Canceled) {
			t.Errorf("Close = %v, want context.Canceled", err)
		}

		if n := len(fake.Posted()); n != 0 {
			t.Errorf("%d posted with a cancelled ctx", n)
		}
	})

	t.Run("after restart targets new owner", func(t *testing.T) {
		addr := testbus.Start(t)
		fake := testbus.NewFakeNotifications(t, addr)
		c := New(testbus.Connect(t, addr))
		ch := watched(t, c)

		_, first, err := c.Notify(t.Context(), 0, core.Notification{Summary: "a"})
		if err != nil {
			t.Fatal(err)
		}

		fake.Close()
		fake2 := testbus.NewFakeNotifications(t, addr)

		got, ok := next(t, ch).(core.NotifierRestarted)
		if !ok || got.Owner == "" || got.Owner == first {
			t.Fatalf("restart event = %#v, first owner %q", got, first)
		}

		_, second, err := c.Notify(t.Context(), 0, core.Notification{Summary: "b"})
		if err != nil || second != got.Owner {
			t.Fatalf("Notify owner = %q, %v; want %q", second, err, got.Owner)
		}

		if len(fake2.Posted()) != 1 {
			t.Errorf("new server saw %d posts, want 1", len(fake2.Posted()))
		}
	})
}

func TestActionAndClosedSignals(t *testing.T) {
	addr := testbus.Start(t)
	fake := testbus.NewFakeNotifications(t, addr)
	c := New(testbus.Connect(t, addr))
	check := leakCheck(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch, err := c.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}

	id, _, err := c.Notify(t.Context(), 0, core.Notification{Summary: "s", Body: "b"})
	if err != nil {
		t.Fatal(err)
	}

	fake.Invoke(id, "allow")

	if got := next(t, ch); got != (core.NotificationAction{ID: id, Action: "allow"}) {
		t.Fatalf("got %#v", got)
	}

	if got := next(t, ch); got != (core.NotificationClosed{ID: id, Reason: 2}) {
		t.Fatalf("got %#v", got)
	}

	if err = c.Close(t.Context(), id); err != nil { // already closed: no signal
		t.Fatal(err)
	}

	id2, _, _ := c.Notify(t.Context(), 0, core.Notification{Summary: "s2"})
	fake.UserClose(id2)

	if got := next(t, ch); got != (core.NotificationClosed{ID: id2, Reason: 2}) {
		t.Fatalf("got %#v", got)
	}

	id3, _, _ := c.Notify(t.Context(), 0, core.Notification{Summary: "s3"})
	if err = c.Close(t.Context(), id3); err != nil {
		t.Fatal(err)
	}

	if got := next(t, ch); got != (core.NotificationClosed{ID: id3, Reason: 3}) {
		t.Fatalf("got %#v", got)
	}

	cancel()
	expectClosed(t, ch)
	check()
}

func TestForgedSignalsNotForwarded(t *testing.T) {
	addr := testbus.Start(t)
	fake := testbus.NewFakeNotifications(t, addr)
	c := New(testbus.Connect(t, addr))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch, err := c.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}

	forger := testbus.Connect(t, addr)
	path := dbus.ObjectPath("/org/freedesktop/Notifications")

	// A forged owner change, then an action from the same forger.
	if err = forger.Emit("/org/freedesktop/DBus", "org.freedesktop.DBus.NameOwnerChanged",
		"org.freedesktop.Notifications", "", forger.Names()[0]); err != nil {
		t.Fatal(err)
	}

	for _, member := range []string{"ActionInvoked", "NotificationClosed"} {
		var args []any
		if member == "ActionInvoked" {
			args = []any{uint32(66), "allow"}
		} else {
			args = []any{uint32(66), uint32(2)}
		}

		if err = forger.Emit(path, "org.freedesktop.Notifications."+member, args...); err != nil {
			t.Fatal(err)
		}
	}

	// The real server's signal, sent after the forgeries, arrives first.
	fake.Invoke(7, "block")

	if got := next(t, ch); got != (core.NotificationAction{ID: 7, Action: "block"}) {
		t.Fatalf("got %#v, want the genuine action only", got)
	}

	if got := next(t, ch); got != (core.NotificationClosed{ID: 7, Reason: 2}) {
		t.Fatalf("got %#v", got)
	}
}

func TestRestartDetected(t *testing.T) {
	addr := testbus.Start(t)
	fake := testbus.NewFakeNotifications(t, addr)
	c := New(testbus.Connect(t, addr))
	ch := watched(t, c)

	fake.Close()
	testbus.NewFakeNotifications(t, addr)

	if got, ok := next(t, ch).(core.NotifierRestarted); !ok || got.Owner == "" {
		t.Fatalf("got %#v, want NotifierRestarted with an owner", got)
	}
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
		c.nameOwner = func(context.Context) (string, error) { return "", errors.New("boom") }

		if _, err := c.Watch(context.Background()); err == nil {
			t.Fatal("want error")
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
		fake := testbus.NewFakeNotifications(t, addr)
		c := New(testbus.Connect(t, addr))
		check := leakCheck(t)

		ctx, cancel := context.WithCancel(context.Background())

		ch, err := c.Watch(ctx)
		if err != nil {
			t.Fatal(err)
		}

		// Emit, do not read, cancel: the pending send must not block exit.
		fake.UserClose(1)
		fake.UserClose(2)
		cancel()
		expectClosed(t, ch)
		check()
	})
}
