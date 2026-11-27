// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import "testing"

func TestKind(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want Kind
	}{
		{"root hub", `allow id 1d6b:0002 serial "0000:03:00.0" hash "H" with-interface 09:00:00`, KindController},
		{"root hub wildcard", "allow id 1d6b:*", KindController},
		{"usb 1 root hub", `allow id 1d6b:0001 hash "H"`, KindController},
		{"usb 3 root hub", `allow id 1d6b:0003 hash "H" via-port "usb2"`, KindController},
		{"root hub wildcard with a hash", `allow id 1d6b:* hash "H"`, KindController},
		// Linux USB gadgets use the Linux Foundation's vendor id too.
		{"gadget mode rule", `allow id 1d6b:0104 serial "S" name "Composite Gadget" hash "H" parent-hash "P" with-interface { 02:02:01 0a:00:00 } with-connect-type "hotplug"`, KindMode},
		{"gadget device rule", `allow id 1d6b:* serial "S" with-interface none-of { 03:*:* }`, KindDevice},
		{"gadget device block rule", `block id 1d6b:* serial "S" name "N"`, KindDevice},
		{"gadget custom rule", "allow id 1d6b:0104", KindCustom},
		{"mode rule", `allow id 1a2b:0002 serial "S" name "N" hash "H" parent-hash "P" with-interface { 06:01:01 } with-connect-type "hotplug"`, KindMode},
		{"mode rule minimal", `block id 1a2b:0002 hash "H"`, KindMode},
		{"mode rule with unsupported", `allow id 1a2b:0002 hash "H" label "x"`, KindCustom},
		{"mode rule with wildcard product", `allow id 1a2b:* hash "H"`, KindCustom},
		{"mode rule with wildcard vendor", `allow id *:0002 hash "H"`, KindCustom},
		{"device rule", `allow id 1a2b:* serial "S" name "N" with-interface none-of { 03:*:* }`, KindDevice},
		{"device block rule", `block id 1a2b:* serial "S"`, KindDevice},
		{"device rule without name", `allow id 1a2b:* serial "S" with-interface none-of { 03:*:* }`, KindDevice},
		{"device rule with hash", `allow id 1a2b:* serial "S" hash "H"`, KindCustom},
		{"device rule with other interfaces", `allow id 1a2b:* serial "S" with-interface { 08:*:* }`, KindCustom},
		{"device rule with other operator", `allow id 1a2b:* serial "S" with-interface one-of { 03:*:* }`, KindCustom},
		{"device rule with two interfaces", `allow id 1a2b:* serial "S" with-interface none-of { 03:*:* 08:*:* }`, KindCustom},
		{"device rule with other iface", `allow id 1a2b:* serial "S" with-interface none-of { 08:*:* }`, KindCustom},
		{"device rule with parent hash", `allow id 1a2b:* serial "S" parent-hash "P"`, KindCustom},
		{"device rule with port", `allow id 1a2b:* serial "S" via-port "1-1"`, KindCustom},
		{"device rule with connect type", `allow id 1a2b:* serial "S" with-connect-type "hotplug"`, KindCustom},
		{"device rule with unsupported", `allow id 1a2b:* serial "S" label "x"`, KindCustom},
		{"device rule wildcard vendor", `allow id *:* serial "S"`, KindCustom},
		{"vid only without serial", "allow id 1a2b:*", KindCustom},
		{"target only", "allow", KindCustom},
		{"if rule", "allow id 1a2b:0002 hash \"H\" if rule-applied", KindCustom},
		{"no id", `allow serial "S"`, KindCustom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, err := Parse(tt.in)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}

			if got := r.Kind(); got != tt.want {
				t.Fatalf("Kind() = %q, want %q", got, tt.want)
			}
		})
	}
}
