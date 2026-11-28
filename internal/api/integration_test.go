// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package api

import (
	"context"
	"errors"
	"net"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"usbsentinel/internal/core"
	"usbsentinel/internal/rule"
	"usbsentinel/internal/testbus"

	"github.com/godbus/dbus/v5"
)

const wait = 5 * time.Second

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

// export starts a bus and exports a service on its own connection.
func export(t *testing.T) (addr string, conn *dbus.Conn, svc *Service) {
	t.Helper()

	addr = testbus.Start(t)
	conn = testbus.Connect(t, addr)

	svc, err := Export(conn)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}

	return addr, conn, svc
}

// callAsync calls member on the service and delivers the finished call.
func callAsync(c *dbus.Conn, member string, args ...any) <-chan *dbus.Call {
	done := make(chan *dbus.Call, 1)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()

		done <- c.Object(BusName, ObjectPath).CallWithContext(ctx, Interface+"."+member, 0, args...)
	}()

	return done
}

func finished(t *testing.T, done <-chan *dbus.Call) *dbus.Call {
	t.Helper()

	select {
	case c := <-done:
		return c
	case <-time.After(wait):
		t.Fatal("timed out waiting for the call")
	}

	return nil
}

func nextRequest(t *testing.T, svc *Service) Request {
	t.Helper()

	select {
	case r := <-svc.Requests():
		return r
	case <-time.After(wait):
		t.Fatal("timed out waiting for a request")
	}

	return Request{}
}

func nextEvent(t *testing.T, ch <-chan core.Event) core.Event {
	t.Helper()

	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("attachments closed")
		}

		return ev
	case <-time.After(wait):
		t.Fatal("timed out waiting for an attachment event")
	}

	return nil
}

// nextSignal returns the next signal from the service's object, skipping the
// bus daemon's own (NameAcquired reaches every channel).
func nextSignal(t *testing.T, ch <-chan *dbus.Signal) *dbus.Signal {
	t.Helper()

	timeout := time.After(wait)

	for {
		select {
		case s := <-ch:
			if s.Path == ObjectPath {
				return s
			}
		case <-timeout:
			t.Fatal("timed out waiting for a signal")

			return nil
		}
	}
}

func badKeyMessage(s string) string {
	_, err := core.ParseKey(s)

	return core.Message(err)
}

