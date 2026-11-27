// SPDX-License-Identifier: GPL-2.0-or-later

package usbguard

import (
	"reflect"
	"testing"
	"usbsentinel/internal/core"

	"github.com/godbus/dbus/v5"
)

func TestDecode(t *testing.T) {
	t.Parallel()

	const text = `allow id 1a2b:3c4d serial "N1" name "Nimbus Phone" hash "h1"`

	attrs := map[string]string{"id": "1a2b:3c4d"}
	sig := func(name string, body ...any) *dbus.Signal {
		return &dbus.Signal{Sender: ":1.5", Path: devicesPath, Name: devicesIface + "." + name, Body: body}
	}
	u := func(v uint32) uint32 { return v }

	tests := []struct {
		name string
		sig  *dbus.Signal
		want core.Event
	}{
		{"insert", sig("DevicePresenceChanged", u(7), u(1), u(1), text, attrs), core.DeviceInserted{ID: 7, Rule: text}},
		{"update", sig("DevicePresenceChanged", u(7), u(2), u(0), text, attrs), core.DeviceUpdated{ID: 7, Rule: text}},
		{"remove", sig("DevicePresenceChanged", u(7), u(3), u(1), text, attrs), core.DeviceRemoved{ID: 7}},
		{"present is covered by listDevices", sig("DevicePresenceChanged", u(7), u(0), u(1), text, attrs), nil},
		{"unknown presence event", sig("DevicePresenceChanged", u(7), u(9), u(1), text, attrs), nil},
		{"presence bad body", sig("DevicePresenceChanged", u(7), "insert", u(1), text, attrs), nil},
		{"presence short body", sig("DevicePresenceChanged", u(7), u(1)), nil},
		{
			"policy applied",
			sig("DevicePolicyApplied", u(7), u(0), text, u(12), attrs),
			core.PolicyApplied{ID: 7, Target: "allow", Rule: text, RuleID: 12},
		},
		{
			"policy applied implicit reject",
			sig("DevicePolicyApplied", u(7), u(2), text, uint32(core.ImplicitID), attrs),
			core.PolicyApplied{ID: 7, Target: "reject", Rule: text, RuleID: core.ImplicitID},
		},
		{"policy applied bad target", sig("DevicePolicyApplied", u(7), u(3), text, u(12), attrs), nil},
		{"policy applied bad body", sig("DevicePolicyApplied", u(7), u(0), u(5), u(12), attrs), nil},
		{
			"policy changed",
			sig("DevicePolicyChanged", u(7), u(1), u(0), text, u(12), attrs),
			core.PolicyChanged{ID: 7, Old: "block", New: "allow", Rule: text, RuleID: 12},
		},
		{"policy changed bad old target", sig("DevicePolicyChanged", u(7), u(5), u(0), text, u(12), attrs), nil},
		{"policy changed bad new target", sig("DevicePolicyChanged", u(7), u(1), u(5), text, u(12), attrs), nil},
		{"policy changed bad body", sig("DevicePolicyChanged", u(7), u(1), u(0), text, attrs), nil},
		{"policy changed long body", sig("DevicePolicyChanged", u(7), u(1), u(0), text, u(12), attrs, u(1)), nil},
		{"attributes of another type", sig("DevicePresenceChanged", u(7), u(1), u(1), text, map[string]dbus.Variant{}), nil},
		{"attributes missing", sig("DevicePolicyApplied", u(7), u(0), text, u(12), nil), nil},
		{"unrelated member", sig("DeviceSomething", u(7)), nil},
		{
			"right member on the wrong interface",
			&dbus.Signal{
				Sender: ":1.5", Path: devicesPath, Name: "org.usbguard.Policy1.DevicePresenceChanged",
				Body: []any{u(7), u(1), u(1), text, attrs},
			},
			nil,
		},
		{"presence long body", sig("DevicePresenceChanged", u(7), u(1), u(1), text, attrs, u(1)), nil},
		{"policy applied short body", sig("DevicePolicyApplied", u(7), u(0), text, u(12)), nil},
		{"policy applied long body", sig("DevicePolicyApplied", u(7), u(0), text, u(12), attrs, u(1)), nil},
		{"policy changed short body", sig("DevicePolicyChanged", u(7), u(1), u(0), text), nil},
		{
			"wrong path",
			&dbus.Signal{Path: "/org/usbguard1/Policy", Name: devicesIface + ".DevicePresenceChanged", Body: []any{u(7), u(3), u(1), text, attrs}},
			nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := Decode(tt.sig)
			if ok != (tt.want != nil) || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Decode = %#v, %v; want %#v", got, ok, tt.want)
			}
		})
	}
}

// The device signals of a storm, one of each.
func stormSignals() []*dbus.Signal {
	const text = `block id 5a5a:0001 serial "LD00001" name "Load Disk 1" hash "TG9hZA00001" via-port "2-2" with-interface { 08:06:50 }`

	attrs := map[string]string{"id": "5a5a:0001", "serial": "LD00001", "name": "Load Disk 1", "hash": "TG9hZA00001", "via-port": "2-2", "with-interface": "08:06:50"}

	return []*dbus.Signal{
		{Sender: ":1.5", Path: devicesPath, Name: presenceChanged, Body: []any{uint32(7), eventInsert, uint32(1), text, attrs}},
		{Sender: ":1.5", Path: devicesPath, Name: policyApplied, Body: []any{uint32(7), uint32(1), text, uint32(core.ImplicitID), attrs}},
		{Sender: ":1.5", Path: devicesPath, Name: policyChanged, Body: []any{uint32(7), uint32(1), uint32(0), text, uint32(core.ImplicitID), attrs}},
		{Sender: ":1.5", Path: devicesPath, Name: presenceChanged, Body: []any{uint32(7), eventRemove, uint32(0), text, attrs}},
	}
}

// TestDecodeAllocs: decoding a device signal allocates only the event it
// returns (docs/performance.md: the signal storm profile).
func TestDecodeAllocs(t *testing.T) { //nolint:paralleltest // AllocsPerRun refuses parallel tests
	for _, sig := range stormSignals() { //nolint:paralleltest // likewise
		t.Run(sig.Name, func(t *testing.T) {
			if n := testing.AllocsPerRun(100, func() { Decode(sig) }); n > 1 {
				t.Errorf("Decode(%s) allocates %.0f times, want at most 1", sig.Name, n)
			}
		})
	}
}

func BenchmarkDecode(b *testing.B) {
	sigs := stormSignals()

	for b.Loop() {
		for _, sig := range sigs {
			Decode(sig)
		}
	}
}
