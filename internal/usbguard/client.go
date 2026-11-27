// SPDX-License-Identifier: GPL-2.0-or-later

// Package usbguard talks to the USBGuard daemon (org.usbguard1) on the system
// bus: it follows the daemon's owner, turns its device signals into core
// events, lists devices and rules, and runs the privileged calls of a step
// with interactive (polkit) authorization.
package usbguard

import (
	"context"
	"errors"
	"fmt"
	"time"
	"usbsentinel/internal/core"
	"usbsentinel/internal/polkitcall"

	"github.com/godbus/dbus/v5"
)

const (
	busName      = "org.usbguard1"
	devicesPath  = dbus.ObjectPath("/org/usbguard1/Devices")
	policyPath   = dbus.ObjectPath("/org/usbguard1/Policy")
	devicesIface = "org.usbguard.Devices1"
	policyIface  = "org.usbguard.Policy1"

	presenceChanged = devicesIface + ".DevicePresenceChanged"
	policyApplied   = devicesIface + ".DevicePolicyApplied"
	policyChanged   = devicesIface + ".DevicePolicyChanged"

	dbusName     = "org.freedesktop.DBus"
	dbusPath     = dbus.ObjectPath("/org/freedesktop/DBus")
	ownerChanged = dbusName + ".NameOwnerChanged"
	noOwnerError = dbusName + ".Error.NameHasNoOwner"

	// matchAll is listDevices' query for every device.
	matchAll = "match"
)

// Defaults for the bounds of unattended calls and the retry of failed syncs.
const (
	listTimeout = 30 * time.Second
	retryBase   = time.Second
	retryMax    = 30 * time.Second
)

// Client is the USBGuard adapter. Its connection must have been opened with
// dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()): the order of
// USBGuard's signals matters (Insert before PolicyApplied).
type Client struct {
	// Logf, when set, receives what Watch cannot report as an event: why
	// fetching the lists failed and when it retries. Set it before Watch.
	Logf func(format string, args ...any)

	conn *dbus.Conn
	// nameOwner resolves the current owner of org.usbguard1 and resync
	// fetches both lists; fields so tests can inject failures and pauses.
	nameOwner func(ctx context.Context) (string, error)
	resync    func(ctx context.Context) (core.Event, error)
	// listTimeout bounds each list call (a hung bridge must not stall a
	// sync); retryBase and retryMax shape the backoff between failed syncs.
	listTimeout, retryBase, retryMax time.Duration
}

// New returns a Client on conn, a system bus connection.
func New(conn *dbus.Conn) *Client {
	c := &Client{conn: conn, listTimeout: listTimeout, retryBase: retryBase, retryMax: retryMax}
	c.nameOwner = c.busNameOwner
	c.resync = c.Resync

	return c
}

// busNameOwner asks the bus who owns org.usbguard1; no owner is "". Other
// errors are returned.
func (c *Client) busNameOwner(ctx context.Context) (string, error) {
	var owner string

	err := c.conn.BusObject().CallWithContext(ctx, dbusName+".GetNameOwner", 0, busName).Store(&owner)

	var derr dbus.Error
	if errors.As(err, &derr) && derr.Name == noOwnerError {
		return "", nil
	}

	return owner, err
}

type idText struct {
	ID   uint32
	Text string
}

// list calls a USBGuard list method, bounded by listTimeout. NoAutoStart: a
// stopped USBGuard must show as down, not be D-Bus-activated behind the
// user's back.
func (c *Client) list(ctx context.Context, path dbus.ObjectPath, method, arg string) ([]idText, error) {
	ctx, cancel := context.WithTimeout(ctx, c.listTimeout)
	defer cancel()

	var out []idText

	err := c.conn.Object(busName, path).CallWithContext(ctx, method, dbus.FlagNoAutoStart, arg).Store(&out)
	if err != nil {
		return nil, fmt.Errorf("usbguard: %s: %w", method, mapError(err))
	}

	return out, nil
}

// ListRules returns the whole rule set, in USBGuard's order.
func (c *Client) ListRules(ctx context.Context) ([]core.RawRule, error) {
	entries, err := c.list(ctx, policyPath, policyIface+".listRules", "")
	if err != nil {
		return nil, err
	}

	rules := make([]core.RawRule, len(entries))
	for i, e := range entries {
		rules[i] = core.RawRule{ID: core.RuleID(e.ID), Rule: e.Text}
	}

	return rules, nil
}