func TestMethodsRoundTrip(t *testing.T) {
	addr, _, svc := export(t)
	client := testbus.Connect(t, addr)
	key := core.Key("1a2b\x00NP7EXAMPLE001")

	tests := []struct {
		name   string
		member string
		args   []any
		want   core.Command
		noOut  bool
	}{
		{name: "AllowMode", member: "AllowMode", args: []any{uint32(27)}, want: core.Command{Kind: core.CmdAllowMode, Device: 27}},
		{name: "AllowOnce", member: "AllowOnce", args: []any{uint32(27)}, want: core.Command{Kind: core.CmdAllowOnce, Device: 27}},
		{name: "AllowDevice", member: "AllowDevice", args: []any{uint32(27)}, want: core.Command{Kind: core.CmdAllowDevice, Device: 27}},
		{name: "Dismiss", member: "Dismiss", args: []any{uint32(27)}, want: core.Command{Kind: core.CmdDismiss, Device: 27}},
		{name: "BlockNow", member: "BlockNow", args: []any{uint32(28)}, want: core.Command{Kind: core.CmdBlockNow, Device: 28}},
		{name: "BlockMode", member: "BlockMode", args: []any{uint32(28)}, want: core.Command{Kind: core.CmdBlockMode, Device: 28}},
		{name: "BlockDevice", member: "BlockDevice", args: []any{uint32(28)}, want: core.Command{Kind: core.CmdBlockDevice, Device: 28}},
		{name: "RemoveRule", member: "RemoveRule", args: []any{uint32(9)}, want: core.Command{Kind: core.CmdRemoveRule, Rule: 9}},
		{
			name: "ForgetDevice external key", member: "ForgetDevice", args: []any{key.External()},
			want: core.Command{Kind: core.CmdForgetDevice, Key: key},
		},
		{
			name: "ForgetDevice escaped percent", member: "ForgetDevice", args: []any{"1a2b%00NP7%25X"},
			want: core.Command{Kind: core.CmdForgetDevice, Key: core.Key("1a2b\x00NP7%X")},
		},
		{
			name: "ForgetMode", member: "ForgetMode", args: []any{key.External(), "1a2b:0002:Ef56Gh78"},
			want: core.Command{Kind: core.CmdForgetMode, Key: key, ModeRef: "1a2b:0002:Ef56Gh78"},
		},
		{
			name: "SetModeRule allow", member: "SetModeRule", args: []any{"1a2b:0001:Ab12Cd34", "allow"},
			want: core.Command{Kind: core.CmdSetModeRule, ModeRef: "1a2b:0001:Ab12Cd34", Target: rule.TargetAllow},
		},
		{
			name: "SetModeRule block", member: "SetModeRule", args: []any{"1a2b:0002:Ef56Gh78", "block"},
			want: core.Command{Kind: core.CmdSetModeRule, ModeRef: "1a2b:0002:Ef56Gh78", Target: rule.TargetBlock},
		},
		{name: "Undo", member: "Undo", args: []any{uint32(3)}, want: core.Command{Kind: core.CmdUndo, Request: 3}},
		{name: "StartUsbGuard", member: "StartUsbGuard", want: core.Command{Kind: core.CmdStartUsbGuard}},
		{name: "Refresh", member: "Refresh", want: core.Command{Kind: core.CmdRefresh}, noOut: true},
		{
			name: "SetPreferences", member: "SetPreferences",
			args: []any{map[string]dbus.Variant{
				PrefDefaultAnswer:    dbus.MakeVariant("allow-mode"),
				PrefConnectedNotices: dbus.MakeVariant("unknown"),
				"aLaterSetting":      dbus.MakeVariant(uint32(3)), // unknown keys are skipped
			}},
			want: core.Command{Kind: core.CmdSetPreferences, Prefs: core.Preferences{
				DefaultAnswer: core.AnswerAllowMode, ConnectedNotices: core.NoticesUnknown,
			}},
			noOut: true,
		},
		{
			name: "SetPreferences, one key", member: "SetPreferences",
			args:  []any{map[string]dbus.Variant{PrefConnectedNotices: dbus.MakeVariant("never")}},
			want:  core.Command{Kind: core.CmdSetPreferences, Prefs: core.Preferences{ConnectedNotices: core.NoticesNever}},
			noOut: true,
		},
	}

	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			done := callAsync(client, tc.member, tc.args...)

			req := nextRequest(t, svc)
			if req.Cmd != tc.want || req.Sender != client.Names()[0] {
				t.Errorf("request = %+v from %q; want %+v from %q", req.Cmd, req.Sender, tc.want, client.Names()[0])
			}

			id := core.RequestID(100 + i)
			req.Reply <- Reply{Request: id}

			call := finished(t, done)
			if call.Err != nil {
				t.Fatalf("call: %v", call.Err)
			}

			if tc.noOut {
				if len(call.Body) != 0 {
					t.Errorf("reply body = %v; want none", call.Body)
				}

				return
			}

			var got uint32
			if err := call.Store(&got); err != nil || got != uint32(id) {
				t.Errorf("reply = %v (%v); want %d", got, err, id)
			}
		})
	}
}

