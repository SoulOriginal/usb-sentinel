// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"testing"
	"time"
	"usbsentinel/internal/rule"
)

const (
	soakEvents  = 100_000
	soakDevices = 200
	soakBudget  = 2 * time.Second
)

// soakModes are the three modes every soak device switches between.
var soakModes = [...]struct{ pid, ifaces string }{
	{"0001", "{ 08:06:50 }"},
	{"0002", "{ 03:01:01 03:00:00 }"},
	{"0003", "{ 02:0d:00 0a:00:01 }"},
}

type soakPresent struct{ dev, mode int }

type soakRuleKey struct {
	dev, mode int
	target    string
}

// soak drives a Machine with random events and tracks what the shell would
// know: present devices, the outstanding step, scheduled timers, posted
// notifications and the notification server's owner.
type soak struct {
	t       *testing.T
	rng     *rand.Rand
	m       *Machine
	now     time.Time
	n       int
	nextID  DeviceID
	present map[DeviceID]soakPresent
	step    *RunStep
	timers  map[uint64]time.Time
	pending []Notify
	posted  []uint32
	owner   string
	owners  int
	down    bool
	rules   map[soakRuleKey]string
	modes   []PhysicalDevice
}

func newSoak(t *testing.T, seed uint64) *soak {
	t.Helper()

	s := &soak{
		t: t, rng: rand.New(rand.NewPCG( //nolint:gosec // seeded test generator

			seed, seed^0x9e3779b97f4a7c15)),
		now: t0, nextID: 100, present: map[DeviceID]soakPresent{}, timers: map[uint64]time.Time{},
		owner: ":1.1", owners: 1, rules: map[soakRuleKey]string{},
	}
	s.m = New(DefaultConfig(), History{}, s.now)

	return s
}

func (s *soak) deviceRule(dev, mode int, target string) string {
	md := soakModes[mode]

	k := soakRuleKey{dev, mode, target}
	if r, ok := s.rules[k]; ok {
		return r
	}

	r := fmt.Sprintf(`%s id %04x:%s serial "SN%03d" name "Soak Device %d" hash "H%03d%d" parent-hash "PH" via-port "1-%d" with-interface %s with-connect-type "hotplug"`,
		target, 0x4000+dev%7, md.pid, dev, dev, dev, mode, dev%30+1, md.ifaces)
	s.rules[k] = r

	return r
}

// apply feeds one event and checks every invariant afterwards.
func (s *soak) apply(ev Event) {
	s.t.Helper()
	s.absorb(s.m.Handle(ev, s.now))
	s.check(ev)
}

func (s *soak) absorb(fx []Effect) {
	for _, e := range fx {
		switch e := e.(type) {
		case RunStep:
			if s.step != nil {
				s.t.Fatalf("event %d: RunStep for %d while step of %d is outstanding", s.n, e.Request, s.step.Request)
			}

			s.step = &e
		case ScheduleTimer:
			s.timers[e.Token] = s.now.Add(e.After)
		case CancelTimer:
			delete(s.timers, e.Token)
		case Notify:
			s.pending = append(s.pending, e)
		case CloseNotification:
			s.posted = append(s.posted, e.ID)
		}
	}
}

func (s *soak) check(ev Event) {
	s.t.Helper()

	if err := s.m.CheckInvariants(s.now); err != nil {
		s.t.Fatalf("event %d (%T %+v): %v", s.n, ev, ev, err)
	}

	if s.n%64 != 0 {
		return
	}

	snap := s.m.Snapshot(s.now)

	switch {
	case snap.Busy != nil && s.step == nil:
		s.t.Fatalf("event %d (%T): busy with no step outstanding", s.n, ev)
	case len(snap.Results) > 5, len(snap.Outcomes) > 10, len(snap.Activity) > 50:
		s.t.Fatalf("event %d: %d results, %d outcomes, %d activity", s.n, len(snap.Results), len(snap.Outcomes), len(snap.Activity))
	case len(snap.Prompts) > len(snap.Devices):
		s.t.Fatalf("event %d: %d prompts for %d devices", s.n, len(snap.Prompts), len(snap.Devices))
	}

	keys := map[Key]bool{}

	for _, p := range snap.Prompts {
		if keys[p.Key] {
			s.t.Fatalf("event %d: two prompts for %q", s.n, p.Key)
		}

		keys[p.Key] = true
	}

	if len(s.m.History().Devices) > 64 {
		s.t.Fatalf("event %d: history of %d devices", s.n, len(s.m.History().Devices))
	}

	for _, d := range s.m.History().Devices {
		if len(d.Modes) > 16 {
			s.t.Fatalf("event %d: %d modes in history", s.n, len(d.Modes))
		}
	}
}

