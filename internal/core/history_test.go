// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"usbsentinel/internal/rule"
)

// stick is a fictional flash drive with serial number n, in mode p.
func stick(n, p int) string {
	return fmt.Sprintf(`allow id 5e6f:%04x serial "SER-%02d" name "Stick %02d" hash "U3RpY2s%02dU3RpY2s%04xU3RpY2tTdGljazAwMDA=" parent-hash "%s" via-port "2-%d" with-interface 08:06:50 with-connect-type "hotplug"`,
		p, n, n, n, p, hashUsb1, n%8+1)
}

func stickKey(n int) Key { return Key(fmt.Sprintf("5e6f\x00SER-%02d", n)) }

func histEntry(h History, key Key) (HistDevice, bool) {
	for _, d := range h.Devices {
		if d.Key == key {
			return d, true
		}
	}

	return HistDevice{}, false
}

func countEffects[T Effect](fx []Effect) int {
	n := 0

	for _, e := range fx {
		if _, ok := e.(T); ok {
			n++
		}
	}

	return n
}

func TestHistoryRecordsModesAndBounds(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name  string
		check func(t *testing.T)
	}{
		{"records modes with first and last seen", checkRecordsModes},
		{"controllers and built-ins are not stored", checkNoBuiltinsStored},
		{"65th device evicts the least recent", checkDeviceBound},
		{"17th mode evicts the least recent", checkModeBound},
		{"save only when history changes", checkSaveEffects},
		{"a limit of zero stores nothing", checkZeroLimits},
		{"survives a restart", checkReload},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.check(t)
		})
	}
}

func checkRecordsModes(t *testing.T) {
	t.Helper()

	h := started(t).History()

	d, ok := histEntry(h, keyPhone)
	if !ok || d.LastSeen != t0.Unix() || d.Name != "Nimbus Phone" || d.VendorID != "1a2b" || d.Serial != "NP7EXAMPLE001" || len(d.Modes) != 2 {
		t.Fatalf("phone history = %+v (found %v), want two modes seen until t0", d, ok)
	}

	dev, err := rule.Parse(devMTP)
	if err != nil {
		t.Fatal(err)
	}

	want := []HistMode{
		phoneHistory().Devices[0].Modes[0],
		{
			Ref: "1a2b:0001:Ab12Cd34", ProductID: "0001", Hash: hashMTP, Label: "File transfer (MTP/PTP)",
			DeviceRule: rule.PortlessRule(dev, dev.Target).String(), Port: "1-3", FirstSeen: t0.Unix(), LastSeen: t0.Unix(),
		},
	}

	if !reflect.DeepEqual(d.Modes, want) {
		t.Errorf("phone modes =\n%+v\nwant\n%+v", d.Modes, want)
	}

	// The blocked mode keeps its parent hash: the remembered device rule is
	// what rules are evaluated against, and an allow rule names the parent.
	if r, err := rule.Parse(d.Modes[1].DeviceRule); err != nil || r.ViaPort != nil || r.Target != rule.TargetBlock ||
		deref(r.ParentHash) != hashUsb1 {
		t.Errorf("device rule %q (%v), want the blocked mode without via-port, with its parent hash", d.Modes[1].DeviceRule, err)
	}

	if _, ok := histEntry(h, keyRecv); !ok {
		t.Errorf("receiver not recorded")
	}
}

func checkNoBuiltinsStored(t *testing.T) {
	t.Helper()

	for _, d := range started(t).History().Devices {
		if d.VendorID == "1d6b" || d.Key == keyCamera || d.Key == keyBT {
			t.Errorf("stored %q", d.Key)
		}
	}
}

func checkDeviceBound(t *testing.T) {
	t.Helper()

	m := upWith(t, History{}, nil, nil)
	for n := range 64 {
		m.Handle(DeviceInserted{ID: DeviceID(100 + n), Rule: stick(n, 1)}, at(n))
	}

	// stick 0 is seen again, so stick 1 is now the least recent
	m.Handle(DeviceRemoved{ID: 100}, at(64))
	m.Handle(DeviceInserted{ID: 200, Rule: stick(0, 1)}, at(64))

	if n := len(m.History().Devices); n != 64 {
		t.Fatalf("%d devices before the 65th, want 64", n)
	}

	m.Handle(DeviceInserted{ID: 201, Rule: stick(64, 1)}, at(65))
	mustHold(t, m, at(65))

	h := m.History()
	if len(h.Devices) != 64 {
		t.Errorf("%d devices, want 64", len(h.Devices))
	}

	for n, want := range map[int]bool{0: true, 1: false, 2: true, 64: true} {
		if _, ok := histEntry(h, stickKey(n)); ok != want {
			t.Errorf("stick %d stored = %v, want %v", n, ok, want)
		}
	}
}

