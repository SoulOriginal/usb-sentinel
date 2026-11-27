// SPDX-License-Identifier: GPL-2.0-or-later

package testbus

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
)

const (
	systemdName  = "org.freedesktop.systemd1"
	systemdPath  = dbus.ObjectPath("/org/freedesktop/systemd1")
	systemdIface = "org.freedesktop.systemd1.Manager"
)

// FakeSystemd answers Manager.StartUnit, Subscribe and Unsubscribe (per
// client, with systemd's AlreadySubscribed and NotSubscribed errors) and
// records the started units. Each started job ends at once with
// JobRemoved(id, job, unit, result), emitted before the StartUnit reply (as
// can happen with systemd), unless SetJobResult("") keeps jobs running.
type FakeSystemd struct {
	mu         sync.Mutex
	started    []StartCall
	conn       *dbus.Conn
	result     string
	failures   []scriptedError
	subscribed map[dbus.Sender]bool
}

// StartCall is one StartUnit call.
type StartCall struct {
	Unit string
	Mode string
}

// NewFakeSystemd owns org.freedesktop.systemd1 on the bus at addr.
func NewFakeSystemd(tb testing.TB, addr string) *FakeSystemd {
	tb.Helper()

	f := &FakeSystemd{conn: Connect(tb, addr), result: "done", subscribed: map[dbus.Sender]bool{}}

	methods := map[string]any{"StartUnit": f.startUnit, "Subscribe": f.subscribe, "Unsubscribe": f.unsubscribe}

	err := f.conn.ExportMethodTable(methods, systemdPath, systemdIface)
	if err != nil {
		tb.Fatalf("testbus: export systemd: %v", err)
	}

	ownName(tb, f.conn, systemdName)

	return f
}

// Started returns a copy of the StartUnit calls so far, in order.
func (f *FakeSystemd) Started() []StartCall {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.started)
}

// Units returns the unit names started so far, in order.
func (f *FakeSystemd) Units() []string {
	calls := f.Started()
	out := make([]string, len(calls))

	for i, c := range calls {
		out[i] = c.Unit
	}

	return out
}

// Subscribed reports whether the client with unique name sender is
// subscribed.
func (f *FakeSystemd) Subscribed(sender string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.subscribed[dbus.Sender(sender)]
}

func (f *FakeSystemd) subscribe(sender dbus.Sender) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.subscribed[sender] {
		return dbus.NewError(systemdName+".AlreadySubscribed", []any{"Client is already subscribed."})
	}

	f.subscribed[sender] = true

	return nil
}

func (f *FakeSystemd) unsubscribe(sender dbus.Sender) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.subscribed[sender] {
		return dbus.NewError(systemdName+".NotSubscribed", []any{"Client is not subscribed."})
	}

	delete(f.subscribed, sender)

	return nil
}

// FailNext makes the next StartUnit fail with the given D-Bus error; the unit
// is not recorded. Several calls queue up in order.
func (f *FakeSystemd) FailNext(errName, msg string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.failures = append(f.failures, scriptedError{errName, msg})
}

// SetJobResult sets the result later jobs end with ("done", "failed",
// "canceled", …); "" leaves them running, without JobRemoved.
func (f *FakeSystemd) SetJobResult(result string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.result = result
}

func (f *FakeSystemd) startUnit(name, mode string) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if len(f.failures) > 0 {
		e := f.failures[0]
		f.failures = f.failures[1:]

		return "", dbus.NewError(e.name, []any{e.msg})
	}

	f.started = append(f.started, StartCall{Unit: name, Mode: mode})
	n := uint32(len(f.started)) //nolint:gosec // test-sized counter
	job := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/systemd1/job/%d", n))

	if f.result != "" {
		_ = f.conn.Emit(systemdPath, systemdIface+".JobRemoved", n, job, name, f.result)
	}

	return job, nil
}