// Resync lists every device and the whole rule set and returns them as a
// core.UsbGuardUp (startup, owner return, Refresh).
func (c *Client) Resync(ctx context.Context) (core.Event, error) {
	entries, err := c.list(ctx, devicesPath, devicesIface+".listDevices", matchAll)
	if err != nil {
		return nil, err
	}

	rules, err := c.ListRules(ctx)
	if err != nil {
		return nil, err
	}

	devices := make([]core.RawDevice, len(entries))
	for i, e := range entries {
		devices[i] = core.RawDevice{ID: core.DeviceID(e.ID), Rule: e.Text}
	}

	return core.UsbGuardUp{Devices: devices, Rules: rules}, nil
}

// Run executes one privileged call: apply (Devices1.applyDevicePolicy),
// append (Policy1.appendRule, never temporary) or remove
// (Policy1.removeRule). Start-units steps belong to internal/systemd. A
// cancelled or refused password dialog yields an error wrapping
// core.ErrCancelled; "Cannot upsert; multiple matching rules" wraps
// core.ErrMultipleMatches.
func (c *Client) Run(ctx context.Context, call core.Call) (core.StepResult, error) {
	var (
		path   dbus.ObjectPath
		method string
		args   []any
	)

	switch call.Kind {
	case core.CallApply:
		target, ok := targetCode(call.Target)
		if !ok {
			return core.StepResult{}, fmt.Errorf("usbguard: apply: unknown target %q", call.Target)
		}

		path, method, args = devicesPath, devicesIface+".applyDevicePolicy", []any{uint32(call.Device), target, call.Permanent}
	case core.CallAppend:
		path, method, args = policyPath, policyIface+".appendRule", []any{call.RuleText, call.Parent, false}
	case core.CallRemove:
		path, method, args = policyPath, policyIface+".removeRule", []any{uint32(call.Rule)}
	case core.CallStartUnits:
		return core.StepResult{}, errors.New("usbguard: start-units steps run through internal/systemd")
	default:
		return core.StepResult{}, fmt.Errorf("usbguard: unsupported call kind %q", call.Kind)
	}

	var ruleID uint32

	ret := []any{&ruleID}
	if call.Kind == core.CallRemove {
		ret = nil
	}

	if err := polkitcall.Call(ctx, c.conn, busName, path, method, args, ret...); err != nil {
		return core.StepResult{}, fmt.Errorf("usbguard: %s: %w", method, mapError(err))
	}

	return core.StepResult{RuleID: core.RuleID(ruleID)}, nil
}

// Watch follows org.usbguard1 and returns its device signals as core events.
// When the name has an owner the device signals are already subscribed and
// both lists are fetched; signals that arrive meanwhile are forwarded at
// once (the core buffers and deduplicates them, design section 7.1) and
// the lists follow as core.UsbGuardUp. When the owner goes away Watch
// reports core.UsbGuardDown; a new owner gets a full resync. When the lists
// cannot be fetched Watch reports core.UsbGuardDown once, logs the cause
// through Logf and retries with capped backoff while the owner stays. Device signals are accepted only from the current
// owner, owner changes only from the bus daemon. The channel closes when ctx
// ends or the connection is lost.
func (c *Client) Watch(ctx context.Context) (<-chan core.Event, error) {
	// The channel is registered before the matches so no signal is missed.
	sigs := make(chan *dbus.Signal, 64)
	c.conn.Signal(sigs)

	matches := [][]dbus.MatchOption{
		{dbus.WithMatchSender(busName), dbus.WithMatchObjectPath(devicesPath), dbus.WithMatchInterface(devicesIface)},
		{
			dbus.WithMatchSender(dbusName), dbus.WithMatchObjectPath(dbusPath), dbus.WithMatchInterface(dbusName),
			dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, busName),
		},
	}

	for i, m := range matches {
		if err := c.conn.AddMatchSignalContext(ctx, m...); err != nil {
			c.unwatch(sigs, matches[:i])

			return nil, fmt.Errorf("usbguard: subscribe: %w", err)
		}
	}

	// Asked after the matches exist, so an owner change cannot slip between.
	owner, err := c.nameOwner(ctx)
	if err != nil {
		c.unwatch(sigs, matches)

		return nil, fmt.Errorf("usbguard: GetNameOwner: %w", err)
	}

	out := make(chan core.Event)
	w := &watcher{c: c}

	go func() {
		defer close(out)
		defer c.unwatch(sigs, matches)
		defer w.stopSync()

		if owner == "" {
			w.pending = core.UsbGuardDown{}
		} else {
			w.setOwner(ctx, owner)
		}

		w.loop(ctx, sigs, out)
	}()

	return out, nil
}

