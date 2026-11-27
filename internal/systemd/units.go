// SPDX-License-Identifier: GPL-2.0-or-later

// Package systemd starts system units through org.freedesktop.systemd1 with
// interactive (polkit) authorization; used to start a stopped USBGuard.
package systemd

import (
	"context"
	"errors"
	"fmt"
	"time"
	"usbsentinel/internal/polkitcall"

	"github.com/godbus/dbus/v5"
)

const (
	busName    = "org.freedesktop.systemd1"
	objPath    = dbus.ObjectPath("/org/freedesktop/systemd1")
	iface      = "org.freedesktop.systemd1.Manager"
	jobRemoved = iface + ".JobRemoved"
	jobDone    = "done"

	alreadySubscribed = busName + ".AlreadySubscribed"

	// jobTimeout bounds the wait for a job's JobRemoved, so a missed signal
	// cannot hang a step. systemd's own start timeout is 90 s by default.
	jobTimeout = 2 * time.Minute
)

// StartUnits starts units in order with Manager.StartUnit(unit, "replace")
// and waits for each unit's job to finish before starting the next. Each
// StartUnit may ask for a password (interactive authorization, bounded by
// polkitcall.Timeout); a cancelled dialog yields an error wrapping
// core.ErrCancelled. A job that ends other than "done", or whose JobRemoved
// does not come within two minutes, stops the sequence. JobRemoved is
// accepted only from the owner of org.freedesktop.systemd1.
func StartUnits(ctx context.Context, conn *dbus.Conn, units ...string) error {
	// Subscribed before the first StartUnit: JobRemoved may arrive before
	// its reply.
	sigs := make(chan *dbus.Signal, 16)

	conn.Signal(sigs)
	defer conn.RemoveSignal(sigs)

	match := []dbus.MatchOption{
		dbus.WithMatchSender(busName), dbus.WithMatchObjectPath(objPath),
		dbus.WithMatchInterface(iface), dbus.WithMatchMember("JobRemoved"),
	}
	if err := conn.AddMatchSignalContext(ctx, match...); err != nil {
		return fmt.Errorf("systemd: subscribe: %w", err)
	}

	defer func() { _ = conn.RemoveMatchSignal(match...) }()

	var owner string
	if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, busName).Store(&owner); err != nil {
		return fmt.Errorf("systemd: GetNameOwner: %w", err)
	}

	// systemd sends job signals on the system bus only while some client is
	// subscribed. A connection that already is (AlreadySubscribed) keeps its
	// subscription: no Unsubscribe then.
	manager := conn.Object(busName, objPath)

	err := manager.CallWithContext(ctx, iface+".Subscribe", 0).Err
	name, _, _ := polkitcall.DBusError(err)

	switch {
	case err == nil:
		defer manager.Go(iface+".Unsubscribe", dbus.FlagNoReplyExpected, nil)
	case name != alreadySubscribed:
		return fmt.Errorf("systemd: Subscribe: %w", err)
	}

	for _, unit := range units {
		var job dbus.ObjectPath

		err := polkitcall.Call(ctx, conn, busName, objPath, iface+".StartUnit", []any{unit, "replace"}, &job)
		if err != nil {
			return fmt.Errorf("systemd: StartUnit %s: %w", unit, err)
		}

		if err = waitJob(ctx, sigs, owner, job, jobTimeout); err != nil {
			return fmt.Errorf("systemd: start %s: %w", unit, err)
		}
	}

	return nil
}

// waitJob waits up to timeout for JobRemoved of job from owner and returns
// nil when the job's result is "done".
func waitJob(ctx context.Context, sigs <-chan *dbus.Signal, owner string, job dbus.ObjectPath, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case sig, ok := <-sigs:
			if !ok {
				return errors.New("connection lost while waiting for the job")
			}

			var (
				id          uint32
				path        dbus.ObjectPath
				unit, state string
			)

			if sig.Sender != owner || sig.Path != objPath || sig.Name != jobRemoved ||
				dbus.SignatureOf(sig.Body...).String() != "uoss" {
				continue
			}

			// The signature matched, so Store cannot fail.
			_ = dbus.Store(sig.Body, &id, &path, &unit, &state)
			if path != job {
				continue
			}

			if state != jobDone {
				return fmt.Errorf("job ended with %q", state)
			}

			return nil
		}
	}
}
