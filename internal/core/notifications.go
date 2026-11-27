// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"usbsentinel/internal/classify"
)

// Notification actions (design section 9).
const (
	actionAllowMode = "allow-mode"
	actionAllowOnce = "allow-once"
	actionDismiss   = "dismiss"
	actionDefault   = "default" // clicking the body
)

// notifyIcon is the icon theme name the notifications show.
const notifyIcon = "drive-removable-media-usb"

// actionCloseWindow: a notification closed this soon after one of its
// buttons was pressed was closed by the server (as Plasma does for
// notifications that are not resident), not by the user.
const actionCloseWindow = 2 * time.Second

// inputGuard: allow buttons count only this long after their notification
// was (re)posted, so a click meant for the content it replaced is not taken
// for the new one (the widget guards its input the same way).
const inputGuard = 400 * time.Millisecond

// notice is the desktop notification of a prompt. The shell answers every
// Notify with exactly one NotificationPosted, in order; ID 0 there means
// posting failed.
type notice struct {
	id       uint32        // the server's id; 0 while none is shown
	inflight bool          // a Notify waits for its NotificationPosted
	token    uint64        // the token of that Notify
	shown    Notification  // what was last sent
	about    *device       // the device instance shown was built for
	previous string        // and the previous mode it was built with
	answer   DefaultAnswer // and the default answer it was built with
	closed   bool          // the user closed it: not posted again for this prompt
	failed   bool          // posting failed: not tried again until the server restarts (id is what is still shown)
	held     bool          // a command started from it runs: not posted again unless that fails
	postedAt time.Time     // when the server reported the id; allow buttons wait inputGuard
}

// notifyOn tells whether prompts get notifications now: always, never, or
// with auto only while no widget view is attached.
func (m *Machine) notifyOn() bool {
	switch m.cfg.Notify {
	case NotifyAlways:
		return true
	case NotifyNever:
		return false
	case NotifyAuto:
	}

	return len(m.views) == 0
}

// syncNotices brings the notifications in line with the prompts and the
// policy: a pending prompt without one gets one, one whose content changed
// (the prompt moved to another mode) is replaced in place, and unwanted ones
// are closed. A lingering prompt keeps its notification but gets no new one.
// Nothing is sent for a prompt while a Notify for it is unanswered.
func (m *Machine) syncNotices() {
	on := m.notifyOn()

	for _, p := range m.prompts {
		n := &p.n

		switch {
		case n.inflight:
		case !on:
			m.closeNotice(n.id)
			n.id = 0
		case n.closed || n.failed || n.held || p.lingering:
		default:
			m.showNotice(p)
		}
	}
}

// showNotice posts p's notification, or replaces it when its content
// changed. The content depends only on the device instance (a new one after
// every Update, resync or move), the previous mode and the default answer,
// so it is built again only when one of them changed.
func (m *Machine) showNotice(p *prompt) {
	n, d := &p.n, m.devices[p.device]
	if n.id != 0 && n.about == d && n.previous == p.previous && n.answer == m.prefs.DefaultAnswer {
		return
	}

	c := noticeFor(d, p.previous, m.prefs.DefaultAnswer)
	if n.id == 0 || !sameNotification(c, n.shown) {
		m.posts++
		m.emit(Notify{Key: p.key, Token: m.posts, ReplacesID: n.id, N: c})
		n.inflight, n.token, n.shown = true, m.posts, c
	}

	n.about, n.previous, n.answer = d, p.previous, m.prefs.DefaultAnswer
}

func (m *Machine) closeNotice(id uint32) {
	if id != 0 {
		m.emit(CloseNotification{ID: id})
	}
}

// dropNotice closes the notification of a prompt that ends. A Notify still
// unanswered leaves an orphan: its id is closed when it arrives.
func (m *Machine) dropNotice(p *prompt) {
	m.closeNotice(p.n.id)
	m.orphan(&p.n)
}

// orphan notes that the answer to n's unanswered Notify, if any, belongs to
// no prompt any more.
func (m *Machine) orphan(n *notice) {
	if !n.inflight {
		return
	}

	if m.orphans == nil {
		m.orphans = make(map[uint64]bool)
	}

	m.orphans[n.token] = true
}

// onPosted takes the server's answer to a Notify: the id of the prompt's
// notification, or of one that is no longer wanted and is closed.
//
// An id from a server other than the current owner comes from one that is
// gone, with its notifications: it is never closed, and the prompt is posted
// again per policy. ID 0 is a failure whatever owner it names: the prompt is
// not posted again until the server restarts. Until an owner is reported,
// the first successful post names it.
func (m *Machine) onPosted(e NotificationPosted, now time.Time) {
	if !m.ownerSet && e.ID != 0 {
		m.owner, m.ownerSet = e.Owner, true
	}

	if m.takeTransient(e.Token) {
		return
	}

	gone := e.ID != 0 && m.ownerSet && e.Owner != m.owner
	if !gone && m.orphans[e.Token] {
		m.closeNotice(e.ID)
	}

	if m.orphans[e.Token] {
		delete(m.orphans, e.Token)

		return
	}

	for _, p := range m.prompts {
		if n := &p.n; n.inflight && n.token == e.Token {
			n.inflight = false

			switch {
			case gone:
				n.id, n.about = 0, nil
			case e.ID == 0:
				n.failed = true // a failed replacement leaves the old one shown
			default:
				n.id, n.postedAt = e.ID, now
			}

			return
		}
	}

	if !gone {
		m.closeNotice(e.ID)
	}
}

// promptOfNotice returns the prompt whose notification has id.
func (m *Machine) promptOfNotice(id uint32) *prompt {
	if id == 0 {
		return nil
	}

	for _, p := range m.prompts {
		if p.n.id == id {
			return p
		}
	}

	return nil
}

