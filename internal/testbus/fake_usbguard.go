// SPDX-License-Identifier: GPL-2.0-or-later

package testbus

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
)

// USBGuard constants (design section 3).
const (
	TargetAllow  uint32 = 0
	TargetBlock  uint32 = 1
	TargetReject uint32 = 2

	EventPresent uint32 = 0
	EventInsert  uint32 = 1
	EventUpdate  uint32 = 2
	EventRemove  uint32 = 3

	RootID     uint32 = 0
	LastID     uint32 = 4294967293
	ImplicitID uint32 = 4294967294
)

const (
	usbguardName   = "org.usbguard1"
	devicesPath    = dbus.ObjectPath("/org/usbguard1/Devices")
	policyPath     = dbus.ObjectPath("/org/usbguard1/Policy")
	devicesIface   = "org.usbguard.Devices1"
	policyIface    = "org.usbguard.Policy1"
	errInvalidArgs = "org.freedesktop.DBus.Error.InvalidArgs"
	errFailed      = "org.freedesktop.DBus.Error.Failed"
)

var (
	targetWords = []string{"allow", "block", "reject"}
	hashRe      = regexp.MustCompile(`(?:^|\s)hash\s+"([^"]*)"`)
	tokenRe     = regexp.MustCompile(`"[^"]*"|\{[^}]*\}|\S+`)
	attrKeys    = []string{"id", "serial", "name", "hash", "parent-hash", "via-port", "with-interface", "with-connect-type"}
)

// Device is a device the fake currently has attached.
type Device struct {
	ID     uint32
	Target uint32
	// Rule is the device rule text with the current target as its first word.
	Rule string
}

// Rule is one policy rule.
type Rule struct {
	ID   uint32
	Text string
}

type scriptedError struct{ name, msg string }

// FakeUsbGuard mimics the USBGuard D-Bus daemon: Devices1 and Policy1 with
// the same signatures, signals and id constants.
//
// Approximation: USBGuard evaluates full rule conditions; the fake decides
// that a policy rule "matches" a device when the device's hash attribute
// appears in the rule text as `hash "<value>"`. A device without a hash
// matches nothing. This drives both the target chosen on Insert and the
// applyDevicePolicy(permanent=true) upsert (rewrite the single matching
// rule, append when none match, fail with "Cannot upsert; multiple matching
// rules" when several match). Existing devices are not re-evaluated when
// the policy changes, as in USBGuard.
type FakeUsbGuard struct {
	mu         sync.Mutex
	tb         testing.TB
	conn       *dbus.Conn
	devices    []Device
	rules      []Rule
	nextDevice uint32
	nextRule   uint32
	failures   map[string][]scriptedError
}

// NewFakeUsbGuard owns org.usbguard1 on the bus at addr and exports
// /org/usbguard1/Devices and /org/usbguard1/Policy.
func NewFakeUsbGuard(tb testing.TB, addr string) *FakeUsbGuard {
	tb.Helper()

	f := &FakeUsbGuard{
		tb:         tb,
		conn:       Connect(tb, addr),
		nextDevice: 1,
		nextRule:   1,
		failures:   map[string][]scriptedError{},
	}

	err := f.conn.ExportMethodTable(map[string]any{
		"listDevices":       f.listDevices,
		"applyDevicePolicy": f.applyDevicePolicy,
	}, devicesPath, devicesIface)
	if err != nil {
		tb.Fatalf("testbus: export devices: %v", err)
	}

	err = f.conn.ExportMethodTable(map[string]any{
		"listRules":  f.listRules,
		"appendRule": f.appendRule,
		"removeRule": f.removeRule,
	}, policyPath, policyIface)
	if err != nil {
		tb.Fatalf("testbus: export policy: %v", err)
	}

	ownName(tb, f.conn, usbguardName)

	return f
}

// Stop releases the bus name and closes the connection; later calls to
// org.usbguard1 fail as they do when the daemon is down. Idempotent.
func (f *FakeUsbGuard) Stop() {
	_, _ = f.conn.ReleaseName(usbguardName)
	_ = f.conn.Close()
}

// FailNext makes the next call of method (listDevices, applyDevicePolicy,
// listRules, appendRule or removeRule) fail with the given D-Bus error.
// Several calls queue up in order.
func (f *FakeUsbGuard) FailNext(method, errName, msg string) {
	f.tb.Helper()

	switch method {
	case "listDevices", "applyDevicePolicy", "listRules", "appendRule", "removeRule":
	default:
		f.tb.Fatalf("testbus: FailNext: unknown method %q", method)
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.failures[method] = append(f.failures[method], scriptedError{errName, msg})
}

// AddRule appends a policy rule without going through D-Bus and returns its
// id. It emits no signal, like USBGuard's policy file loading.
func (f *FakeUsbGuard) AddRule(text string) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()

	id := f.nextRule
	f.nextRule++
	f.rules = append(f.rules, Rule{ID: id, Text: text})

	return id
}

