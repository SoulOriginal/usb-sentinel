// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"slices"
	"time"
)

// removal is a device just unplugged by a Remove signal (design section 7.3).
// Until its grace timer fires it may come back: re-inserted with the same
// PhysicalKey it continues where it left off, which is a mode switch when the
// mode differs and a blip otherwise (a quick replug, or every device on
// resume). Its prompt lingers meanwhile, and so does its "unplugged" activity
// entry: a mode switch is logged as one "switched to" entry instead.
type removal struct {
	dev    *device // the device as it was
	at     int64   // Unix seconds
	token  uint64  // the grace timer
	prompt *prompt // the lingering prompt, or nil
}

// arrival links a re-inserted device to the removal it continues, until its
// first policy event settles the prompt.
type arrival struct {
	prompt   *prompt // the lingering prompt to move or end, or nil
	switched bool    // the device came back in another mode
	from     string  // label of the mode it was in before
}

func (m *Machine) newToken() uint64 {
	m.tokens++

	return m.tokens
}

// linger starts the grace period of d, just unplugged. A device removed again
// before its first policy event passes on the prompt it was to continue.
func (m *Machine) linger(d *device, now time.Time) {
	r := &removal{dev: d, at: now.Unix(), token: m.newToken(), prompt: m.promptOn(d)}
	if a := d.arrival; a != nil && r.prompt == nil {
		r.prompt, a.prompt = a.prompt, nil
	}

	if r.prompt != nil {
		r.prompt.lingering = true
	}

	m.removals = append(m.removals, r)
	m.emit(ScheduleTimer{Token: r.token, After: m.cfg.Grace})
}

// arrive correlates d, being inserted, with the removal it continues, if any:
// the same PhysicalKey within grace, preferably on the same port. In another
// mode d gets a new previous mode; in the same one it keeps the dismissal and
// the previous mode (and its timer), and the unplug is logged after all. It
// returns the key d should get back.
func (m *Machine) arrive(d *device, now time.Time) Key {
	r := m.removalFor(d)
	if r == nil {
		return ""
	}

	m.dropRemoval(r)
	m.emit(CancelTimer{Token: r.token})
	d.arrival = &arrival{prompt: r.prompt, switched: r.dev.hash != d.hash, from: r.dev.mode.Label}

	if d.arrival.switched {
		m.forgetPrevious(r.dev)
		d.previous = &PreviousMode{Label: r.dev.mode.Label, ChangedAt: now.Unix()}
		d.prevTimer = m.newToken()
		m.emit(ScheduleTimer{Token: d.prevTimer, After: m.cfg.ModeMemory})
	} else {
		d.dismissed = r.dev.dismissed
		d.previous, d.prevTimer = r.dev.previous, r.dev.prevTimer
		r.dev.previous, r.dev.prevTimer = nil, 0
		m.logUnplugged(r)
	}

	return r.dev.key
}

// removalFor finds the latest removal with d's PhysicalKey, on d's port if
// there is one.
func (m *Machine) removalFor(d *device) *removal {
	var last, samePort *removal

	for _, r := range m.removals {
		if r.dev.baseKey == d.baseKey {
			last = r

			if r.dev.port == d.port {
				samePort = r
			}
		}
	}

	if samePort != nil {
		return samePort
	}

	return last
}

func (m *Machine) dropRemoval(r *removal) {
	m.removals = slices.DeleteFunc(m.removals, func(x *removal) bool { return x == r })
}

func (m *Machine) logUnplugged(r *removal) {
	m.logAt(r.at, r.dev.key, ActivityUnplugged, unpluggedText(r.dev.displayName()))
}

// expire ends a removal's grace period: the device stays unplugged, its
// previous mode is forgotten and its prompt ends.
func (m *Machine) expire(r *removal, now time.Time) {
	m.dropRemoval(r)
	m.forgetPrevious(r.dev)
	m.logUnplugged(r)

	if p := r.prompt; p != nil {
		m.resolve(p, OutcomeUnplugged, HowNone, 0, now)
	}
}

// flushRemovals ends every grace period at once (USBGuard went away): the
// unplugs are logged and the timers cancelled. Their prompts end with the
// others.
func (m *Machine) flushRemovals() {
	for _, r := range m.removals {
		m.emit(CancelTimer{Token: r.token})
		m.forgetPrevious(r.dev)
		m.logUnplugged(r)
	}

	m.removals = nil
}

// onTimer handles a fired timer: a grace period, an outcome's lifetime or a
// previous mode's. Unknown (cancelled) tokens are ignored.
func (m *Machine) onTimer(token uint64, now time.Time) {
	for _, r := range m.removals {
		if r.token == token {
			m.expire(r, now)

			return
		}
	}

	if !m.expireOutcome(token) && !m.expireUndo(token) && !m.expireSync(token, now) {
		m.expirePrevious(token)
	}
}

// expirePrevious clears the previous mode whose ModeMemory is over: of a
// present device, or of one in its grace period, which shows nothing.
func (m *Machine) expirePrevious(token uint64) {
	for _, d := range m.devices {
		if d.prevTimer == token {
			d.previous, d.prevTimer = nil, 0

			m.touch()

			return
		}
	}

	for _, r := range m.removals {
		if r.dev.prevTimer == token {
			r.dev.previous, r.dev.prevTimer = nil, 0
		}
	}
}

// forgetPrevious drops d's previous mode and its timer.
func (m *Machine) forgetPrevious(d *device) {
	if d.prevTimer != 0 {
		m.emit(CancelTimer{Token: d.prevTimer})
	}

	d.previous, d.prevTimer = nil, 0
}
