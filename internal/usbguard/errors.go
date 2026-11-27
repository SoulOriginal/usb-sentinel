// SPDX-License-Identifier: GPL-2.0-or-later

package usbguard

import (
	"fmt"
	"strings"
	"usbsentinel/internal/core"
	"usbsentinel/internal/polkitcall"
)

// multipleMatches is USBGuard's refusal to upsert a permanent rule.
const multipleMatches = "Cannot upsert; multiple matching rules"

// mapError classifies a USBGuard call error: polkit cancel wraps
// core.ErrCancelled (polkitcall.MapError), "Cannot upsert; multiple matching
// rules" wraps core.ErrMultipleMatches so the core can re-plan. The original
// error stays in the chain.
func mapError(err error) error {
	err = polkitcall.MapError(err)

	if _, msg, ok := polkitcall.DBusError(err); ok && strings.Contains(msg, multipleMatches) {
		return fmt.Errorf("%w: %w", core.ErrMultipleMatches, err)
	}

	return err
}
