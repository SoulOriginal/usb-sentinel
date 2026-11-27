// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import (
	"bufio"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func ptr(s string) *string { return &s }

func TestParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want Rule
	}{
		{"target only", "allow", Rule{Target: TargetAllow}},
		{"block", "block", Rule{Target: TargetBlock}},
		{"reject", "  reject  ", Rule{Target: TargetReject}},
		{"id", "allow id 1d6b:0002", Rule{Target: TargetAllow, ID: &DeviceID{"1d6b", "0002"}}},
		{"id upper case is lowered", "allow id 1D6B:00AF", Rule{Target: TargetAllow, ID: &DeviceID{"1d6b", "00af"}}},
		{"id wildcard product", "allow id 1a2b:*", Rule{Target: TargetAllow, ID: &DeviceID{"1a2b", "*"}}},
		{"id wildcard all", "allow id *:*", Rule{Target: TargetAllow, ID: &DeviceID{"*", "*"}}},
		{"serial", `allow serial "S1"`, Rule{Target: TargetAllow, Serial: ptr("S1")}},
		{"name", `allow name "Nimbus Phone"`, Rule{Target: TargetAllow, Name: ptr("Nimbus Phone")}},
		{"hash", `allow hash "abc="`, Rule{Target: TargetAllow, Hash: ptr("abc=")}},
		{"parent-hash", `allow parent-hash "def="`, Rule{Target: TargetAllow, ParentHash: ptr("def=")}},
		{"via-port", `allow via-port "1-2.3"`, Rule{Target: TargetAllow, ViaPort: ptr("1-2.3")}},
		{"connect type", `allow with-connect-type "hotplug"`, Rule{Target: TargetAllow, ConnectType: ptr("hotplug")}},
		{"empty connect type", `allow with-connect-type ""`, Rule{Target: TargetAllow, ConnectType: ptr("")}},
		{"escaped quote and backslash", `allow name "say \"hi\" \\ there"`, Rule{Target: TargetAllow, Name: ptr(`say "hi" \ there`)}},
		{"hex escape", `allow name "\x41BC"`, Rule{Target: TargetAllow, Name: ptr("ABC")}},
		{"single interface", "allow with-interface 08:06:50", Rule{
			Target: TargetAllow, Interfaces: &IfaceSet{Items: []Iface{{"08", "06", "50"}}},
		}},
		{"wildcard interface", "allow with-interface 08:*:*", Rule{
			Target: TargetAllow, Interfaces: &IfaceSet{Items: []Iface{{"08", "*", "*"}}},
		}},
		{"set without operator", "allow with-interface { 02:0d:00 0a:00:01 }", Rule{
			Target: TargetAllow, Interfaces: &IfaceSet{Items: []Iface{{"02", "0d", "00"}, {"0a", "00", "01"}}},
		}},
		{"set with operator", "allow with-interface one-of { 08:*:* 06:*:* }", Rule{
			Target: TargetAllow, Interfaces: &IfaceSet{Op: OpOneOf, Items: []Iface{{"08", "*", "*"}, {"06", "*", "*"}}},
		}},
		{"operator with single value", "allow with-interface none-of 03:*:*", Rule{
			Target: TargetAllow, Interfaces: &IfaceSet{Op: OpNoneOf, Items: []Iface{{"03", "*", "*"}}},
		}},
		{"empty set", "allow with-interface { }", Rule{Target: TargetAllow, Interfaces: &IfaceSet{}}},
		{"all operators", "allow with-interface match-all { 08:*:* }", Rule{
			Target: TargetAllow, Interfaces: &IfaceSet{Op: OpMatchAll, Items: []Iface{{"08", "*", "*"}}},
		}},
		{"nested set is unsupported", "allow with-interface all-of { 08:*:* one-of { 03:*:* 0e:*:* } }", Rule{
			Target: TargetAllow, Unsupported: []string{"with-interface"},
		}},
		{"nested braces without operator", "allow with-interface { 08:*:* { 03:*:* } }", Rule{
			Target: TargetAllow, Unsupported: []string{"with-interface"},
		}},
		{"string set is unsupported", `allow serial one-of { "A" "B" }`, Rule{
			Target: TargetAllow, Unsupported: []string{"serial"},
		}},
		{"string set without operator is unsupported", `allow name { "A" }`, Rule{
			Target: TargetAllow, Unsupported: []string{"name"},
		}},
		{"string with operator is unsupported", `allow hash equals "A"`, Rule{
			Target: TargetAllow, Unsupported: []string{"hash"},
		}},
		{"id set is unsupported", "allow id one-of { 1d6b:0002 1a2b:0002 }", Rule{
			Target: TargetAllow, Unsupported: []string{"id"},
		}},
		{"connect type set is unsupported", `allow with-connect-type { "hotplug" "hardwired" }`, Rule{
			Target: TargetAllow, Unsupported: []string{"with-connect-type"},
		}},
		{"label is unsupported", `allow label "mine"`, Rule{Target: TargetAllow, Unsupported: []string{"label"}}},
		{"if condition is unsupported", "allow id 1a2b:0002 if rule-applied", Rule{
			Target: TargetAllow, ID: &DeviceID{"1a2b", "0002"}, Unsupported: []string{"if"},
		}},
		{"if swallows the rest", `allow if localtime(08:00-17:00) serial "x`, Rule{
			Target: TargetAllow, Unsupported: []string{"if"},
		}},
		{"unsupported keep text order", `allow label "x" serial one-of { "a" } if true`, Rule{
			Target: TargetAllow, Unsupported: []string{"label", "serial", "if"},
		}},
		{"full device rule", `allow id 1a2b:0002 serial "NP7" name "Nimbus" hash "H" parent-hash "P" via-port "1-2" with-interface { 06:01:01 } with-connect-type "hotplug"`, Rule{
			Target: TargetAllow, ID: &DeviceID{"1a2b", "0002"}, Serial: ptr("NP7"), Name: ptr("Nimbus"),
			Hash: ptr("H"), ParentHash: ptr("P"), ViaPort: ptr("1-2"),
			Interfaces:  &IfaceSet{Items: []Iface{{"06", "01", "01"}}},
			ConnectType: ptr("hotplug"),
		}},
		{"attribute order does not matter", `block name "N" id 1a2b:0002`, Rule{
			Target: TargetBlock, ID: &DeviceID{"1a2b", "0002"}, Name: ptr("N"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Parse(tt.in)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.in, err)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Parse(%q)\n got %#v\nwant %#v", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
	}{
		{"empty text", ""},
		{"blank text", "   "},
		{"unknown target", "permit id 1a2b:0002"},
		{"quoted target", `"allow"`},
		{"brace as target", "{"},
		{"bad first token", `"abc`},
		{"bad token in attribute position", `allow "abc`},
		{"unterminated quote", `allow name "abc`},
		{"bad hex escape", `allow name "\xZZ"`},
		{"unknown escape", `allow name "a\qb"`},
		{"missing value at end", "allow serial"},
		{"missing value before keyword braces", "allow serial }"},
		{"missing value empty operator", "allow with-interface one-of"},
		{"missing id value", "allow id"},
		{"unknown keyword", "allow frobnicate 1"},
		{"keyword as string", `allow "id" 1a2b:0002`},
		{"duplicate attribute", `allow serial "a" serial "b"`},
		{"duplicate unsupported", `allow label "a" label "b"`},
		{"unquoted string value", "allow serial abc"},
		{"bad value after operator", `allow serial one-of "a`},
		{"unterminated set", "allow with-interface { 08:*:*"},
		{"unterminated nested set", "allow with-interface { one-of { 08:*:* }"},
		{"bad string in set", `allow serial { "a`},
		{"stray close brace", "allow }"},
		{"bad id format", "allow id 1a2b"},
		{"bad id vendor length", "allow id 1a2:0002"},
		{"bad id hex", "allow id zzzz:0002"},
		{"bad id product", "allow id 1a2b:zzzz"},
		{"quoted id", `allow id "1a2b:0002"`},
		{"bad interface format", "allow with-interface 08:06"},
		{"bad interface class", "allow with-interface 0:06:50"},
		{"bad interface hex", "allow with-interface 08:0g:50"},
		{"bad interface proto", "allow with-interface 08:06:5"},
		{"quoted interface", `allow with-interface "08:06:50"`},
		{"bad interface in set", "allow with-interface { 08:06:50 xx }"},
		{"interface word too long", "allow with-interface 008:06:50"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := Parse(tt.in)
			if !errors.Is(err, ErrSyntax) {
				t.Fatalf("Parse(%q) err = %v, want ErrSyntax", tt.in, err)
			}
		})
	}
}

