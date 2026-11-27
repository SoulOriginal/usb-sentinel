// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"slices"
	"time"
)

// Activity texts. Device names are data: they go in through plain, so a
// bidi override or a line break in a name cannot reorder or split the line.
const (
	textUsbGuardDown = "USBGuard stopped"
	textUsbGuardUp   = "USBGuard started"
)

func connectedText(name, state string) string { return plain(name) + " connected, " + state }

func unpluggedText(name string) string { return plain(name) + " was unplugged" }

// changedText is a change between allowed and blocked: "Gaming Mouse
// blocked".
func changedText(name, state string) string { return plain(name) + " " + state }

// switchedText is a mode switch: "Nimbus Phone switched to USB tethering,
// allowed by your rule". phrase is the new mode's sentence form.
func switchedText(name, phrase, state string) string {
	return plain(name) + " switched to " + phrase + ", " + state
}

// stateWords describes a device's target and what set it: "allowed",
// "blocked", "allowed by your rule", "blocked by your rule".
func (m *Machine) stateWords(d *device) string {
	w := "blocked"
	if d.allowed() {
		w = "allowed"
	}

	switch m.governedBy(d).Kind {
	case GovMode, GovDevice, GovCustom:
		w += " by your rule"
	case GovImplicit, GovOnce, GovUnknown:
	}

	return w
}

// log appends an activity entry, dropping the oldest beyond ActivityLimit.
func (m *Machine) log(now time.Time, key Key, kind ActivityKind, text string) {
	m.logAt(now.Unix(), key, kind, text)
}

// logAt adds an activity entry of time at (Unix seconds) after every entry
// that is not later: an unplug is logged once its grace period is over, but
// under the time it happened. The oldest entries beyond ActivityLimit go.
func (m *Machine) logAt(at int64, key Key, kind ActivityKind, text string) {
	limit := m.cfg.ActivityLimit
	if limit <= 0 {
		return
	}

	i := len(m.activity)
	for i > 0 && m.activity[i-1].At > at {
		i--
	}

	m.activity = slices.Insert(m.activity, i, ActivityEntry{At: at, Key: key, Kind: kind, Text: text})

	if over := len(m.activity) - limit; over > 0 {
		m.activity = slices.Delete(m.activity, 0, over)
		if i < over {
			return // the entry was older than everything kept: nothing changed
		}
	}

	m.touch()
}

// recentActivity returns the newest ActivityInSnapshot entries, newest first.
func (m *Machine) recentActivity() []ActivityEntry {
	n := min(len(m.activity), max(m.cfg.ActivityInSnapshot, 0))
	out := make([]ActivityEntry, 0, n)

	for i := len(m.activity) - 1; len(out) < n; i-- {
		out = append(out, m.activity[i])
	}

	return out
}