// onClosed: the notification went away without the core closing it. Closed
// by the user, the prompt stays in the widget and is not posted again. Closed
// by the server right after one of its buttons was pressed, it is posted
// again per policy if the prompt is still pending.
func (m *Machine) onClosed(e NotificationClosed, now time.Time) {
	afterAction := e.ID == m.invoked && now.Sub(m.invokedAt) <= actionCloseWindow
	if e.ID == m.invoked {
		m.invoked = 0
	}

	if p := m.promptOfNotice(e.ID); p != nil {
		p.n.id, p.n.closed = 0, !afterAction
	}
}

// onAction handles a notification button. The body opens the widget; "Keep
// blocked" and the allow actions run the widget's commands.
func (m *Machine) onAction(e NotificationAction, now time.Time) {
	p := m.promptOfNotice(e.ID)
	if p == nil {
		return
	}

	m.invoked, m.invokedAt = e.ID, now

	switch {
	case e.Action == actionDefault:
		m.emit(EmitAttention{Key: p.key})
	case p.n.held:
		// a command it started runs: a second click asks no second password
	case e.Action == actionDismiss:
		_, _ = m.submit(Command{Kind: CmdDismiss, Device: p.device}, p, now)
	case e.Action != actionAllowMode && e.Action != actionAllowOnce:
	case !m.showsCurrent(p, e.Action, now):
		// the button was for what the notification showed, not for the
		// device the prompt is about now: the widget asks again
		m.emit(EmitAttention{Key: p.key})
	default:
		// a refused command leaves the prompt as it is; the widget says why
		if _, err := m.submit(Command{Kind: CommandKind(e.Action), Device: p.device}, p, now); err != nil {
			m.emit(EmitAttention{Key: p.key})
		}
	}
}

// showsCurrent tells whether p's notification shows p's present device and
// offers the action: no replacement is under way or failed.
func (m *Machine) showsCurrent(p *prompt, action string, now time.Time) bool {
	n := &p.n
	if n.inflight || n.failed || n.about != m.devices[p.device] || now.Sub(n.postedAt) < inputGuard {
		return false
	}

	return slices.ContainsFunc(n.shown.Actions, func(a Action) bool { return a.Key == action })
}

// onNotifierRestarted: every id of the old server is dead. Pending prompts
// are posted afresh by syncNotices, except those the user closed. A Notify
// still unanswered is orphaned: whatever it returns is not the new post.
func (m *Machine) onNotifierRestarted(e NotifierRestarted) {
	m.owner, m.ownerSet = e.Owner, true

	for _, p := range m.prompts {
		m.orphan(&p.n)
		p.n = notice{closed: p.n.closed, held: p.n.held}
	}

	m.invoked = 0
}

func (m *Machine) onView(name string, attached bool) {
	if m.views == nil {
		m.views = make(map[string]bool)
	}

	if attached {
		m.views[name] = true
	} else {
		delete(m.views, name)
	}
}

// noticeFor is the notification about d (design section 9): what blocked
// it, the mode, the ids and port and the risk. A device that can type gets
// no allow buttons, only "Review…" and "Keep blocked"; for the others the
// default answer's button comes first. The text is plain; the notify adapter
// escapes markup.
func noticeFor(d *device, previous string, first DefaultAnswer) Notification {
	name := plain(d.displayName())
	summary := "Blocked: " + name

	if previous != "" {
		summary = name + " switched to " + d.mode.Phrase + " — blocked"
	}

	where := "ID " + d.vendorID + ":" + d.productID
	if d.port != "" {
		where += " on port " + d.port
	}

	lines := []string{d.mode.Label, plain(where)}
	if note := riskNote(d.mode.Risk.Level); note != "" {
		lines = append(lines, note)
	}

	return Notification{
		Summary: summary, Body: strings.Join(lines, "\n"), Icon: notifyIcon,
		Actions: noticeActions(d.mode.Risk.Level, first), Critical: true,
	}
}

// riskNote is the risk line of a notification; design section 6 for caution
// and info.
func riskNote(level classify.RiskLevel) string {
	switch level {
	case classify.RiskDanger:
		return "It says it’s also a keyboard."
	case classify.RiskCaution:
		return "It can type. Mice and receivers often do, for macros. Allow it only if it’s yours."
	case classify.RiskInfo:
		return "It can route your traffic."
	case classify.RiskNone:
	}

	return ""
}

// noticeActions are a notification's buttons, in the order the server shows
// them: the default answer first, then the other allow, Keep blocked and
// Review… (the body).
func noticeActions(level classify.RiskLevel, first DefaultAnswer) []Action {
	review := Action{Key: actionDefault, Label: "Review…"}
	keep := Action{Key: actionDismiss, Label: "Keep blocked"}

	if level == classify.RiskDanger || level == classify.RiskCaution {
		return []Action{review, keep}
	}

	always := Action{Key: actionAllowMode, Label: "Always allow"}
	once := Action{Key: actionAllowOnce, Label: "Until unplugged"}

	if first == AnswerAllowMode {
		return []Action{always, once, keep, review}
	}

	return []Action{once, always, keep, review}
}

func sameNotification(a, b Notification) bool {
	return a.Summary == b.Summary && a.Body == b.Body && a.Icon == b.Icon && a.Critical == b.Critical &&
		a.Transient == b.Transient && slices.Equal(a.Actions, b.Actions)
}

// plain makes device-supplied text safe to show on one line: control
// characters and line or paragraph separators become spaces and bidirectional
// controls are dropped, so a device name can neither add lines nor reorder the
// text around it.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Bidi_Control, r):
			return -1
		case unicode.IsControl(r), unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		}

		return r
	}, s)
}
