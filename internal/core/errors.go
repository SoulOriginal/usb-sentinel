// SPDX-License-Identifier: GPL-2.0-or-later

package core

import "errors"

// Errors of Submit (validation) and of finished commands. Adapters wrap
// ErrCancelled and ErrMultipleMatches; the core tests them with errors.Is.
var (
	// ErrDeviceGone: the device id is not (or no longer) present.
	ErrDeviceGone = errors.New("device gone")
	// ErrNotBlocked: AllowOnce on a device that is not blocked.
	ErrNotBlocked = errors.New("device not blocked")
	// ErrNotAllowed: BlockNow on a device that is not allowed.
	ErrNotAllowed = errors.New("device not allowed")
	// ErrNoPrompt: Dismiss without a prompt for the device.
	ErrNoPrompt = errors.New("no prompt")
	// ErrUnknownRule: the rule id (or the device key's rules) is unknown.
	ErrUnknownRule = errors.New("unknown rule")
	// ErrRuleExists: SetModeRule on a mode that a rule decides already.
	ErrRuleExists = errors.New("rule exists")
	// ErrUnknownMode: SetModeRule or ForgetMode on a mode that is not known.
	ErrUnknownMode = errors.New("unknown mode")
	// ErrModeInUse: ForgetMode on the mode the device is plugged in with.
	ErrModeInUse = errors.New("mode in use")
	// ErrUsbGuardDown: a USBGuard command while USBGuard is down.
	ErrUsbGuardDown = errors.New("usbguard down")
	// ErrUsbGuardUp: StartUsbGuard while USBGuard is up.
	ErrUsbGuardUp = errors.New("usbguard up")
	// ErrQueueFull: too many privileged requests are waiting.
	ErrQueueFull = errors.New("queue full")
	// ErrUndoExpired: the undo window is over or the device changed since.
	ErrUndoExpired = errors.New("undo expired")
	// ErrNothingToUndo: the request is unknown, failed or has no inverse.
	ErrNothingToUndo = errors.New("nothing to undo")
	// ErrNoSerial: a whole-device rule needs a serial number.
	ErrNoSerial = errors.New("no serial")
	// ErrHasHID: a whole-device allow rule is refused for HID devices.
	ErrHasHID = errors.New("has hid")
	// ErrControllerRule: controller rules are not removed.
	ErrControllerRule = errors.New("controller rule")
	// ErrBadTarget: SetModeRule takes allow or block.
	ErrBadTarget = errors.New("bad target")
	// ErrShadowed: an allow that an earlier block rule would always override.
	ErrShadowed = errors.New("shadowed by a block rule")
	// ErrUnknownInterfaces: a whole-device allow needs fully known interfaces.
	ErrUnknownInterfaces = errors.New("unknown interfaces")
	// ErrControllerDevice: USB controllers get no whole-device rule.
	ErrControllerDevice = errors.New("controller device")
	// ErrUnknownCommand: a command kind the core does not know.
	ErrUnknownCommand = errors.New("unknown command")
	// ErrBadPreference: SetPreferences with a value the core does not know.
	ErrBadPreference = errors.New("bad preference")
	// ErrNoView: Show while no widget view is attached (the session API
	// answers it; there is no popup to open).
	ErrNoView = errors.New("no view")

	// ErrCancelled is wrapped by the shell's error when the user cancelled the
	// password dialog or authentication failed: the call changed nothing.
	ErrCancelled = errors.New("cancelled")
	// ErrMultipleMatches is wrapped by the shell's error when USBGuard refused
	// applyDevicePolicy(permanent=true) with "Cannot upsert; multiple matching
	// rules"; the core re-plans the step.
	//
	//lint:ignore ST1005 USBGuard's own text, as ruled
	ErrMultipleMatches = errors.New("Cannot upsert; multiple matching rules") //nolint:staticcheck // USBGuard's own text, as ruled
)

// errorCopy maps each error to its D-Bus error name and human copy.
var errorCopy = []struct { //nolint:gochecknoglobals // read-only table
	err        error
	name, text string
}{
	{ErrDeviceGone, "DeviceGone", "Device was unplugged or switched mode"},
	{ErrNotBlocked, "NotBlocked", "Device is not blocked"},
	{ErrNotAllowed, "NotAllowed", "Device is not allowed"},
	{ErrNoPrompt, "NoPrompt", "Nothing is waiting for an answer about this device"},
	{ErrUnknownRule, "UnknownRule", "Rule no longer exists"},
	{ErrRuleExists, "RuleExists", "This mode already has a rule"},
	{ErrUnknownMode, "UnknownMode", "Mode is not known"},
	{ErrModeInUse, "ModeInUse", "The device is using this mode now"},
	{ErrUsbGuardDown, "UsbGuardDown", "USBGuard is not running"},
	{ErrUsbGuardUp, "UsbGuardUp", "USBGuard is already running"},
	{ErrQueueFull, "QueueFull", "Too many pending requests"},
	{ErrUndoExpired, "UndoExpired", "Too late to undo: time ran out or the device changed"},
	{ErrNothingToUndo, "NothingToUndo", "Nothing to undo"},
	{ErrCancelled, "Cancelled", "Password dialog closed. Nothing was changed."},
	{ErrMultipleMatches, "MultipleMatches", "Cannot upsert; multiple matching rules"},
	{ErrShadowed, "Shadowed", "A block rule for this device comes first. Unblock it first."},
	{ErrUnknownInterfaces, "UnknownInterfaces", "The device's interfaces are not fully known"},
	{ErrControllerDevice, "ControllerDevice", "USB controllers can't get a rule"},
	{ErrNoSerial, "NoSerial", "Device has no serial number"},
	{ErrHasHID, "HasHID", "Keyboards and mice can't be allowed as a whole device"},
	{ErrControllerRule, "ControllerRule", "USB controller rules can't be removed"},
	{ErrBadTarget, "BadTarget", "Target must be allow or block"},
	{ErrUnknownCommand, "UnknownCommand", "Unknown command"},
	{ErrBadPreference, "BadPreference", "Unknown preference value"},
	{ErrNoView, "NoView", "The USB Guard widget is not running"},
}

// ErrorName is the D-Bus error name suffix for err ("DeviceGone",
// "QueueFull", …), "Failed" for any other error and "" for nil.
func ErrorName(err error) string {
	if err == nil {
		return ""
	}

	for _, c := range errorCopy {
		if errors.Is(err, c.err) {
			return c.name
		}
	}

	return "Failed"
}

// Message is the human copy for err; an error the core does not know keeps
// its own text. nil gives "".
func Message(err error) string {
	if err == nil {
		return ""
	}

	for _, c := range errorCopy {
		if errors.Is(err, c.err) {
			return c.text
		}
	}

	return err.Error()
}
