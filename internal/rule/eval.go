// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import "slices"

// Coverage is the answer of Evaluate.
type Coverage int

// Evaluate results. CoverNo is the zero value.
const (
	CoverNo Coverage = iota
	CoverYes
	CoverUnknown
)

// Evaluate reports whether rule r matches the device that dev describes. dev is
// a USBGuard device rule (as returned by listDevices): its attributes are the
// device's, and a missing string attribute counts as empty. The target of
// either rule is ignored. A rule with unsupported keywords gives CoverUnknown
// because its real conditions are not known.
func Evaluate(r, dev Rule) Coverage {
	if len(r.Unsupported) > 0 {
		return CoverUnknown
	}

	if r.ID != nil && !matchID(*r.ID, dev.ID) {
		return CoverNo
	}

	if !matchString(r.Serial, dev.Serial) || !matchString(r.Name, dev.Name) ||
		!matchString(r.Hash, dev.Hash) || !matchString(r.ParentHash, dev.ParentHash) ||
		!matchString(r.ViaPort, dev.ViaPort) || !matchString(r.ConnectType, dev.ConnectType) {
		return CoverNo
	}

	if r.Interfaces != nil {
		var have []Iface
		if dev.Interfaces != nil {
			have = dev.Interfaces.Items
		}

		if !r.Interfaces.Matches(have) {
			return CoverNo
		}
	}

	return CoverYes
}

func matchID(want DeviceID, have *DeviceID) bool {
	return have != nil && matchField(want.Vendor, have.Vendor) && matchField(want.Product, have.Product)
}

func matchString(want, have *string) bool {
	if want == nil {
		return true
	}

	return have != nil && *want == *have || have == nil && *want == ""
}

func matchField(pattern, value string) bool { return pattern == anyField || pattern == value }

func (i Iface) matches(dev Iface) bool {
	return matchField(i.Class, dev.Class) && matchField(i.Sub, dev.Sub) && matchField(i.Proto, dev.Proto)
}

// Matches applies USBGuard's set semantics to the interfaces dev that a device
// exposes. Each item of the set is a pattern; "*" in a field matches anything.
// An unknown operator never matches. Equals (and a set without operator) is
// USBGuard's setSolveEquals: as many items as the device has interfaces
// (duplicates count), and every item matches one of them.
func (s IfaceSet) Matches(dev []Iface) bool {
	switch s.Op {
	case OpAllOf:
		return s.allPresent(dev)
	case OpOneOf:
		return s.anyPresent(dev)
	case OpNoneOf:
		return !s.anyPresent(dev)
	case OpNone, OpEquals:
		return len(s.Items) == len(dev) && s.allPresent(dev)
	case OpEqualsOrdered:
		return s.sameOrder(dev)
	case OpMatchAll:
		return s.allCovered(dev)
	}

	return false
}

// present reports whether some device interface matches pattern.
func present(pattern Iface, dev []Iface) bool {
	return slices.ContainsFunc(dev, pattern.matches)
}

// allPresent: every item matches some device interface.
func (s IfaceSet) allPresent(dev []Iface) bool {
	for _, it := range s.Items {
		if !present(it, dev) {
			return false
		}
	}

	return true
}

// anyPresent: at least one item matches some device interface.
func (s IfaceSet) anyPresent(dev []Iface) bool {
	for _, it := range s.Items {
		if present(it, dev) {
			return true
		}
	}

	return false
}

// allCovered: every device interface is matched by some item.
func (s IfaceSet) allCovered(dev []Iface) bool {
	for _, d := range dev {
		covered := false

		for _, it := range s.Items {
			if it.matches(d) {
				covered = true

				break
			}
		}

		if !covered {
			return false
		}
	}

	return true
}

// sameOrder: same length and item i matches device interface i.
func (s IfaceSet) sameOrder(dev []Iface) bool {
	if len(s.Items) != len(dev) {
		return false
	}

	for i, it := range s.Items {
		if !it.matches(dev[i]) {
			return false
		}
	}

	return true
}
