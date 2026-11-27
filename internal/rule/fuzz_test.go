// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzParse(f *testing.F) {
	data, err := os.ReadFile("testdata/rules.txt")
	if err != nil {
		f.Fatal(err)
	}

	for line := range strings.SplitSeq(string(data), "\n") {
		f.Add(line)
	}

	f.Add(`allow name "\xff\x00\"\\" serial one-of { "a" } if x`)
	f.Add("allow with-interface { one-of { { } } }")
	f.Add(`"`)
	f.Add("{{{{")

	f.Fuzz(func(t *testing.T, text string) {
		r, err := Parse(text)
		if err != nil {
			return
		}

		out := r.String()

		again, err := Parse(out)
		if err != nil {
			t.Fatalf("String() of a parsed rule does not re-parse: %q -> %q: %v", text, out, err)
		}

		if !reflect.DeepEqual(r, again) {
			t.Fatalf("round trip differs for %q via %q:\n %#v\n %#v", text, out, r, again)
		}

		if again.String() != out {
			t.Fatalf("String() not stable: %q vs %q", out, again.String())
		}
	})
}

func FuzzQuoteRoundTrip(f *testing.F) {
	for _, s := range []string{"", "plain", `a"b\c`, "\n\x00\x7f", "При \U0001F50C", "\xff\xfe", `\x41`, `"`} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		q := Quote(s)

		for i := range len(q) {
			if q[i] < ' ' || q[i] > '~' {
				t.Fatalf("Quote(%q) = %q has a raw non-printable byte", s, q)
			}
		}

		r, err := Parse("allow name " + q)
		if err != nil {
			t.Fatalf("Parse of Quote(%q) = %q: %v", s, q, err)
		}

		want := s
		if !utf8.ValidString(s) {
			want = strings.ToValidUTF8(s, "\uFFFD")
		}

		if r.Name == nil || *r.Name != want {
			t.Fatalf("Name = %v, want %q", r.Name, want)
		}
	})
}
