// SPDX-License-Identifier: GPL-2.0-or-later

// Package api is the session-bus service the widget talks to (design section
// 8): it exports the command methods, the Snapshot property and the signals
// on BusName, hands every command to the shell as a Request and reports
// widget views coming and going as core events. It holds no state of its own
// beyond the last snapshot and the set of attached views, which also answers
// Show.
package api

import (
	"context"
	"fmt"
	"sync"
	"time"
	"usbsentinel/internal/core"
	"usbsentinel/internal/rule"

	"github.com/godbus/dbus/v5"
)

// Request is one method call for the shell to submit to the core. The shell
// answers it exactly once on Reply (buffered, so answering never blocks).
// Attach and Detach do not come here; that goes through Attachments. Neither
// does Show, which only asks the attached views to open.
type Request struct {
	Cmd    core.Command
	Sender string // unique bus name of the caller
	Reply  chan<- Reply
}

// Reply is the shell's answer: the request id, or the error the caller gets
// as ErrorPrefix + core.ErrorName(Err).
type Reply struct {
	Request core.RequestID
	Err     error
}

// Service is the exported object. It lives as long as its connection: when
// the connection closes, waiting calls return, Attachments closes and its
// goroutine ends.
type Service struct {
	conn        *dbus.Conn
	requests    chan Request
	views       chan viewOp
	attachments chan core.Event
	bound       time.Duration // per call: hand-off plus reply, and NameHasOwner

	emitMu   sync.Mutex // orders PropertiesChanged like the stores
	mu       sync.Mutex // guards snapshot
	snapshot string
}

// callBound limits how long a method handler waits for the shell to take its
// request and answer it. The answer only acknowledges the enqueue (the core's
// Submit returns at once; a password dialog's outcome comes later as
// CommandFinished), so the bound is the D-Bus default call timeout: after it
// no caller is listening any more.
const callBound = 25 * time.Second

// viewOp tells the view loop that name attached, detached once, or is gone;
// or, with attached set, asks whether any view is attached (answered on it,
// buffered, and nothing else changes).
type viewOp struct {
	name     string
	gone     bool
	detach   bool
	attached chan<- bool
}

// Export exports the service on conn and takes BusName without queueing.
// conn must deliver signals in order (dbus.NewSequentialSignalHandler); the
// service follows NameOwnerChanged on it to detach views. ErrNameTaken: the
// name has another owner; nothing stays exported then.
func Export(conn *dbus.Conn) (*Service, error) { return exportWith(conn, callBound) }

// exportWith is Export with the per-call bound; tests shorten it.
func exportWith(conn *dbus.Conn, bound time.Duration) (*Service, error) {
	s := &Service{
		conn:        conn,
		bound:       bound,
		requests:    make(chan Request),
		views:       make(chan viewOp),
		attachments: make(chan core.Event),
	}

	// Registered before the match so no vanished view is missed.
	sigs := make(chan *dbus.Signal, 16)
	conn.Signal(sigs)

	// A unique name vanishing: old owner set, new owner empty.
	match := []dbus.MatchOption{
		dbus.WithMatchSender(dbusName), dbus.WithMatchObjectPath(dbusPath),
		dbus.WithMatchInterface(dbusName), dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(2, ""),
	}

	// Everything is in place before the name is taken, so the first call
	// after the name appears finds the object.
	steps := []func() error{
		func() error { return conn.Export(methods{s}, ObjectPath, Interface) },
		func() error { return conn.Export(properties{s}, ObjectPath, propsIface) },
		func() error { return conn.Export(introspectable{}, ObjectPath, introspectIface) },
		func() error { return conn.AddMatchSignal(match...) },
		func() error {
			reply, err := conn.RequestName(BusName, dbus.NameFlagDoNotQueue)
			if err == nil && reply != dbus.RequestNameReplyPrimaryOwner {
				err = ErrNameTaken
			}

			return err
		},
	}

	for _, step := range steps {
		if err := step(); err != nil {
			for _, iface := range []string{Interface, propsIface, introspectIface} {
				_ = conn.Export(nil, ObjectPath, iface)
			}

			_ = conn.RemoveMatchSignal(match...)

			conn.RemoveSignal(sigs)

			return nil, fmt.Errorf("api: export %s: %w", BusName, err)
		}
	}

	go s.loop(sigs)

	return s, nil
}

// Requests delivers every method call except Attach, Detach and Show. It is
// never closed; after the connection closes no more requests arrive.
func (s *Service) Requests() <-chan Request { return s.requests }

// Attachments delivers ViewAttached when a bus name first calls Attach and
// ViewDetached when its last Attach is detached or the name leaves the bus.
// It closes with the connection.
func (s *Service) Attachments() <-chan core.Event { return s.attachments }

