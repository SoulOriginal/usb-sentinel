// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"slices"
	"time"
	"usbsentinel/internal/classify"
	"usbsentinel/internal/rule"
)

const fallbackIcon = "plug"

// history is the machine's record of known modes per physical device, bounded
// to maxDevices × maxModes; the least recently seen entry is dropped first.
type history struct {
	devices              []*histDevice // in the order first seen
	byKey                map[Key]*histDevice
	maxDevices, maxModes int
}

type histDevice struct {
	key                    Key
	name, vendorID, serial string
	lastSeen               int64
	modes                  []*histMode // in the order first seen
}

type histMode struct {
	ref, productID, hash, label, deviceRule, port string
	firstSeen, lastSeen                           int64

	ok   bool          // deviceRule parsed
	dev  rule.Rule     // deviceRule parsed, on its last port: what decides the mode
	mode classify.Mode // its classification; only an icon when !ok
}

// newHistory loads a persisted history: entries without a key, controllers,
// built-in devices, modes of another vendor and duplicates are dropped, times
// after now are clamped to now, refs are derived again, and the bounds are
// applied.
func newHistory(h History, maxDevices, maxModes int, now int64) history {
	hs := history{byKey: make(map[Key]*histDevice), maxDevices: maxDevices, maxModes: maxModes}
	if maxDevices <= 0 || maxModes <= 0 {
		return hs
	}

	for _, d := range h.Devices {
		if d.Key == "" || hs.byKey[d.Key] != nil {
			continue
		}

		hd := &histDevice{key: d.Key, name: d.Name, vendorID: d.VendorID, serial: d.Serial, lastSeen: min(d.LastSeen, now)}
		if !hd.loadModes(d.Modes, now) {
			continue
		}

		for len(hd.modes) > maxModes {
			hd.evictMode()
		}

		hs.add(hd)
	}

	for len(hs.devices) > maxDevices {
		hs.evictDevice()
	}

	return hs
}

// loadModes adds the device's persisted modes, skipping duplicates and modes
// of another vendor. It reports false when a mode shows the device is built in
// or a root hub.
func (d *histDevice) loadModes(ms []HistMode, now int64) bool {
	for _, md := range ms {
		hm, ok := loadMode(md, d.vendorID, now)

		switch {
		case hm.ok && isBuiltin(deref(hm.dev.ConnectType)), rule.IsRootPort(hm.port):
			return false
		case ok && d.mode(hm.hash) == nil:
			d.modes = append(d.modes, hm)
		}
	}

	return true
}

// loadMode reads one persisted mode. A readable device rule is the source of
// product id, hash and label; the ref is always derived from them. It reports
// false for a device rule of another vendor.
func loadMode(md HistMode, vendorID string, now int64) (*histMode, bool) {
	hm := &histMode{
		productID: md.ProductID, hash: md.Hash, label: md.Label, deviceRule: md.DeviceRule, port: md.Port,
		firstSeen: min(md.FirstSeen, now), lastSeen: min(md.LastSeen, now),
		mode: classify.Mode{Icon: fallbackIcon},
	}

	if r, err := rule.Parse(md.DeviceRule); err == nil && r.ID != nil {
		if r.ID.Vendor != vendorID {
			return hm, false
		}

		hm.ok, hm.dev = true, onPort(r, md.Port)
		hm.productID, hm.hash = r.ID.Product, deref(r.Hash)
		hm.mode = classify.Classify(interfaces(r))
		hm.label = hm.mode.Label
	}

	hm.ref = modeRef(vendorID, hm.productID, hm.hash)

	return hm, true
}

// onPort returns r with via-port set to port, or r unchanged when port is "".
func onPort(r rule.Rule, port string) rule.Rule {
	if port != "" {
		r.ViaPort = &port
	}

	return r
}

func (h *history) add(d *histDevice) {
	h.devices = append(h.devices, d)
	h.byKey[d.key] = d
}

func (h *history) evictDevice() {
	i := leastRecent(h.devices, func(d *histDevice) int64 { return d.lastSeen })
	delete(h.byKey, h.devices[i].key)
	h.devices = append(h.devices[:i], h.devices[i+1:]...)
}

func (d *histDevice) evictMode() {
	i := leastRecent(d.modes, func(m *histMode) int64 { return m.lastSeen })
	d.modes = append(d.modes[:i], d.modes[i+1:]...)
}

// leastRecent returns the index of the entry seen longest ago; the earliest
// one on a tie.
func leastRecent[T any](s []T, seen func(T) int64) int {
	best := 0

	for i := range s {
		if seen(s[i]) < seen(s[best]) {
			best = i
		}
	}

	return best
}

func (d *histDevice) mode(hash string) *histMode {
	for _, m := range d.modes {
		if m.hash == hash {
			return m
		}
	}

	return nil
}

