// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import "testing"

func mustParse(t *testing.T, text string) Rule {
	t.Helper()

	r, err := Parse(text)
	if err != nil {
		t.Fatalf("Parse(%q): %v", text, err)
	}

	return r
}

const (
	mtpMode      = `allow id 1a2b:0002 serial "NP7" name "Nimbus Phone" hash "HMTP" parent-hash "PH" via-port "1-2" with-interface { 06:01:01 0a:00:01 } with-connect-type "hotplug"`
	keyboardMode = `block id 5e6f:0001 serial "KB1" name "Keypad" hash "HKEY" parent-hash "PH" via-port "1-3" with-interface { 03:01:01 } with-connect-type "hotplug"`
	tetherMode   = `allow id 1a2b:0003 serial "NP7" hash "HTET" with-interface { 02:0d:00 0a:00:01 0a:00:01 }`
	receiverMode = `block id 3c4d:0101 serial "WR5" hash "HRCV" with-interface { 03:01:02 03:01:01 03:00:00 }`
)

func TestEvaluate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		rule string
		dev  string
		want Coverage
	}{
		{"mode rule same hash", `allow id 1a2b:0002 hash "HMTP"`, mtpMode, CoverYes},
		{"mode rule other hash", `allow id 1a2b:0002 hash "OTHER"`, mtpMode, CoverNo},
		{"mode rule other id", `allow id 1a2b:0003 hash "HMTP"`, mtpMode, CoverNo},
		{"device rule vs mtp mode", `allow id 1a2b:* serial "NP7" name "Nimbus Phone" with-interface none-of { 03:*:* }`, mtpMode, CoverYes},
		{"device rule vs keyboard mode", `allow id 5e6f:* serial "KB1" name "Keypad" with-interface none-of { 03:*:* }`, keyboardMode, CoverNo},
		{"device rule other serial", `allow id 1a2b:* serial "OTHER" with-interface none-of { 03:*:* }`, mtpMode, CoverNo},
		{"device rule other name", `allow id 1a2b:* serial "NP7" name "Other"`, mtpMode, CoverNo},
		{"wildcard everything", "allow", mtpMode, CoverYes},
		{"wildcard id", "allow id *:*", mtpMode, CoverYes},
		{"vendor mismatch", "allow id 5e6f:*", mtpMode, CoverNo},
		{"wildcard vendor product match", "allow id *:0002", mtpMode, CoverYes},
		{"wildcard vendor product mismatch", "allow id *:0009", mtpMode, CoverNo},
		{"device without id", `allow id 1a2b:*`, `allow serial "x"`, CoverNo},
		{"parent hash", `allow parent-hash "PH"`, mtpMode, CoverYes},
		{"parent hash mismatch", `allow parent-hash "XX"`, mtpMode, CoverNo},
		{"via port", `allow via-port "1-2"`, mtpMode, CoverYes},
		{"via port mismatch", `allow via-port "9-9"`, mtpMode, CoverNo},
		{"connect type", `allow with-connect-type "hotplug"`, mtpMode, CoverYes},
		{"connect type mismatch", `allow with-connect-type ""`, mtpMode, CoverNo},
		{"attribute absent on device is empty", `allow serial ""`, `allow id 1a2b:0002`, CoverYes},
		{"attribute absent on device mismatches", `allow serial "x"`, `allow id 1a2b:0002`, CoverNo},
		{"custom with if", `allow id 1a2b:0002 if rule-applied`, mtpMode, CoverUnknown},
		{"string set operator", `allow serial one-of { "NP7" "X" }`, mtpMode, CoverUnknown},
		{"unsupported beats a definite no", `allow id 9999:0002 label "x"`, mtpMode, CoverUnknown},
		{"all-of present", "allow with-interface all-of { 06:*:* }", mtpMode, CoverYes},
		{"all-of missing", "allow with-interface all-of { 06:*:* 08:*:* }", mtpMode, CoverNo},
		{"one-of hit", "allow with-interface one-of { 08:*:* 0a:*:* }", mtpMode, CoverYes},
		{"one-of miss", "allow with-interface one-of { 08:*:* 03:*:* }", mtpMode, CoverNo},
		{"none-of clean", "allow with-interface none-of { 03:*:* }", mtpMode, CoverYes},
		{"none-of hit", "allow with-interface none-of { 06:*:* }", mtpMode, CoverNo},
		{"equals exact", "allow with-interface equals { 06:01:01 0a:00:01 }", mtpMode, CoverYes},
		{"equals default operator", "allow with-interface { 06:01:01 0a:00:01 }", mtpMode, CoverYes},
		{"equals with wildcards", "allow with-interface { 06:*:* 0a:*:* }", mtpMode, CoverYes},
		{"equals subset is not enough", "allow with-interface { 06:01:01 }", mtpMode, CoverNo},
		{"equals superset is not enough", "allow with-interface { 06:01:01 0a:00:01 08:*:* }", mtpMode, CoverNo},
		// USBGuard's setSolveEquals (Rule.hpp): the same number of items, and
		// every rule item matches some device interface. Duplicates count.
		{"equals counts the device's duplicates", "allow with-interface { 02:0d:00 0a:00:01 }", tetherMode, CoverNo},
		{"equals with the duplicates", "allow with-interface { 02:0d:00 0a:00:01 0a:00:01 }", tetherMode, CoverYes},
		{"equals one wildcard for three interfaces", "allow with-interface equals { 03:*:* }", receiverMode, CoverNo},
		{"equals a wildcard per interface", "allow with-interface equals { 03:*:* 03:*:* 03:*:* }", receiverMode, CoverYes},
		{"equals checks sizes, not that each interface is named", "allow with-interface { 06:*:* 06:*:* }", mtpMode, CoverYes},
		{"single item is equals of one", "allow with-interface 03:*:*", receiverMode, CoverNo},
		{"equals-ordered in order", "allow with-interface equals-ordered { 06:01:01 0a:00:01 }", mtpMode, CoverYes},
		{"equals-ordered wrong order", "allow with-interface equals-ordered { 0a:00:01 06:01:01 }", mtpMode, CoverNo},
		{"equals-ordered wrong length", "allow with-interface equals-ordered { 06:01:01 }", mtpMode, CoverNo},
		{"match-all superset", "allow with-interface match-all { 06:*:* 0a:*:* 08:*:* }", mtpMode, CoverYes},
		{"match-all subset", "allow with-interface match-all { 06:*:* }", mtpMode, CoverNo},
		{"empty set vs device with interfaces", "allow with-interface { }", mtpMode, CoverNo},
		{"interface set on device without interfaces", "allow with-interface one-of { 06:*:* }", `allow id 1a2b:0002`, CoverNo},
		{"target is ignored", `block id 1a2b:0002 hash "HMTP"`, mtpMode, CoverYes},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := Evaluate(mustParse(t, tt.rule), mustParse(t, tt.dev))
			if got != tt.want {
				t.Fatalf("Evaluate = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestIfaceSetMatches(t *testing.T) {
	t.Parallel()

	dev := []Iface{{"06", "01", "01"}, {"0a", "00", "01"}}
	tests := []struct {
		name string
		set  IfaceSet
		want bool
	}{
		{"unknown operator never matches", IfaceSet{Op: SetOp("bogus"), Items: []Iface{{"06", "*", "*"}}}, false},
		{"wildcard proto", IfaceSet{Op: OpOneOf, Items: []Iface{{"06", "01", "*"}}}, true},
		{"wildcard class", IfaceSet{Op: OpOneOf, Items: []Iface{{"*", "*", "*"}}}, true},
		{"subclass mismatch", IfaceSet{Op: OpOneOf, Items: []Iface{{"06", "02", "*"}}}, false},
		{"proto mismatch", IfaceSet{Op: OpOneOf, Items: []Iface{{"06", "01", "02"}}}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.set.Matches(dev); got != tt.want {
				t.Fatalf("Matches = %v, want %v", got, tt.want)
			}
		})
	}
}