func TestErrorsMapped(t *testing.T) {
	addr, _, svc := export(t)
	client := testbus.Connect(t, addr)

	tests := []struct {
		name     string
		member   string
		arg      any
		reply    error // nil: no request expected
		wantName string
		wantMsg  string
	}{
		{name: "core error", member: "AllowMode", arg: uint32(27), reply: core.ErrDeviceGone, wantName: "DeviceGone", wantMsg: core.Message(core.ErrDeviceGone)},
		{
			name: "wrapped cancel", member: "BlockDevice", arg: uint32(27),
			reply: errors.Join(errors.New("usbguard: applyDevicePolicy"), core.ErrCancelled), wantName: "Cancelled",
			wantMsg: "Password dialog closed. Nothing was changed.",
		},
		{name: "unknown error", member: "Undo", arg: uint32(3), reply: errors.New("disk on fire"), wantName: "Failed", wantMsg: "disk on fire"},
		{name: "malformed key", member: "ForgetDevice", arg: "1a2b%zzNP7", wantName: "Failed", wantMsg: badKeyMessage("1a2b%zzNP7")},
		{name: "raw percent in key", member: "ForgetDevice", arg: "1a2b%", wantName: "Failed", wantMsg: badKeyMessage("1a2b%")},
		{
			name: "preference of another type", member: "SetPreferences",
			arg:      map[string]dbus.Variant{PrefDefaultAnswer: dbus.MakeVariant(true)},
			wantName: "BadPreference", wantMsg: core.Message(core.ErrBadPreference),
		},
		{
			name: "notices setting of another type", member: "SetPreferences",
			arg:      map[string]dbus.Variant{PrefConnectedNotices: dbus.MakeVariant(int32(2))},
			wantName: "BadPreference", wantMsg: core.Message(core.ErrBadPreference),
		},
		{
			name: "empty default answer", member: "SetPreferences",
			arg:      map[string]dbus.Variant{PrefDefaultAnswer: dbus.MakeVariant("")},
			wantName: "BadPreference", wantMsg: core.Message(core.ErrBadPreference),
		},
		{
			name: "empty notices setting", member: "SetPreferences",
			arg:      map[string]dbus.Variant{PrefDefaultAnswer: dbus.MakeVariant("allow-mode"), PrefConnectedNotices: dbus.MakeVariant("")},
			wantName: "BadPreference", wantMsg: core.Message(core.ErrBadPreference),
		},
		{
			name: "preference the core refuses", member: "SetPreferences",
			arg:   map[string]dbus.Variant{PrefDefaultAnswer: dbus.MakeVariant("dismiss")},
			reply: core.ErrBadPreference, wantName: "BadPreference", wantMsg: core.Message(core.ErrBadPreference),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			done := callAsync(client, tc.member, tc.arg)

			if tc.reply != nil {
				nextRequest(t, svc).Reply <- Reply{Err: tc.reply}
			}

			call := finished(t, done)

			var got dbus.Error
			if !errors.As(call.Err, &got) {
				t.Fatalf("call error = %v; want a D-Bus error", call.Err)
			}

			if got.Name != Interface+".Error."+tc.wantName || !reflect.DeepEqual(got.Body, []any{tc.wantMsg}) {
				t.Errorf("error = %s %v; want %s [%s]", got.Name, got.Body, tc.wantName, tc.wantMsg)
			}

			select {
			case r := <-svc.Requests():
				t.Errorf("unexpected request %+v", r.Cmd)
			default:
			}
		})
	}
}

// ForgetMode refuses a malformed device key itself, as ForgetDevice does.
func TestForgetModeMalformedKey(t *testing.T) {
	addr, _, svc := export(t)
	client := testbus.Connect(t, addr)

	call := finished(t, callAsync(client, "ForgetMode", "1a2b%zzNP7", "1a2b:0002:Ef56Gh78"))

	var got dbus.Error
	if !errors.As(call.Err, &got) || got.Name != Interface+".Error.Failed" ||
		!reflect.DeepEqual(got.Body, []any{badKeyMessage("1a2b%zzNP7")}) {
		t.Errorf("error = %v; want Failed with the key's message", call.Err)
	}

	select {
	case r := <-svc.Requests():
		t.Errorf("unexpected request %+v", r.Cmd)
	default:
	}
}

