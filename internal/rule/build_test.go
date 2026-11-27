// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import (
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// TestModeRule pins the shape of USBGuard's upsertDeviceRule (Daemon.cpp, the
// same in 0.7.8, 1.0.0 and 1.1.4): never via-port (DeviceRulesWithPort is
// off by default); an allow keeps the parent hash, a block or reject drops it
// ("so that the same device inserted in a different port is still blocked").
func TestModeRule(t *testing.T) {
	t.Parallel()

	const (
		device = ` id 1a2b:0002 serial "NP7" name "Nimbus Phone" hash "HMTP"`
		ifaces = ` with-interface { 06:01:01 0a:00:01 } with-connect-type "hotplug"`
	)

	tests := []struct {
		target Target
		want   string
	}{
		{TargetAllow, "allow" + device + ` parent-hash "PH"` + ifaces},
		{TargetBlock, "block" + device + ifaces},
		{TargetReject, "reject" + device + ifaces},
	}

	for _, tt := range tests {
		t.Run(string(tt.target), func(t *testing.T) {
			t.Parallel()

			dev := mustParse(t, mtpMode)

			got := ModeRule(dev, tt.target)
			if got.String() != tt.want {
				t.Fatalf("String = %s\nwant %s", got.String(), tt.want)
			}

			if got.Kind() != KindMode {
				t.Fatalf("Kind = %q, want mode", got.Kind())
			}

			checkWithRealParser(t, got)
			checkNoAlias(t, dev, got)
		})
	}
}

// TestPortlessRule: the history's form of a mode keeps the parent hash for
// every target; only via-port goes.
func TestPortlessRule(t *testing.T) {
	t.Parallel()

	for _, target := range []Target{TargetAllow, TargetBlock, TargetReject} {
		t.Run(string(target), func(t *testing.T) {
			t.Parallel()

			dev := mustParse(t, mtpMode)

			got := PortlessRule(dev, target)
			want := string(target) + ` id 1a2b:0002 serial "NP7" name "Nimbus Phone" hash "HMTP" parent-hash "PH" ` +
				`with-interface { 06:01:01 0a:00:01 } with-connect-type "hotplug"`

			if got.String() != want {
				t.Fatalf("String = %s\nwant %s", got.String(), want)
			}

			checkNoAlias(t, dev, got)
		})
	}
}

// checkNoAlias: dev is untouched by the builder and shares no memory with
// its result got.
func checkNoAlias(t *testing.T, dev, got Rule) {
	t.Helper()

	if dev.ViaPort == nil || dev.ParentHash == nil || dev.Target != TargetAllow {
		t.Fatalf("input modified: %#v", dev)
	}

	*got.Hash = "changed"
	got.Interfaces.Items[0].Class = "ff"
	got.ID.Vendor = "ffff"

	if !reflect.DeepEqual(dev, mustParse(t, mtpMode)) {
		t.Fatalf("result aliases input: %#v", dev)
	}
}

func TestModeRuleCopiesUnsupported(t *testing.T) {
	t.Parallel()

	dev := Rule{Target: TargetAllow, Unsupported: []string{"label"}}
	got := ModeRule(dev, TargetAllow)
	got.Unsupported[0] = "x"

	if dev.Unsupported[0] != "label" {
		t.Fatal("Unsupported aliased")
	}
}

func TestPortlessText(t *testing.T) {
	t.Parallel()

	tests := []struct{ name, dev string }{
		{"mode with port", mtpMode},
		{"keyboard", keyboardMode},
		{"no port", `allow id 1a2b:0002 serial "NP7" hash "H" with-interface 08:06:50`},
		{"unsupported attributes", `allow id 1a2b:0002 label "x" via-port "2-1" if true`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dev := mustParse(t, tt.dev)

			for _, target := range []Target{TargetAllow, TargetBlock, TargetReject} {
				if got, want := PortlessText(dev, target), PortlessRule(dev, target).String(); got != want {
					t.Errorf("PortlessText(%s) = %s\nwant %s", target, got, want)
				}
			}

			if !reflect.DeepEqual(dev, mustParse(t, tt.dev)) {
				t.Errorf("input modified: %#v", dev)
			}
		})
	}
}

func TestWholeDeviceAllow(t *testing.T) {
	t.Parallel()

	r, err := WholeDeviceAllow(mustParse(t, mtpMode))
	if err != nil {
		t.Fatal(err)
	}

	if err := CheckWholeDeviceAllow(mustParse(t, mtpMode)); err != nil {
		t.Fatalf("CheckWholeDeviceAllow = %v", err)
	}

	want := `allow id 1a2b:* serial "NP7" name "Nimbus Phone" with-interface none-of { 03:*:* }`
	if r.String() != want {
		t.Fatalf("got %s\nwant %s", r.String(), want)
	}

	if r.Kind() != KindDevice {
		t.Fatalf("Kind = %q", r.Kind())
	}

	checkWithRealParser(t, r)

	noName := mustParse(t, `allow id 1a2b:0002 serial "NP7" with-interface { 06:01:01 }`)

	r, err = WholeDeviceAllow(noName)
	if err != nil || r.String() != `allow id 1a2b:* serial "NP7" with-interface none-of { 03:*:* }` {
		t.Fatalf("no name: %v, %s", err, r.String())
	}

	emptyName := mustParse(t, `allow id 1a2b:0002 serial "NP7" name ""`)

	r, err = WholeDeviceAllow(emptyName)
	if err != nil || r.Name != nil {
		t.Fatalf("empty name: %v, %#v", err, r)
	}
}

