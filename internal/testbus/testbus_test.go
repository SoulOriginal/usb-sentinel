// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package testbus

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestFakesRespond(t *testing.T) {
	t.Parallel()

	addr := Start(t)
	mon := NewMonitor(t, addr)
	ug := NewFakeUsbGuard(t, addr)
	ns := NewFakeNotifications(t, addr)
	sd := NewFakeSystemd(t, addr)
	conn := Connect(t, addr)

	sigs := make(chan *dbus.Signal, 16)
	conn.Signal(sigs)

	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath("/org/usbguard1/Devices")); err != nil {
		t.Fatal(err)
	}

	// next returns the next USBGuard signal, skipping bus housekeeping.
	next := func() *dbus.Signal {
		for sig := range sigs {
			if sig.Path == "/org/usbguard1/Devices" {
				return sig
			}
		}

		return nil
	}

	t.Run("listDevices carries flags", func(t *testing.T) {
		id := ug.Insert(`allow id 1d6b:0002 serial "S1" name "Gadget" hash "H1"`)
		next()
		next()

		var got []struct {
			ID   uint32
			Rule string
		}

		obj := conn.Object("org.usbguard1", "/org/usbguard1/Devices")
		if err := obj.Call("org.usbguard.Devices1.listDevices", dbus.FlagNoAutoStart, "match").Store(&got); err != nil {
			t.Fatal(err)
		}

		if len(got) != 1 || got[0].ID != id {
			t.Fatalf("listDevices = %v, want one device %d", got, id)
		}

		calls := mon.WaitCalls("listDevices", 1)
		if len(calls) != 1 || calls[0].Flags&dbus.FlagNoAutoStart == 0 {
			t.Fatalf("monitor saw %v, want one call with NoAutoStart", calls)
		}
	})

	t.Run("insert signals in order", func(t *testing.T) {
		ug.AddRule(`allow hash "H2"`)
		ug.Insert(`block id 1:2 hash "H2"`)

		first, second := next(), next()
		if first.Name != devicesIface+".DevicePresenceChanged" || second.Name != devicesIface+".DevicePolicyApplied" {
			t.Fatalf("signal order %s, %s", first.Name, second.Name)
		}

		if second.Body[1] != TargetAllow || second.Body[3] != uint32(1) {
			t.Fatalf("applied body = %v, want allow by rule 1", second.Body)
		}
	})

	t.Run("notify and systemd", func(t *testing.T) {
		var nid uint32

		obj := conn.Object(notifyName, notifyPath)

		err := obj.Call(notifyIface+".Notify", 0, "app", uint32(0), "", "sum", "body",
			[]string{"a", "A"}, map[string]dbus.Variant{}, int32(-1)).Store(&nid)
		if err != nil || nid == 0 {
			t.Fatalf("Notify = %d, %v", nid, err)
		}

		if p := ns.Posted(); len(p) != 1 || p[0].Summary != "sum" {
			t.Fatalf("posted = %v", p)
		}

		var job dbus.ObjectPath

		sysd := conn.Object(systemdName, systemdPath)
		if err = sysd.Call(systemdIface+".StartUnit", 0, "usbguard.service", "replace").Store(&job); err != nil {
			t.Fatal(err)
		}

		if c := sd.Started(); len(c) != 1 || c[0] != (StartCall{Unit: "usbguard.service", Mode: "replace"}) {
			t.Fatalf("started = %v", sd.Started())
		}
	})

	t.Run("scripted failure", func(t *testing.T) {
		ug.FailNext("listRules", "org.example.Boom", "boom")

		obj := conn.Object("org.usbguard1", "/org/usbguard1/Policy")
		if err := obj.Call("org.usbguard.Policy1.listRules", 0, "").Err; err == nil {
			t.Fatal("expected scripted error")
		}
	})
}

func TestUpsertAndStop(t *testing.T) {
	t.Parallel()

	addr := Start(t)
	ug := NewFakeUsbGuard(t, addr)
	id := ug.Insert(`allow id 1:2 hash "H"`)

	if rid, err := ug.Apply(id, TargetAllow, true); err != nil || len(ug.Rules()) != 1 || rid != ug.Rules()[0].ID {
		t.Fatalf("append upsert: %d %v %v", rid, err, ug.Rules())
	}

	ug.AddRule(`allow hash "H"`)

	if _, err := ug.Apply(id, TargetBlock, true); err == nil {
		t.Fatal("expected multiple-match failure")
	}

	ug.Remove(id)

	if len(ug.Devices()) != 0 {
		t.Fatal("device not removed")
	}

	ug.Stop()
}

