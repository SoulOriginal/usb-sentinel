// SPDX-License-Identifier: GPL-2.0-or-later

package polkitcall

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"usbsentinel/internal/core"

	"github.com/godbus/dbus/v5"
)

// cancelNames are the D-Bus error names of a privileged call the user
// cancelled or failed to authenticate (polkit dialog dismissed, wrong
// password, not allowed). To be checked against the real daemons (on a live
// desktop, tools/probe).
var cancelNames = []string{
	"org.freedesktop.DBus.Error.AccessDenied",
	"org.freedesktop.PolicyKit1.Error.NotAuthorized",
	"org.freedesktop.PolicyKit1.Error.Cancelled",
}

// notAuthorized in an error message, in any case, also counts as cancel.
const notAuthorized = "not authorized"

// MapError wraps core.ErrCancelled around a D-Bus error that means the
// password dialog was cancelled or authorization failed. The original error
// stays in the chain (errors.As finds the dbus.Error and its name); other
// errors, context errors included, are returned unchanged.
func MapError(err error) error {
	if name, msg, ok := DBusError(err); ok &&
		(slices.Contains(cancelNames, name) || strings.Contains(strings.ToLower(msg), notAuthorized)) {
		return fmt.Errorf("%w: %w", core.ErrCancelled, err)
	}

	return err
}

// DBusError returns the name and message of a D-Bus error (value or
// pointer) in err's chain.
func DBusError(err error) (name, msg string, ok bool) {
	var (
		val dbus.Error
		ptr *dbus.Error
	)

	switch {
	case errors.As(err, &val):
	case errors.As(err, &ptr):
		val = *ptr
	default:
		return "", "", false
	}

	if len(val.Body) > 0 {
		msg, _ = val.Body[0].(string)
	}

	return val.Name, msg, true
}
