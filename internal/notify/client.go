// SPDX-License-Identifier: GPL-2.0-or-later

// Package notify talks to org.freedesktop.Notifications on the session bus:
// it posts, replaces and closes notifications and turns the server's signals
// into core events.
package notify

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"usbsentinel/internal/core"

	"github.com/godbus/dbus/v5"
)

const (
	busName = "org.freedesktop.Notifications"
	objPath = dbus.ObjectPath("/org/freedesktop/Notifications")
	iface   = "org.freedesktop.Notifications"

	appName = "USB Guard"

	noOwnerError   = dbusIface + ".Error.NameHasNoOwner"
	dbusPath       = dbus.ObjectPath("/org/freedesktop/DBus")
	dbusIface      = "org.freedesktop.DBus"
	ownerChanged   = dbusIface + ".NameOwnerChanged"
	actionInvoked  = iface + ".ActionInvoked"
	notifClosed    = iface + ".NotificationClosed"
	urgencyNormal  = byte(1)
	urgencyCrit    = byte(2)
	timeoutDefault = int32(-1)
	timeoutNever   = int32(0)
)

var errNoOwner = errors.New("notify: no notification server owner known")

// Client is the notification-server adapter. Its connection must have been
// opened with dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()).
type Client struct {
	conn *dbus.Conn

	mu    sync.Mutex
	owner string // unique name of the server's current owner, "" when unknown

	// nameOwner resolves the current owner of the server's name; a field so
	// tests can inject failures.
	nameOwner func(ctx context.Context) (string, error)
}

// New returns a Client on conn.
func New(conn *dbus.Conn) *Client {
	c := &Client{conn: conn}
	c.nameOwner = c.busNameOwner

	return c
}

// busNameOwner asks the bus who owns the server's name; no owner is "".
func (c *Client) busNameOwner(ctx context.Context) (string, error) {
	var owner string

	err := c.conn.BusObject().CallWithContext(ctx, dbusIface+".GetNameOwner", 0, busName).Store(&owner)

	var derr dbus.Error
	if errors.As(err, &derr) && derr.Name == noOwnerError {
		return "", nil
	}

	return owner, err
}

func (c *Client) setOwner(owner string) {
	c.mu.Lock()
	c.owner = owner
	c.mu.Unlock()
}

func (c *Client) currentOwner() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.owner
}

// Notify posts n to the tracked owner of the server's name (see Watch),
// replacing notification replaces when it is non-zero, and returns the
// server's id and the unique name it was posted to; a failed call still
// names the owner it went to. The body is markup-escaped; the summary is
// plain text. Critical notifications use urgency 2, never expire and are
// resident: the server keeps them after an action is invoked. Transient ones
// (connected notices) carry the transient hint and stay out of the server's
// history. With no known
// owner nothing is sent and the owner is "". ctx bounds the call.
func (c *Client) Notify(ctx context.Context, replaces uint32, n core.Notification) (id uint32, owner string, err error) {
	owner = c.currentOwner()
	if owner == "" {
		return 0, "", errNoOwner
	}

	actions := make([]string, 0, 2*len(n.Actions))
	for _, a := range n.Actions {
		actions = append(actions, a.Key, a.Label)
	}

	urgency, timeout := urgencyNormal, timeoutDefault
	if n.Critical {
		urgency, timeout = urgencyCrit, timeoutNever
	}

	hints := map[string]dbus.Variant{"urgency": dbus.MakeVariant(urgency)}
	if n.Critical {
		hints["resident"] = dbus.MakeVariant(true)
	}

	if n.Transient {
		hints["transient"] = dbus.MakeVariant(true)
	}

	call := c.conn.Object(owner, objPath).CallWithContext(ctx, iface+".Notify", dbus.FlagNoAutoStart,
		appName, replaces, n.Icon, n.Summary, EscapeMarkup(n.Body), actions, hints, timeout)
	if err = call.Store(&id); err != nil {
		return 0, owner, fmt.Errorf("notify: Notify: %w", err)
	}

	return id, owner, nil
}

