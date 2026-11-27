// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"usbsentinel/internal/classify"
	"usbsentinel/internal/rule"
)

const anyField = "*"

// device is one present USBGuard device: one insertion of one mode.
type device struct {
	id     DeviceID
	raw    string    // device rule text as USBGuard reported it
	parsed rule.Rule // raw, parsed
	target rule.Target

	vendorID, productID, serial, name   string
	hash, parentHash, port, connectType string
	ref                                 string // modeRef of vendorID, productID and hash, made once
	mode                                classify.Mode

	baseKey Key // PhysicalKey before disambiguation
	key     Key // unique among present devices

	builtin bool
	session
}

// session is what the core knows about a device instance beyond its rule
// text. It survives an Update (new text, same id) and a resync (the same
// insertion, perhaps under a new id).
type session struct {
	gov         governance
	connectedAt int64 // Unix seconds
	announced   bool  // its "connected" activity entry was written
	unknown     bool  // its key was not in the history when it was plugged in

	dismissed bool          // the user kept it blocked: no prompt until it is replugged
	previous  *PreviousMode // the mode it switched from, until ModeMemory passes
	prevTimer uint64        // the timer that clears previous, 0 for none
	arrival   *arrival      // the removal it continues, until its first policy event
}

// govSource says what decided a device's current target.
type govSource uint8

const (
	govImplicit govSource = iota // no rule matched; USBGuard's implicit policy (block)
	govOnce                      // applied without a rule, or the rule is gone
	govRule                      // the rule with id governance.rule
	govUnknown                   // a rule the core cannot evaluate may have matched
)

type governance struct {
	src  govSource
	rule RuleID
}

// parseDevice reads a device rule from listDevices or a device signal. It
// reports false for text it cannot read and for USB controllers, which the core
// ignores entirely: root hubs, on their root port ("usbN"). The vendor id
// 1d6b alone is no controller: Linux USB gadgets use it too.
func parseDevice(id DeviceID, text string) (*device, bool) {
	r, err := rule.Parse(text)
	if err != nil || r.ID == nil {
		return nil, false
	}

	d := &device{
		id: id, raw: text, parsed: r, target: r.Target,
		vendorID: r.ID.Vendor, productID: r.ID.Product,
		serial: deref(r.Serial), name: deref(r.Name), hash: deref(r.Hash),
		parentHash: deref(r.ParentHash), port: deref(r.ViaPort), connectType: deref(r.ConnectType),
		mode: classify.Classify(interfaces(r)),
	}

	if rule.IsRootPort(d.port) {
		return nil, false
	}

	d.builtin = isBuiltin(d.connectType)
	d.baseKey = physicalKey(d.vendorID, d.serial, d.parentHash, d.port)
	d.ref = modeRef(d.vendorID, d.productID, d.hash)

	return d, true
}

// physicalKey is the PhysicalKey of design section 6: vendor and serial, or the
// parent hub and port for a device without a serial.
func physicalKey(vendorID, serial, parentHash, port string) Key {
	if serial != "" {
		return Key(vendorID + "\x00" + serial)
	}

	return Key("port\x00" + parentHash + "\x00" + port)
}

// isBuiltin reports whether a connect type means the device is part of the
// machine.
func isBuiltin(connectType string) bool {
	return connectType == "hardwired" || connectType == "not used"
}

