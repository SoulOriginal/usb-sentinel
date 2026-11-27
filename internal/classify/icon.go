// SPDX-License-Identifier: GPL-2.0-or-later

package classify

import (
	"slices"
	"strings"
)

// DeviceIcon picks the icon of a whole device from its name and the modes it
// has used: a phone when any mode is MTP or ADB, a receiver when a mode has
// both mouse and keyboard and the name says "receiver", otherwise the icon of
// the first mode.
func DeviceIcon(name string, modes []Mode) string {
	for _, m := range modes {
		if slices.Contains(m.Functions, FuncMTP) || slices.Contains(m.Functions, FuncADB) {
			return "phone"
		}
	}

	// The modes first: lowering the name allocates, and every snapshot asks
	// for every device's icon.
	for _, m := range modes {
		if slices.Contains(m.Functions, FuncMouse) && slices.Contains(m.Functions, FuncKeyboard) {
			if strings.Contains(strings.ToLower(name), "receiver") {
				return "receiver"
			}

			break
		}
	}

	if len(modes) > 0 {
		return modes[0].Icon
	}

	return defaultIcon
}