func TestSnapshotPropertiesChanged(t *testing.T) {
	addr, _, svc := export(t)
	client := testbus.Connect(t, addr)

	sigs := make(chan *dbus.Signal, 8)
	client.Signal(sigs)

	if err := client.AddMatchSignal(
		dbus.WithMatchSender(BusName), dbus.WithMatchObjectPath(ObjectPath),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged"),
	); err != nil {
		t.Fatalf("AddMatchSignal: %v", err)
	}

	values := []string{`{"schema":1,"seq":1}`, `{"schema":1,"seq":2,"usbguard":"up"}`, `{"schema":1,"seq":3}`}
	// An unchanged value emits nothing: the duplicates must not show up
	// between the signals below.
	for _, v := range values {
		svc.SetSnapshot(v)
		svc.SetSnapshot(v)
	}

	for _, v := range values {
		t.Run(v, func(t *testing.T) {
			sig := nextSignal(t, sigs)
			want := []any{Interface, map[string]dbus.Variant{"Snapshot": dbus.MakeVariant(v)}, []string{}}

			if !reflect.DeepEqual(sig.Body, want) {
				t.Errorf("PropertiesChanged = %v; want %v", sig.Body, want)
			}
		})
	}

	t.Run("get", func(t *testing.T) {
		got, err := client.Object(BusName, ObjectPath).GetProperty(Interface + ".Snapshot")
		if err != nil || got.Value() != values[2] {
			t.Errorf("Snapshot = %v (%v); want %s", got, err, values[2])
		}
	})
}

func TestAttachDetach(t *testing.T) {
	t.Run("view leaves", func(t *testing.T) {
		addr, _, svc := export(t)
		view := testbus.Connect(t, addr)
		bystander := testbus.Connect(t, addr)
		name := view.Names()[0]

		for range 2 { // the second Attach from the same view adds nothing
			if c := finished(t, callAsync(view, "Attach")); c.Err != nil {
				t.Fatalf("Attach: %v", c.Err)
			}
		}

		if ev := nextEvent(t, svc.Attachments()); ev != (core.ViewAttached{Name: name}) {
			t.Fatalf("event = %#v; want ViewAttached{%s}", ev, name)
		}

		_ = bystander.Close() // never attached: no event
		_ = view.Close()

		if ev := nextEvent(t, svc.Attachments()); ev != (core.ViewDetached{Name: name}) {
			t.Errorf("event = %#v; want ViewDetached{%s}", ev, name)
		}
	})

	t.Run("caller already gone", func(t *testing.T) {
		_, _, svc := export(t)

		if err := (methods{svc}).Attach(":1.4040"); err != nil {
			t.Fatalf("Attach: %v", err)
		}

		want := []core.Event{core.ViewAttached{Name: ":1.4040"}, core.ViewDetached{Name: ":1.4040"}}
		for _, w := range want {
			if ev := nextEvent(t, svc.Attachments()); ev != w {
				t.Errorf("event = %#v; want %#v", ev, w)
			}
		}
	})
}