func deref(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

func interfaces(r rule.Rule) []rule.Iface {
	if r.Interfaces == nil {
		return nil
	}

	return r.Interfaces.Items
}

// modeRef names a mode stably across plugs: vid:pid: and 8 chars of the hash.
func modeRef(vendorID, productID, hash string) string {
	return vendorID + ":" + productID + ":" + hash[:min(8, len(hash))]
}

// modeRef is made once in parseDevice: every snapshot shows it, twice.
func (d *device) modeRef() string { return d.ref }

// displayName is the device's name, or vid:pid when it reports none.
func (d *device) displayName() string {
	if d.name != "" {
		return d.name
	}

	return d.vendorID + ":" + d.productID
}

// identity tells whether two device rules describe the same insertion.
func (d *device) identity() string {
	return d.vendorID + ":" + d.productID + "\x00" + d.serial + "\x00" + d.hash + "\x00" + d.parentHash + "\x00" + d.port
}

func (d *device) allowed() bool { return d.target == rule.TargetAllow }

// presentDevices returns the present devices by connection time, then id.
func (m *Machine) presentDevices() []*device {
	ds := slices.Collect(maps.Values(m.devices))
	slices.SortFunc(ds, func(a, b *device) int {
		return cmp.Or(cmp.Compare(a.connectedAt, b.connectedAt), cmp.Compare(a.id, b.id))
	})

	return ds
}

// addDevice files d under a key no other present device has: prefer when it
// is free (the key of the device d continues), else its PhysicalKey, or for a
// twin the key plus its port (plus its id should even that be taken).
func (m *Machine) addDevice(d *device, prefer Key) {
	k := d.baseKey

	switch {
	case prefer != "" && !m.keyTaken(prefer):
		k = prefer
	case m.keyTaken(k):
		k += Key("\x00" + d.port)
	}

	for m.keyTaken(k) {
		k += Key("\x00" + strconv.FormatUint(uint64(d.id), 10))
	}

	d.key = k
	m.devices[d.id] = d
	m.keys[k] = d.id
}

func (m *Machine) keyTaken(k Key) bool {
	_, ok := m.keys[k]

	return ok
}

func (m *Machine) onInsert(ev DeviceInserted, now time.Time) {
	if old := m.devices[ev.ID]; old != nil {
		m.relist = true
		m.updateDevice(old, ev.Rule, now)

		return
	}

	d, ok := parseDevice(ev.ID, ev.Rule)
	if !ok {
		return
	}

	d.connectedAt = now.Unix()
	d.gov = m.syncGovernance(d)
	d.unknown = !d.builtin && m.hist.byKey[d.baseKey] == nil
	m.addDevice(d, m.arrive(d, now))
	m.record(d, now)
	m.relist = true
	m.touch()
}

func (m *Machine) onUpdate(ev DeviceUpdated, now time.Time) {
	if d := m.devices[ev.ID]; d != nil {
		m.relist = true
		m.updateDevice(d, ev.Rule, now)
	}
}

// updateDevice refreshes the attributes of a present device. Its key stays
// unless its PhysicalKey changed.
func (m *Machine) updateDevice(d *device, text string, now time.Time) {
	if text == d.raw {
		return
	}

	n, ok := parseDevice(d.id, text)
	if !ok {
		return
	}

	n.session = d.session
	if n.target != d.target {
		n.gov = m.syncGovernance(n)
	}

	delete(m.keys, d.key)

	if n.baseKey == d.baseKey {
		n.key = d.key
		m.devices[n.id], m.keys[n.key] = n, n.id
	} else {
		m.addDevice(n, "")
	}

	if p := m.promptOn(n); p != nil {
		m.retarget(p, n, now)
	}

	m.record(n, now)
	m.touch()
}

func (m *Machine) onRemove(ev DeviceRemoved, now time.Time) {
	if d := m.devices[ev.ID]; d != nil {
		m.relist = true
		m.removeDevice(d, now)
		m.linger(d, now)
	}
}

// removeDevice drops d from the present devices. The caller logs it and
// decides about its previous mode: a device in its grace period keeps it.
func (m *Machine) removeDevice(d *device, now time.Time) {
	delete(m.devices, d.id)
	delete(m.keys, d.key)
	m.record(d, now)
	m.touch()
}

// onPolicy applies DevicePolicyApplied / DevicePolicyChanged. The first policy
// event after an insert announces the device; later ones log a change between
// allowed and blocked.
func (m *Machine) onPolicy(id DeviceID, target rule.Target, ruleID RuleID, now time.Time) {
	d := m.devices[id]
	if d == nil {
		return
	}

	m.relist = true
	wasAllowed := d.allowed()

	if gov := policyGovernance(target, ruleID); gov != d.gov || target != d.target {
		d.gov, d.target = gov, target
		d.raw, d.parsed.Target = withTarget(d.raw, target), target

		m.touch()
	}

	switch {
	case !d.announced && d.arrival != nil && d.arrival.switched:
		d.announced = true
		m.log(now, d.key, ActivityModeSwitched, switchedText(d.displayName(), d.mode.Phrase, m.stateWords(d)))
	case !d.announced:
		d.announced = true
		m.log(now, d.key, ActivityConnected, connectedText(d.displayName(), m.stateWords(d)))
		m.noticeConnected(d)
	case wasAllowed != d.allowed():
		kind := ActivityBlocked
		if d.allowed() {
			kind = ActivityAllowed
		}

		m.log(now, d.key, kind, changedText(d.displayName(), m.stateWords(d)))
	}

	m.settle(d, now)
}

// withTarget returns device rule text with its leading target replaced, so the
// stored text stays what USBGuard lists for the device now.
func withTarget(raw string, t rule.Target) string {
	_, attrs, _ := strings.Cut(raw, " ")

	return string(t) + " " + attrs
}

// policyGovernance reads the rule id of a policy signal.
func policyGovernance(target rule.Target, id RuleID) governance {
	switch {
	case id == ImplicitID && target != rule.TargetAllow:
		return governance{src: govImplicit}
	case id == ImplicitID || id == OnceID || id == RuleID(RootID):
		return governance{src: govOnce}
	}

	return governance{src: govRule, rule: id}
}

// syncDevices reconciles the present devices with a full listDevices result.
// A listed device that matches a present one (same id, or the same insertion
// under a new id after USBGuard restarted) keeps its key and connection time,
// and with the same id and target also its governance: a rule link reported by
// a policy signal is more than evaluation can tell. Present devices missing
// from the list are removed. An id listed twice counts once. With quiet set
// (the first sync) nothing is logged.
func (m *Machine) syncDevices(raws []RawDevice, now time.Time, quiet bool) {
	incoming := make([]*device, 0, len(raws))
	listed := make(map[DeviceID]bool, len(raws))

	for _, r := range raws {
		if d, ok := parseDevice(r.ID, r.Rule); ok && !listed[r.ID] {
			incoming = append(incoming, d)
			listed[r.ID] = true
		}
	}

	pairs, used := m.pairDevices(incoming)

	for _, o := range m.presentDevices() {
		if !used[o] {
			m.removeDevice(o, now)
			m.forgetPrevious(o)
			m.log(now, o.key, ActivityUnplugged, unpluggedText(o.displayName()))
		}
	}

	fresh, rework := m.adopt(incoming, pairs)
	switched := make(map[*device]bool)

	for _, n := range fresh {
		n.connectedAt, n.announced = now.Unix(), true
		m.addDevice(n, m.arrive(n, now)) // a device in its grace period may be back
		m.touch()

		switched[n] = n.arrival != nil && n.arrival.switched
	}

	for _, n := range append(rework, fresh...) {
		if gov := m.syncGovernance(n); gov != n.gov {
			n.gov = gov

			m.touch()
		}

		if n.arrival != nil {
			m.settle(n, now) // its lingering prompt goes on, or ends
		}
	}

	for _, n := range incoming {
		m.record(n, now)
	}

	if !quiet {
		for _, n := range fresh {
			m.logListed(n, switched[n], now)
		}
	}
}

// logListed logs a device that a resync found: connected, or switched from
// the mode of the device whose grace period it ended.
func (m *Machine) logListed(n *device, switched bool, now time.Time) {
	if switched {
		m.log(now, n.key, ActivityModeSwitched, switchedText(n.displayName(), n.mode.Phrase, m.stateWords(n)))

		return
	}

	m.log(now, n.key, ActivityConnected, connectedText(n.displayName(), m.stateWords(n)))
}

// adopt makes the listed devices the present ones. A device continuing a
// present one takes over its key and session (connection time, announcement,
// governance, dismissal, previous mode); it is returned in rework when its id
// or target changed. Devices
// continuing none are returned in fresh, not yet filed.
func (m *Machine) adopt(incoming, pairs []*device) (fresh, rework []*device) {
	m.devices = make(map[DeviceID]*device, len(incoming))
	m.keys = make(map[Key]DeviceID, len(incoming))

	for i, n := range incoming {
		o := pairs[i]
		if o == nil {
			fresh = append(fresh, n)

			continue
		}

		if o.raw != n.raw || o.id != n.id {
			m.touch()
		}

		if o.id != n.id || o.target != n.target {
			rework = append(rework, n)
		}

		n.key, n.session = o.key, o.session
		m.devices[n.id], m.keys[n.key] = n, n.id
	}

	return fresh, rework
}

// pairDevices finds the present device each incoming one continues: first by
// id and identity, then by identity alone.
func (m *Machine) pairDevices(incoming []*device) ([]*device, map[*device]bool) {
	pairs := make([]*device, len(incoming))
	used := make(map[*device]bool, len(incoming))

	for i, n := range incoming {
		if o := m.devices[n.id]; o != nil && o.identity() == n.identity() {
			pairs[i], used[o] = o, true
		}
	}

	present := m.presentDevices()

	for i, n := range incoming {
		if pairs[i] != nil {
			continue
		}

		for _, o := range present {
			if !used[o] && o.identity() == n.identity() {
				pairs[i], used[o] = o, true

				break
			}
		}
	}

	return pairs, used
}
