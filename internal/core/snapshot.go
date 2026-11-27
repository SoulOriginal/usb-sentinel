// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
	"usbsentinel/internal/classify"
	"usbsentinel/internal/rule"
)

// SchemaVersion is the version of the Snapshot JSON.
const SchemaVersion = 1

// Snapshot is the state the widget renders, serialized as the D-Bus Snapshot
// property (design section 8, field shapes as pinned by the widget fixtures).
// Lists are never nil, so they encode as [] rather than null.
type Snapshot struct {
	Schema   int              `json:"schema"`
	Seq      uint64           `json:"seq"`
	UsbGuard ServiceState     `json:"usbguard"`
	Prompts  []Prompt         `json:"prompts"`
	Devices  []PhysicalDevice `json:"devices"`
	Activity []ActivityEntry  `json:"activity"`
	Results  []Result         `json:"results"`
	Busy     *Busy            `json:"busy"`
	Outcomes []Outcome        `json:"outcomes"`
}

// ServiceState is whether USBGuard's D-Bus service is available.
type ServiceState string

// USBGuard states.
const (
	ServiceUp   ServiceState = "up"
	ServiceDown ServiceState = "down"
)

// Prompt is a pending question about one physical device.
type Prompt struct {
	Key          Key          `json:"key"`
	DeviceID     DeviceID     `json:"deviceId"`
	Kind         PromptKind   `json:"kind"`
	Origin       PromptOrigin `json:"origin"`
	PreviousMode *string      `json:"previousMode"` // label of the mode it switched from, or null
	AttentionSeq uint64       `json:"attentionSeq"`
}

// PromptKind is the kind of question.
type PromptKind string

// PromptQuestion is the kind of every prompt so far: a question to answer.
const PromptQuestion PromptKind = "question"

// PromptOrigin says how a prompt came about.
type PromptOrigin string

// Prompt origins.
const (
	OriginInsert  PromptOrigin = "insert"
	OriginStartup PromptOrigin = "startup"
)

// PhysicalDevice is one card of the widget: a device across its modes.
type PhysicalDevice struct {
	Key         Key              `json:"key"`
	Name        string           `json:"name"`
	VendorID    string           `json:"vendorId"`
	Serial      string           `json:"serial"`
	Icon        string           `json:"icon"`
	Builtin     bool             `json:"builtin"`
	Connected   *ConnectedDevice `json:"connected"` // null when not connected
	Modes       []ModeRow        `json:"modes"`
	DeviceRule  *RuleRef         `json:"deviceRule"` // the whole-device rule, or null
	CustomRules []CustomRule     `json:"customRules"`
}

// ConnectedDevice is the present instance of a physical device.
type ConnectedDevice struct {
	ID             DeviceID      `json:"id"`
	ProductID      string        `json:"productId"`
	Port           string        `json:"port"`
	State          DeviceState   `json:"state"`
	GovernedBy     GovernedBy    `json:"governedBy"`
	ModeRef        string        `json:"modeRef"`
	ConnectedAt    int64         `json:"connectedAt"` // Unix seconds
	PreviousMode   *PreviousMode `json:"previousMode"`
	Risk           Risk          `json:"risk"`
	Busy           bool          `json:"busy"`
	CanAllowDevice bool          `json:"canAllowDevice"`
	RuleText       string        `json:"ruleText"` // the device's USBGuard rule text, for "Copy rule text"
}

// DeviceState is a connected device's USBGuard target as the widget shows it.
type DeviceState string

// Device states; reject shows as blocked.
const (
	StateAllowed DeviceState = "allowed"
	StateBlocked DeviceState = "blocked"
)

// GovernedBy says what decided a connected device's state. RuleID is 0 for
// the kinds without a rule.
type GovernedBy struct {
	Kind   GovernanceKind `json:"kind"`
	RuleID RuleID         `json:"ruleId"`
}

// GovernanceKind is the kind of GovernedBy.
type GovernanceKind string