// Rules returns the policy in evaluation order.
func (f *FakeUsbGuard) Rules() []Rule {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.rules)
}

// Devices returns the attached devices.
func (f *FakeUsbGuard) Devices() []Device {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.devices)
}

// Insert plugs in a device described by a device rule such as
// `allow id 1234:5678 serial "S1" name "Gadget" hash "H1"` (the leading
// target word is ignored; the fake picks the target from the policy). It
// emits DevicePresenceChanged(Insert) and then DevicePolicyApplied with the
// matching rule id, or ImplicitID (target Block) when no rule matches.
func (f *FakeUsbGuard) Insert(rule string) uint32 {
	f.mu.Lock()

	id := f.nextDevice
	f.nextDevice++
	target, ruleID := TargetBlock, ImplicitID

	if hash := hashOf(rule); hash != "" {
		for _, r := range f.rules {
			if hashOf(r.Text) == hash {
				target, ruleID = targetOf(r.Text), r.ID

				break
			}
		}
	}

	text := withTarget(rule, target)
	f.devices = append(f.devices, Device{ID: id, Target: target, Rule: text})
	attrs := attributes(text)

	f.emit(devicesIface+".DevicePresenceChanged", id, EventInsert, target, text, attrs)
	f.emit(devicesIface+".DevicePolicyApplied", id, target, text, ruleID, attrs)
	f.mu.Unlock()

	return id
}

// Remove unplugs device id, emitting DevicePresenceChanged(Remove). Unknown
// ids are ignored.
func (f *FakeUsbGuard) Remove(id uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()

	i := f.deviceIndex(id)
	if i < 0 {
		return
	}

	d := f.devices[i]
	f.devices = slices.Delete(f.devices, i, i+1)
	f.emit(devicesIface+".DevicePresenceChanged", id, EventRemove, d.Target, d.Rule, attributes(d.Rule))
}

// Apply is what applyDevicePolicy does, callable directly from a test: it
// retargets device id, upserts a rule when permanent, and emits
// DevicePolicyChanged. It returns the rule id (ImplicitID when not
// permanent).
func (f *FakeUsbGuard) Apply(id, target uint32, permanent bool) (uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	ruleID, derr := f.apply(id, target, permanent)
	if derr != nil {
		return 0, derr
	}

	return ruleID, nil
}

func (f *FakeUsbGuard) apply(id, target uint32, permanent bool) (uint32, *dbus.Error) {
	i := f.deviceIndex(id)
	if i < 0 {
		return 0, dbus.NewError(errInvalidArgs, []any{fmt.Sprintf("device %d not found", id)})
	}

	if target > TargetReject {
		return 0, dbus.NewError(errInvalidArgs, []any{"invalid target"})
	}

	d := f.devices[i]
	newRule := withTarget(d.Rule, target)
	ruleID := ImplicitID

	if permanent {
		var derr *dbus.Error

		ruleID, derr = f.upsert(d.Rule, newRule)
		if derr != nil {
			return 0, derr
		}
	}

	f.devices[i] = Device{ID: id, Target: target, Rule: newRule}
	f.emit(devicesIface+".DevicePolicyChanged", id, d.Target, target, newRule, ruleID, attributes(newRule))

	return ruleID, nil
}

func (f *FakeUsbGuard) upsert(oldRule, newRule string) (uint32, *dbus.Error) {
	var matches []int

	if hash := hashOf(oldRule); hash != "" {
		for i, r := range f.rules {
			if hashOf(r.Text) == hash {
				matches = append(matches, i)
			}
		}
	}

	switch len(matches) {
	case 0:
		id := f.nextRule
		f.nextRule++
		f.rules = append(f.rules, Rule{ID: id, Text: newRule})

		return id, nil
	case 1:
		f.rules[matches[0]].Text = newRule

		return f.rules[matches[0]].ID, nil
	default:
		return 0, dbus.NewError(errFailed, []any{"Cannot upsert; multiple matching rules"})
	}
}

// emit sends a signal; the caller holds f.mu so signals keep their order.
func (f *FakeUsbGuard) emit(name string, args ...any) {
	_ = f.conn.Emit(devicesPath, name, args...)
}

func (f *FakeUsbGuard) deviceIndex(id uint32) int {
	return slices.IndexFunc(f.devices, func(d Device) bool { return d.ID == id })
}

