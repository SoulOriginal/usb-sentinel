// SPDX-License-Identifier: GPL-2.0-or-later

// Package core is the functional core of usb-sentinel: devices, rules, modes,
// prompts, commands and the snapshot the widget renders. Machine.Handle turns
// one Event into the Effects the shell has to carry out. The package does no
// I/O, starts no goroutines and never reads the clock: time comes in as `now`.
// It imports only the standard library, rule and classify.
package core

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"usbsentinel/internal/rule"
)

// DeviceID is USBGuard's id of one insertion of a device.
type DeviceID uint32

// RuleID is USBGuard's id of a rule.
type RuleID uint32

// RequestID names one command submitted to the core.
type RequestID uint32

// Key is a PhysicalKey: what identifies a physical device across mode
// switches (design section 6). Inside the core it may contain NUL bytes; every
// key that leaves the core is in its External form, which D-Bus can carry.
// Keys marshal to JSON (and any other text encoding) in that form.
type Key string

// ErrBadKey marks text that is not the External form of a key.
var ErrBadKey = errors.New("malformed device key")

// External returns k with NUL written as %00 and '%' as %25.
func (k Key) External() string {
	if !strings.ContainsAny(string(k), "\x00%") {
		return string(k)
	}

	return string(k.appendExternal())
}

// appendExternal returns the External form in a new slice, with room for
// four escapes, so the usual key takes a single allocation.
func (k Key) appendExternal() []byte {
	b, _ := k.AppendText(make([]byte, 0, len(k)+8))

	return b
}

// AppendText appends the External form of k to b. JSON uses it instead of
// MarshalText, so a key in a snapshot costs no allocation of its own.
func (k Key) AppendText(b []byte) ([]byte, error) {
	for i := range len(k) {
		switch c := k[i]; c {
		case 0:
			b = append(b, "%00"...)
		case '%':
			b = append(b, "%25"...)
		default:
			b = append(b, c)
		}
	}

	return b, nil
}

// ParseKey reverses Key.External. Any other use of '%', and a raw NUL, is
// refused with ErrBadKey.
func ParseKey(s string) (Key, error) {
	if !strings.ContainsAny(s, "\x00%") {
		return Key(s), nil
	}

	var b strings.Builder

	for i := 0; i < len(s); i++ {
		switch {
		case strings.HasPrefix(s[i:], "%00"):
			b.WriteByte(0)
		case strings.HasPrefix(s[i:], "%25"):
			b.WriteByte('%')
		case s[i] == '%' || s[i] == 0:
			return "", fmt.Errorf("%w: unexpected %q at %d", ErrBadKey, s[i], i)
		default:
			b.WriteByte(s[i])

			continue
		}

		i += 2
	}

	return Key(b.String()), nil
}

// MarshalText encodes k in its External form.
func (k Key) MarshalText() ([]byte, error) { return k.appendExternal(), nil }

// UnmarshalText decodes the External form.
func (k *Key) UnmarshalText(text []byte) error {
	parsed, err := ParseKey(string(text))
	if err != nil {
		return err
	}

	*k = parsed

	return nil
}

// USBGuard's special rule ids.
const (
	// RootID as a parent id inserts a rule at the top of the rule set.
	RootID uint32 = 0
	// LastID as a parent id appends a rule at the end.
	LastID uint32 = 4294967293
	// ImplicitID is the rule id of a policy decision no rule made.
	ImplicitID RuleID = 4294967294
	// OnceID (UINT32_MAX) is the rule id USBGuard reports when a policy is
	// applied without a rule: applyDevicePolicy with permanent=false returns
	// the id of a fresh Rule, which is Rule::DefaultID (Rule.cpp; Daemon.cpp
	// applyDevicePolicy, the same in 0.7.8, 1.0.0 and 1.1.4).
	OnceID RuleID = 4294967295
)

// RawDevice is one entry of USBGuard's listDevices: id and device rule text.
type RawDevice struct {
	ID   DeviceID
	Rule string
}

// RawRule is one entry of USBGuard's listRules: id and rule text.
type RawRule struct {
	ID   RuleID
	Rule string
}

// Event is something the shell reports to the core.
type Event interface{ event() }

// UsbGuardUp reports that USBGuard has an owner, with its device and rule
// lists (startup, restart or resync).
type UsbGuardUp struct {
	Devices []RawDevice
	Rules   []RawRule
}

// UsbGuardDown reports that org.usbguard1 lost its owner.
type UsbGuardDown struct{}

// RulesListed carries a fresh listRules result.
type RulesListed struct{ Rules []RawRule }

// DeviceInserted is DevicePresenceChanged with event Insert.
type DeviceInserted struct {
	ID   DeviceID
	Rule string
}

// DeviceUpdated is DevicePresenceChanged with event Update.
type DeviceUpdated struct {
	ID   DeviceID
	Rule string
}

// DeviceRemoved is DevicePresenceChanged with event Remove.
type DeviceRemoved struct{ ID DeviceID }

// PolicyApplied is DevicePolicyApplied.
type PolicyApplied struct {
	ID     DeviceID
	Target rule.Target
	Rule   string
	RuleID RuleID
}

// PolicyChanged is DevicePolicyChanged.
type PolicyChanged struct {
	ID       DeviceID
	Old, New rule.Target
	Rule     string
	RuleID   RuleID
}

// TimerFired reports that the timer scheduled with Token is due.
type TimerFired struct{ Token uint64 }

// ViewAttached reports that a widget view called Attach.
type ViewAttached struct{ Name string }

// ViewDetached reports that a widget view's bus name went away.
type ViewDetached struct{ Name string }