type pair struct {
	ID   uint32
	Text string
}

func ruleTexts(rs []Rule) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.Text
	}

	return out
}

func TestPolicyMethods(t *testing.T) {
	t.Parallel()

	addr := Start(t)
	ug := NewFakeUsbGuard(t, addr)
	conn := Connect(t, addr)
	pol := conn.Object("org.usbguard1", "/org/usbguard1/Policy")

	appendRule := func(text string, parent uint32) (uint32, error) {
		var id uint32

		err := pol.Call(policyIface+".appendRule", dbus.FlagNoAutoStart, text, parent, false).Store(&id)

		return id, err
	}

	steps := []struct {
		name    string
		do      func() error
		want    []string
		wantErr bool
	}{
		{"append last", func() error { _, e := appendRule("allow id 1:1", LastID); return e }, []string{"allow id 1:1"}, false},
		{"append root goes first", func() error { _, e := appendRule("block id 2:2", RootID); return e }, []string{"block id 2:2", "allow id 1:1"}, false},
		{"append after parent", func() error { _, e := appendRule("reject id 3:3", 1); return e }, []string{"block id 2:2", "allow id 1:1", "reject id 3:3"}, false},
		{"unknown parent", func() error { _, e := appendRule("allow id 4:4", 999); return e }, []string{"block id 2:2", "allow id 1:1", "reject id 3:3"}, true},
		{"remove unknown", func() error { return pol.Call(policyIface+".removeRule", 0, uint32(999)).Err }, []string{"block id 2:2", "allow id 1:1", "reject id 3:3"}, true},
		{"remove known", func() error { return pol.Call(policyIface+".removeRule", 0, uint32(1)).Err }, []string{"block id 2:2", "reject id 3:3"}, false},
	}

	for _, s := range steps {
		err := s.do()
		if (err != nil) != s.wantErr {
			t.Fatalf("%s: err = %v, wantErr %v", s.name, err, s.wantErr)
		}

		if got := ruleTexts(ug.Rules()); !slices.Equal(got, s.want) {
			t.Fatalf("%s: rules = %v, want %v", s.name, got, s.want)
		}
	}
}

func TestListFilters(t *testing.T) {
	t.Parallel()

	addr := Start(t)
	ug := NewFakeUsbGuard(t, addr)
	conn := Connect(t, addr)

	ug.AddRule(`allow hash "A" label "work"`)
	ug.AddRule(`block hash "B"`)
	ug.Insert(`block hash "A"`)
	ug.Insert(`block hash "B"`)
	ug.Insert(`block hash "C"`)

	list := func(path dbus.ObjectPath, call, arg string) ([]pair, error) {
		var out []pair

		err := conn.Object("org.usbguard1", path).Call(call, 0, arg).Store(&out)

		return out, err
	}

	for _, c := range []struct {
		query   string
		want    int
		wantErr bool
	}{{"match", 3, false}, {"allow", 1, false}, {"block", 2, false}, {"reject", 0, false}, {"bogus", 0, true}} {
		got, err := list("/org/usbguard1/Devices", devicesIface+".listDevices", c.query)
		if (err != nil) != c.wantErr || len(got) != c.want {
			t.Fatalf("listDevices(%q) = %v, %v; want %d devices, err %v", c.query, got, err, c.want, c.wantErr)
		}
	}

	for _, c := range []struct {
		label string
		want  int
	}{{"", 2}, {"work", 1}, {"none", 0}} {
		got, err := list("/org/usbguard1/Policy", policyIface+".listRules", c.label)
		if err != nil || len(got) != c.want {
			t.Fatalf("listRules(%q) = %v, %v; want %d", c.label, got, err, c.want)
		}
	}
}

