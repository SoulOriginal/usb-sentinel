// SPDX-License-Identifier: GPL-2.0-or-later

package core

// Preferences are the widget's settings that the core acts on; the widget
// sends them with SetPreferences when it attaches and whenever they change.
// A field left empty keeps its current value: the API leaves it empty for a
// key the call omits, and refuses an empty string.
type Preferences struct {
	DefaultAnswer    DefaultAnswer
	ConnectedNotices ConnectedNotices
}

// DefaultAnswer is the allow answer offered first: the widget focuses it and
// the notification shows its button first. It is never "Keep blocked", and a
// device that can type keeps its safe answer whatever this says.
type DefaultAnswer string

// Default answers.
const (
	AnswerAllowOnce DefaultAnswer = "allow-once" // "Allow until unplugged" (the default)
	AnswerAllowMode DefaultAnswer = "allow-mode" // "Always allow"
)

// ConnectedNotices says which connected devices get a short notice.
type ConnectedNotices string

// Connected-notice settings. KDE's own "USB Device Detected" notice is
// switched by the widget (the daemon cannot write the user's KDE settings);
// the core only posts its own.
const (
	NoticesKDE     ConnectedNotices = "kde"     // KDE shows its own; the core posts none (the default)
	NoticesUnknown ConnectedNotices = "unknown" // a short notice for an allowed device the history doesn't know
	NoticesNever   ConnectedNotices = "never"   // no notice from anyone
)

// DefaultPreferences are in force until the widget sends its own.
func DefaultPreferences() Preferences {
	return Preferences{DefaultAnswer: AnswerAllowOnce, ConnectedNotices: NoticesKDE}
}

// setPreferences checks p and applies its set fields; on an unknown value
// nothing changes.
func (m *Machine) setPreferences(p Preferences) error {
	switch p.DefaultAnswer {
	case "", AnswerAllowOnce, AnswerAllowMode:
	default:
		return ErrBadPreference
	}

	switch p.ConnectedNotices {
	case "", NoticesKDE, NoticesUnknown, NoticesNever:
	default:
		return ErrBadPreference
	}

	if p.DefaultAnswer != "" {
		m.prefs.DefaultAnswer = p.DefaultAnswer
	}

	if p.ConnectedNotices != "" {
		m.prefs.ConnectedNotices = p.ConnectedNotices
	}

	return nil
}