// Close asks the tracked owner to close notification id; with no known owner
// there is nothing to close. ctx bounds the call.
func (c *Client) Close(ctx context.Context, id uint32) error {
	owner := c.currentOwner()
	if owner == "" {
		return nil
	}

	call := c.conn.Object(owner, objPath).CallWithContext(ctx, iface+".CloseNotification", dbus.FlagNoAutoStart, id)
	if err := call.Err; err != nil {
		return fmt.Errorf("notify: CloseNotification: %w", err)
	}

	return nil
}

// Watch subscribes to the server's signals and returns them as core events:
// ActionInvoked, NotificationClosed and, when the server's name gets a new
// owner, NotifierRestarted. NotifierRestarted means every previously posted
// id is dead: callers must not reuse them as replaces_id. Signals are
// accepted only from the current owner of the server's name. The channel
// closes when ctx ends or the connection is lost.
func (c *Client) Watch(ctx context.Context) (<-chan core.Event, error) {
	// The channel is registered before the matches so no signal is missed.
	sigs := make(chan *dbus.Signal, 16)
	c.conn.Signal(sigs)

	matches := [][]dbus.MatchOption{
		{dbus.WithMatchSender(busName), dbus.WithMatchObjectPath(objPath), dbus.WithMatchInterface(iface)},
		{
			dbus.WithMatchSender(dbusIface), dbus.WithMatchInterface(dbusIface),
			dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, busName),
		},
	}

	for i, m := range matches {
		if err := c.conn.AddMatchSignalContext(ctx, m...); err != nil {
			c.unwatch(sigs, matches[:i])

			return nil, fmt.Errorf("notify: subscribe: %w", err)
		}
	}

	// Asked after the matches exist, so an owner change cannot slip between.
	owner, err := c.nameOwner(ctx)
	if err != nil {
		c.unwatch(sigs, matches)

		return nil, fmt.Errorf("notify: GetNameOwner: %w", err)
	}

	c.setOwner(owner)

	out := make(chan core.Event)

	go func() {
		defer close(out)
		defer c.unwatch(sigs, matches)

		// One select: while an event waits for the consumer, intake pauses
		// (recv nil) and the send case is live.
		var (
			pending core.Event
			send    chan<- core.Event
			recv    = sigs
		)

		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-recv:
				if !ok {
					return
				}

				pending = decode(sig, &owner)
				c.setOwner(owner)

				if pending != nil {
					send, recv = out, nil
				}
			case send <- pending:
				pending, send, recv = nil, nil, sigs
			}
		}
	}()

	return out, nil
}

func (c *Client) unwatch(sigs chan *dbus.Signal, matches [][]dbus.MatchOption) {
	c.conn.RemoveSignal(sigs)

	for _, m := range matches {
		_ = c.conn.RemoveMatchSignal(m...)
	}
}

// decode maps a signal to a core event, or nil when it is not one we use, its
// body has the wrong shape, or a Notifications signal does not come from the
// owner of the server's name. owner follows NameOwnerChanged.
func decode(sig *dbus.Signal, owner *string) core.Event {
	if sig.Name == ownerChanged {
		// Only the bus daemon may say who owns a name.
		if sig.Sender != dbusIface || sig.Path != dbusPath {
			return nil
		}

		var name, oldOwner, newOwner string
		if dbus.Store(sig.Body, &name, &oldOwner, &newOwner) != nil || name != busName {
			return nil
		}

		*owner = newOwner
		if newOwner == "" {
			return nil
		}

		return core.NotifierRestarted{Owner: newOwner}
	}

	if *owner == "" || sig.Sender != *owner {
		return nil
	}

	switch sig.Name {
	case actionInvoked:
		var id uint32

		var action string
		if dbus.Store(sig.Body, &id, &action) != nil {
			return nil
		}

		return core.NotificationAction{ID: id, Action: action}
	case notifClosed:
		var id, reason uint32
		if dbus.Store(sig.Body, &id, &reason) != nil {
			return nil
		}

		return core.NotificationClosed{ID: id, Reason: reason}
	}

	return nil
}
