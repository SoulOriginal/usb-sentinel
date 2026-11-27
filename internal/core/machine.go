// SPDX-License-Identifier: GPL-2.0-or-later

package core

import "time"

// service is what the core knows about USBGuard's D-Bus service.
type service uint8

const (
	serviceUnknown service = iota // nothing heard yet; shown as down
	serviceUp
	serviceDown
)

// Machine is the core state machine. It is not safe for concurrent use: one
// goroutine owns it and feeds it events.
type Machine struct {
	cfg   Config
	prefs Preferences // the widget's settings (SetPreferences)

	service service
	synced  bool // a UsbGuardUp has been handled

	devices map[DeviceID]*device // present, non-controller devices
	keys    map[Key]DeviceID     // device key → id, one per present device

	rules     []ruleEntry // in USBGuard's order
	ruleIndex map[RuleID]int

	hist     history
	activity []ActivityEntry // oldest first

	prompts   []*prompt       // oldest first
	removals  []*removal      // devices in their grace period, oldest first
	outcomes  []outcome       // oldest first
	attention uint64          // attention sequence number of the latest prompt that asked for it
	views     map[string]bool // attached widget views, by bus name
	invoked   uint32          // the notification whose button was pressed last, 0 for none
	invokedAt time.Time       // when
	orphans   map[uint64]bool // tokens of unanswered Notify effects of prompts that ended
	transient map[uint64]bool // tokens of unanswered Notify effects of connected notices
	tokens    uint64          // the last timer token handed out
	posts     uint64          // the last Notify token handed out
	owner     string          // the notification server's unique name, as last reported
	ownerSet  bool            // owner was reported
	buffered  syncBuffer      // device events that arrived while USBGuard was not synced
	syncing   bool            // a Resync is under way: device events wait for its UsbGuardUp
	syncTimer uint64          // the resync timeout, 0 for none

	queue   []*request          // privileged requests, the running one first
	results []*finishedReq      // finished commands, oldest first
	lastReq RequestID           // the last request id handed out
	answers map[DeviceID]answer // what the next policy event of a device answers

	seq   uint64
	dirty bool // snapshot content changed during this Handle

	// effects of the event being handled
	fx       []Effect
	saveHist bool
	relist   bool
}

// New returns a machine that knows the persisted history h and nothing else
// yet. Times in h later than now are clamped to now.
func New(cfg Config, h History, now time.Time) *Machine {
	return &Machine{
		cfg:       cfg,
		prefs:     DefaultPreferences(),
		devices:   make(map[DeviceID]*device),
		keys:      make(map[Key]DeviceID),
		ruleIndex: make(map[RuleID]int),
		answers:   make(map[DeviceID]answer),
		hist:      newHistory(h, cfg.HistoryDevices, cfg.HistoryModes, now.Unix()),
		seq:       1,
	}
}

// Handle applies one event and returns the effects the shell has to carry out,
// in order.
func (m *Machine) Handle(ev Event, now time.Time) []Effect {
	switch e := ev.(type) {
	case UsbGuardUp:
		m.onUp(e, now)
	case UsbGuardDown:
		m.onDown(now)
	case RulesListed:
		if m.service == serviceUp {
			m.setRules(e.Rules)
		}
	case DeviceInserted, DeviceUpdated, DeviceRemoved, PolicyApplied, PolicyChanged:
		if m.service == serviceUp && !m.syncing {
			m.onDeviceEvent(ev, now)
		} else {
			m.buffered.add(ev)
		}
	default:
		m.onShellEvent(ev, now)
	}

	return m.flush()
}

// onShellEvent applies an event of the shell: timers, widget views and
// notifications and command steps.
func (m *Machine) onShellEvent(ev Event, now time.Time) {
	switch e := ev.(type) {
	case TimerFired:
		m.onTimer(e.Token, now)
	case ViewAttached:
		m.onView(e.Name, true)
	case ViewDetached:
		m.onView(e.Name, false)
	case NotificationPosted:
		m.onPosted(e, now)
	case NotificationAction:
		m.onAction(e, now)
	case NotificationClosed:
		m.onClosed(e, now)
	case NotifierRestarted:
		m.onNotifierRestarted(e)
	case StepFinished:
		m.onStepFinished(e, now)
	}
}

// onDeviceEvent applies a device signal; they only count while USBGuard is up.
func (m *Machine) onDeviceEvent(ev Event, now time.Time) {
	switch e := ev.(type) {
	case DeviceInserted:
		m.onInsert(e, now)
	case DeviceUpdated:
		m.onUpdate(e, now)
	case DeviceRemoved:
		m.onRemove(e, now)
	case PolicyApplied:
		m.onPolicy(e.ID, e.Target, e.RuleID, now)
	case PolicyChanged:
		m.onPolicy(e.ID, e.New, e.RuleID, now)
	}
}

