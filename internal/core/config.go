// SPDX-License-Identifier: GPL-2.0-or-later

package core

import "time"

// NotifyPolicy says when prompts get a desktop notification.
type NotifyPolicy string

// Notification policies (--notify).
const (
	NotifyAuto   NotifyPolicy = "auto"   // only while no widget view is attached
	NotifyAlways NotifyPolicy = "always" // always
	NotifyNever  NotifyPolicy = "never"  // never
)

// Config holds the core's timings and limits. A limit of zero or less keeps
// nothing.
type Config struct {
	Grace         time.Duration // how long an unplugged device may come back as the same one (mode switch, quick replug); its prompt lingers that long
	ModeMemory    time.Duration // how long a device that switched modes shows the mode it came from
	UndoWindow    time.Duration // how long a finished command can be undone
	OutcomeTTL    time.Duration // how long an outcome stays in the snapshot
	CoalesceDelay time.Duration // snapshot signal coalescing
	AutoOpenDelay time.Duration // widget auto-open delay
	Notify        NotifyPolicy

	QueueLimit         int // privileged requests waiting at most
	ActivityLimit      int // activity entries kept
	ActivityInSnapshot int // activity entries in the snapshot
	ResultsLimit       int // command results in the snapshot
	OutcomesLimit      int // prompt outcomes in the snapshot
	HistoryDevices     int // remembered devices
	HistoryModes       int // remembered modes per device
}

// DefaultConfig returns the defaults of the design.
func DefaultConfig() Config {
	return Config{
		Grace:         4 * time.Second,
		ModeMemory:    60 * time.Second,
		UndoWindow:    60 * time.Second,
		OutcomeTTL:    5 * time.Minute,
		CoalesceDelay: 50 * time.Millisecond,
		AutoOpenDelay: 400 * time.Millisecond,
		Notify:        NotifyAuto,

		QueueLimit:         4,
		ActivityLimit:      50,
		ActivityInSnapshot: 20,
		ResultsLimit:       5,
		OutcomesLimit:      10,
		HistoryDevices:     64,
		HistoryModes:       16,
	}
}