// SetSnapshot stores the Snapshot property and, when the value changed, emits
// PropertiesChanged with it. With the connection closed there is nobody to
// tell, so the signal's error is dropped.
func (s *Service) SetSnapshot(json string) {
	// emitMu keeps the signals in the stores' order; mu is not held across
	// the socket write, so a slow write never holds up Get.
	s.emitMu.Lock()
	defer s.emitMu.Unlock()

	s.mu.Lock()
	changed := json != s.snapshot
	s.snapshot = json
	s.mu.Unlock()

	if changed {
		_ = s.conn.Emit(ObjectPath, propsChanged, Interface,
			map[string]dbus.Variant{snapshotProp: dbus.MakeVariant(json)}, []string{})
	}
}

// EmitAttention emits AttentionRequested with key in its external form.
func (s *Service) EmitAttention(key core.Key) error {
	return s.emit("AttentionRequested", key.External())
}

// EmitCommandFinished emits CommandFinished(request, ok, message).
func (s *Service) EmitCommandFinished(req core.RequestID, ok bool, msg string) error {
	return s.emit("CommandFinished", uint32(req), ok, msg)
}

func (s *Service) emit(member string, body ...any) error {
	if err := s.conn.Emit(ObjectPath, Interface+"."+member, body...); err != nil {
		return fmt.Errorf("api: emit %s: %w", member, err)
	}

	return nil
}

// submit hands cmd to the shell and waits for its reply, for s.bound at most
// (both steps together), or until the connection closes. A late reply lands
// in the buffered channel and is dropped with it.
func (s *Service) submit(sender dbus.Sender, cmd core.Command) (uint32, *dbus.Error) {
	reply := make(chan Reply, 1)
	done := s.conn.Context().Done()

	timer := time.NewTimer(s.bound)
	defer timer.Stop()

	select {
	case s.requests <- Request{Cmd: cmd, Sender: string(sender), Reply: reply}:
	case <-timer.C:
		return 0, dbusError(errTimeout)
	case <-done:
		return 0, dbusError(errStopped)
	}

	select {
	case r := <-reply:
		if r.Err != nil {
			return 0, dbusError(r.Err)
		}

		return uint32(r.Request), nil
	case <-timer.C:
		return 0, dbusError(errTimeout)
	case <-done:
		return 0, dbusError(errStopped)
	}
}

// view hands op to the view loop; false once the connection is closed.
func (s *Service) view(op viewOp) bool {
	select {
	case s.views <- op:
		return true
	case <-s.conn.Context().Done():
		return false
	}
}

// loop owns the set of attached views. Events queue here so neither the
// signal intake nor Attach waits for the consumer. It ends when the
// connection closes (which closes sigs).
func (s *Service) loop(sigs <-chan *dbus.Signal) {
	defer close(s.attachments)

	attached := map[string]int{} // Attach calls not yet detached, per sender

	var queue []core.Event

	for {
		var (
			out  chan<- core.Event
			head core.Event
		)

		if len(queue) > 0 {
			out, head = s.attachments, queue[0]
		}

		var op viewOp

		select {
		case sig, ok := <-sigs:
			if !ok {
				return
			}

			name, gone := vanished(sig)
			op = viewOp{name: name, gone: gone}
		case op = <-s.views:
		case out <- head:
			queue = queue[1:]

			continue
		}

		if op.attached != nil {
			op.attached <- len(attached) > 0
		} else if ev := count(attached, op); ev != nil {
			queue = append(queue, ev)
		}
	}
}

// count applies op to the Attach counts and returns the event it causes, if
// any: a first Attach attaches the sender, its last Detach (or its name
// leaving the bus) detaches it.
func count(attached map[string]int, op viewOp) core.Event {
	switch {
	case op.gone && attached[op.name] > 0:
		delete(attached, op.name)

		return core.ViewDetached{Name: op.name}
	case op.detach && attached[op.name] > 0:
		if attached[op.name]--; attached[op.name] == 0 {
			delete(attached, op.name)

			return core.ViewDetached{Name: op.name}
		}
	case !op.gone && !op.detach && op.name != "":
		if attached[op.name]++; attached[op.name] == 1 {
			return core.ViewAttached{Name: op.name}
		}
	}

	return nil
}

// vanished reports the name a NameOwnerChanged signal says has left the bus.
// Only the bus daemon may say so: any other sender (a forged unicast signal)
// and any other signal give false.
func vanished(sig *dbus.Signal) (string, bool) {
	if sig.Name != ownerChanged || sig.Sender != dbusName || sig.Path != dbusPath {
		return "", false
	}

	var name, oldOwner, newOwner string
	if dbus.Store(sig.Body, &name, &oldOwner, &newOwner) != nil || newOwner != "" {
		return "", false
	}

	return name, true
}