// Governance kinds.
const (
	GovImplicit GovernanceKind = "implicit" // no rule matched
	GovOnce     GovernanceKind = "once"     // applied without a rule
	GovMode     GovernanceKind = "mode"     // a rule for this mode
	GovDevice   GovernanceKind = "device"   // the whole-device rule
	GovCustom   GovernanceKind = "custom"   // another rule
	GovUnknown  GovernanceKind = "unknown"  // a rule the core cannot evaluate may have matched
)

// PreviousMode is the mode a device switched from.
type PreviousMode struct {
	Label     string `json:"label"`
	ChangedAt int64  `json:"changedAt"` // Unix seconds
}

// Risk is the risk level of a mode and its reasons: "keyboard" plus the
// functions that make a keyboard suspicious ("storage", "mtp", "tethering",
// "serial", "vendor") for danger, the network functions for info.
type Risk struct {
	Level   classify.RiskLevel `json:"level"`
	Reasons []string           `json:"reasons"`
}

// ModeRow is one row of a device's mode table.
type ModeRow struct {
	Ref        string   `json:"ref"`
	Label      string   `json:"label"`
	Icon       string   `json:"icon"`
	ProductID  string   `json:"productId"`
	Decision   Decision `json:"decision"`
	RuleID     RuleID   `json:"ruleId"` // the deciding rule, 0 for none
	InUse      bool     `json:"inUse"`
	CanSetRule bool     `json:"canSetRule"`
}

// Decision is what happens to a mode when it is plugged in.
type Decision string

// Mode decisions.
const (
	DecisionAlwaysAllowed Decision = "always-allowed"
	DecisionAlwaysBlocked Decision = "always-blocked"
	DecisionAllowedOnce   Decision = "allowed-once"
	DecisionAsks          Decision = "asks"
	DecisionCustom        Decision = "custom"
)

// RuleRef names a rule and its target.
type RuleRef struct {
	ID     RuleID      `json:"id"`
	Target rule.Target `json:"target"`
}

// CustomRule is a rule listed with its raw USBGuard text.
type CustomRule struct {
	ID   RuleID `json:"id"`
	Text string `json:"text"`
}

// ActivityEntry is one line of the activity log.
type ActivityEntry struct {
	At   int64        `json:"at"` // Unix seconds
	Key  Key          `json:"key"`
	Kind ActivityKind `json:"kind"`
	Text string       `json:"text"`
}

// ActivityKind is the kind of an activity entry.
type ActivityKind string

// Activity kinds.
const (
	ActivityConnected    ActivityKind = "connected"
	ActivityUnplugged    ActivityKind = "unplugged"
	ActivityModeSwitched ActivityKind = "mode-switched"
	ActivityAllowed      ActivityKind = "allowed"
	ActivityBlocked      ActivityKind = "blocked"
	ActivityRuleRemoved  ActivityKind = "rule-removed"
	ActivityUsbGuardDown ActivityKind = "usbguard-down"
	ActivityUsbGuardUp   ActivityKind = "usbguard-up"
)

// Result is a finished command.
type Result struct {
	Request   RequestID `json:"request"`
	OK        bool      `json:"ok"`
	Cancelled bool      `json:"cancelled"`
	Message   string    `json:"message"`
	At        int64     `json:"at"` // Unix seconds
	Undoable  bool      `json:"undoable"`
	Steps     int       `json:"steps"` // the calls it was planned as
	Done      int       `json:"done"`  // how many of them completed
}

// Busy is the command waiting for a password.
type Busy struct {
	Request RequestID `json:"request"`
	Step    int       `json:"step"`
	Steps   int       `json:"steps"`
}

// Outcome says why a prompt ended.
type Outcome struct {
	Key      Key         `json:"key"`
	DeviceID DeviceID    `json:"deviceId"`
	Kind     OutcomeKind `json:"kind"`
	How      OutcomeHow  `json:"how"`
	Mode     string      `json:"mode"`
	Request  RequestID   `json:"request"`
	At       int64       `json:"at"` // Unix seconds
}