// Seq is the snapshot sequence number; it changes exactly when the content of
// Snapshot does.
func (m *Machine) Seq() uint64 { return m.seq }

// History returns a copy of the device-mode history, for persisting.
func (m *Machine) History() History { return m.hist.export() }

// touch marks the snapshot content as changed.
func (m *Machine) touch() { m.dirty = true }

// emit adds an effect of the event being handled. Most events have a few, so
// the slice starts with room for four instead of growing from one.
func (m *Machine) emit(e Effect) {
	if m.fx == nil {
		m.fx = make([]Effect, 0, 4)
	}

	m.fx = append(m.fx, e)
}

func (m *Machine) flush() []Effect {
	m.syncNotices()

	if m.saveHist {
		m.emit(SaveHistory{})
	}

	if m.relist {
		m.emit(RelistRules{})
	}

	if m.dirty {
		m.seq++
	}

	fx := m.fx
	m.fx, m.saveHist, m.relist, m.dirty = nil, false, false, false

	return fx
}

func (m *Machine) onUp(e UsbGuardUp, now time.Time) {
	quiet := !m.synced

	if m.service != serviceUp {
		if m.synced {
			m.log(now, "", ActivityUsbGuardUp, textUsbGuardUp)
		}

		m.service = serviceUp
		m.touch()
	}

	m.syncing = false
	m.stopSyncTimer()
	m.setRules(e.Rules)
	m.syncDevices(e.Devices, now, quiet)
	m.synced = true
	m.syncPrompts(now)

	for _, ev := range m.buffered.drain() {
		m.onDeviceEvent(ev, now)
	}
}

// onDown: org.usbguard1 lost its owner. Grace periods end, every prompt is
// dropped (its notification closed), and events buffered for the sync that
// was under way belong to a USBGuard that is gone.
func (m *Machine) onDown(now time.Time) {
	if m.service == serviceUp {
		m.flushRemovals()
		m.log(now, "", ActivityUsbGuardDown, textUsbGuardDown)
		m.touch()
	}

	m.service, m.syncing = serviceDown, false
	m.stopSyncTimer()
	m.dropPrompts()
	m.buffered.drain()
}

// syncBuffer holds the device signals that arrive while USBGuard is not
// synced: after a (re)start the shell subscribes to the signals before it
// lists devices and rules, so signals can come in before the listing (design
// section 7.1). They are applied after it, deduplicated by device id: per
// device the last presence event and the last policy event, and a removal
// drops what came before it. A device that came and went during the sync thus
// never prompts.
type syncBuffer struct {
	order []DeviceID // in the order first seen
	byID  map[DeviceID]*bufferedDevice
}

type bufferedDevice struct {
	removed  bool
	presence Event // DeviceInserted (with the latest rule text) or DeviceUpdated
	policy   Event // the last PolicyApplied or PolicyChanged
}

func (b *syncBuffer) entry(id DeviceID) *bufferedDevice {
	if b.byID == nil {
		b.byID = make(map[DeviceID]*bufferedDevice)
	}

	e := b.byID[id]
	if e == nil {
		e = &bufferedDevice{}
		b.byID[id] = e
		b.order = append(b.order, id)
	}

	return e
}

func (b *syncBuffer) add(ev Event) {
	switch v := ev.(type) {
	case DeviceInserted:
		b.entry(v.ID).presence = v
	case DeviceUpdated:
		e := b.entry(v.ID)
		if _, inserted := e.presence.(DeviceInserted); inserted {
			e.presence = DeviceInserted(v)
		} else {
			e.presence = v
		}
	case DeviceRemoved:
		*b.entry(v.ID) = bufferedDevice{removed: true}
	case PolicyApplied:
		b.entry(v.ID).policy = v
	case PolicyChanged:
		b.entry(v.ID).policy = v
	}
}

// drain returns the buffered events in the order to apply them and empties
// the buffer.
func (b *syncBuffer) drain() []Event {
	var out []Event

	for _, id := range b.order {
		e := b.byID[id]
		if e.removed {
			out = append(out, DeviceRemoved{ID: id})
		}

		if e.presence != nil {
			out = append(out, e.presence)
		}

		if e.policy != nil {
			out = append(out, e.policy)
		}
	}

	*b = syncBuffer{}

	return out
}