func TestParseErrorMentionsPosition(t *testing.T) {
	t.Parallel()

	_, err := Parse(`allow serial "abc`)
	if err == nil || !strings.Contains(err.Error(), "offset 13") {
		t.Fatalf("err = %v, want offset 13", err)
	}
}

func TestParseErrorsDoNotEchoInput(t *testing.T) {
	t.Parallel()

	for _, in := range []string{
		"allow SECRETWORD 1", "SECRETWORD", `allow name "a\SECRETWORD"`,
		"allow id SECRETWORD", "allow with-interface SECRETWORD",
	} {
		_, err := Parse(in)
		if !errors.Is(err, ErrSyntax) || strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("Parse(%q) err = %v", in, err)
		}
	}
}

func TestParseUTF8Escapes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, in, want string
	}{
		{"cyrillic", `allow name "\xd0\x9f\xd1\x80\xd0\xb8"`, "При"},
		{"emoji", `allow name "\xf0\x9f\x94\x8c"`, "\U0001F50C"},
		{"lone invalid byte", `allow name "\xff"`, "�"},
		{"truncated sequence", `allow name "\xd0"`, "�"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, err := Parse(tt.in)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}

			if r.Name == nil || *r.Name != tt.want {
				t.Fatalf("Name = %v, want %q", r.Name, tt.want)
			}
		})
	}
}

