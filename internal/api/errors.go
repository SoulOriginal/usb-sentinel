// SPDX-License-Identifier: GPL-2.0-or-later

package api

import (
	"errors"
	"usbsentinel/internal/core"

	"github.com/godbus/dbus/v5"
)

// ErrNameTaken is returned by Export when another process owns BusName;
// Export does not queue for it.
var ErrNameTaken = errors.New("api: bus name already taken")

// errStopped answers calls that arrive or wait while the connection closes.
var errStopped = errors.New("service stopped")

// errTimeout answers calls the shell did not take or answer within the bound.
var errTimeout = errors.New("service did not answer in time")

// dbusError maps err to ErrorPrefix + core.ErrorName(err) with the human copy
// as its only body value.
func dbusError(err error) *dbus.Error {
	return &dbus.Error{Name: ErrorPrefix + core.ErrorName(err), Body: []any{core.Message(err)}}
}