// OutcomeKind is why a prompt ended.
type OutcomeKind string

// Outcome kinds.
const (
	OutcomeAnswered          OutcomeKind = "answered"
	OutcomeResolvedElsewhere OutcomeKind = "resolved-elsewhere"
	OutcomeModeSwitched      OutcomeKind = "mode-switched"
	OutcomeUnplugged         OutcomeKind = "unplugged"
)

// OutcomeHow details an outcome: the answer for answered, the new state for
// resolved-elsewhere, the new mode's decision for mode-switched, empty for
// unplugged.
type OutcomeHow string

// Outcome details.
const (
	HowAlwaysAllowed OutcomeHow = "always-allowed"
	HowAllowedOnce   OutcomeHow = "allowed-once"
	HowAlwaysBlocked OutcomeHow = "always-blocked"
	HowDeviceAllowed OutcomeHow = "device-allowed"
	HowDeviceBlocked OutcomeHow = "device-blocked"
	HowKeptBlocked   OutcomeHow = "kept-blocked"
	HowAllowed       OutcomeHow = "allowed"
	HowBlocked       OutcomeHow = "blocked"
	HowNone          OutcomeHow = ""
)

// Snapshot builds the state the widget renders. While USBGuard is down no
// devices are listed (and there are no prompts). now is accepted for the
// time-dependent parts later tasks add; everything that expires does so by
// a timer, so that Seq changes with it.
func (m *Machine) Snapshot(_ time.Time) Snapshot {
	s := Snapshot{
		Schema: SchemaVersion, Seq: m.seq, UsbGuard: ServiceDown,
		Prompts: m.snapshotPrompts(), Devices: []PhysicalDevice{}, Activity: m.recentActivity(),
		Results: m.snapshotResults(), Busy: m.busy(), Outcomes: m.recentOutcomes(),
	}

	if m.service == serviceUp {
		s.UsbGuard = ServiceUp
		s.Devices = m.physicalDevices()
	}

	return s
}

// card gathers what makes up one physical device.
type card struct {
	key     Key
	present *device
	gone    *device // unplugged, its prompt lingering
	hist    *histDevice
	rules   []*ruleEntry // in USBGuard's order
}

// physicalDevices lists connected devices (by connection time) and then the
// not-connected devices that have a rule or a lingering prompt (most recently
// seen first, then by name). Remembered devices without either are not listed.
func (m *Machine) physicalDevices() []PhysicalDevice {
	// Every card comes from a present device, a removal or a rule (the three
	// loops below), so most bounds them: one allocation for all, and a map
	// that does not grow. byKey holds indexes, not pointers, and get's
	// pointer is used before the next get, so an append that moved the cards
	// would still leave every card where its index says.
	most := len(m.devices) + len(m.removals) + len(m.rules)
	cards := make([]card, 0, most)

	byKey := make(map[Key]int, most)
	get := func(k Key) *card {
		i, ok := byKey[k]
		if !ok {
			i = len(cards)
			byKey[k] = i
			cards = append(cards, card{key: k, hist: m.hist.byKey[k]})
		}

		return &cards[i]
	}

	present := m.presentDevices()
	for _, d := range present {
		get(d.key).present = d
	}

	for _, r := range m.removals {
		if r.prompt != nil {
			get(r.prompt.key).gone = r.dev
		}
	}

	byHash := m.hashKeys(present)

	for i := range m.rules {
		if e := &m.rules[i]; e.kind != rule.KindController {
			c := get(e.ruleKey(byHash))
			c.rules = append(c.rules, e)
		}
	}

	out := make([]PhysicalDevice, 0, len(cards))
	for i := range cards {
		out = append(out, m.physical(&cards[i]))
	}

	lastSeen := func(k Key) int64 {
		if h := m.hist.byKey[k]; h != nil {
			return h.lastSeen
		}

		return 0
	}

	slices.SortStableFunc(out[len(present):], func(a, b PhysicalDevice) int {
		return cmp.Or(cmp.Compare(lastSeen(b.Key), lastSeen(a.Key)),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Key, b.Key))
	})

	return out
}