func checkModeBound(t *testing.T) {
	t.Helper()

	m := upWith(t, History{}, nil, nil)
	id := DeviceID(300)
	seen := func(p, sec int) {
		id++
		m.Handle(DeviceInserted{ID: id, Rule: stick(7, p)}, at(sec))
		m.Handle(DeviceRemoved{ID: id}, at(sec))
	}

	for p := 1; p <= 16; p++ {
		seen(p, p)
	}

	seen(1, 17) // mode 1 again: mode 2 is now the least recent
	seen(17, 18)
	mustHold(t, m, at(18))

	d, _ := histEntry(m.History(), stickKey(7))

	var pids []string
	for _, md := range d.Modes {
		pids = append(pids, md.ProductID)
	}

	want := "0001 0003 0004 0005 0006 0007 0008 0009 000a 000b 000c 000d 000e 000f 0010 0011"
	if got := strings.Join(pids, " "); got != want {
		t.Errorf("modes %s, want %s", got, want)
	}

	if d.Modes[0].FirstSeen != at(1).Unix() || d.Modes[0].LastSeen != at(17).Unix() {
		t.Errorf("mode 0001 = %+v, want first seen t+1, last seen t+17", d.Modes[0])
	}
}

func checkSaveEffects(t *testing.T) {
	t.Helper()

	m := started(t)
	if fx := m.Handle(RulesListed{Rules: realRules()[:5]}, at(1)); hasEffect[SaveHistory](fx) {
		t.Errorf("rules listing saved history: %v", fx)
	}

	if fx := m.Handle(PolicyApplied{ID: 27, Target: rule.TargetAllow, RuleID: ImplicitID}, at(2)); hasEffect[SaveHistory](fx) {
		t.Errorf("policy event saved history: %v", fx)
	}

	if n := countEffects[SaveHistory](m.Handle(DeviceInserted{ID: 30, Rule: devMouse}, at(3))); n != 1 {
		t.Errorf("insert emitted %d SaveHistory, want 1", n)
	}
}

func checkZeroLimits(t *testing.T) {
	t.Helper()

	for _, c := range []struct {
		name string
		cfg  Config
	}{
		{"no devices", configWith(func(c *Config) { c.HistoryDevices = 0 })},
		{"no modes", configWith(func(c *Config) { c.HistoryModes = 0 })},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			m := New(c.cfg, phoneHistory(), t0)
			m.Handle(UsbGuardUp{Devices: realDevices(), Rules: realRules()}, t0)

			if h := m.History(); len(h.Devices) != 0 {
				t.Errorf("history = %+v, want empty", h)
			}
		})
	}
}

func checkReload(t *testing.T) {
	t.Helper()

	m := started(t)
	m.Handle(DeviceInserted{ID: 30, Rule: devMouse}, at(5))
	m.Handle(DeviceRemoved{ID: 30}, at(6))

	h := m.History()
	if got := New(DefaultConfig(), h, at(7)).History(); !reflect.DeepEqual(got, h) {
		t.Errorf("reloaded history =\n%+v\nwant\n%+v", got, h)
	}
}

