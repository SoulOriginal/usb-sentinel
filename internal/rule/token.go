// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type tokKind uint8

const (
	tokEOF tokKind = iota
	tokWord
	tokString
	tokOpen
	tokClose
)

// token is one lexical element of a rule. For tokString, text is the decoded
// value with invalid UTF-8 replaced by U+FFFD; pos is the byte offset where the
// token starts.
type token struct {
	kind tokKind
	text string
	pos  int
}

// scanner is a hand-written tokenizer over the rule text.
type scanner struct {
	s   string
	pos int
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func (sc *scanner) errorf(pos int, format string, args ...any) error {
	return fmt.Errorf("%w at offset %d: %s", ErrSyntax, pos, fmt.Sprintf(format, args...))
}

// next consumes and returns the next token; tokEOF marks the end of the text.
func (sc *scanner) next() (token, error) {
	for sc.pos < len(sc.s) && isSpace(sc.s[sc.pos]) {
		sc.pos++
	}

	if sc.pos >= len(sc.s) {
		return token{kind: tokEOF, pos: sc.pos}, nil
	}

	start := sc.pos

	switch sc.s[start] {
	case '{':
		sc.pos++

		return token{kind: tokOpen, text: "{", pos: start}, nil
	case '}':
		sc.pos++

		return token{kind: tokClose, text: "}", pos: start}, nil
	case '"':
		return sc.quoted()
	}

	for sc.pos < len(sc.s) && !isSpace(sc.s[sc.pos]) && sc.s[sc.pos] != '{' && sc.s[sc.pos] != '}' && sc.s[sc.pos] != '"' {
		sc.pos++
	}

	return token{kind: tokWord, text: sc.s[start:sc.pos], pos: start}, nil
}

// quoted scans a double-quoted literal starting at sc.pos. Supported escapes
// are \", \\ and \xHH (one byte, any value); anything else is a syntax error.
func (sc *scanner) quoted() (token, error) {
	start := sc.pos
	i := start + 1

	// Fast path: no escapes, the value is a slice of the input.
	for i < len(sc.s) && sc.s[i] != '"' && sc.s[i] != '\\' {
		i++
	}

	if i >= len(sc.s) {
		return token{}, sc.errorf(start, "unterminated string")
	}

	if sc.s[i] == '"' {
		sc.pos = i + 1

		return token{kind: tokString, text: validUTF8(sc.s[start+1 : i]), pos: start}, nil
	}

	var b strings.Builder

	b.WriteString(sc.s[start+1 : i])

	for i < len(sc.s) {
		c := sc.s[i]

		switch c {
		case '"':
			sc.pos = i + 1

			return token{kind: tokString, text: validUTF8(b.String()), pos: start}, nil
		case '\\':
			decoded, n, err := sc.escape(i)
			if err != nil {
				return token{}, err
			}

			b.WriteByte(decoded)

			i += n
		default:
			b.WriteByte(c)

			i++
		}
	}

	return token{}, sc.errorf(start, "unterminated string")
}

// escape decodes the escape sequence whose backslash is at index i and returns
// the byte it stands for and the number of input bytes it occupies.
func (sc *scanner) escape(i int) (byte, int, error) {
	if i+1 >= len(sc.s) {
		return 0, 0, sc.errorf(i, "unterminated escape")
	}

	switch sc.s[i+1] {
	case '"', '\\':
		return sc.s[i+1], 2, nil
	case 'x':
		if i+3 >= len(sc.s) {
			return 0, 0, sc.errorf(i, "short \\x escape")
		}

		hi, ok1 := hexVal(sc.s[i+2])
		lo, ok2 := hexVal(sc.s[i+3])

		if !ok1 || !ok2 {
			return 0, 0, sc.errorf(i, "bad hex digits in \\x escape")
		}

		return hi<<4 | lo, 4, nil
	}

	return 0, 0, sc.errorf(i, "unknown escape")
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}

	return 0, false
}

// validUTF8 returns s unchanged when it is valid UTF-8, otherwise s with every
// run of invalid bytes replaced by one U+FFFD.
func validUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}

	return strings.ToValidUTF8(s, "�")
}