func (s *soak) tick() {
	s.now = s.now.Add(time.Duration(1+s.rng.IntN(5)) * time.Millisecond)
	if s.rng.IntN(50) == 0 {
		s.now = s.now.Add(time.Duration(s.rng.IntN(90)) * time.Second)
	}
}

// fireDue fires the timers that are due, earliest first.
func (s *soak) fireDue() bool {
	var due []uint64

	for tok, at := range s.timers {
		if !at.After(s.now) {
			due = append(due, tok)
		}
	}

	if len(due) == 0 {
		return false
	}

	sort.Slice(due, func(i, j int) bool {
		return s.timers[due[i]].Before(s.timers[due[j]]) || (s.timers[due[i]].Equal(s.timers[due[j]]) && due[i] < due[j])
	})
	tok := due[0]
	delete(s.timers, tok)
	s.apply(TimerFired{Token: tok})

	return true
}

func (s *soak) pickPresent() (DeviceID, soakPresent, bool) {
	if len(s.present) == 0 {
		return 0, soakPresent{}, false
	}

	ids := make([]DeviceID, 0, len(s.present))
	for id := range s.present {
		ids = append(ids, id)
	}

	slices.Sort(ids)
	id := ids[s.rng.IntN(len(ids))]

	return id, s.present[id], true
}

func (s *soak) insert(dev, mode int) {
	s.nextID++
	id := s.nextID
	target := [...]string{"block", "allow", "block"}[s.rng.IntN(3)]
	s.present[id] = soakPresent{dev, mode}
	s.apply(DeviceInserted{ID: id, Rule: s.deviceRule(dev, mode, target)})
}

func (s *soak) remove(id DeviceID) {
	delete(s.present, id)
	s.apply(DeviceRemoved{ID: id})
}

var soakErrors = [...]error{nil, nil, nil, ErrCancelled, ErrMultipleMatches, errors.New("boom"), fmt.Errorf("wrapped: %w", ErrCancelled)}

var soakKinds = [...]CommandKind{
	CmdAllowMode, CmdAllowOnce, CmdAllowDevice, CmdDismiss, CmdBlockNow, CmdBlockMode, CmdBlockDevice,
	CmdRemoveRule, CmdForgetDevice, CmdSetModeRule, CmdUndo, CmdStartUsbGuard, CmdRefresh,
}

func (s *soak) command() {
	c := Command{
		Kind: soakKinds[s.rng.IntN(len(soakKinds))], Rule: RuleID(u32(s.rng.IntN(12))), Request: RequestID(u32(s.rng.IntN(40))),
		Target: []rule.Target{rule.TargetAllow, rule.TargetBlock}[s.rng.IntN(2)], ModeRef: "x",
	}

	if id, _, ok := s.pickPresent(); ok && s.rng.IntN(5) > 0 {
		c.Device = id
	} else {
		c.Device = DeviceID(u32(s.rng.IntN(300)))
	}

	if dev := s.rng.IntN(soakDevices); true {
		c.Key = Key(fmt.Sprintf("%04x\x00SN%03d", 0x4000+dev%7, dev))
	}

	if s.rng.IntN(3) == 0 {
		if s.n%500 == 0 || s.modes == nil {
			s.modes = s.m.Snapshot(s.now).Devices
		}

		for _, d := range s.modes {
			if len(d.Modes) > 0 {
				c.ModeRef = d.Modes[s.rng.IntN(len(d.Modes))].Ref
				c.Key = d.Key

				break
			}
		}
	}

	_, fx, err := s.m.Submit(c, s.now)
	if err != nil && len(fx) != 0 {
		s.t.Fatalf("event %d: %v with effects %v", s.n, err, fx)
	}

	s.absorb(fx)
	s.check(nil)
}

