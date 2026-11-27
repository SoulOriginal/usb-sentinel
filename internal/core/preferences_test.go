// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"reflect"
	"testing"
)

func setPrefs(t *testing.T, m *Machine, p Preferences) []Effect {
	t.Helper()

	req, fx, err := m.Submit(Command{Kind: CmdSetPreferences, Prefs: p}, at(5))
	if err != nil || req != 0 {
		t.Fatalf("SetPreferences(%+v) = %d, %v; want 0, nil", p, req, err)
	}

	return fx
}

func TestSetPreferencesValidates(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		p    Preferences
		want Preferences
		err  error
	}{
		{"nothing set keeps the defaults", Preferences{}, DefaultPreferences(), nil},
		{"always allow first", Preferences{DefaultAnswer: AnswerAllowMode}, Preferences{DefaultAnswer: AnswerAllowMode, ConnectedNotices: NoticesKDE}, nil},
		{"until unplugged first", Preferences{DefaultAnswer: AnswerAllowOnce}, DefaultPreferences(), nil},
		{"keep blocked is no default answer", Preferences{DefaultAnswer: "dismiss"}, DefaultPreferences(), ErrBadPreference},
		{"unknown answer", Preferences{DefaultAnswer: "allow-forever"}, DefaultPreferences(), ErrBadPreference},
		{"KDE's notices", Preferences{ConnectedNotices: NoticesKDE}, DefaultPreferences(), nil},
		{"notices for unknown devices", Preferences{ConnectedNotices: NoticesUnknown}, Preferences{DefaultAnswer: AnswerAllowOnce, ConnectedNotices: NoticesUnknown}, nil},
		{"no notices", Preferences{ConnectedNotices: NoticesNever}, Preferences{DefaultAnswer: AnswerAllowOnce, ConnectedNotices: NoticesNever}, nil},
		{"unknown notices", Preferences{DefaultAnswer: AnswerAllowMode, ConnectedNotices: "sometimes"}, DefaultPreferences(), ErrBadPreference},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			seq := m.Seq()

			req, fx, err := m.Submit(Command{Kind: CmdSetPreferences, Prefs: tt.p}, at(1))
			if !errors.Is(err, tt.err) || req != 0 || len(fx) != 0 {
				t.Errorf("Submit = %d, %v, %v; want 0, %v, no effects", req, fx, err, tt.err)
			}

			if m.prefs != tt.want || m.Seq() != seq {
				t.Errorf("preferences %+v (seq %d → %d), want %+v and the same snapshot", m.prefs, seq, m.Seq(), tt.want)
			}
		})
	}
}

// The notification's buttons follow the widget's default answer; a device
// that can type keeps offering only Review… and Keep blocked.
func TestNotificationButtonsFollowTheDefaultAnswer(t *testing.T) {
	t.Parallel()

	always, once := Action{"allow-mode", "Always allow"}, Action{"allow-once", "Until unplugged"}
	keep, review := Action{"dismiss", "Keep blocked"}, Action{"default", "Review…"}

	for _, tt := range []struct {
		name   string
		answer DefaultAnswer
		id     DeviceID
		text   string
		want   []Action
	}{
		{"default: until unplugged first", "", 27, devMTP, []Action{once, always, keep, review}},
		{"until unplugged first", AnswerAllowOnce, 27, devMTP, []Action{once, always, keep, review}},
		{"always allow first", AnswerAllowMode, 27, devMTP, []Action{always, once, keep, review}},
		{"danger ignores it", AnswerAllowMode, 31, devDisk, []Action{review, keep}},
		{"caution ignores it", AnswerAllowOnce, 32, devRecvB, []Action{review, keep}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := bare(t, nil)
			if tt.answer != "" {
				setPrefs(t, m, Preferences{DefaultAnswer: tt.answer})
			}

			if got := one[Notify](t, plug(t, m, tt.id, tt.text, at(6))).N.Actions; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("actions %v, want %v", got, tt.want)
			}
		})
	}
}

// A pending prompt's notification is replaced in place when the default
// answer changes, and left alone when it doesn't.
func TestDefaultAnswerChangeReplacesThePostedNotification(t *testing.T) {
	t.Parallel()

	m := bare(t, nil)
	posted(t, m, plug(t, m, 27, devMTP, at(1)), 7, at(1))

	n := phoneNote()
	n.Actions = []Action{{"allow-mode", "Always allow"}, {"allow-once", "Until unplugged"}, {"dismiss", "Keep blocked"}, {"default", "Review…"}}

	sameEffects(t, "always allow first", setPrefs(t, m, Preferences{DefaultAnswer: AnswerAllowMode}),
		[]Effect{Notify{Key: keyPhone, ReplacesID: 7, N: n}})
	sameEffects(t, "the same again", setPrefs(t, m, Preferences{DefaultAnswer: AnswerAllowMode}), nil)
	mustHold(t, m, at(5))
}