func TestNewSanitizesHistory(t *testing.T) {
	t.Parallel()

	mode := func(p int, seen int64) HistMode {
		pid := fmt.Sprintf("%04x", p)

		return HistMode{
			Ref: "5e6f:" + pid + ":U3RpY2s0", ProductID: pid, Hash: "U3RpY2s01U3RpY2s" + pid + "U3RpY2tTdGljazAwMDA=", Label: "Storage",
			DeviceRule: strings.Replace(stick(1, p), ` via-port "2-2"`, "", 1), Port: "2-2", FirstSeen: seen, LastSeen: seen,
		}
	}
	with := func(md HistMode, f func(md *HistMode)) HistMode {
		f(&md)

		return md
	}
	builtin := with(mode(1, 5), func(md *HistMode) { md.DeviceRule = strings.Replace(md.DeviceRule, `"hotplug"`, `"hardwired"`, 1) })
	otherVendor := with(mode(1, 5), func(md *HistMode) { md.DeviceRule = strings.Replace(md.DeviceRule, "id 5e6f:", "id 7a7a:", 1) })
	stale := with(mode(1, 5), func(md *HistMode) { md.Ref, md.ProductID, md.Hash = "5e6f:ffff:old", "ffff", "old" })
	// a root hub (on its root port), and a Linux gadget that shares its vendor id
	rootHub := HistDevice{Key: "1d6b\x000000:03:00.0", VendorID: "1d6b", Modes: []HistMode{{
		Ref: "1d6b:0002:Zm9vYmFy", ProductID: "0002", Hash: hashUsb1, DeviceRule: ruleUsb1, Port: "usb1",
	}}}
	gadget := HistDevice{Key: "1d6b\x00GD1EXAMPLE001", VendorID: "1d6b", Modes: []HistMode{{
		Ref: "1d6b:0104:R2FkR2Fk", ProductID: "0104", Hash: hashGadget, Label: "Modem / serial port and storage",
		DeviceRule: strings.Replace(devGadget, ` via-port "1-4"`, "", 1), Port: "1-4",
	}}}
	dev := func(n int, seen int64, modes ...HistMode) HistDevice {
		return HistDevice{Key: stickKey(n), VendorID: "5e6f", LastSeen: seen, Modes: append([]HistMode{}, modes...)}
	}

	var many []HistDevice
	for n := range 70 {
		many = append(many, dev(n, int64(n), mode(1, int64(n))))
	}

	var modes []HistMode
	for p := 1; p <= 20; p++ {
		modes = append(modes, mode(p, int64(p)))
	}

	future, now := t0.Unix()+1000, t0.Unix()

	tests := []struct {
		name string
		in   []HistDevice
		want []HistDevice
	}{
		{"empty key dropped", []HistDevice{{Key: ""}}, []HistDevice{}},
		{"controller dropped", []HistDevice{rootHub}, []HistDevice{}},
		{"gadget kept", []HistDevice{gadget}, []HistDevice{gadget}},
		{"duplicate key keeps the first", []HistDevice{dev(1, 5), dev(1, 6)}, []HistDevice{dev(1, 5)}},
		{"duplicate mode hash keeps the first", []HistDevice{dev(1, 5, mode(1, 5), mode(1, 6))}, []HistDevice{dev(1, 5, mode(1, 5))}},
		{"too many devices keeps the most recent", many, many[6:]},
		{"too many modes keeps the most recent", []HistDevice{dev(1, 20, modes...)}, []HistDevice{dev(1, 20, modes[4:]...)}},
		{"times from the future are clamped", []HistDevice{dev(1, future, mode(1, future))}, []HistDevice{dev(1, now, mode(1, now))}},
		{"built-in device dropped", []HistDevice{dev(1, 5, builtin)}, []HistDevice{}},
		{"mode of another vendor dropped", []HistDevice{dev(1, 5, otherVendor, mode(2, 5))}, []HistDevice{dev(1, 5, mode(2, 5))}},
		{"ref, product and hash follow the device rule", []HistDevice{dev(1, 5, stale)}, []HistDevice{dev(1, 5, mode(1, 5))}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := New(DefaultConfig(), History{Devices: tt.in}, t0)
			mustHold(t, m, t0)

			if got := m.History().Devices; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("history =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}

	t.Run("unreadable device rule keeps the stored label", func(t *testing.T) {
		t.Parallel()

		bad := mode(1, 5)
		bad.DeviceRule = "allow id"
		bad.Label = "Storage (old)"

		h := History{Devices: []HistDevice{{Key: stickKey(1), Name: "Stick 01", VendorID: "5e6f", Serial: "SER-01", Modes: []HistMode{bad}}}}
		m := upWith(t, h, nil, []RawRule{{3, `block id 5e6f:* serial "SER-01"`}})
		d := findDevice(t, m.Snapshot(t0), stickKey(1))

		want := []ModeRow{{Ref: bad.Ref, Label: "Storage (old)", Icon: "plug", ProductID: "0001", Decision: DecisionAsks, CanSetRule: false}}
		if !reflect.DeepEqual(d.Modes, want) {
			t.Errorf("modes = %+v, want %+v", d.Modes, want)
		}
	})
}

func TestHistoryIsCopied(t *testing.T) {
	t.Parallel()

	in := phoneHistory()
	m := New(DefaultConfig(), in, t0)
	in.Devices[0].Modes[0].Label = "changed"
	in.Devices[0].Name = "changed"

	out := m.History()
	out.Devices[0].Modes[0].Label = "changed too"

	if got := m.History(); !reflect.DeepEqual(got, phoneHistory()) {
		t.Errorf("history = %+v, want the original", got)
	}
}

func TestRememberedModeFollowsLastPort(t *testing.T) {
	t.Parallel()

	on := func(port string) string {
		return strings.Replace(devTether, `via-port "1-3"`, `via-port "`+port+`"`, 1)
	}
	pinned := on("1-2") // a mode rule that names port 1-2, as generate-policy writes

	m := upWith(t, History{}, nil, []RawRule{{7, pinned}})

	for i, st := range []struct {
		port     string
		decision Decision
		ruleID   RuleID
	}{
		{"1-2", DecisionAlwaysAllowed, 7},
		{"1-3", DecisionAsks, 0},
		{"1-2", DecisionAlwaysAllowed, 7},
	} {
		id := DeviceID(40 + i)
		m.Handle(DeviceInserted{ID: id, Rule: on(st.port)}, at(2*i+1))
		m.Handle(DeviceRemoved{ID: id}, at(2*i+2))

		got := findMode(t, findDevice(t, m.Snapshot(at(2*i+2)), keyPhone), "1a2b:0002:Ef56Gh78")

		if got.Decision != st.decision || got.RuleID != st.ruleID {
			t.Errorf("last seen on %s: %s by %d, want %s by %d", st.port, got.Decision, got.RuleID, st.decision, st.ruleID)
		}

		if reloaded := upWith(t, m.History(), nil, []RawRule{{7, pinned}}); findMode(t, findDevice(t, reloaded.Snapshot(at(30)), keyPhone), got.Ref) != got {
			t.Errorf("last seen on %s: the reloaded history decides differently", st.port)
		}
	}
}

// Forget this mode takes one mode out of a device's history; Undo puts it
// back in its place, unless the device came back with it or is gone.
func TestHistoryForgetAndRestore(t *testing.T) {
	t.Parallel()

	tether := modeOf{key: keyPhone, ref: refTether}

	for _, tt := range []struct {
		name     string
		maxModes int
		between  func(h *history)
		want     bool
		refs     []string
	}{
		{"back in its place", 16, nil, true, []string{refTether, refMTP}},
		{"the device is no longer remembered", 16, func(h *history) { h.evictDevice() }, false, nil},
		{"plugged in with it since", 16, func(h *history) {
			h.byKey[keyPhone].modes = append(h.byKey[keyPhone].modes, &histMode{ref: refTether, hash: hashTether})
		}, false, []string{refMTP, refTether}},
		{"a full device makes room", 1, nil, true, []string{refTether}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHistory(phoneHistory(), 64, 16, t0.Unix())
			h.maxModes = tt.maxModes
			hd := h.byKey[keyPhone]
			hd.modes = append(hd.modes, &histMode{ref: refMTP, hash: hashMTP})

			f := h.forget(tether)
			if f == nil || f.at != 0 || h.modeByRef(tether) != nil {
				t.Fatalf("forget = %+v, want tethering out of the history", f)
			}

			if tt.between != nil {
				tt.between(&h)
			}

			if got := h.restore(f); got != tt.want {
				t.Errorf("restore = %v, want %v", got, tt.want)
			}

			var refs []string

			if hd := h.byKey[keyPhone]; hd != nil {
				for _, hm := range hd.modes {
					refs = append(refs, hm.ref)
				}
			}

			if !reflect.DeepEqual(refs, tt.refs) {
				t.Errorf("modes %v, want %v", refs, tt.refs)
			}
		})
	}

	h := newHistory(phoneHistory(), 64, 16, t0.Unix())
	if f := h.forget(modeOf{key: keyMouse, ref: refTether}); f != nil {
		t.Errorf("forget of an unknown device = %+v, want nil", f)
	}
}