// methods is the exported Interface; godbus fills each dbus.Sender argument
// with the caller's unique name and leaves it out of the signature.
type methods struct{ s *Service }

func (m methods) device(sender dbus.Sender, kind core.CommandKind, id uint32) (uint32, *dbus.Error) {
	return m.s.submit(sender, core.Command{Kind: kind, Device: core.DeviceID(id)})
}

// AllowMode allows the device's mode for good (design section 7.5).
func (m methods) AllowMode(sender dbus.Sender, id uint32) (uint32, *dbus.Error) {
	return m.device(sender, core.CmdAllowMode, id)
}

// AllowOnce allows the device until it is unplugged.
func (m methods) AllowOnce(sender dbus.Sender, id uint32) (uint32, *dbus.Error) {
	return m.device(sender, core.CmdAllowOnce, id)
}

// AllowDevice allows the whole physical device in every mode.
func (m methods) AllowDevice(sender dbus.Sender, id uint32) (uint32, *dbus.Error) {
	return m.device(sender, core.CmdAllowDevice, id)
}

// Dismiss keeps the device blocked and drops its prompt.
func (m methods) Dismiss(sender dbus.Sender, id uint32) (uint32, *dbus.Error) {
	return m.device(sender, core.CmdDismiss, id)
}

// BlockNow blocks the device until it is unplugged.
func (m methods) BlockNow(sender dbus.Sender, id uint32) (uint32, *dbus.Error) {
	return m.device(sender, core.CmdBlockNow, id)
}

// BlockMode blocks the device's mode for good.
func (m methods) BlockMode(sender dbus.Sender, id uint32) (uint32, *dbus.Error) {
	return m.device(sender, core.CmdBlockMode, id)
}

// BlockDevice blocks the whole physical device in every mode.
func (m methods) BlockDevice(sender dbus.Sender, id uint32) (uint32, *dbus.Error) {
	return m.device(sender, core.CmdBlockDevice, id)
}

// RemoveRule removes one rule by id.
func (m methods) RemoveRule(sender dbus.Sender, id uint32) (uint32, *dbus.Error) {
	return m.s.submit(sender, core.Command{Kind: core.CmdRemoveRule, Rule: core.RuleID(id)})
}

// ForgetDevice removes every rule of the physical device; key is the external
// form (core.Key.External) and a malformed one is refused here.
func (m methods) ForgetDevice(sender dbus.Sender, key string) (uint32, *dbus.Error) {
	k, err := core.ParseKey(key)
	if err != nil {
		return 0, dbusError(err)
	}

	return m.s.submit(sender, core.Command{Kind: core.CmdForgetDevice, Key: k})
}

// ForgetMode forgets one mode of a physical device: removes the mode's own
// rules and drops it from the history (design section 7.5). key is the
// external form; a malformed one is refused here.
func (m methods) ForgetMode(sender dbus.Sender, key, ref string) (uint32, *dbus.Error) {
	k, err := core.ParseKey(key)
	if err != nil {
		return 0, dbusError(err)
	}

	return m.s.submit(sender, core.Command{Kind: core.CmdForgetMode, Key: k, ModeRef: ref})
}

// SetModeRule adds an allow or block rule for a remembered mode; the core
// refuses any other target.
func (m methods) SetModeRule(sender dbus.Sender, ref, target string) (uint32, *dbus.Error) {
	return m.s.submit(sender, core.Command{Kind: core.CmdSetModeRule, ModeRef: ref, Target: rule.Target(target)})
}

// Undo reverts a finished request inside the undo window.
func (m methods) Undo(sender dbus.Sender, req uint32) (uint32, *dbus.Error) {
	return m.s.submit(sender, core.Command{Kind: core.CmdUndo, Request: core.RequestID(req)})
}

// StartUsbGuard starts usbguard.service.
func (m methods) StartUsbGuard(sender dbus.Sender) (uint32, *dbus.Error) {
	return m.s.submit(sender, core.Command{Kind: core.CmdStartUsbGuard})
}

// Refresh re-reads devices and rules from USBGuard.
func (m methods) Refresh(sender dbus.Sender) *dbus.Error {
	_, err := m.s.submit(sender, core.Command{Kind: core.CmdRefresh})

	return err
}