// record notes that d is (or was until now) present: its device entry and its
// mode, created if new. It reports whether anything changed, and whether a
// change can show in the snapshot (more than last-seen times). Built-in
// devices are not stored; controllers never reach it.
func (h *history) record(d *device, now int64) (changed, visible bool) {
	if d.builtin || h.maxDevices <= 0 || h.maxModes <= 0 {
		return false, false
	}

	hd := h.byKey[d.baseKey]
	if hd == nil {
		if len(h.devices) >= h.maxDevices {
			h.evictDevice()
		}

		hd = &histDevice{key: d.baseKey}
		h.add(hd)

		visible = true
	}

	if hd.name != d.name || hd.vendorID != d.vendorID || hd.serial != d.serial {
		hd.name, hd.vendorID, hd.serial = d.name, d.vendorID, d.serial
		visible = true
	}

	modeChanged, modeVisible := hd.recordMode(d, now, h.maxModes)
	changed = visible || modeChanged || hd.lastSeen != now
	hd.lastSeen = now

	return changed, visible || modeVisible
}

// recordMode notes dev's mode: its device rule and the port it is on. The
// target in the stored text is the device's state when last seen; it takes no
// part in decisions, so a change of target alone is saved but does not show.
func (d *histDevice) recordMode(dev *device, now int64, maxModes int) (changed, visible bool) {
	hm := d.mode(dev.hash)
	if hm == nil {
		if len(d.modes) >= maxModes {
			d.evictMode()
		}

		hm = &histMode{hash: dev.hash, firstSeen: now}
		d.modes = append(d.modes, hm)
	}

	// The text first: most records find it unchanged, and the copy that
	// rule.PortlessRule makes is only kept when it isn't.
	text, moved := rule.PortlessText(dev.parsed, dev.target), hm.port != dev.port
	retargeted := hm.ok && hm.deviceRule != text && withTarget(hm.deviceRule, dev.target) == text

	if !hm.ok || hm.deviceRule != text || moved {
		hm.ref, hm.productID, hm.label, hm.deviceRule, hm.port = dev.modeRef(), dev.productID, dev.mode.Label, text, dev.port
		hm.ok, hm.dev, hm.mode = true, onPort(rule.PortlessRule(dev.parsed, dev.target), dev.port), dev.mode
		visible = moved || !retargeted
	}

	changed = visible || retargeted || hm.lastSeen != now
	hm.lastSeen = now

	return changed, visible
}

// forgotMode is a mode taken out of a device's history, kept for Undo.
type forgotMode struct {
	key  Key
	mode *histMode
	at   int // its place among the device's modes
}

// modeByRef returns the remembered mode md, or nil.
func (h *history) modeByRef(md modeOf) *histMode {
	if hd := h.byKey[md.key]; hd != nil {
		for _, hm := range hd.modes {
			if hm.ref == md.ref {
				return hm
			}
		}
	}

	return nil
}

// forget takes the mode md out of its device's history (the device itself
// stays remembered); nil when it isn't there.
func (h *history) forget(md modeOf) *forgotMode {
	hm := h.modeByRef(md)
	if hm == nil {
		return nil
	}

	hd := h.byKey[md.key]
	i := slices.Index(hd.modes, hm)
	hd.modes = slices.Delete(hd.modes, i, i+1)

	return &forgotMode{key: md.key, mode: hm, at: i}
}

// restore puts a forgotten mode back in its place. It reports false when its
// device is no longer remembered, or remembers a mode with that hash again
// (it was plugged in with it since).
func (h *history) restore(f *forgotMode) bool {
	hd := h.byKey[f.key]
	if hd == nil || hd.mode(f.mode.hash) != nil {
		return false
	}

	if len(hd.modes) >= h.maxModes {
		hd.evictMode()
	}

	hd.modes = slices.Insert(hd.modes, min(f.at, len(hd.modes)), f.mode)

	return true
}

// export returns a deep copy in the persisted form.
func (h *history) export() History {
	out := History{Devices: make([]HistDevice, 0, len(h.devices))}

	for _, d := range h.devices {
		hd := HistDevice{
			Key: d.key, Name: d.name, VendorID: d.vendorID, Serial: d.serial, LastSeen: d.lastSeen,
			Modes: make([]HistMode, 0, len(d.modes)),
		}

		for _, m := range d.modes {
			hd.Modes = append(hd.Modes, HistMode{
				Ref: m.ref, ProductID: m.productID, Hash: m.hash, Label: m.label, DeviceRule: m.deviceRule,
				Port: m.port, FirstSeen: m.firstSeen, LastSeen: m.lastSeen,
			})
		}

		out.Devices = append(out.Devices, hd)
	}

	return out
}

// record updates the history for d and notes what that means for the
// effects and the snapshot sequence.
func (m *Machine) record(d *device, now time.Time) {
	changed, visible := m.hist.record(d, now.Unix())
	m.saveHist = m.saveHist || changed

	if visible {
		m.touch()
	}
}
