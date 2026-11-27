// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestKeyExternal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		key      Key
		external string
	}{
		{"empty", "", ""},
		{"plain", "rule-12", "rule-12"},
		{"vendor and serial", keyPhone, "1a2b%00NP7EXAMPLE001"},
		{"port key", "port\x00abc=\x001-5", "port%00abc=%001-5"},
		{"percent", "9c9c\x00100%", "9c9c%00100%25"},
		{"escape-looking serial", "9c9c\x00%00", "9c9c%00%2500"},
		{"twin", keyPhone + "\x001-4", "1a2b%00NP7EXAMPLE001%001-4"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.key.External(); got != tt.external {
				t.Errorf("External() = %q, want %q", got, tt.external)
			}

			if got, err := tt.key.MarshalText(); err != nil || string(got) != tt.external {
				t.Errorf("MarshalText() = %q, %v; want %q", got, err, tt.external)
			}

			if got, err := tt.key.AppendText([]byte("x")); err != nil || string(got) != "x"+tt.external {
				t.Errorf("AppendText(x) = %q, %v; want x%q", got, err, tt.external)
			}

			got, err := ParseKey(tt.external)
			if err != nil || got != tt.key {
				t.Errorf("ParseKey(%q) = %q, %v; want %q", tt.external, got, err, tt.key)
			}
		})
	}
}

func TestParseKeyRejectsMalformed(t *testing.T) {
	t.Parallel()

	for _, s := range []string{"%", "%2", "%0", "%41", "a%2x", "a\x00b", "%%"} {
		t.Run(s, func(t *testing.T) {
			t.Parallel()

			if k, err := ParseKey(s); !errors.Is(err, ErrBadKey) {
				t.Errorf("ParseKey(%q) = %q, %v; want ErrBadKey", s, k, err)
			}
		})
	}
}

func TestKeyJSONIsExternal(t *testing.T) {
	t.Parallel()

	b, err := json.Marshal(started(t).Snapshot(t0))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(b), `\u0000`) || !strings.Contains(string(b), `"key":"1a2b%00NP7EXAMPLE001"`) {
		t.Errorf("snapshot keys not external: %s", b)
	}

	var s Snapshot
	if err := json.Unmarshal(b, &s); err != nil || !hasDevice(s, keyPhone) {
		t.Errorf("decoded snapshot lacks the phone (%v)", err)
	}

	var bad Snapshot
	if err := json.Unmarshal([]byte(`{"devices":[{"key":"1a2b%zz"}]}`), &bad); !errors.Is(err, ErrBadKey) {
		t.Errorf("decoding a malformed key: %v, want ErrBadKey", err)
	}
}

func FuzzKeyRoundTrip(f *testing.F) {
	for _, s := range []string{"", "1a2b\x00NP7EXAMPLE001", "%", "%00", "port\x00x\x001-2", "\x00%\x00%%"} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		k := Key(s)
		ext := k.External()

		if strings.ContainsRune(ext, 0) {
			t.Fatalf("External(%q) = %q contains NUL", s, ext)
		}

		got, err := ParseKey(ext)
		if err != nil || got != k {
			t.Fatalf("ParseKey(External(%q)) = %q, %v", s, got, err)
		}

		if back, err := ParseKey(s); err == nil && back.External() != s {
			t.Fatalf("External(ParseKey(%q)) = %q", s, back.External())
		}
	})
}
