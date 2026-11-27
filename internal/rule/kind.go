// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import "strings"

// Kind says what role a rule plays for usb-sentinel.
type Kind string

// The four rule kinds (design section 6).
const (
	KindController Kind = "controller"
	KindMode       Kind = "mode"
	KindDevice     Kind = "device"
	KindCustom     Kind = "custom"
)

const (
	rootHubVendor = "1d6b"
	anyField      = "*"
)

// IsRootPort reports whether port names a root hub ("usb1", "usb2", ...): the
// via-port USBGuard reports for a USB controller's root hub.
func IsRootPort(port string) bool {
	n, ok := strings.CutPrefix(port, "usb")

	return ok && n != "" && strings.Trim(n, "0123456789") == ""
}

// Kind classifies the rule: a root-hub rule, a rule for one exact mode of a
// device (what applyDevicePolicy writes), a whole-device rule in the shape this
// package builds, or anything else. Root-hub rules name Linux's root-hub ids
// (1d6b:0001, 0002, 0003), or 1d6b:* in any other than the whole-device
// shape: Linux USB gadgets share the vendor id, and their rules are rules
// like any device's.
func (r Rule) Kind() Kind {
	switch {
	case r.ID != nil && isRootHubID(*r.ID):
		return KindController
	case r.isModeRule():
		return KindMode
	case r.isDeviceRule():
		return KindDevice
	case r.ID != nil && r.ID.Vendor == rootHubVendor && r.ID.Product == anyField:
		return KindController
	}

	return KindCustom
}

// isRootHubID reports whether id is one of the ids Linux gives root hubs
// (drivers/usb/core/hcd.c): 1d6b:0001, 1d6b:0002 or 1d6b:0003.
func isRootHubID(id DeviceID) bool {
	switch id.Product {
	case "0001", "0002", "0003":
		return id.Vendor == rootHubVendor
	}

	return false
}

func (r Rule) isModeRule() bool {
	return r.ID != nil && r.ID.Vendor != anyField && r.ID.Product != anyField &&
		r.Hash != nil && len(r.Unsupported) == 0
}

func (r Rule) isDeviceRule() bool {
	if r.ID == nil || r.ID.Vendor == anyField || r.ID.Product != anyField || r.Serial == nil {
		return false
	}

	if r.Hash != nil || r.ParentHash != nil || r.ViaPort != nil || r.ConnectType != nil || len(r.Unsupported) != 0 {
		return false
	}

	return r.Interfaces == nil || isNoHID(r.Interfaces)
}

// isNoHID reports whether s is exactly `none-of { 03:*:* }`.
func isNoHID(s *IfaceSet) bool {
	return s.Op == OpNoneOf && len(s.Items) == 1 && s.Items[0] == Iface{Class: "03", Sub: anyField, Proto: anyField}
}
