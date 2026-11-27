// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"usbsentinel/internal/rule"
)

// CommandKind names a command of the session API (design section 7.5).
type CommandKind string

// Command kinds.
const (
	CmdAllowMode     CommandKind = "allow-mode"
	CmdAllowOnce     CommandKind = "allow-once"
	CmdAllowDevice   CommandKind = "allow-device"
	CmdDismiss       CommandKind = "dismiss"
	CmdBlockNow      CommandKind = "block-now"
	CmdBlockMode     CommandKind = "block-mode"
	CmdBlockDevice   CommandKind = "block-device"
	CmdRemoveRule    CommandKind = "remove-rule"
	CmdForgetDevice  CommandKind = "forget-device"
	CmdForgetMode    CommandKind = "forget-mode"
	CmdSetModeRule   CommandKind = "set-mode-rule"
	CmdUndo          CommandKind = "undo"
	CmdStartUsbGuard CommandKind = "start-usbguard"
	CmdRefresh       CommandKind = "refresh"
	// CmdSetPreferences takes the widget's settings; like Refresh it gets no
	// request id.
	CmdSetPreferences CommandKind = "set-preferences"
)

// Command is one call of the session API; only the fields of its Kind are
// set: Device for the device commands, Rule for RemoveRule, Key (the internal
// form; the API parses Key.External with ParseKey) for ForgetDevice, ModeRef
// and Target for SetModeRule, Key and ModeRef for ForgetMode, Request for
// Undo, Prefs for SetPreferences.
type Command struct {
	Kind    CommandKind
	Device  DeviceID
	Rule    RuleID
	Key     Key
	ModeRef string
	Target  rule.Target
	Request RequestID
	Prefs   Preferences
}

// resyncTimeout ends a Resync that got no answer as if USBGuard went down,
// so device events are not buffered for ever.
const resyncTimeout = 60 * time.Second

// startResync asks for a listing, unless one is pending: its answer counts,
// and a second one would end the buffering while the other is still out.
func (m *Machine) startResync() {
	if m.syncTimer != 0 {
		return
	}

	m.emit(Resync{})
	m.syncing = m.service == serviceUp
	m.syncTimer = m.newToken()
	m.emit(ScheduleTimer{Token: m.syncTimer, After: resyncTimeout})
}

// stopSyncTimer cancels the resync timeout: the answer came.
func (m *Machine) stopSyncTimer() {
	if m.syncTimer != 0 {
		m.emit(CancelTimer{Token: m.syncTimer})
		m.syncTimer = 0
	}
}

// expireSync handles the resync timeout.
func (m *Machine) expireSync(token uint64, now time.Time) bool {
	if m.syncTimer == 0 || token != m.syncTimer {
		return false
	}

	m.syncTimer = 0
	m.onDown(now)

	return true
}

// Result messages that are not errors.
const (
	msgPartialAllow = "Rule saved; the device stays blocked until you replug it."
	msgPartialBlock = "Rule saved; the device stays allowed until you unplug it."
)

// request is a submitted privileged command.
type request struct {
	id       RequestID
	cmd      Command
	plan     plan
	started  bool
	done     int          // steps finished OK
	ids      []RuleID     // what each finished step returned
	held     *prompt      // the prompt whose notification started it, re-posted only if it fails
	original *finishedReq // for Undo: the result it undoes
}

// finishedReq is a result with what Undo needs.
type finishedReq struct {
	Result

	inverse []Call      // the calls that undo it; nil if it cannot be undone
	forgot  *forgotMode // the mode it took out of the history, put back by its Undo
	device  DeviceID    // the device it changed, 0 for none
	key     Key         // that device's key then
	target  rule.Target
	dismiss bool   // the undo blocks the device: no prompt for it
	queued  []Call // the inverse while its Undo is queued or running
	timer   uint64
}

// Submit validates c against the current state and queues it. It returns the
// request id (0 for Refresh) and the effects, or a validation error and no
// effects. Privileged calls run one RunStep at a time; Dismiss and Refresh
// need none.
func (m *Machine) Submit(c Command, now time.Time) (RequestID, []Effect, error) {
	req, err := m.submit(c, nil, now)
	if err != nil {
		return 0, nil, err
	}

	return req, m.flush(), nil
}