func TestParseFixtureFile(t *testing.T) {
	t.Parallel()

	f, err := os.Open("testdata/rules.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	n := 0
	sc := bufio.NewScanner(f)

	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		n++

		r, err := Parse(line)
		if err != nil {
			t.Fatalf("Parse(%q): %v", line, err)
		}

		again, err := Parse(r.String())
		if err != nil || !reflect.DeepEqual(again, r) {
			t.Fatalf("round trip of %q: %v, %#v != %#v", line, err, again, r)
		}
	}

	if sc.Err() != nil || n < 10 {
		t.Fatalf("read %d rules, err %v", n, sc.Err())
	}
}

func TestParseFixtureShapes(t *testing.T) {
	t.Parallel()

	r, err := Parse(`allow id 1a2b:0002 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "Ef56Gh78Ij90Kl12Mn34Op56Qr78St90Uv12Wx34Yz0=" parent-hash "YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXoxMjM0NTY=" with-interface { 02:0d:00 0a:00:01 0a:00:01 } with-connect-type "hotplug"`)
	if err != nil {
		t.Fatal(err)
	}

	if r.Interfaces == nil || len(r.Interfaces.Items) != 3 || r.Interfaces.Items[2] != (Iface{"0a", "00", "01"}) {
		t.Fatalf("interfaces = %#v", r.Interfaces)
	}

	if *r.ConnectType != "hotplug" || *r.Serial != "NP7EXAMPLE001" || len(r.Unsupported) != 0 {
		t.Fatalf("rule = %#v", r)
	}
}
