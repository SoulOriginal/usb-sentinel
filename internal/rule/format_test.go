// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import (
	"reflect"
	"testing"
)

func TestQuote(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, in, want string
	}{
		{"empty", "", `""`},
		{"plain", "abc", `"abc"`},
		{"quote and backslash", `a"b\c`, `"a\"b\\c"`},
		{"newline", "\n", `"\x0a"`},
		{"tab and del", "\t\x7f", `"\x09\x7f"`},
		{"space kept", "a b", `"a b"`},
		{"cyrillic", "При", `"\xd0\x9f\xd1\x80\xd0\xb8"`},
		{"invalid byte", "\xff", `"\xff"`},
		{"tilde kept", "~", `"~"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := Quote(tt.in); got != tt.want {
				t.Fatalf("Quote(%q) = %s, want %s", tt.in, got, tt.want)
			}
		})
	}
}

func TestIfaceString(t *testing.T) {
	t.Parallel()

	if got := (Iface{"06", "01", "01"}).String(); got != "06:01:01" {
		t.Fatalf("got %q", got)
	}

	if got := (Iface{"03", "*", "*"}).String(); got != "03:*:*" {
		t.Fatalf("got %q", got)
	}
}

func TestFormat(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   Rule
		want string
	}{
		{"target only", Rule{Target: TargetBlock}, "block"},
		{"canonical order", Rule{
			Target: TargetAllow, ID: &DeviceID{"1a2b", "0002"}, Serial: ptr("S"), Name: ptr("N"),
			Hash: ptr("H"), ParentHash: ptr("P"), ViaPort: ptr("1-2"),
			Interfaces: &IfaceSet{Items: []Iface{{"06", "01", "01"}, {"ff", "42", "01"}}}, ConnectType: ptr("hotplug"),
		}, `allow id 1a2b:0002 serial "S" name "N" hash "H" parent-hash "P" via-port "1-2" with-interface { 06:01:01 ff:42:01 } with-connect-type "hotplug"`},
		{
			"single interface bare",
			Rule{Target: TargetAllow, Interfaces: &IfaceSet{Items: []Iface{{"08", "*", "*"}}}},
			"allow with-interface 08:*:*",
		},
		{
			"operator set",
			Rule{Target: TargetAllow, Interfaces: &IfaceSet{Op: OpNoneOf, Items: []Iface{{"03", "*", "*"}}}},
			"allow with-interface none-of { 03:*:* }",
		},
		{"empty set", Rule{Target: TargetAllow, Interfaces: &IfaceSet{}}, "allow with-interface { }"},
		{"escaped values", Rule{Target: TargetReject, Name: ptr("a\"b\n")}, `reject name "a\"b\x0a"`},
		{
			"empty strings kept",
			Rule{Target: TargetAllow, Serial: ptr(""), ConnectType: ptr("")},
			`allow serial "" with-connect-type ""`,
		},
		{
			"unsupported placeholders",
			Rule{Target: TargetAllow, Unsupported: []string{"label", "if"}},
			"allow label { { } } if true",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.in.String(); got != tt.want {
				t.Fatalf("String() =\n %s\nwant\n %s", got, tt.want)
			}
		})
	}
}

func TestFormatRoundTrip(t *testing.T) {
	t.Parallel()

	inputs := []string{
		"allow",
		`allow id 1a2b:* serial "S 1" name "N\x0a\"q\"" with-interface none-of { 03:*:* }`,
		`block id *:* hash "H" parent-hash "P" via-port "1-1.2" with-connect-type ""`,
		`allow name "\xd0\x9f\xff"`,
		"allow with-interface equals-ordered { 02:0d:00 0a:00:01 0a:00:01 }",
		"allow with-interface one-of 08:06:50",
		"allow with-interface { }",
		`allow serial one-of { "a" } label "x" with-interface { { } } if !rule-applied`,
	}

	for _, in := range inputs {
		t.Run(in, func(t *testing.T) {
			t.Parallel()

			r, err := Parse(in)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}

			again, err := Parse(r.String())
			if err != nil {
				t.Fatalf("re-Parse(%q): %v", r.String(), err)
			}

			if !reflect.DeepEqual(r, again) {
				t.Fatalf("round trip differs:\n %#v\n %#v", r, again)
			}
		})
	}
}
