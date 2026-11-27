// SPDX-License-Identifier: GPL-2.0-or-later

package notify

import "testing"

func TestEscapeMarkup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, in, want string
	}{
		{"plain", "Gadget", "Gadget"},
		{"empty", "", ""},
		{"anchor tag", "<a href=x>", "&lt;a href=x&gt;"},
		{"existing entity", "&amp;", "&amp;amp;"},
		{"quotes", `say "hi" it's`, "say &quot;hi&quot; it&apos;s"},
		{"unicode kept", "Клавиатура ✓", "Клавиатура ✓"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := EscapeMarkup(tt.in); got != tt.want {
				t.Fatalf("EscapeMarkup(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