func (c *Client) unwatch(sigs chan *dbus.Signal, matches [][]dbus.MatchOption) {
	c.conn.RemoveSignal(sigs)

	for _, m := range matches {
		_ = c.conn.RemoveMatchSignal(m...)
	}
}

type syncResult struct {
	ev  core.Event
	err error
}

// watcher is the state of one Watch: the owner it trusts, the event waiting
// for the consumer, the sync under way and the retry after failed ones.
type watcher struct {
	c        *Client
	owner    string
	pending  core.Event
	synced   chan syncResult    // result of the running sync; nil when none runs
	cancel   context.CancelFunc // cancels the running sync
	retry    *time.Timer        // next sync after a failure; nil when none is due
	failures int                // failed syncs in a row for the current owner
}

// loop forwards events one at a time: while one waits for the consumer,
// intake (signals and the sync result) pauses.
func (w *watcher) loop(ctx context.Context, sigs <-chan *dbus.Signal, out chan<- core.Event) {
	for {
		var (
			send  chan<- core.Event
			retry <-chan time.Time
		)

		if w.retry != nil {
			retry = w.retry.C
		}

		recv, synced := sigs, w.synced
		if w.pending != nil {
			send, recv, synced = out, nil, nil
		}

		select {
		case <-ctx.Done():
			return
		case sig, ok := <-recv:
			if !ok {
				return
			}

			w.signal(ctx, sig)
		case res := <-synced:
			w.onSynced(res)
		case <-retry:
			w.retry = nil
			w.startSync(ctx)
		case send <- w.pending:
			w.pending = nil
		}
	}
}

// onSynced takes the result of the current owner's sync: the lists become
// UsbGuardUp; the first failure in a row reports USBGuard down, and every
// failure is logged and retried after a backoff.
func (w *watcher) onSynced(res syncResult) {
	w.cancel()
	w.synced, w.cancel = nil, nil

	if res.err == nil {
		w.failures, w.pending = 0, res.ev

		return
	}

	w.failures++
	delay := w.c.backoff(w.failures)
	w.c.logf("usbguard: fetching devices and rules failed (attempt %d), retrying in %s: %v", w.failures, delay, res.err)

	if w.failures == 1 {
		w.pending = core.UsbGuardDown{}
	}

	w.retry = time.NewTimer(delay)
}

// signal handles one signal: owner changes from the bus daemon, device
// signals from the current owner; everything else is dropped.
func (w *watcher) signal(ctx context.Context, sig *dbus.Signal) {
	if sig.Name == ownerChanged {
		// Only the bus daemon may say who owns a name.
		if sig.Sender != dbusName || sig.Path != dbusPath {
			return
		}

		var name, oldOwner, newOwner string
		if dbus.Store(sig.Body, &name, &oldOwner, &newOwner) != nil || name != busName {
			return
		}

		w.setOwner(ctx, newOwner)

		return
	}

	if w.owner == "" || sig.Sender != w.owner {
		return
	}

	if ev, ok := Decode(sig); ok {
		w.pending = ev
	}
}

// setOwner follows a new owner of org.usbguard1: losing one reports
// USBGuard down, gaining one starts a resync; a sync or retry for an earlier
// owner is cancelled and its result dropped.
func (w *watcher) setOwner(ctx context.Context, owner string) {
	if owner == w.owner {
		return
	}

	if w.owner != "" {
		w.pending = core.UsbGuardDown{}
	}

	w.owner = owner
	w.stopSync()

	if owner != "" {
		w.startSync(ctx)
	}
}

// startSync fetches both lists for the current owner in the background.
func (w *watcher) startSync(ctx context.Context) {
	sctx, cancel := context.WithCancel(ctx)
	res := make(chan syncResult, 1)
	w.synced, w.cancel = res, cancel

	go func() {
		ev, err := w.c.resync(sctx)
		res <- syncResult{ev, err}
	}()
}

// stopSync cancels the running sync and a due retry, if any, and forgets
// their results and the failure count.
func (w *watcher) stopSync() {
	if w.cancel != nil {
		w.cancel()
	}

	if w.retry != nil {
		w.retry.Stop()
	}

	w.synced, w.cancel, w.retry, w.failures = nil, nil, nil, 0
}

// backoff is the delay before retry number failures: retryBase doubling up
// to retryMax.
func (c *Client) backoff(failures int) time.Duration {
	return min(c.retryBase<<min(failures-1, 30), c.retryMax)
}

// logf passes a message to Logf when one is set.
func (c *Client) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}