// NotificationPosted reports the server's id for the notification of Key.
// Token is the Notify's, ID 0 means posting failed, and Owner is the unique
// bus name of the server that answered.
type NotificationPosted struct {
	Key   Key
	Token uint64
	ID    uint32
	Owner string
}

// NotificationAction is the ActionInvoked signal.
type NotificationAction struct {
	ID     uint32
	Action string
}

// NotificationClosed is the NotificationClosed signal.
type NotificationClosed struct {
	ID     uint32
	Reason uint32
}

// NotifierRestarted reports that the notification server changed owner.
// Owner is the new owner's unique bus name, "" when the server is gone.
type NotifierRestarted struct{ Owner string }

// StepFinished reports the end of one RunStep.
type StepFinished struct {
	Request RequestID
	Result  StepResult
	Err     error
}

// StepResult is what a successful step returned.
type StepResult struct {
	RuleID RuleID // id returned by applyDevicePolicy or appendRule
}

func (UsbGuardUp) event()         {}
func (UsbGuardDown) event()       {}
func (RulesListed) event()        {}
func (DeviceInserted) event()     {}
func (DeviceUpdated) event()      {}
func (DeviceRemoved) event()      {}
func (PolicyApplied) event()      {}
func (PolicyChanged) event()      {}
func (TimerFired) event()         {}
func (ViewAttached) event()       {}
func (ViewDetached) event()       {}
func (NotificationPosted) event() {}
func (NotificationAction) event() {}
func (NotificationClosed) event() {}
func (NotifierRestarted) event()  {}
func (StepFinished) event()       {}

// Effect is something the core asks the shell to do.
type Effect interface{ effect() }

// ScheduleTimer asks for TimerFired{Token} after the given delay.
type ScheduleTimer struct {
	Token uint64
	After time.Duration
}

// CancelTimer drops a scheduled timer.
type CancelTimer struct{ Token uint64 }

// RunStep runs one privileged call, step Step of Of for Request.
type RunStep struct {
	Request  RequestID
	Step, Of int
	Call     Call
}

// RelistRules asks for listRules; the answer comes back as RulesListed.
type RelistRules struct{}

// Resync asks for listDevices and listRules; the answer comes back as
// UsbGuardUp. The shell answers a failed Resync with UsbGuardDown; without
// any answer the core gives up after a timeout as if USBGuard went down.
type Resync struct{}

// Notify posts (or, with ReplacesID, replaces) the notification of Key.
// Token is unique per Notify and comes back in its NotificationPosted.
type Notify struct {
	Key        Key
	Token      uint64
	ReplacesID uint32
	N          Notification
}

// CloseNotification closes a posted notification.
type CloseNotification struct{ ID uint32 }

// EmitAttention emits the AttentionRequested signal for Key, sent as
// Key.External().
type EmitAttention struct{ Key Key }

// EmitCommandFinished emits the CommandFinished signal.
type EmitCommandFinished struct {
	Request RequestID
	OK      bool
	Message string
}

// SaveHistory asks the shell to persist Machine.History.
type SaveHistory struct{}

func (ScheduleTimer) effect()       {}
func (CancelTimer) effect()         {}
func (RunStep) effect()             {}
func (RelistRules) effect()         {}
func (Resync) effect()              {}
func (Notify) effect()              {}
func (CloseNotification) effect()   {}
func (EmitAttention) effect()       {}
func (EmitCommandFinished) effect() {}
func (SaveHistory) effect()         {}

// CallKind names the privileged call of a step.
type CallKind string

// Privileged calls.
const (
	CallApply      CallKind = "apply"       // Devices1.applyDevicePolicy(Device, Target, Permanent)
	CallAppend     CallKind = "append"      // Policy1.appendRule(RuleText, Parent, false)
	CallRemove     CallKind = "remove"      // Policy1.removeRule(Rule)
	CallStartUnits CallKind = "start-units" // systemd StartUnit for each of Units
)

// Call is one privileged call; only the fields of its Kind are set.
type Call struct {
	Kind      CallKind
	Device    DeviceID
	Target    rule.Target
	Permanent bool
	RuleText  string
	Parent    uint32
	Rule      RuleID
	Units     []string
}

// Notification is a desktop notification. Summary and Body are plain text;
// the notify adapter escapes markup. A critical one (a prompt's) never
// expires and is resident; a transient one (a connected notice) stays out of
// the notification history.
type Notification struct {
	Summary, Body, Icon string
	Actions             []Action
	Critical            bool
	Transient           bool
}

// Action is a notification button: action key and label.
type Action struct{ Key, Label string }

// History is the persisted record of the modes each physical device has used
// (design section 6, "Known modes / history").
type History struct {
	Devices []HistDevice `json:"devices"`
}

// HistDevice is one remembered physical device.
type HistDevice struct {
	Key      Key        `json:"key"`
	Name     string     `json:"name"`
	VendorID string     `json:"vendorId"`
	Serial   string     `json:"serial"`
	LastSeen int64      `json:"lastSeen"` // Unix seconds
	Modes    []HistMode `json:"modes"`
}

// HistMode is one remembered mode of a device. DeviceRule is USBGuard's device
// rule text of that mode without via-port; Port is the via-port it was last
// seen on, so that rules naming a port (as usbguard generate-policy writes for
// devices without a serial) still decide the mode once it is unplugged.
type HistMode struct {
	Ref        string `json:"ref"`
	ProductID  string `json:"productId"`
	Hash       string `json:"hash"`
	Label      string `json:"label"`
	DeviceRule string `json:"deviceRule"`
	Port       string `json:"port"`
	FirstSeen  int64  `json:"firstSeen"` // Unix seconds
	LastSeen   int64  `json:"lastSeen"`  // Unix seconds
}
