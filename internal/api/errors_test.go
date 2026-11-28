// SPDX-License-Identifier: GPL-2.0-or-later

package api

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"usbsentinel/internal/core"
)

func TestDBusError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		wantName string
		wantMsg  string
	}{
		{name: "core error", err: core.ErrQueueFull, wantName: "QueueFull", wantMsg: "Too many pending requests"},
		{name: "no view", err: core.ErrNoView, wantName: "NoView", wantMsg: "The USB Guard widget is not running"},
		{
			name:     "wrapped core error",
			err:      fmt.Errorf("usbguard: applyDevicePolicy: %w", core.ErrCancelled),
			wantName: "Cancelled", wantMsg: "Password dialog closed. Nothing was changed.",
		},
		{name: "unknown error", err: errors.New("disk on fire"), wantName: "Failed", wantMsg: "disk on fire"},
		{name: "stopped service", err: errStopped, wantName: "Failed", wantMsg: errStopped.Error()},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := dbusError(tc.err)
			if got.Name != Interface+".Error."+tc.wantName || !reflect.DeepEqual(got.Body, []any{tc.wantMsg}) {
				t.Errorf("dbusError = %q %v; want %q [%s]", got.Name, got.Body, tc.wantName, tc.wantMsg)
			}
		})
	}
}
