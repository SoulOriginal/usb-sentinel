// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import "strings"

const hexDigits = "0123456789abcdef"

// String returns the interface as class:subclass:protocol.
func (i Iface) String() string { return i.Class + ":" + i.Sub + ":" + i.Proto }

// Quote returns s as a USBGuard string literal, quotes included. Quote and
// backslash are backslash-escaped; every byte outside printable ASCII becomes
// \xHH, so the result never contains a raw control character or non-ASCII byte.
func Quote(s string) string {
	var b strings.Builder

	b.Grow(len(s) + 2)
	writeQuoted(&b, s)

	return b.String()
}

func writeQuoted(b *strings.Builder, s string) {
	b.WriteByte('"')

	for i := range len(s) {
		c := s[i]

		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c >= ' ' && c <= '~':
			b.WriteByte(c)
		default:
			b.WriteString(`\x`)
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0f])
		}
	}

	b.WriteByte('"')
}

// String returns the canonical rule text: attributes in USBGuard's own order,
// strings quoted with Quote. Parse(r.String()) yields a Rule equal to r.
// Unsupported keywords are written as placeholders that parse back to the same
// keyword; the original values are not kept.
func (r Rule) String() string {
	var b strings.Builder

	b.Grow(128)
	b.WriteString(string(r.Target))

	if r.ID != nil {
		b.WriteString(" id ")
		b.WriteString(r.ID.Vendor)
		b.WriteByte(':')
		b.WriteString(r.ID.Product)
	}

	writeStringAttr(&b, "serial", r.Serial)
	writeStringAttr(&b, "name", r.Name)
	writeStringAttr(&b, "hash", r.Hash)
	writeStringAttr(&b, "parent-hash", r.ParentHash)
	writeStringAttr(&b, "via-port", r.ViaPort)

	if r.Interfaces != nil {
		writeInterfaces(&b, r.Interfaces)
	}

	writeStringAttr(&b, "with-connect-type", r.ConnectType)

	for _, kw := range r.Unsupported {
		b.WriteByte(' ')
		b.WriteString(kw)

		if kw == "if" {
			b.WriteString(" true")
		} else {
			b.WriteString(" { { } }")
		}
	}

	return b.String()
}

func writeStringAttr(b *strings.Builder, key string, v *string) {
	if v == nil {
		return
	}

	b.WriteByte(' ')
	b.WriteString(key)
	b.WriteByte(' ')
	writeQuoted(b, *v)
}

func writeInterfaces(b *strings.Builder, s *IfaceSet) {
	b.WriteString(" with-interface ")

	if s.Op != OpNone {
		b.WriteString(string(s.Op))
		b.WriteByte(' ')
	}

	if s.Op == OpNone && len(s.Items) == 1 {
		b.WriteString(s.Items[0].String())

		return
	}

	b.WriteByte('{')

	for _, it := range s.Items {
		b.WriteByte(' ')
		b.WriteString(it.String())
	}

	b.WriteString(" }")
}