func TestDetach(t *testing.T) {
	call := func(t *testing.T, c *dbus.Conn, member string) {
		t.Helper()

		if r := finished(t, callAsync(c, member)); r.Err != nil {
			t.Fatalf("%s: %v", member, r.Err)
		}
	}

	events := func(t *testing.T, svc *Service, want ...core.Event) {
		t.Helper()

		for _, w := range want {
			if ev := nextEvent(t, svc.Attachments()); ev != w {
				t.Fatalf("event = %#v; want %#v", ev, w)
			}
		}
	}

	t.Run("attach then detach", func(t *testing.T) {
		addr, _, svc := export(t)
		view := testbus.Connect(t, addr) // stays on the bus, like plasmashell
		name := view.Names()[0]

		call(t, view, "Attach")
		call(t, view, "Detach")
		events(t, svc, core.ViewAttached{Name: name}, core.ViewDetached{Name: name})
	})

	t.Run("counted per sender", func(t *testing.T) {
		addr, _, svc := export(t)
		view := testbus.Connect(t, addr)
		other := testbus.Connect(t, addr)
		name := view.Names()[0]

		call(t, view, "Attach")
		call(t, view, "Attach")
		call(t, view, "Detach")  // one applet left: still a view
		call(t, other, "Detach") // never attached: harmless
		call(t, view, "Detach")
		events(t, svc, core.ViewAttached{Name: name}, core.ViewDetached{Name: name})

		select {
		case ev := <-svc.Attachments():
			t.Errorf("extra event %#v", ev)
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("name vanishes with a count", func(t *testing.T) {
		addr, _, svc := export(t)
		view := testbus.Connect(t, addr)
		name := view.Names()[0]

		call(t, view, "Attach")
		call(t, view, "Attach")
		_ = view.Close()
		events(t, svc, core.ViewAttached{Name: name}, core.ViewDetached{Name: name})
	})
}

func TestNameTaken(t *testing.T) {
	addr, first, _ := export(t)
	second := testbus.Connect(t, addr)

	t.Run("second service", func(t *testing.T) {
		if _, err := Export(second); !errors.Is(err, ErrNameTaken) {
			t.Fatalf("Export = %v; want ErrNameTaken", err)
		}

		call := second.Object(second.Names()[0], ObjectPath).Call(Interface+".Refresh", 0)

		var got dbus.Error
		if !errors.As(call.Err, &got) || !strings.HasPrefix(got.Name, "org.freedesktop.DBus.Error.Unknown") {
			t.Errorf("call on the refused service = %v; want an unknown-object error", call.Err)
		}

		var owner string
		if err := second.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, BusName).Store(&owner); err != nil || owner != first.Names()[0] {
			t.Errorf("owner = %q (%v); want %q", owner, err, first.Names()[0])
		}
	})

	t.Run("closed connection", func(t *testing.T) {
		closed := testbus.Connect(t, addr)
		_ = closed.Close()

		// godbus reports either its own ErrClosed or the socket's.
		if _, err := Export(closed); !errors.Is(err, dbus.ErrClosed) && !errors.Is(err, net.ErrClosed) {
			t.Errorf("Export = %v; want a closed-connection error", err)
		}
	})
}

func TestSignals(t *testing.T) {
	addr, _, svc := export(t)
	client := testbus.Connect(t, addr)

	sigs := make(chan *dbus.Signal, 8)
	client.Signal(sigs)

	if err := client.AddMatchSignal(dbus.WithMatchSender(BusName), dbus.WithMatchInterface(Interface)); err != nil {
		t.Fatalf("AddMatchSignal: %v", err)
	}

	tests := []struct {
		name     string
		emit     func() error
		wantName string
		wantBody []any
	}{
		{
			name:     "AttentionRequested carries the external key",
			emit:     func() error { return svc.EmitAttention(core.Key("1a2b\x00NP7%EXAMPLE")) },
			wantName: "AttentionRequested", wantBody: []any{"1a2b%00NP7%25EXAMPLE"},
		},
		{
			name:     "CommandFinished",
			emit:     func() error { return svc.EmitCommandFinished(3, false, "Password dialog closed. Nothing was changed.") },
			wantName: "CommandFinished", wantBody: []any{uint32(3), false, "Password dialog closed. Nothing was changed."},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.emit(); err != nil {
				t.Fatalf("emit: %v", err)
			}

			sig := nextSignal(t, sigs)
			if sig.Name != Interface+"."+tc.wantName || sig.Path != ObjectPath || !reflect.DeepEqual(sig.Body, tc.wantBody) {
				t.Errorf("signal = %s %s %v; want %s %v", sig.Name, sig.Path, sig.Body, tc.wantName, tc.wantBody)
			}
		})
	}
}

// TestShow: Show emits ShowRequested once while a view is attached, from any
// caller, and answers NoView without a signal once no view is left.
func TestShow(t *testing.T) {
	call := func(t *testing.T, c *dbus.Conn, member string) {
		t.Helper()

		if r := finished(t, callAsync(c, member)); r.Err != nil {
			t.Fatalf("%s: %v", member, r.Err)
		}
	}

	// listen subscribes a client to the service's signals.
	listen := func(t *testing.T, addr string) <-chan *dbus.Signal {
		t.Helper()

		c := testbus.Connect(t, addr)
		sigs := make(chan *dbus.Signal, 8)
		c.Signal(sigs)

		if err := c.AddMatchSignal(dbus.WithMatchSender(BusName), dbus.WithMatchInterface(Interface)); err != nil {
			t.Fatalf("AddMatchSignal: %v", err)
		}

		return sigs
	}

	quiet := func(t *testing.T, sigs <-chan *dbus.Signal) {
		t.Helper()

		select {
		case s := <-sigs:
			if s.Path == ObjectPath {
				t.Errorf("extra signal %s %v", s.Name, s.Body)
			}
		case <-time.After(50 * time.Millisecond):
		}
	}

	noView := func(t *testing.T, c *dbus.Conn, sigs <-chan *dbus.Signal) {
		t.Helper()

		r := finished(t, callAsync(c, "Show"))

		var got dbus.Error
		if !errors.As(r.Err, &got) || got.Name != Interface+".Error.NoView" ||
			!reflect.DeepEqual(got.Body, []any{"The USB Guard widget is not running"}) {
			t.Errorf("Show = %v; want %s.Error.NoView", r.Err, Interface)
		}

		quiet(t, sigs)
	}

	t.Run("no view", func(t *testing.T) {
		addr, _, _ := export(t)
		sigs := listen(t, addr)
		noView(t, testbus.Connect(t, addr), sigs)
	})

	t.Run("view attached", func(t *testing.T) {
		addr, _, svc := export(t)
		sigs := listen(t, addr)
		view := testbus.Connect(t, addr)
		other := testbus.Connect(t, addr) // another applet, never attached

		call(t, view, "Attach")
		nextEvent(t, svc.Attachments())
		call(t, other, "Show")

		sig := nextSignal(t, sigs)
		if sig.Name != Interface+".ShowRequested" || len(sig.Body) != 0 {
			t.Errorf("signal = %s %v; want ShowRequested with no body", sig.Name, sig.Body)
		}

		quiet(t, sigs)
	})

	t.Run("view detached", func(t *testing.T) {
		addr, _, svc := export(t)
		sigs := listen(t, addr)
		view := testbus.Connect(t, addr)

		call(t, view, "Attach")
		call(t, view, "Detach")
		nextEvent(t, svc.Attachments())
		nextEvent(t, svc.Attachments())
		noView(t, view, sigs)
	})

	t.Run("view vanished", func(t *testing.T) {
		addr, _, svc := export(t)
		sigs := listen(t, addr)
		view := testbus.Connect(t, addr)

		name := view.Names()[0]

		call(t, view, "Attach")
		nextEvent(t, svc.Attachments())

		_ = view.Close()

		if ev := nextEvent(t, svc.Attachments()); ev != (core.ViewDetached{Name: name}) {
			t.Fatalf("event = %#v; want ViewDetached", ev)
		}

		noView(t, testbus.Connect(t, addr), sigs)
	})
}

func TestIntrospectOverBus(t *testing.T) {
	addr, _, _ := export(t)
	client := testbus.Connect(t, addr)

	var got string
	if err := client.Object(BusName, ObjectPath).Call("org.freedesktop.DBus.Introspectable.Introspect", 0).Store(&got); err != nil || got != introspection {
		t.Errorf("Introspect = %q (%v)", got, err)
	}
}

// TestStopped: once the service's connection closes, waiting and new
// handlers return, signals report ErrClosed and no goroutine stays behind.
func TestStopped(t *testing.T) {
	addr := testbus.Start(t)
	client := testbus.Connect(t, addr)
	check := leakCheck(t)

	conn := testbus.Connect(t, addr)

	svc, err := Export(conn)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}

	if c := finished(t, callAsync(client, "Attach")); c.Err != nil {
		t.Fatalf("Attach: %v", c.Err)
	}

	nextEvent(t, svc.Attachments())

	waiting := make(chan *dbus.Error, 1)

	go func() {
		_, err := (methods{svc}).AllowMode(":1.4041", 27)
		waiting <- err
	}()

	nextRequest(t, svc)
	_ = conn.Close()

	isStopped := func(err *dbus.Error) bool {
		return err != nil && err.Name == Interface+".Error.Failed" && reflect.DeepEqual(err.Body, []any{errStopped.Error()})
	}

	tests := []struct {
		name string
		ok   func() bool
	}{
		{name: "waiting handler returns", ok: func() bool {
			select {
			case err := <-waiting:
				return isStopped(err)
			case <-time.After(wait):
				return false
			}
		}},
		{name: "new call fails", ok: func() bool { _, err := (methods{svc}).Undo(":1.4041", 3); return isStopped(err) }},
		{name: "attach fails", ok: func() bool { return isStopped((methods{svc}).Attach(":1.4041")) }},
		{name: "detach fails", ok: func() bool { return isStopped((methods{svc}).Detach(":1.4041")) }},
		{name: "show fails", ok: func() bool { return isStopped((methods{svc}).Show(":1.4041")) }},
		{name: "attention fails", ok: func() bool { return errors.Is(svc.EmitAttention("1a2b\x00X"), dbus.ErrClosed) }},
		{name: "finished fails", ok: func() bool { return errors.Is(svc.EmitCommandFinished(3, true, ""), dbus.ErrClosed) }},
		{name: "snapshot is kept", ok: func() bool {
			svc.SetSnapshot(`{"schema":1}`)
			v, _ := (properties{svc}).Get(Interface, "Snapshot")

			return v.Value() == `{"schema":1}`
		}},
		{name: "attachments close", ok: func() bool {
			for {
				select {
				case _, open := <-svc.Attachments():
					if !open {
						return true
					}
				case <-time.After(wait):
					return false
				}
			}
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.ok() {
				t.Error("failed")
			}
		})
	}

	check()
}