// next performs one random event.
func (s *soak) next() { //nolint:gocyclo // one flat dispatch over the event kinds
	s.tick()

	if s.rng.IntN(4) == 0 && s.fireDue() {
		return
	}

	switch r := s.rng.IntN(100); {
	case r < 22 && !s.down:
		s.insert(s.rng.IntN(soakDevices), s.rng.IntN(len(soakModes)))
	case r < 36:
		if id, _, ok := s.pickPresent(); ok {
			s.remove(id)
		}
	case r < 46:
		// Mode flapping: the device returns in another mode 1-5 ms later.
		if id, p, ok := s.pickPresent(); ok && !s.down {
			s.remove(id)
			s.tick()
			s.insert(p.dev, (p.mode+1+s.rng.IntN(len(soakModes)-1))%len(soakModes))
		}
	case r < 54:
		if id, p, ok := s.pickPresent(); ok {
			target := [...]rule.Target{rule.TargetAllow, rule.TargetBlock, rule.TargetReject}[s.rng.IntN(3)]
			rid := RuleID(u32(s.rng.IntN(10)))
			text := s.deviceRule(p.dev, p.mode, "allow")

			if s.rng.IntN(2) == 0 {
				s.apply(PolicyApplied{ID: id, Target: target, Rule: text, RuleID: rid})
			} else {
				s.apply(PolicyChanged{ID: id, Old: rule.TargetBlock, New: target, Rule: text, RuleID: rid})
			}
		}
	case r < 57:
		s.down = true
		s.present = map[DeviceID]soakPresent{}
		s.apply(UsbGuardDown{})
	case r < 62:
		devs := make([]RawDevice, 0, len(s.present))
		for id, p := range s.present {
			devs = append(devs, RawDevice{ID: id, Rule: s.deviceRule(p.dev, p.mode, "block")})
		}

		sort.Slice(devs, func(i, j int) bool { return devs[i].ID < devs[j].ID })

		s.down = false
		s.apply(UsbGuardUp{Devices: devs, Rules: []RawRule{{ID: 1, Rule: `allow with-interface one-of { 03:*:* }`}}})
	case r < 72:
		s.command()
	case r < 84:
		if s.step != nil {
			st := s.step
			s.step = nil
			s.apply(StepFinished{Request: st.Request, Result: StepResult{RuleID: RuleID(u32(s.rng.IntN(20)))}, Err: soakErrors[s.rng.IntN(len(soakErrors))]})
		}
	case r < 90:
		if len(s.pending) > 0 {
			i := s.rng.IntN(len(s.pending))
			n := s.pending[i]
			s.pending = append(s.pending[:i], s.pending[i+1:]...)
			owner := s.owner
			id := u32(1 + s.rng.IntN(500))

			switch s.rng.IntN(8) {
			case 0:
				id = 0
			case 1:
				owner = ":stale"
			}

			s.apply(NotificationPosted{Key: n.Key, Token: n.Token, ID: id, Owner: owner})
		}
	case r < 92:
		s.owners++
		s.owner = fmt.Sprintf(":1.%d", s.owners)

		if s.rng.IntN(5) == 0 {
			s.apply(NotifierRestarted{Owner: ""})
		} else {
			s.apply(NotifierRestarted{Owner: s.owner})
		}
	case r < 94:
		s.apply(ViewAttached{Name: fmt.Sprintf(":2.%d", s.rng.IntN(3))})
	case r < 96:
		s.apply(ViewDetached{Name: fmt.Sprintf(":2.%d", s.rng.IntN(3))})
	case r < 98:
		if _, _, ok := s.pickPresent(); ok {
			s.apply(NotificationAction{ID: u32(1 + s.rng.IntN(500)), Action: [...]string{"allow-mode", "allow-once", "block", "default", "bogus"}[s.rng.IntN(5)]})
		}
	default:
		s.apply(NotificationClosed{ID: u32(1 + s.rng.IntN(500)), Reason: 2})
	}
}

// drain unplugs everything, finishes the outstanding step and fires every
// timer; then no timer may remain.
func (s *soak) drain() {
	s.t.Helper()

	for range 10000 {
		switch {
		case s.step != nil:
			st := s.step
			s.step = nil
			s.apply(StepFinished{Request: st.Request})
		case len(s.present) > 0:
			id, _, _ := s.pickPresent()
			s.remove(id)
		case len(s.timers) > 0:
			s.now = s.now.Add(time.Hour)
			s.fireDue()
		default:
			return
		}
	}

	s.t.Fatalf("drain did not settle: %d present, %d timers", len(s.present), len(s.timers))
}

func runSoak(t *testing.T, seed uint64) time.Duration {
	t.Helper()

	s := newSoak(t, seed)
	s.apply(UsbGuardUp{})

	start := time.Now()

	for s.n = 1; s.n <= soakEvents; s.n++ {
		s.next()
	}

	elapsed := time.Since(start)

	s.drain()

	if len(s.timers) != 0 {
		t.Fatalf("%d timers left after drain", len(s.timers))
	}

	return elapsed
}

// Not parallel: the wall-clock budget needs the CPU to itself.
func TestSoak100kEvents(t *testing.T) { //nolint:paralleltest // timing
	for seed := uint64(1); seed <= 5; seed++ {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			// CPU-bound loop; under machine load take the best of three.
			best := runSoak(t, seed)
			for try := 1; try < 3 && !raceEnabled && best >= soakBudget; try++ {
				best = min(best, runSoak(t, seed))
			}

			if !raceEnabled && best >= soakBudget {
				t.Fatalf("soak of %d events took %v (best of 3), budget %v", soakEvents, best, soakBudget)
			}
		})
	}
}

func u32(n int) uint32 { return uint32(n) } //nolint:gosec // small non-negative test values
