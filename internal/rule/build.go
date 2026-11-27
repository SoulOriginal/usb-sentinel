// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import (
	"fmt"
	"slices"
)

// ModeRule returns the rule USBGuard's applyDevicePolicy(permanent) writes for
// the device that dev describes: dev without via-port, with target t. For a
// block or reject the parent hash goes too (port agnostic, like USBGuard's
// upsertDeviceRule); an allow keeps it. The result shares no memory with dev.
func ModeRule(dev Rule, t Target) Rule {
	r := PortlessRule(dev, t)
	if t != TargetAllow {
		r.ParentHash = nil
	}

	return r
}

// PortlessRule returns dev without via-port, with target t: a mode as the
// history remembers it, on the parent hub it was last seen on. The result
// shares no memory with dev.
func PortlessRule(dev Rule, t Target) Rule {
	r := dev.clone()
	r.Target = t
	r.ViaPort = nil

	return r
}

// PortlessText returns PortlessRule(dev, t).String() without copying dev
// first: for comparing with stored rule text, where the copy would be thrown
// away.
func PortlessText(dev Rule, t Target) string {
	dev.Target, dev.ViaPort = t, nil

	return dev.String()
}

// WholeDeviceAllow builds `allow id V:* serial S [name N] with-interface
// none-of { 03:*:* }` for the device dev describes. It refuses root hubs
// (ErrController), devices without a serial (ErrNoSerial) and devices with a
// HID interface (ErrHasHID).
func WholeDeviceAllow(dev Rule) (Rule, error) {
	if err := CheckWholeDeviceAllow(dev); err != nil {
		return Rule{}, err
	}

	r := wholeDevice(dev, TargetAllow)
	r.Interfaces = &IfaceSet{Op: OpNoneOf, Items: []Iface{{Class: "03", Sub: anyField, Proto: anyField}}}

	return r, nil
}

// CheckWholeDeviceAllow returns the error WholeDeviceAllow returns for dev, or
// nil, without building the rule (it allocates nothing for a device it
// accepts).
func CheckWholeDeviceAllow(dev Rule) error {
	if err := checkWholeDevice(dev); err != nil {
		return err
	}

	if slices.Contains(dev.Unsupported, "with-interface") {
		return ErrUnknownInterfaces
	}

	for _, it := range dev.interfaces() {
		if it.Class == "03" || it.Class == anyField {
			return ErrHasHID
		}
	}

	return nil
}

// WholeDeviceBlock builds `block id V:* serial S [name N]` for the device dev
// describes. It refuses root hubs (ErrController) and devices without a serial
// (ErrNoSerial).
func WholeDeviceBlock(dev Rule) (Rule, error) {
	if err := checkWholeDevice(dev); err != nil {
		return Rule{}, err
	}

	return wholeDevice(dev, TargetBlock), nil
}

// checkWholeDevice refuses devices no whole-device rule can name: without a
// vendor id, root hubs (by their ids or their root port) and devices without
// a serial.
func checkWholeDevice(dev Rule) error {
	if dev.ID == nil || dev.ID.Vendor == anyField {
		return fmt.Errorf("%w: device has no vendor id", ErrSyntax)
	}

	if isRootHubID(*dev.ID) || dev.ViaPort != nil && IsRootPort(*dev.ViaPort) {
		return ErrController
	}

	if dev.Serial == nil || *dev.Serial == "" {
		return ErrNoSerial
	}

	return nil
}

// wholeDevice builds the rule for a device checkWholeDevice accepts.
func wholeDevice(dev Rule, t Target) Rule {
	serial := *dev.Serial
	r := Rule{Target: t, ID: &DeviceID{Vendor: dev.ID.Vendor, Product: anyField}, Serial: &serial}

	if dev.Name != nil && *dev.Name != "" {
		name := *dev.Name
		r.Name = &name
	}

	return r
}

func (r Rule) interfaces() []Iface {
	if r.Interfaces == nil {
		return nil
	}

	return r.Interfaces.Items
}

func (r Rule) clone() Rule {
	c := r

	if r.ID != nil {
		id := *r.ID
		c.ID = &id
	}

	for _, p := range []**string{&c.Serial, &c.Name, &c.Hash, &c.ParentHash, &c.ViaPort, &c.ConnectType} {
		if *p != nil {
			v := **p
			*p = &v
		}
	}

	if r.Interfaces != nil {
		c.Interfaces = &IfaceSet{Op: r.Interfaces.Op, Items: append([]Iface(nil), r.Interfaces.Items...)}
	}

	c.Unsupported = append([]string(nil), r.Unsupported...)

	return c
}
