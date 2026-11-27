// SPDX-License-Identifier: GPL-2.0-or-later

package usbguard

import (
	"context"
	"errors"
	"testing"
	"usbsentinel/internal/core"

	"github.com/godbus/dbus/v5"
)

func TestErrorMapping(t *testing.T) {
	t.Parallel()

	dbusErr := func(name, msg string) error { return dbus.Error{Name: name, Body: []any{msg}} }

	tests := []struct {
		name      string
		err       error
		cancelled bool
		multiple  bool
	}{
		{"multiple matching rules", dbusErr("org.freedesktop.DBus.Error.Failed", "Cannot upsert; multiple matching rules"), false, true},
		{"polkit cancel still maps", dbusErr("org.freedesktop.PolicyKit1.Error.Cancelled", "dismissed"), true, false},
		{"other D-Bus error", dbusErr("org.freedesktop.DBus.Error.InvalidArgs", "device 9 not found"), false, false},
		{"not a D-Bus error", context.DeadlineExceeded, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := mapError(tt.err)

			var orig, kept dbus.Error
			if errors.As(tt.err, &orig) && (!errors.As(got, &kept) || kept.Name != orig.Name) {
				t.Fatalf("mapError(%v) = %v; lost D-Bus error %s", tt.err, got, orig.Name)
			}

			if errors.Is(got, core.ErrCancelled) != tt.cancelled || errors.Is(got, core.ErrMultipleMatches) != tt.multiple {
				t.Fatalf("mapError(%v) = %v; want cancelled %v, multiple %v", tt.err, got, tt.cancelled, tt.multiple)
			}
		})
	}
}
