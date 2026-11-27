// SPDX-License-Identifier: GPL-2.0-or-later

package systemd

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestWaitJob(t *testing.T) {
	t.Parallel()

	const (
		owner = ":1.3"
		job   = dbus.ObjectPath("/org/freedesktop/systemd1/job/7")
	)

	removed := func(sender string, path dbus.ObjectPath, body ...any) *dbus.Signal {
		return &dbus.Signal{Sender: sender, Path: path, Name: jobRemoved, Body: body}
	}
	done := removed(owner, objPath, uint32(7), job, "usbguard.service", "done")

	tests := []struct {
		name    string
		sigs    []*dbus.Signal
		close   bool
		wantErr bool
	}{
		{"done", []*dbus.Signal{done}, false, false},
		{"failed", []*dbus.Signal{removed(owner, objPath, uint32(7), job, "usbguard.service", "failed")}, false, true},
		{
			// Forged, other jobs, wrong path or member, bad bodies: skipped
			// until the genuine signal for our job.
			"skips everything else",
			[]*dbus.Signal{
				removed(":1.66", objPath, uint32(7), job, "usbguard.service", "failed"),
				removed(owner, objPath, uint32(8), dbus.ObjectPath("/org/freedesktop/systemd1/job/8"), "other.service", "failed"),
				removed(owner, "/org/example", uint32(7), job, "usbguard.service", "failed"),
				{Sender: owner, Path: objPath, Name: iface + ".JobNew", Body: []any{uint32(7), job, "usbguard.service"}},
				removed(owner, objPath, uint32(7), job, "usbguard.service"),
				removed(owner, objPath, "7", "job", "usbguard.service", "failed"),
				done,
			},
			false, false,
		},
		{"connection lost", nil, true, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ch := make(chan *dbus.Signal, len(tt.sigs))
			for _, s := range tt.sigs {
				ch <- s
			}

			if tt.close {
				close(ch)
			}

			if err := waitJob(context.Background(), ch, owner, job, time.Minute); (err != nil) != tt.wantErr {
				t.Fatalf("waitJob = %v, want error %v", err, tt.wantErr)
			}
		})
	}

	t.Run("context ends", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if err := waitJob(ctx, make(chan *dbus.Signal), owner, job, time.Minute); !errors.Is(err, context.Canceled) {
			t.Fatalf("waitJob = %v", err)
		}
	})

	t.Run("JobRemoved never comes", func(t *testing.T) {
		t.Parallel()

		err := waitJob(context.Background(), make(chan *dbus.Signal), owner, job, time.Millisecond)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waitJob = %v, want DeadlineExceeded", err)
		}
	})
}