func TestWholeDeviceBlock(t *testing.T) {
	t.Parallel()

	r, err := WholeDeviceBlock(mustParse(t, mtpMode))
	if err != nil {
		t.Fatal(err)
	}

	want := `block id 1a2b:* serial "NP7" name "Nimbus Phone"`
	if r.String() != want {
		t.Fatalf("got %s\nwant %s", r.String(), want)
	}

	checkWithRealParser(t, r)

	// A HID device may be blocked as a whole.
	if _, err := WholeDeviceBlock(mustParse(t, keyboardMode)); err != nil {
		t.Fatalf("block keyboard: %v", err)
	}
}

// A Linux USB gadget (vendor 1d6b, not a root hub) gets whole-device rules
// like any device, and they are device rules.
func TestWholeDeviceRulesForAGadget(t *testing.T) {
	t.Parallel()

	dev := mustParse(t, `block id 1d6b:0104 serial "GD1" name "Composite Gadget" hash "HG" parent-hash "PH" via-port "1-4" `+
		`with-interface { 02:02:01 0a:00:00 } with-connect-type "hotplug"`)

	allow, err := WholeDeviceAllow(dev)
	if want := `allow id 1d6b:* serial "GD1" name "Composite Gadget" with-interface none-of { 03:*:* }`; err != nil || allow.String() != want {
		t.Fatalf("WholeDeviceAllow = %s, %v; want %s", allow.String(), err, want)
	}

	block, err := WholeDeviceBlock(dev)
	if want := `block id 1d6b:* serial "GD1" name "Composite Gadget"`; err != nil || block.String() != want {
		t.Fatalf("WholeDeviceBlock = %s, %v; want %s", block.String(), err, want)
	}

	for _, r := range []Rule{allow, block} {
		if r.Kind() != KindDevice {
			t.Errorf("%s: Kind = %q, want device", r.String(), r.Kind())
		}

		checkWithRealParser(t, r)
	}
}

func TestIsRootPort(t *testing.T) {
	t.Parallel()

	for port, want := range map[string]bool{"usb1": true, "usb12": true, "usb": false, "usb1a": false, "1-4": false, "": false, "xusb1": false} {
		if got := IsRootPort(port); got != want {
			t.Errorf("IsRootPort(%q) = %v, want %v", port, got, want)
		}
	}
}

func TestWholeDeviceRefusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		dev   string
		allow error
		block error
	}{
		{"no serial", `allow id 1a2b:0002 name "N"`, ErrNoSerial, ErrNoSerial},
		{"empty serial", `allow id 1a2b:0002 serial ""`, ErrNoSerial, ErrNoSerial},
		{"controller", `allow id 1d6b:0002 serial "0000:03:00.0"`, ErrController, ErrController},
		{"usb 3 controller", `allow id 1d6b:0003 serial "0000:03:00.0"`, ErrController, ErrController},
		{"device on a root port", `allow id 5e6f:0001 serial "S" via-port "usb2"`, ErrController, ErrController},
		{"hid interface", keyboardMode, ErrHasHID, nil},
		{"hid among others", `allow id 1a2b:0002 serial "S" with-interface { 08:06:50 03:01:02 }`, ErrHasHID, nil},
		{"hid wildcard", `allow id 1a2b:0002 serial "S" with-interface 03:*:*`, ErrHasHID, nil},
		{"unmodelled interface set", `allow id 1a2b:0002 serial "S" with-interface all-of { 08:*:* one-of { 03:*:* } }`, ErrUnknownInterfaces, nil},
		{"no id", `allow serial "S"`, ErrSyntax, ErrSyntax},
		{"wildcard vendor", `allow id *:* serial "S"`, ErrSyntax, ErrSyntax},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dev := mustParse(t, tt.dev)

			if _, err := WholeDeviceAllow(dev); !errors.Is(err, tt.allow) {
				t.Fatalf("Allow err = %v, want %v", err, tt.allow)
			}

			if err := CheckWholeDeviceAllow(dev); !errors.Is(err, tt.allow) {
				t.Fatalf("CheckWholeDeviceAllow err = %v, want %v", err, tt.allow)
			}

			_, err := WholeDeviceBlock(dev)
			if tt.block == nil && err != nil || tt.block != nil && !errors.Is(err, tt.block) {
				t.Fatalf("Block err = %v, want %v", err, tt.block)
			}
		})
	}
}

func TestBuilderOutputWithHostileStrings(t *testing.T) {
	t.Parallel()

	dev := Rule{
		Target: TargetBlock,
		ID:     &DeviceID{"1a2b", "0002"},
		Serial: ptr("a\"b\\c\n"),
		Name:   ptr("При \U0001F50C \"x\""),
	}

	r, err := WholeDeviceAllow(dev)
	if err != nil {
		t.Fatal(err)
	}

	again, err := Parse(r.String())
	if err != nil || !reflect.DeepEqual(again, r) {
		t.Fatalf("re-parse: %v, %#v vs %#v", err, again, r)
	}

	if strings.ContainsAny(r.String(), "\n") {
		t.Fatalf("raw newline in %q", r.String())
	}

	checkWithRealParser(t, r)
}

// checkWithRealParser feeds the rule to usbguard-rule-parser when it is installed.
func checkWithRealParser(t *testing.T, r Rule) {
	t.Helper()

	path, err := exec.LookPath("usbguard-rule-parser")
	if err != nil {
		path = "/usr/bin/usbguard-rule-parser"
	}

	cmd := exec.CommandContext(t.Context(), path, r.String()) //nolint:gosec // fixed tool, rule text is built by the package under test
	if out, err := cmd.CombinedOutput(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("usbguard-rule-parser rejected %s: %v\n%s", r.String(), err, out)
		}

		t.Skipf("usbguard-rule-parser unavailable: %v", err)
	}
}