// SetPreferences hands the widget's settings to the core (design section 8).
// Unknown keys are skipped, so a newer widget works with this daemon; a known
// key whose value is not a string, or is empty, is refused here (leaving the
// key out keeps the current value), an unknown value by the core.
func (m methods) SetPreferences(sender dbus.Sender, prefs map[string]dbus.Variant) *dbus.Error {
	p, err := preferences(prefs)
	if err != nil {
		return dbusError(err)
	}

	_, derr := m.s.submit(sender, core.Command{Kind: core.CmdSetPreferences, Prefs: p})

	return derr
}

// preferences reads SetPreferences' argument.
func preferences(in map[string]dbus.Variant) (core.Preferences, error) {
	var p core.Preferences

	for key, v := range in {
		if key != PrefDefaultAnswer && key != PrefConnectedNotices {
			continue
		}

		text, ok := v.Value().(string)
		if !ok {
			return core.Preferences{}, fmt.Errorf("%w: %s is %s, want a string", core.ErrBadPreference, key, v.Signature())
		}

		// to the core an empty field means "keep"; from the bus that is an omitted key
		if text == "" {
			return core.Preferences{}, fmt.Errorf("%w: %s is empty", core.ErrBadPreference, key)
		}

		if key == PrefDefaultAnswer {
			p.DefaultAnswer = core.DefaultAnswer(text)
		} else {
			p.ConnectedNotices = core.ConnectedNotices(text)
		}
	}

	return p, nil
}

// Attach registers the caller as a view until it detaches or its name leaves
// the bus; each Attach is counted (see Detach). The
// name may have left before the vanish signal could be matched against the
// set, so after registering, the bus is asked whether it is still there; if
// it cannot confirm that, the view counts as gone (the core then falls back
// to notifications).
func (m methods) Attach(sender dbus.Sender) *dbus.Error {
	name := string(sender)
	if !m.s.view(viewOp{name: name}) {
		return dbusError(errStopped)
	}

	var has bool

	ctx, cancel := context.WithTimeout(m.s.conn.Context(), m.s.bound)
	defer cancel()

	err := m.s.conn.BusObject().CallWithContext(ctx, dbusName+".NameHasOwner", 0, name).Store(&has)
	if err != nil || !has {
		m.s.view(viewOp{name: name, gone: true})
	}

	return nil
}

// Detach undoes one Attach of the caller. Several applets share plasmashell's
// one connection, so Attach calls are counted per sender and the caller stays
// a view until every one of them is detached (or its name leaves the bus).
// Detach without an Attach changes nothing.
func (m methods) Detach(sender dbus.Sender) *dbus.Error {
	if !m.s.view(viewOp{name: string(sender), detach: true}) {
		return dbusError(errStopped)
	}

	return nil
}

// Show asks the attached views to open their popup as if the user had opened
// it (another applet's button for USB Guard, say): with at least one view
// attached it emits ShowRequested and returns, otherwise the caller gets
// NoView and nothing is emitted. A view that predates ShowRequested ignores
// it. With the connection closed there is nobody to tell, so the signal's
// error is dropped as SetSnapshot drops it.
func (m methods) Show(sender dbus.Sender) *dbus.Error {
	attached := make(chan bool, 1)
	if !m.s.view(viewOp{name: string(sender), attached: attached}) {
		return dbusError(errStopped)
	}

	// the loop answers as it takes the op, so this never waits on a closed loop
	if !<-attached {
		return dbusError(core.ErrNoView)
	}

	_ = m.s.emit("ShowRequested")

	return nil
}

// properties implements org.freedesktop.DBus.Properties for the one
// read-only property, Snapshot.
type properties struct{ s *Service }

// Get returns Snapshot.
func (p properties) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	all, err := p.GetAll(iface)
	if err != nil {
		return dbus.Variant{}, err
	}

	v, ok := all[name]
	if !ok {
		return dbus.Variant{}, dbus.NewError(dbusName+".Error.UnknownProperty", []any{"Unknown property " + name})
	}

	return v, nil
}

// GetAll returns every property of iface.
func (p properties) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != Interface {
		return nil, dbus.NewError(dbusName+".Error.UnknownInterface", []any{"Unknown interface " + iface})
	}

	p.s.mu.Lock()
	defer p.s.mu.Unlock()

	return map[string]dbus.Variant{snapshotProp: dbus.MakeVariant(p.s.snapshot)}, nil
}

// Set refuses: every property is read-only.
func (properties) Set(_, name string, _ dbus.Variant) *dbus.Error {
	return dbus.NewError(dbusName+".Error.PropertyReadOnly", []any{"Property " + name + " is read-only"})
}

// introspectable serves the static introspection data.
type introspectable struct{}

// Introspect returns the introspection XML.
func (introspectable) Introspect() (string, *dbus.Error) { return introspection, nil }
