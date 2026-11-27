// SPDX-License-Identifier: GPL-2.0-or-later

package polkitcall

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
	}{
		{"access denied", dbusErr("org.freedesktop.DBus.Error.AccessDenied", "Access denied"), true},
		{"polkit not authorized", dbusErr("org.freedesktop.PolicyKit1.Error.NotAuthorized", "denied"), true},
		{"polkit cancelled", dbusErr("org.freedesktop.PolicyKit1.Error.Cancelled", "dismissed"), true},
		{"message says not authorized", dbusErr("org.freedesktop.DBus.Error.Failed", "Request Not Authorized by policy"), true},
		{"pointer error", dbus.NewError("org.freedesktop.DBus.Error.AccessDenied", nil), true},
		{"error without message", dbus.Error{Name: "org.freedesktop.DBus.Error.Failed"}, false},
		{"other D-Bus error", dbusErr("org.freedesktop.DBus.Error.InvalidArgs", "device 9 not found"), false},
		{"interactive auth missing is no cancel", dbusErr("org.freedesktop.DBus.Error.InteractiveAuthorizationRequired", "need auth"), false},
		{"context cancel is no polkit cancel", context.Canceled, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := MapError(tt.err)

			// The original stays in the chain: the D-Bus error with its name
			// (dbus.Error holds a slice, so errors.Is cannot compare it),
			// anything else by identity.
			var orig, kept dbus.Error
			switch {
			case errors.As(tt.err, &orig):
				if !errors.As(got, &kept) || kept.Name != orig.Name {
					t.Fatalf("MapError(%v) = %v; lost D-Bus error %s", tt.err, got, orig.Name)
				}
			case !errors.Is(got, tt.err):
				t.Fatalf("MapError(%v) = %v; lost the original error", tt.err, got)
			}

			if errors.Is(got, core.ErrCancelled) != tt.cancelled {
				t.Fatalf("errors.Is(%v, ErrCancelled) = %v, want %v", got, !tt.cancelled, tt.cancelled)
			}
		})
	}

	t.Run("nil", func(t *testing.T) {
		t.Parallel()

		if err := MapError(nil); err != nil {
			t.Fatalf("MapError(nil) = %v", err)
		}
	})
}
