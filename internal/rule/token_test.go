// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import (
	"errors"
	"testing"
)

func TestScanner(t *testing.T) {
	t.Parallel()

	type tok struct {
		kind tokKind
		text string
	}

	tests := []struct {
		name string
		in   string
		want []tok
	}{
		{"empty", "", nil},
		{"blanks only", " \t\r\n ", nil},
		{"words", "allow id 1d6b:0002", []tok{{tokWord, "allow"}, {tokWord, "id"}, {tokWord, "1d6b:0002"}}},
		{"braces split words", "{a}", []tok{{tokOpen, "{"}, {tokWord, "a"}, {tokClose, "}"}}},
		{"plain string", `"hello world"`, []tok{{tokString, "hello world"}}},
		{"empty string", `""`, []tok{{tokString, ""}}},
		{"escaped quote and backslash", `"a\"b\\c"`, []tok{{tokString, `a"b\c`}}},
		{"hex escape", `"\x41\x62"`, []tok{{tokString, "Ab"}}},
		{"upper hex escape", `"\x4A"`, []tok{{tokString, "J"}}},
		{"utf8 escapes", `"\xd0\x9f\xd1\x80\xd0\xb8"`, []tok{{tokString, "При"}}},
		{"lone invalid byte", `"\xff"`, []tok{{tokString, "�"}}},
		{"raw utf8 kept", `"При"`, []tok{{tokString, "При"}}},
		{"invalid raw byte replaced", "\"a\xffb\"", []tok{{tokString, "a�b"}}},
		{"string then word", `"x"y`, []tok{{tokString, "x"}, {tokWord, "y"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sc := scanner{s: tt.in}

			var got []tok

			for {
				tk, err := sc.next()
				if err != nil {
					t.Fatalf("next: %v", err)
				}

				if tk.kind == tokEOF {
					break
				}

				got = append(got, tok{tk.kind, tk.text})
			}

			if len(got) != len(tt.want) {
				t.Fatalf("tokens = %v, want %v", got, tt.want)
			}

			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("token %d = %v, want %v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestScannerErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
	}{
		{"unterminated string", `"abc`},
		{"unterminated after backslash", `"abc\`},
		{"unterminated after escape", `"\x41ab`},
		{"unknown escape", `"a\nb"`},
		{"short hex escape", `"\x4"`},
		{"hex escape at end", `"\x`},
		{"bad hex digit", `"\xZZ"`},
		{"bad second hex digit", `"\x4Z"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sc := scanner{s: tt.in}

			_, err := sc.next()
			if !errors.Is(err, ErrSyntax) {
				t.Fatalf("err = %v, want ErrSyntax", err)
			}
		})
	}
}
