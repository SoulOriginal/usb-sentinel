// SPDX-License-Identifier: GPL-2.0-or-later

package testbus

import (
	"slices"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
)

const (
	notifyName  = "org.freedesktop.Notifications"
	notifyPath  = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifyIface = "org.freedesktop.Notifications"
)

// Close reasons from the Desktop Notifications specification.
const (
	closedByUser uint32 = 2
	closedByCall uint32 = 3
)

// Notification is one Notify call as the server saw it.
type Notification struct {
	ID         uint32
	AppName    string
	ReplacesID uint32
	Icon       string
	Summary    string
	Body       string
	Actions    []string
	Hints      map[string]dbus.Variant
	TimeoutMs  int32
}

// FakeNotifications is a notification server: it records Notify calls and
// closes, and lets a test play the user.
type FakeNotifications struct {
	mu     sync.Mutex
	conn   *dbus.Conn
	nextID uint32
	posted []Notification
	closed []uint32
	open   map[uint32]bool
}

// NewFakeNotifications owns org.freedesktop.Notifications on the bus at addr.
func NewFakeNotifications(tb testing.TB, addr string) *FakeNotifications {
	tb.Helper()

	f := &FakeNotifications{conn: Connect(tb, addr), open: map[uint32]bool{}}

	err := f.conn.ExportMethodTable(map[string]any{
		"Notify":               f.notify,
		"CloseNotification":    f.closeNotification,
		"GetCapabilities":      f.capabilities,
		"GetServerInformation": f.serverInformation,
	}, notifyPath, notifyIface)
	if err != nil {
		tb.Fatalf("testbus: export notifications: %v", err)
	}

	ownName(tb, f.conn, notifyName)

	return f
}

// Posted returns every Notify call so far, oldest first. A replacing call
// appears as its own entry carrying the reused ID.
func (f *FakeNotifications) Posted() []Notification {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.posted)
}

// Closed returns the IDs closed through CloseNotification, in call order.
func (f *FakeNotifications) Closed() []uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.closed)
}

// Invoke plays the user clicking action on notification id: ActionInvoked,
// then NotificationClosed (reason: dismissed by the user), as Plasma does.
func (f *FakeNotifications) Invoke(id uint32, action string) {
	f.mu.Lock()
	delete(f.open, id)
	f.mu.Unlock()

	_ = f.conn.Emit(notifyPath, notifyIface+".ActionInvoked", id, action)
	_ = f.conn.Emit(notifyPath, notifyIface+".NotificationClosed", id, closedByUser)
}

// UserClose plays the user dismissing notification id.
func (f *FakeNotifications) UserClose(id uint32) {
	f.mu.Lock()
	delete(f.open, id)
	f.mu.Unlock()

	_ = f.conn.Emit(notifyPath, notifyIface+".NotificationClosed", id, closedByUser)
}

func (f *FakeNotifications) notify(app string, replaces uint32, icon, summary, body string,
	actions []string, hints map[string]dbus.Variant, timeout int32,
) (uint32, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	id := replaces
	if id == 0 {
		f.nextID++
		id = f.nextID
	}

	f.open[id] = true
	f.posted = append(f.posted, Notification{
		ID: id, AppName: app, ReplacesID: replaces, Icon: icon, Summary: summary,
		Body: body, Actions: actions, Hints: hints, TimeoutMs: timeout,
	})

	return id, nil
}

// closeNotification records the call and, like a real server, emits
// NotificationClosed with reason 3 when the notification was open.
func (f *FakeNotifications) closeNotification(id uint32) *dbus.Error {
	f.mu.Lock()
	f.closed = append(f.closed, id)
	wasOpen := f.open[id]
	delete(f.open, id)
	f.mu.Unlock()

	if wasOpen {
		_ = f.conn.Emit(notifyPath, notifyIface+".NotificationClosed", id, closedByCall)
	}

	return nil
}

func (f *FakeNotifications) capabilities() ([]string, *dbus.Error) {
	return []string{"actions", "body", "persistence"}, nil
}

func (f *FakeNotifications) serverInformation() (name, vendor, version, spec string, err *dbus.Error) {
	return "fake-notifications", "usb-sentinel-tests", "1.0", "1.2", nil
}

// Close drops the server's bus connection, releasing the name; a test then
// starts a new FakeNotifications to play a notification-server restart.
func (f *FakeNotifications) Close() {
	_ = f.conn.Close()
}
