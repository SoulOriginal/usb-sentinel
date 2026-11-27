// SPDX-License-Identifier: GPL-2.0-or-later

package core

// noticeConnected posts the short "<Device> connected" notice for a device
// whose first policy event allowed it (a rule let it in), when the widget
// asked for notices about unknown devices and the device's key was not in
// the history when it was plugged in. A blocked device gets the question
// instead; built-in devices are never remembered, so they get none; and
// --notify never means no notification at all. The notice is transient, has
// no buttons and replaces nothing; its answer is taken by takeTransient.
func (m *Machine) noticeConnected(d *device) {
	if !d.unknown || !d.allowed() || m.prefs.ConnectedNotices != NoticesUnknown || m.cfg.Notify == NotifyNever {
		return
	}

	if m.transient == nil {
		m.transient = make(map[uint64]bool)
	}

	m.posts++
	m.transient[m.posts] = true
	m.emit(Notify{Key: d.key, Token: m.posts, N: connectedNotice(d)})
}

// connectedNotice is the notice about d: its name, and the mode it connected
// in. The text is plain; the notify adapter escapes markup.
func connectedNotice(d *device) Notification {
	return Notification{Summary: plain(d.displayName()) + " connected", Body: d.mode.Label, Icon: notifyIcon, Transient: true}
}

// takeTransient reports whether token is a connected notice's and forgets
// it: whatever the server answered (an id, a failure, a server that is gone
// since), there is nothing to keep, close or post again.
func (m *Machine) takeTransient(token uint64) bool {
	if !m.transient[token] {
		return false
	}

	delete(m.transient, token)

	return true
}