// TestConcurrentCalls1000: 50 clients × 20 calls in flight at once are all
// answered, in under 10 s, and leave no goroutine behind.
func TestConcurrentCalls1000(t *testing.T) {
	const clients, calls = 50, 20

	addr := testbus.Start(t)
	conns := make([]*dbus.Conn, clients)

	for i := range conns {
		conns[i] = testbus.Connect(t, addr)
	}

	check := leakCheck(t)
	conn := testbus.Connect(t, addr)

	svc, err := Export(conn)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}

	stop := make(chan struct{})

	var wg sync.WaitGroup

	wg.Go(func() {
		next := core.RequestID(0)

		for {
			select {
			case r := <-svc.Requests():
				next++
				r.Reply <- Reply{Request: next}
			case <-stop:
				return
			}
		}
	})

	done := make(chan *dbus.Call, clients*calls)

	for _, c := range conns {
		for range calls {
			c.Object(BusName, ObjectPath).Go(Interface+".AllowMode", 0, done, uint32(27))
		}
	}

	deadline := time.After(10 * time.Second)
	seen := map[uint32]bool{}

	for range clients * calls {
		select {
		case c := <-done:
			var id uint32
			if err := c.Store(&id); err != nil || seen[id] {
				t.Fatalf("reply %d: %v (duplicate %v)", id, err, seen[id])
			}

			seen[id] = true
		case <-deadline:
			t.Fatalf("only %d of %d calls answered within 10 s", len(seen), clients*calls)
		}
	}

	close(stop)
	wg.Wait()

	_ = conn.Close()

	check()
}