// hashKeys maps mode hashes to the device they belong to, present devices
// first, so that rules without a serial find their card.
func (m *Machine) hashKeys(present []*device) map[string]Key {
	n := len(present)
	for _, d := range m.hist.devices {
		n += len(d.modes)
	}

	byHash := make(map[string]Key, n)

	for _, d := range m.hist.devices {
		for _, md := range d.modes {
			byHash[md.hash] = d.key
		}
	}

	for _, d := range present {
		byHash[d.hash] = d.key
	}

	return byHash
}

func (m *Machine) physical(c *card) PhysicalDevice {
	srcs := modeSources(c)
	p := PhysicalDevice{Key: c.key, Modes: make([]ModeRow, 0, len(srcs)), CustomRules: []CustomRule{}}
	identify(&p, c)

	used := make(map[RuleID]bool)
	classes := make([]classify.Mode, 0, 4)

	for _, src := range srcs {
		row := m.modeRow(src, c.present)
		p.Modes = append(p.Modes, row)
		classes = append(classes, src.mode)
		used[row.RuleID] = true
	}

	for _, e := range c.rules {
		switch {
		case p.DeviceRule == nil && e.kind == rule.KindDevice && deref(e.parsed.Serial) != "":
			p.DeviceRule = &RuleRef{ID: e.id, Target: e.parsed.Target}
		case !used[e.id]:
			p.CustomRules = append(p.CustomRules, CustomRule{ID: e.id, Text: e.raw})
		}
	}

	p.Icon = classify.DeviceIcon(p.Name, classes)

	if d := c.present; d != nil {
		p.Connected = &ConnectedDevice{
			ID: d.id, ProductID: d.productID, Port: d.port, State: StateBlocked,
			GovernedBy: m.governedBy(d), ModeRef: d.modeRef(), ConnectedAt: d.connectedAt,
			Risk: riskOf(d.mode), Busy: m.busyDevice(d.id), CanAllowDevice: rule.CheckWholeDeviceAllow(d.parsed) == nil, RuleText: d.raw,
		}

		if d.allowed() {
			p.Connected.State = StateAllowed
		}

		if pm := d.previous; pm != nil {
			previous := *pm
			p.Connected.PreviousMode = &previous
		}
	}

	return p
}

// identify fills in name, vendor, serial and the built-in flag: from the
// present (or just unplugged) device, else from history, with the gaps filled
// from the rules.
func identify(p *PhysicalDevice, c *card) {
	d := c.present
	if d == nil {
		d = c.gone
	}

	if d != nil {
		p.Name, p.VendorID, p.Serial, p.Builtin = d.displayName(), d.vendorID, d.serial, d.builtin

		return
	}

	if h := c.hist; h != nil {
		p.Name, p.VendorID, p.Serial = h.name, h.vendorID, h.serial
	}

	for _, e := range c.rules {
		r := e.parsed
		if p.VendorID == "" && r.ID != nil && r.ID.Vendor != anyField {
			p.VendorID = r.ID.Vendor
		}

		if p.Serial == "" {
			p.Serial = deref(r.Serial)
		}

		p.Builtin = p.Builtin || isBuiltin(deref(r.ConnectType))
	}

	if p.Name == "" {
		p.Name = ruleName(c.rules)
	}
}

// ruleName names a device known only from its rules: a rule's name, else its
// vendor:product, else "Custom rule <id>".
func ruleName(rs []*ruleEntry) string {
	for _, e := range rs {
		if n := deref(e.parsed.Name); n != "" {
			return n
		}
	}

	for _, e := range rs {
		if id := e.parsed.ID; id != nil {
			return id.Vendor + ":" + id.Product
		}
	}

	return "Custom rule " + strconv.FormatUint(uint64(rs[0].id), 10)
}