func (m *Machine) submit(c Command, held *prompt, now time.Time) (RequestID, error) {
	if c.Kind == CmdRefresh {
		// Device signals until the listing is handled are buffered like at
		// startup: applied now, a device inserted after the listing was
		// taken would be dropped by it as missing.
		m.startResync()

		return 0, nil
	}

	if c.Kind == CmdDismiss {
		return m.submitDismiss(c, now)
	}

	if c.Kind == CmdSetPreferences {
		return 0, m.setPreferences(c.Prefs)
	}

	r := &request{cmd: c}
	if err := m.validate(r); err != nil {
		return 0, err
	}

	if len(m.queue) > m.cfg.QueueLimit {
		return 0, ErrQueueFull
	}

	m.lastReq++
	r.id = m.lastReq
	m.queue = append(m.queue, r)

	if held != nil {
		held.n.held, r.held = true, held
	}

	if r.original != nil {
		m.consume(r.original)
	}

	m.touch()
	m.startNext(now)

	return r.id, nil
}

// validate plans r against the current state.
func (m *Machine) validate(r *request) error {
	if r.cmd.Kind == CmdUndo {
		return m.planUndo(r)
	}

	p, err := m.planCommand(r.cmd)
	r.plan = p

	return err
}

func (m *Machine) submitDismiss(c Command, now time.Time) (RequestID, error) {
	var found *prompt

	for _, p := range m.prompts {
		if p.device == c.Device {
			found = p
		}
	}

	if found == nil {
		return 0, ErrNoPrompt
	}

	m.lastReq++
	m.dismiss(found, m.lastReq, now)
	m.complete(&request{id: m.lastReq, cmd: c}, nil, now)

	return m.lastReq, nil
}

// startNext starts the first queued request unless one is running. A queued
// request is planned again first: what it addresses may have changed.
func (m *Machine) startNext(now time.Time) {
	for len(m.queue) > 0 && !m.queue[0].started {
		r := m.queue[0]
		if err := m.validate(r); err != nil {
			m.complete(r, err, now)

			continue
		}

		if len(r.plan.steps) == 0 { // Forget this mode without a rule, or its Undo: no password
			m.complete(r, nil, now)

			continue
		}

		r.started = true
		m.runStep(r)
	}
}

// runStep emits the next step of r. An apply step for a device with a
// prompt makes the policy event that follows an answer.
func (m *Machine) runStep(r *request) {
	c := r.plan.steps[r.done]
	m.emit(RunStep{Request: r.id, Step: r.done + 1, Of: len(r.plan.steps), Call: c})

	if c.Kind == CallApply && r.plan.how != HowNone {
		m.answers[c.Device] = answer{req: r.id, how: r.plan.how, target: c.Target}
	}

	m.touch()
}

// onStepFinished takes the result of the running step: the next step, a
// re-plan on the explicit path, or the end of the request.
func (m *Machine) onStepFinished(e StepFinished, now time.Time) {
	if len(m.queue) == 0 || !m.queue[0].started || m.queue[0].id != e.Request {
		return
	}

	r := m.queue[0]

	switch {
	case e.Err != nil && r.plan.upsert && errors.Is(e.Err, ErrMultipleMatches) && m.devices[r.plan.device] != nil:
		r.plan = m.explicitPlan(m.devices[r.plan.device], r.plan.target, r.plan.how)
		m.runStep(r)
	case e.Err != nil:
		m.complete(r, e.Err, now)
		m.startNext(now)
	default:
		r.done++
		r.ids = append(r.ids, e.Result.RuleID)

		if r.done < len(r.plan.steps) {
			m.runStep(r)

			return
		}

		m.complete(r, nil, now)
		m.startNext(now)
	}
}

