// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package testbus

import "testing"

// TestBusActivatesNothing: the private bus has no service directories, so no
// service can be started on it on demand (the bus rule of the global
// constraints; a bus that can activate services once started a second
// xdg-document-portal and a second kded6 against the real session).
func TestBusActivatesNothing(t *testing.T) {
	t.Parallel()

	conn := Connect(t, Start(t))

	var names []string
	if err := conn.BusObject().Call("org.freedesktop.DBus.ListActivatableNames", 0).Store(&names); err != nil {
		t.Fatalf("ListActivatableNames: %v", err)
	}

	if len(names) != 1 || names[0] != "org.freedesktop.DBus" {
		t.Fatalf("ListActivatableNames = %q, want only org.freedesktop.DBus", names)
	}
}