func TestPrivilegedFlagsAndPolicyChanged(t *testing.T) {
	t.Parallel()

	addr := Start(t)
	mon := NewMonitor(t, addr)
	ug := NewFakeUsbGuard(t, addr)
	conn := Connect(t, addr)

	sigs := make(chan *dbus.Signal, 16)
	conn.Signal(sigs)

	if err := conn.AddMatchSignal(dbus.WithMatchMember("DevicePolicyChanged")); err != nil {
		t.Fatal(err)
	}

	id := ug.Insert(`allow id 1:2 hash "H"`)

	// BusObject.Call strips FlagAllowInteractiveAuthorization, so build the
	// message by hand as the real client does.
	msg := &dbus.Message{
		Type:  dbus.TypeMethodCall,
		Flags: dbus.FlagNoAutoStart | dbus.FlagAllowInteractiveAuthorization,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldPath:        dbus.MakeVariant(dbus.ObjectPath("/org/usbguard1/Devices")),
			dbus.FieldDestination: dbus.MakeVariant("org.usbguard1"),
			dbus.FieldInterface:   dbus.MakeVariant(devicesIface),
			dbus.FieldMember:      dbus.MakeVariant("applyDevicePolicy"),
			dbus.FieldSignature:   dbus.MakeVariant(dbus.SignatureOf(uint32(0), uint32(0), true)),
		},
		Body: []any{id, TargetAllow, true},
	}

	sent := time.Now()
	call := conn.SendWithContext(context.Background(), msg, make(chan *dbus.Call, 1))

	<-call.Done

	var ruleID uint32
	if err := call.Store(&ruleID); err != nil {
		t.Fatal(err)
	}

	calls := mon.WaitCalls(devicesIface+".applyDevicePolicy", 1)
	if len(calls) != 1 || calls[0].Flags != dbus.FlagNoAutoStart|dbus.FlagAllowInteractiveAuthorization {
		t.Fatalf("captured %v, want one call with both flags", calls)
	}

	if len(mon.Calls(policyIface+".applyDevicePolicy")) != 0 || len(mon.CallTimes(policyIface+".applyDevicePolicy")) != 0 {
		t.Fatal("interface-qualified lookup matched the wrong interface")
	}

	if at := mon.CallTimes(devicesIface + ".applyDevicePolicy"); len(at) != 1 || at[0].Before(sent) || at[0].After(time.Now()) {
		t.Errorf("call times %v, want one between sending at %v and now", at, sent)
	}

	var sig *dbus.Signal

	for sig = range sigs {
		if sig.Name == devicesIface+".DevicePolicyChanged" {
			break
		}
	}

	want := []any{id, TargetBlock, TargetAllow, `allow id 1:2 hash "H"`, ruleID, map[string]string{"id": "1:2", "hash": "H"}}

	if !reflect.DeepEqual(sig.Body, want) {
		t.Fatalf("DevicePolicyChanged body = %#v, want %#v", sig.Body, want)
	}
}

func TestNotificationsUser(t *testing.T) {
	t.Parallel()

	addr := Start(t)
	ns := NewFakeNotifications(t, addr)
	conn := Connect(t, addr)

	sigs := make(chan *dbus.Signal, 16)
	conn.Signal(sigs)

	if err := conn.AddMatchSignal(dbus.WithMatchInterface(notifyIface)); err != nil {
		t.Fatal(err)
	}

	obj := conn.Object(notifyName, notifyPath)
	post := func() uint32 {
		var id uint32

		err := obj.Call(notifyIface+".Notify", 0, "app", uint32(0), "", "s", "b",
			[]string{"a", "A"}, map[string]dbus.Variant{}, int32(-1)).Store(&id)
		if err != nil {
			t.Fatal(err)
		}

		return id
	}
	next := func() *dbus.Signal {
		for s := range sigs {
			if s.Path == notifyPath {
				return s
			}
		}

		return nil
	}

	first := post()
	ns.Invoke(first, "a")

	if s := next(); s.Name != notifyIface+".ActionInvoked" || !reflect.DeepEqual(s.Body, []any{first, "a"}) {
		t.Fatalf("first signal %s %v", s.Name, s.Body)
	}

	if s := next(); s.Name != notifyIface+".NotificationClosed" || !reflect.DeepEqual(s.Body, []any{first, uint32(2)}) {
		t.Fatalf("second signal %s %v", s.Name, s.Body)
	}

	second := post()
	if err := obj.Call(notifyIface+".CloseNotification", 0, second).Err; err != nil {
		t.Fatal(err)
	}

	if s := next(); !reflect.DeepEqual(s.Body, []any{second, uint32(3)}) {
		t.Fatalf("close signal body %v, want reason 3", s.Body)
	}

	if got := ns.Closed(); !slices.Equal(got, []uint32{second}) {
		t.Fatalf("Closed() = %v", got)
	}

	third := post()
	ns.UserClose(third)

	if s := next(); !reflect.DeepEqual(s.Body, []any{third, uint32(2)}) {
		t.Fatalf("user close body %v", s.Body)
	}
}