// complete ends r: its result, the CommandFinished signal, a relisting of the
// rules, and for a successful command an undo window.
func (m *Machine) complete(r *request, err error, now time.Time) {
	m.queue = slices.DeleteFunc(m.queue, func(q *request) bool { return q == r })

	if err == nil {
		err = m.forgetInUse(r)
	}

	f := &finishedReq{Result: Result{Request: r.id, At: now.Unix(), Steps: len(r.plan.steps), Done: r.done}}
	f.OK, f.Cancelled, f.Message = outcomeOf(r, err)

	if f.OK && r.cmd.Kind == CmdStartUsbGuard {
		m.startResync() // the service is back: list it, as a Refresh would
	}

	if f.OK {
		m.forgetMode(f, r)
		m.undoable(f, r)
		m.answered(r, now)
		m.keepBlocked(r)
	}

	if !f.OK || f.Message != "" {
		delete(m.answers, r.plan.device)
		m.release(r)
	}

	if o := r.original; o != nil {
		m.undoFinished(o, err == nil || r.done > 0)

		if err == nil {
			m.unforgetMode(o)
		}
	}

	m.results = append(m.results, f)
	if len(m.results) > m.cfg.ResultsLimit {
		m.dropResult(m.results[0])
	}

	m.emit(EmitCommandFinished{Request: r.id, OK: f.OK, Message: f.Message})
	m.relist = true
	m.touch()
}

// outcomeOf words the end of r. Only a failure before any step was applied
// is "nothing changed"; after one, the copy says what was applied.
func outcomeOf(r *request, err error) (ok, cancelled bool, msg string) {
	n := len(r.plan.steps)

	switch {
	case err == nil:
		return true, false, ""
	case r.done == 0:
		return false, errors.Is(err, ErrCancelled), Message(err)
	case r.plan.partial != "":
		return true, false, r.plan.partial
	case r.cmd.Kind == CmdForgetDevice || r.cmd.Kind == CmdForgetMode:
		return false, false, fmt.Sprintf("Removed %d of %d rules. %s.", r.done, n, failText(err))
	}

	return false, false, fmt.Sprintf("Step %d of %d failed: %s. The steps before it were applied.", r.done+1, n, failText(err))
}

// failText is Message(err) for a failure after a step was applied, where
// "nothing was changed" would be wrong.
func failText(err error) string {
	if errors.Is(err, ErrCancelled) {
		return "Password dialog closed"
	}

	return strings.TrimRight(Message(err), ".")
}

// keepBlocked: after a successful BlockNow (or an Undo that blocks the
// device) the implicit block it causes is no question.
func (m *Machine) keepBlocked(r *request) {
	if d := m.devices[r.plan.device]; d != nil && r.plan.how == HowBlocked {
		d.dismissed = true
	}
}

// release lets the prompt whose notification started r be posted again.
func (m *Machine) release(r *request) {
	if p := r.held; p != nil {
		p.n.held = false
	}
}

// answered ends the prompt of a device that a block command decided without
// a policy event (the device was blocked already).
func (m *Machine) answered(r *request, now time.Time) {
	d := m.devices[r.plan.device]
	if d == nil || r.plan.target != rule.TargetBlock || r.plan.how == HowBlocked {
		return
	}

	if p := m.promptOn(d); p != nil && !p.lingering {
		d.dismissed = true

		m.resolve(p, OutcomeAnswered, r.plan.how, r.id, now)
	}
}

// answer is what a policy event for a device means while a command applies
// a policy to it.
type answer struct {
	req    RequestID
	how    OutcomeHow
	target rule.Target
}

// takeAnswer returns the command that a policy event of d answers, if any.
func (m *Machine) takeAnswer(d *device) (answer, bool) {
	a, ok := m.answers[d.id]
	delete(m.answers, d.id)

	ok = ok && a.target == d.target
	if ok && a.how == HowBlocked {
		d.dismissed = true // the block the user asked for is no question
	}

	return a, ok
}

// busyDevice tells whether a queued or running request addresses id.
func (m *Machine) busyDevice(id DeviceID) bool {
	for _, r := range m.queue {
		if r.plan.device == id {
			return true
		}
	}

	return false
}

func (m *Machine) busy() *Busy {
	if len(m.queue) == 0 {
		return nil
	}

	r := m.queue[0]

	return &Busy{Request: r.id, Step: r.done + 1, Steps: len(r.plan.steps)}
}

func (m *Machine) snapshotResults() []Result {
	out := make([]Result, 0, len(m.results))
	for _, f := range m.results {
		out = append(out, f.Result)
	}

	return out
}
