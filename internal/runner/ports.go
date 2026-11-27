// SPDX-License-Identifier: GPL-2.0-or-later

package runner

import (
	"context"
	"usbsentinel/internal/api"
	"usbsentinel/internal/core"
)

// The ports are the adapters as the runner sees them. Each matches the real
// adapter's methods exactly; ports_test.go pins that at compile time.

// UsbGuard is the USBGuard adapter (usbguard.Client). Its Logf hook is a
// field, which no interface can set: cmd sets it to Runner.LogUsbGuard before
// it calls Run, so before Run starts Watch.
type UsbGuard interface {
	Watch(ctx context.Context) (<-chan core.Event, error)
	ListRules(ctx context.Context) ([]core.RawRule, error)
	Resync(ctx context.Context) (core.Event, error)
	Run(ctx context.Context, call core.Call) (core.StepResult, error)
}

// StartUnits starts system units in order, waiting for each: systemd.StartUnits
// on the system bus connection.
type StartUnits func(ctx context.Context, units ...string) error

// Notifier is the notification-server adapter (notify.Client). Notify and
// Close go to the owner Watch tracks, so Watch runs first; a failed Notify
// still names that owner ("" when none is known).
type Notifier interface {
	Notify(ctx context.Context, replaces uint32, n core.Notification) (id uint32, owner string, err error)
	Close(ctx context.Context, id uint32) error
	Watch(ctx context.Context) (<-chan core.Event, error)
}

// Publisher is the session-bus service the widget talks to (api.Service).
type Publisher interface {
	Requests() <-chan api.Request
	Attachments() <-chan core.Event
	SetSnapshot(json string)
	EmitAttention(key core.Key) error
	EmitCommandFinished(req core.RequestID, ok bool, msg string) error
}

// HistoryStore persists the device-mode history (history.Store).
type HistoryStore interface {
	Save(h core.History) error
}
