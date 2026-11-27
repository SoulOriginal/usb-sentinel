// SPDX-License-Identifier: GPL-2.0-or-later

package usbguard

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"usbsentinel/internal/core"

	"github.com/godbus/dbus/v5"
)

func TestRunRejectsCallsItDoesNotOwn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		call core.Call
		want string
	}{
		{"start units", core.Call{Kind: core.CallStartUnits, Units: []string{"usbguard.service"}}, "systemd"},
		{"unknown kind", core.Call{Kind: "format-disk"}, "unsupported"},
		{"bad target", core.Call{Kind: core.CallApply, Device: 3, Target: "maybe"}, "target"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// No connection: these calls must fail before touching the bus.
			res, err := New(nil).Run(context.Background(), tt.call)
			if err == nil || !strings.Contains(err.Error(), tt.want) || res != (core.StepResult{}) {
				t.Fatalf("Run = %v, %v; want an error about %q", res, err, tt.want)
			}
		})
	}
}

// TestWatcherOwnerHandover drives the watch state machine without a bus: a
// direct owner change (A → B) reports USBGuard down and resyncs, and only
// the bus daemon may announce owners.
func TestWatcherOwnerHandover(t *testing.T) {
	t.Parallel()

	noc := func(sender, name, oldOwner, newOwner string) *dbus.Signal {
		return &dbus.Signal{
			Sender: sender, Path: dbusPath, Name: ownerChanged,
			Body: []any{name, oldOwner, newOwner},
		}
	}
	up := core.UsbGuardUp{Rules: []core.RawRule{{ID: 1, Rule: "allow id 1a2b:3c4d"}}}

	tests := []struct {
		name      string
		owner     string
		sig       *dbus.Signal
		wantOwner string
		want      core.Event
		syncs     bool
	}{
		{"handover", ":1.4", noc(dbusName, busName, ":1.4", ":1.9"), ":1.9", core.UsbGuardDown{}, true},
		{"return", "", noc(dbusName, busName, "", ":1.9"), ":1.9", nil, true},
		{"loss", ":1.4", noc(dbusName, busName, ":1.4", ""), "", core.UsbGuardDown{}, false},
		{"same owner again", ":1.4", noc(dbusName, busName, "", ":1.4"), ":1.4", nil, false},
		{"forged by a peer", ":1.4", noc(":1.66", busName, ":1.4", ":1.66"), ":1.4", nil, false},
		{"other name", ":1.4", noc(dbusName, "org.example.Other", ":1.4", ""), ":1.4", nil, false},
		{"bad body", ":1.4", &dbus.Signal{Sender: dbusName, Path: dbusPath, Name: ownerChanged, Body: []any{busName}}, ":1.4", nil, false},
		{
			"device signal from a stranger",
			":1.4",
			&dbus.Signal{Sender: ":1.66", Path: devicesPath, Name: presenceChanged, Body: []any{uint32(1), uint32(3), uint32(1), "", map[string]string{}}},
			":1.4", nil, false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := New(nil)
			c.resync = func(context.Context) (core.Event, error) { return up, nil }
			w := &watcher{c: c, owner: tt.owner}

			defer w.stopSync()

			w.signal(t.Context(), tt.sig)

			if w.owner != tt.wantOwner || !reflect.DeepEqual(w.pending, tt.want) || (w.synced != nil) != tt.syncs {
				t.Fatalf("owner %q pending %#v syncing %v; want %q %#v %v",
					w.owner, w.pending, w.synced != nil, tt.wantOwner, tt.want, tt.syncs)
			}

			if tt.syncs {
				if res := <-w.synced; !reflect.DeepEqual(res.ev, core.Event(up)) {
					t.Fatalf("sync result %#v", res)
				}
			}
		})
	}
}

func TestBackoff(t *testing.T) {
	t.Parallel()

	c := New(nil)

	tests := []struct {
		failures int
		want     time.Duration
	}{
		{1, time.Second},
		{2, 2 * time.Second},
		{5, 16 * time.Second},
		{6, 30 * time.Second},
		{1000, 30 * time.Second},
	}

	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.failures), func(t *testing.T) {
			t.Parallel()

			if got := c.backoff(tt.failures); got != tt.want {
				t.Fatalf("backoff(%d) = %s, want %s", tt.failures, got, tt.want)
			}
		})
	}
}

// TestWatcherRetry: a failed sync reports down once, logs every failure and
// schedules a retry; a new owner cancels the retry.
func TestWatcherRetry(t *testing.T) {
	t.Parallel()

	var logs []string

	c := New(nil)
	c.Logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	w := &watcher{c: c, owner: ":1.4", cancel: func() {}}
	boom := errors.New("bridge not ready")

	w.onSynced(syncResult{err: boom})

	if w.pending != (core.UsbGuardDown{}) || w.retry == nil || w.failures != 1 || len(logs) != 1 || !strings.Contains(logs[0], "bridge not ready") {
		t.Fatalf("after one failure: pending %#v retry %v failures %d logs %q", w.pending, w.retry != nil, w.failures, logs)
	}

	w.pending, w.cancel = nil, func() {}
	w.onSynced(syncResult{err: boom})

	if w.pending != nil || w.failures != 2 || len(logs) != 2 || !strings.Contains(logs[1], "retrying in 2s") {
		t.Fatalf("second failure: pending %#v failures %d logs %q", w.pending, w.failures, logs)
	}

	w.signal(t.Context(), &dbus.Signal{Sender: dbusName, Path: dbusPath, Name: ownerChanged, Body: []any{busName, ":1.4", ""}})

	if w.retry != nil || w.failures != 0 || w.pending != (core.UsbGuardDown{}) {
		t.Fatalf("after owner loss: retry %v failures %d pending %#v", w.retry != nil, w.failures, w.pending)
	}

	// Without Logf nothing is logged and nothing breaks.
	quiet := &watcher{c: New(nil), owner: ":1.4", cancel: func() {}}
	quiet.onSynced(syncResult{err: boom})
	quiet.stopSync()
}
