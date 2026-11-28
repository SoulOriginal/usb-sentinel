// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrorNamesAndMessages(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		err      error
		wantName string
		wantCopy string
	}{
		{"device gone", ErrDeviceGone, "DeviceGone", "Device was unplugged or switched mode"},
		{"wrapped device gone", fmt.Errorf("allow-mode 27: %w", ErrDeviceGone), "DeviceGone", "Device was unplugged or switched mode"},
		{"not blocked", ErrNotBlocked, "NotBlocked", "Device is not blocked"},
		{"not allowed", ErrNotAllowed, "NotAllowed", "Device is not allowed"},
		{"no prompt", ErrNoPrompt, "NoPrompt", "Nothing is waiting for an answer about this device"},
		{"unknown rule", ErrUnknownRule, "UnknownRule", "Rule no longer exists"},
		{"rule exists", ErrRuleExists, "RuleExists", "This mode already has a rule"},
		{"unknown mode", ErrUnknownMode, "UnknownMode", "Mode is not known"},
		{"usbguard down", ErrUsbGuardDown, "UsbGuardDown", "USBGuard is not running"},
		{"usbguard up", ErrUsbGuardUp, "UsbGuardUp", "USBGuard is already running"},
		{"queue full", ErrQueueFull, "QueueFull", "Too many pending requests"},
		{"undo expired", ErrUndoExpired, "UndoExpired", "Too late to undo: time ran out or the device changed"},
		{"nothing to undo", ErrNothingToUndo, "NothingToUndo", "Nothing to undo"},
		{"cancelled", fmt.Errorf("polkit: %w", ErrCancelled), "Cancelled", "Password dialog closed. Nothing was changed."},
		{"multiple matches", ErrMultipleMatches, "MultipleMatches", "Cannot upsert; multiple matching rules"},
		{"shadowed", ErrShadowed, "Shadowed", "A block rule for this device comes first. Unblock it first."},
		{"unknown interfaces", ErrUnknownInterfaces, "UnknownInterfaces", "The device's interfaces are not fully known"},
		{"controller device", ErrControllerDevice, "ControllerDevice", "USB controllers can't get a rule"},
		{"no serial", ErrNoSerial, "NoSerial", "Device has no serial number"},
		{"has hid", ErrHasHID, "HasHID", "Keyboards and mice can't be allowed as a whole device"},
		{"controller rule", ErrControllerRule, "ControllerRule", "USB controller rules can't be removed"},
		{"bad target", ErrBadTarget, "BadTarget", "Target must be allow or block"},
		{"unknown command", ErrUnknownCommand, "UnknownCommand", "Unknown command"},
		{"no view", ErrNoView, "NoView", "The USB Guard widget is not running"},
		{"adapter error", errors.New("org.usbguard1: timed out"), "Failed", "org.usbguard1: timed out"},
		{"no error", nil, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := ErrorName(tt.err); got != tt.wantName {
				t.Errorf("ErrorName = %q, want %q", got, tt.wantName)
			}

			if got := Message(tt.err); got != tt.wantCopy {
				t.Errorf("Message = %q, want %q", got, tt.wantCopy)
			}
		})
	}
}

func TestSentinelErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		err   error
		other error
	}{
		{"cancelled", ErrCancelled, ErrMultipleMatches},
		{"multiple matches", ErrMultipleMatches, ErrCancelled},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			wrapped := fmt.Errorf("usbguard: call: %w", tt.err)
			if !errors.Is(wrapped, tt.err) {
				t.Fatalf("errors.Is(%v, %v) = false", wrapped, tt.err)
			}

			if errors.Is(wrapped, tt.other) {
				t.Fatalf("errors.Is(%v, %v) = true, sentinels must differ", wrapped, tt.other)
			}
		})
	}
}
