// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import (
	"strings"
	"testing"
)

const typicalRule = `allow id 1a2b:0002 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "Ef56Gh78Ij90Kl12Mn34Op56Qr78St90Uv12Wx34Yz0=" parent-hash "YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXoxMjM0NTY=" with-interface { 02:0d:00 0a:00:01 0a:00:01 } with-connect-type "hotplug"`

func sixteenIfaces() string {
	return "allow id 1a2b:0002 with-interface { " + strings.Repeat("0a:00:01 ", 16) + "}"
}

func worstEscapes() string {
	return `allow name "` + strings.Repeat(`\xd0\x9f\"\\`, 40) + `"`
}

func BenchmarkParseTypical(b *testing.B) {
	b.ReportAllocs()

	for b.Loop() {
		if _, err := Parse(typicalRule); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParse16Ifaces(b *testing.B) {
	text := sixteenIfaces()

	b.ReportAllocs()

	for b.Loop() {
		if _, err := Parse(text); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseWorstEscapes(b *testing.B) {
	text := worstEscapes()

	b.ReportAllocs()

	for b.Loop() {
		if _, err := Parse(text); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkString(b *testing.B) {
	r, err := Parse(typicalRule)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()

	for b.Loop() {
		_ = r.String()
	}
}