// scripted pops the next scripted failure for method; the caller holds f.mu.
func (f *FakeUsbGuard) scripted(method string) *dbus.Error {
	queue := f.failures[method]
	if len(queue) == 0 {
		return nil
	}

	f.failures[method] = queue[1:]

	return dbus.NewError(queue[0].name, []any{queue[0].msg})
}

type idText struct {
	ID   uint32
	Text string
}

// listDevices supports the USBGuard queries "match" (or empty: all devices)
// and "allow", "block", "reject" (devices with that target); anything else is
// an InvalidArgs error rather than a silent "all".
func (f *FakeUsbGuard) listDevices(query string) ([]idText, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if derr := f.scripted("listDevices"); derr != nil {
		return nil, derr
	}

	want, filtered := uint32(0), true

	switch query {
	case "", "match":
		filtered = false
	case "allow":
		want = TargetAllow
	case "block":
		want = TargetBlock
	case "reject":
		want = TargetReject
	default:
		return nil, dbus.NewError(errInvalidArgs, []any{fmt.Sprintf("unsupported query %q", query)})
	}

	out := make([]idText, 0, len(f.devices))

	for _, d := range f.devices {
		if filtered && d.Target != want {
			continue
		}

		out = append(out, idText{ID: d.ID, Text: d.Rule})
	}

	return out, nil
}

func (f *FakeUsbGuard) applyDevicePolicy(id, target uint32, permanent bool) (uint32, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if derr := f.scripted("applyDevicePolicy"); derr != nil {
		return 0, derr
	}

	return f.apply(id, target, permanent)
}

// listRules returns every rule for an empty label, otherwise only the rules
// carrying a `label "<label>"` attribute with that value.
func (f *FakeUsbGuard) listRules(label string) ([]idText, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if derr := f.scripted("listRules"); derr != nil {
		return nil, derr
	}

	out := make([]idText, 0, len(f.rules))

	for _, r := range f.rules {
		if label != "" && !strings.Contains(r.Text, `label "`+label+`"`) {
			continue
		}

		out = append(out, idText(r))
	}

	return out, nil
}

// appendRule places the rule first for RootID, last for LastID, otherwise
// right after rule parent; an unknown parent is an error. The temporary flag
// is accepted and ignored.
func (f *FakeUsbGuard) appendRule(text string, parent uint32, _ bool) (uint32, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if derr := f.scripted("appendRule"); derr != nil {
		return 0, derr
	}

	at := len(f.rules)

	switch parent {
	case RootID:
		at = 0
	case LastID:
	default:
		i := slices.IndexFunc(f.rules, func(r Rule) bool { return r.ID == parent })
		if i < 0 {
			return 0, dbus.NewError(errInvalidArgs, []any{fmt.Sprintf("parent rule %d not found", parent)})
		}

		at = i + 1
	}

	id := f.nextRule
	f.nextRule++
	f.rules = slices.Insert(f.rules, at, Rule{ID: id, Text: text})

	return id, nil
}

func (f *FakeUsbGuard) removeRule(id uint32) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if derr := f.scripted("removeRule"); derr != nil {
		return derr
	}

	i := slices.IndexFunc(f.rules, func(r Rule) bool { return r.ID == id })
	if i < 0 {
		return dbus.NewError(errInvalidArgs, []any{fmt.Sprintf("rule %d not found", id)})
	}

	f.rules = slices.Delete(f.rules, i, i+1)

	return nil
}

func hashOf(rule string) string {
	m := hashRe.FindStringSubmatch(rule)
	if m == nil {
		return ""
	}

	return m[1]
}

func targetOf(rule string) uint32 {
	first, _, _ := strings.Cut(strings.TrimSpace(rule), " ")

	if i := slices.Index(targetWords, first); i >= 0 {
		return uint32(i) //nolint:gosec // index of a 3-element slice
	}

	return TargetBlock
}

// withTarget returns rule with its leading target word set to target,
// adding one when the text has none.
func withTarget(rule string, target uint32) string {
	rule = strings.TrimSpace(rule)
	first, rest, _ := strings.Cut(rule, " ")

	if slices.Contains(targetWords, first) {
		rule = rest
	}

	return targetWords[target] + " " + rule
}

// attributes extracts the key/value pairs of a device rule the way USBGuard
// reports them in signals (values unquoted).
func attributes(rule string) map[string]string {
	out := map[string]string{}
	tokens := tokenRe.FindAllString(rule, -1)

	for i := 0; i+1 < len(tokens); i++ {
		if !slices.Contains(attrKeys, tokens[i]) {
			continue
		}

		v := tokens[i+1]
		v = strings.Trim(v, `"`)
		v = strings.TrimSpace(strings.Trim(v, "{}"))
		out[tokens[i]] = v
		i++
	}

	return out
}
