// SPDX-License-Identifier: GPL-2.0-or-later

package notify

import (
	"testing"
	"usbsentinel/internal/core"

	"github.com/godbus/dbus/v5"
)

func TestDecode(t *testing.T) {
	t.Parallel()

	const srv = ":1.7"

	sig := func(sender, name string, body ...any) *dbus.Signal {
		path := dbus.ObjectPath("/org/freedesktop/Notifications")
		if name == ownerChanged {
			path = dbusPath
		}

		return &dbus.Signal{Sender: sender, Path: path, Name: name, Body: body}
	}

	tests := []struct {
		name  string
		owner string
		sig   *dbus.Signal
		want  core.Event
	}{
		{"action", srv, sig(srv, actionInvoked, uint32(3), "allow"), core.NotificationAction{ID: 3, Action: "allow"}},
		{"closed", srv, sig(srv, notifClosed, uint32(3), uint32(2)), core.NotificationClosed{ID: 3, Reason: 2}},
		{"forged action", srv, sig(":1.99", actionInvoked, uint32(3), "allow"), nil},
		{"forged closed", srv, sig(":1.99", notifClosed, uint32(3), uint32(2)), nil},
		{"no owner known", "", sig(srv, actionInvoked, uint32(3), "allow"), nil},
		{"action bad body", srv, sig(srv, actionInvoked, "x"), nil},
		{"closed bad body", srv, sig(srv, notifClosed, "a", "b"), nil},
		{"unrelated member", srv, sig(srv, iface+".Other", uint32(1)), nil},
		{"owner changed", "", sig("org.freedesktop.DBus", ownerChanged, busName, "", ":1.8"), core.NotifierRestarted{Owner: ":1.8"}},
		{"owner lost", srv, sig("org.freedesktop.DBus", ownerChanged, busName, srv, ""), nil},
		{"owner changed bad body", srv, sig("org.freedesktop.DBus", ownerChanged, "x"), nil},
		{"forged owner change", srv, sig(":1.99", ownerChanged, busName, "", ":1.99"), nil},
		{"other name", srv, sig("org.freedesktop.DBus", ownerChanged, "org.other", "", ":1.8"), nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			owner := tt.owner
			if got := decode(tt.sig, &owner); got != tt.want {
				t.Fatalf("decode = %#v, want %#v", got, tt.want)
			}
		})
	}

	t.Run("forged owner change keeps owner", func(t *testing.T) {
		t.Parallel()

		owner := srv

		decode(sig(":1.99", ownerChanged, busName, srv, ":1.99"), &owner)

		if owner != srv {
			t.Errorf("owner = %q, forged change accepted", owner)
		}
	})

	t.Run("owner change from wrong path", func(t *testing.T) {
		t.Parallel()

		owner := srv
		s := sig("org.freedesktop.DBus", ownerChanged, busName, srv, ":1.99")
		s.Path = "/elsewhere"

		if decode(s, &owner) != nil || owner != srv {
			t.Error("wrong-path owner change accepted")
		}
	})

	t.Run("owner tracks changes", func(t *testing.T) {
		t.Parallel()

		owner := srv

		decode(sig("org.freedesktop.DBus", ownerChanged, busName, srv, ":1.8"), &owner)

		if got := decode(sig(srv, actionInvoked, uint32(1), "a"), &owner); got != nil {
			t.Errorf("old owner accepted: %#v", got)
		}

		if got := decode(sig(":1.8", actionInvoked, uint32(1), "a"), &owner); got == nil {
			t.Error("new owner rejected")
		}
	})
}
