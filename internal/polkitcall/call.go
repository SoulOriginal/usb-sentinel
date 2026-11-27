// SPDX-License-Identifier: GPL-2.0-or-later

// Package polkitcall sends D-Bus method calls that may ask for a password:
// messages carry FlagAllowInteractiveAuthorization (and FlagNoAutoStart), and
// a cancelled or refused polkit dialog becomes core.ErrCancelled. Used by
// internal/usbguard and internal/systemd.
package polkitcall

import (
	"context"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Timeout bounds a call that may wait for the user to type a password into
// the polkit dialog.
const Timeout = 5 * time.Minute

// Call calls method (interface-qualified, "iface.Member") on dest at path
// with args, stores the reply into ret and returns the error passed through
// MapError. The message is built by hand with FlagNoAutoStart and
// FlagAllowInteractiveAuthorization — godbus's BusObject.Call drops the
// latter — so polkit may ask for a password; the call is bounded by Timeout.
func Call(ctx context.Context, conn *dbus.Conn, dest string, path dbus.ObjectPath,
	method string, args []any, ret ...any,
) error {
	i := strings.LastIndexByte(method, '.')
	msg := &dbus.Message{
		Type:  dbus.TypeMethodCall,
		Flags: dbus.FlagNoAutoStart | dbus.FlagAllowInteractiveAuthorization,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldPath:        dbus.MakeVariant(path),
			dbus.FieldDestination: dbus.MakeVariant(dest),
			dbus.FieldInterface:   dbus.MakeVariant(method[:max(i, 0)]),
			dbus.FieldMember:      dbus.MakeVariant(method[i+1:]),
		},
		Body: args,
	}

	if len(args) > 0 {
		msg.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(args...))
	}

	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	call := <-conn.SendWithContext(ctx, msg, make(chan *dbus.Call, 1)).Done

	return MapError(call.Store(ret...))
}