// modeSource is one mode of a card and the device description to decide it by.
type modeSource struct {
	ref, productID, label string
	mode                  classify.Mode
	dev                   rule.Rule
	known                 bool      // dev describes the mode
	hist                  *histMode // nil when not remembered
	inUse                 bool
}

// modeSources lists a card's modes: remembered ones in the order first seen,
// then the connected mode if new, then modes known only from mode rules.
func modeSources(c *card) []modeSource {
	var out []modeSource

	seen := make(map[string]bool)

	if h := c.hist; h != nil {
		for _, hm := range h.modes {
			seen[hm.hash] = true
			src := modeSource{ref: hm.ref, productID: hm.productID, label: hm.label, mode: hm.mode, dev: hm.dev, known: hm.ok, hist: hm}

			if d := c.present; d != nil && d.hash == hm.hash {
				src.label, src.mode, src.dev, src.known, src.inUse = d.mode.Label, d.mode, d.parsed, true, true
			}

			out = append(out, src)
		}
	}

	if d := c.present; d != nil && !seen[d.hash] {
		seen[d.hash] = true
		out = append(out, modeSource{ref: d.modeRef(), productID: d.productID, label: d.mode.Label, mode: d.mode, dev: d.parsed, known: true, inUse: true})
	}

	for _, e := range c.rules {
		h := deref(e.parsed.Hash)
		if e.kind != rule.KindMode || seen[h] {
			continue
		}

		seen[h] = true
		md := classify.Classify(interfaces(e.parsed))
		out = append(out, modeSource{
			ref: modeRef(e.parsed.ID.Vendor, e.parsed.ID.Product, h), productID: e.parsed.ID.Product,
			label: md.Label, mode: md, dev: e.parsed, known: true,
		})
	}

	return out
}

func (m *Machine) modeRow(src modeSource, present *device) ModeRow {
	row := ModeRow{Ref: src.ref, Label: src.label, Icon: src.mode.Icon, ProductID: src.productID, Decision: DecisionAsks, InUse: src.inUse}

	if src.known {
		row.Decision, row.RuleID = m.decide(src.dev, src.inUse && present.allowed())
	}

	row.CanSetRule = src.hist != nil && src.hist.ok && (row.Decision == DecisionAsks || row.Decision == DecisionAllowedOnce)

	return row
}

// Reason tokens of Risk.
var (
	dangerTokens = map[classify.Function]string{ //nolint:gochecknoglobals // read-only table
		classify.FuncStorage: "storage", classify.FuncMTP: "mtp", classify.FuncTethering: "tethering",
		classify.FuncSerial: "serial", classify.FuncVendor: "vendor", classify.FuncADB: "vendor",
	}
	infoTokens = map[classify.Function]string{ //nolint:gochecknoglobals // read-only table
		classify.FuncTethering: "tethering", classify.FuncSerial: "serial",
	}
)

const reasonKeyboard = "keyboard"

// riskOf turns a mode's risk into the snapshot's reason tokens.
func riskOf(md classify.Mode) Risk {
	r := Risk{Level: md.Risk.Level, Reasons: []string{}}

	switch md.Risk.Level {
	case classify.RiskDanger:
		r.Reasons = append(tokens(r.Reasons, md.Functions, dangerTokens), reasonKeyboard)
	case classify.RiskCaution:
		r.Reasons = append(r.Reasons, reasonKeyboard)
	case classify.RiskInfo:
		r.Reasons = tokens(r.Reasons, md.Functions, infoTokens)
	case classify.RiskNone:
	}

	return r
}

func tokens(out []string, fs []classify.Function, table map[classify.Function]string) []string {
	for _, f := range fs {
		if t, ok := table[f]; ok && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}

	return out
}