// TestCallTimeout: a call the shell does not take, or takes and never
// answers, fails with Error.Failed once the bound passes, and its handler
// goroutine ends.
func TestCallTimeout(t *testing.T) {
	const bound = 100 * time.Millisecond

	tests := []struct {
		name string
		take bool // the shell takes the request but never replies
	}{
		{name: "request never taken"},
		{name: "request never answered", take: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			addr := testbus.Start(t)
			client := testbus.Connect(t, addr)
			conn := testbus.Connect(t, addr)

			svc, err := exportWith(conn, bound)
			if err != nil {
				t.Fatalf("export: %v", err)
			}

			check := leakCheck(t)
			start := time.Now()
			done := callAsync(client, "AllowMode", uint32(27))

			if tc.take {
				nextRequest(t, svc)
			}

			call := finished(t, done)
			elapsed := time.Since(start)

			var got dbus.Error
			if !errors.As(call.Err, &got) || got.Name != ErrorPrefix+"Failed" ||
				!reflect.DeepEqual(got.Body, []any{errTimeout.Error()}) {
				t.Errorf("call error = %v; want Failed [%s]", call.Err, errTimeout)
			}

			if elapsed < bound {
				t.Errorf("answered after %v; want the %v bound", elapsed, bound)
			}

			check()
		})
	}
}
