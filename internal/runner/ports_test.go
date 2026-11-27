// SPDX-License-Identifier: GPL-2.0-or-later

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"usbsentinel/internal/api"
	"usbsentinel/internal/core"
	"usbsentinel/internal/history"
	"usbsentinel/internal/notify"
	"usbsentinel/internal/systemd"
	"usbsentinel/internal/usbguard"

	"github.com/godbus/dbus/v5"
)

// The ports match the real adapters, and LogUsbGuard fits usbguard's hook.
var (
	_ UsbGuard     = (*usbguard.Client)(nil)
	_ Notifier     = (*notify.Client)(nil)
	_ Publisher    = (*api.Service)(nil)
	_ HistoryStore = (*history.Store)(nil)
	_ StartUnits   = func(ctx context.Context, units ...string) error {
		return systemd.StartUnits(ctx, (*dbus.Conn)(nil), units...)
	}
	_ = func(c *usbguard.Client, r *Runner) { c.Logf = r.LogUsbGuard }
)

// A fictional machine: one controller, a phone and a flash disk; USBGuard
// blocks both by its implicit policy.
const (
	hashPCI0 = "UGNpUm9vdDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA="
	hashUsb1 = "Zm9vYmFyYmF6cXV4MTIzNDU2Nzg5MGFiY2RlZmdoaWo="
	hashMTP  = "Ab12Cd34Ef56Gh78Ij90Kl12Mn34Op56Qr78St90Uv0="
	hashDisk = "Uv12Wx34Yz56Ab12Cd34Ef56Gh78Ij90Kl12Mn34Op0="

	devUsb1  = `allow id 1d6b:0002 serial "0000:00:14.0" name "xHCI Host Controller" hash "` + hashUsb1 + `" parent-hash "` + hashPCI0 + `" via-port "usb1" with-interface 09:00:00 with-connect-type ""`
	devPhone = `block id 1a2b:0001 serial "NP7EXAMPLE001" name "Nimbus Phone" hash "` + hashMTP + `" parent-hash "` + hashUsb1 + `" via-port "1-3" with-interface 06:01:01 with-connect-type "hotplug"`
	devDisk  = `block id 1234:5678 serial "FD1EXAMPLE001" name "USB Flash Disk" hash "` + hashDisk + `" parent-hash "` + hashUsb1 + `" via-port "1-4" with-interface 08:06:50 with-connect-type "hotplug"`
	ruleUsb1 = `allow id 1d6b:0002 serial "0000:00:14.0" name "xHCI Host Controller" hash "` + hashUsb1 + `" parent-hash "` + hashPCI0 + `" with-interface 09:00:00 with-connect-type ""`
	ruleDisk = `block id 1234:5678 serial "FD1EXAMPLE001" name "USB Flash Disk"`

	idPhone core.DeviceID = 27
	idDisk  core.DeviceID = 28

	keyPhone = core.Key("1a2b\x00NP7EXAMPLE001")
	keyDisk  = core.Key("1234\x00FD1EXAMPLE001")

	// The notification server's unique names before and after a restart.
	ownerA = ":1.7"
	ownerB = ":1.9"

	coalesce = 50 * time.Millisecond
)

func phone() core.RawDevice { return core.RawDevice{ID: idPhone, Rule: devPhone} }
func disk() core.RawDevice  { return core.RawDevice{ID: idDisk, Rule: devDisk} }
func rules() []core.RawRule { return []core.RawRule{{ID: 1, Rule: ruleUsb1}} }

// up is USBGuard's listing with the controller and devs.
func up(devs ...core.RawDevice) core.UsbGuardUp {
	return core.UsbGuardUp{Devices: append([]core.RawDevice{{ID: 1, Rule: devUsb1}}, devs...), Rules: rules()}
}

// errBoom is what a failing fake returns.
var errBoom = errors.New("boom")

// feed is a fake Watch stream: what the test sends on in reaches the runner;
// the stream closes when ctx ends, or when the test closes in (a lost
// connection), as the adapters' streams do.
type feed struct {
	in       chan core.Event
	watchErr error
	watched  func() // called when Watch starts
}

func (f *feed) Watch(ctx context.Context) (<-chan core.Event, error) {
	f.watched()

	if f.watchErr != nil {
		return nil, f.watchErr
	}

	out := make(chan core.Event)

	go func() {
		defer close(out)

		for {
			var ev core.Event

			select {
			case <-ctx.Done():
				return
			case e, ok := <-f.in:
				if !ok {
					return
				}

				ev = e
			}

			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()

	return out, nil
}

// fakeUsbGuard is the USBGuard adapter. With gate set, Run waits for a value
// on it; with listGate set, ListRules and Resync do.
type fakeUsbGuard struct {
	feed

	gate, listGate chan struct{}

	mu                       sync.Mutex
	calls                    []core.Call
	running, most            int
	runErr, listErr, syncErr error
	listed, synced           int
	listing                  []core.RawRule
	resynced                 core.Event
}

func (f *fakeUsbGuard) Run(ctx context.Context, call core.Call) (core.StepResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.running++
	f.most = max(f.most, f.running)
	runErr := f.runErr
	f.mu.Unlock()

	defer func() {
		f.mu.Lock()
		f.running--
		f.mu.Unlock()
	}()

	if err := waitGate(ctx, f.gate); err != nil {
		return core.StepResult{}, err
	}

	return core.StepResult{}, runErr
}

func (f *fakeUsbGuard) ListRules(ctx context.Context) ([]core.RawRule, error) {
	if err := waitGate(ctx, f.listGate); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.listed++

	return f.listing, f.listErr
}

func (f *fakeUsbGuard) Resync(ctx context.Context) (core.Event, error) {
	if err := waitGate(ctx, f.listGate); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.synced++

	return f.resynced, f.syncErr
}

func (f *fakeUsbGuard) runs() ([]core.Call, int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.calls), f.most
}

func (f *fakeUsbGuard) lists() (listed, synced int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.listed, f.synced
}

// waitGate waits for a value on gate (none when gate is nil) or for ctx.
func waitGate(ctx context.Context, gate chan struct{}) error {
	if gate == nil {
		return nil
	}

	select {
	case <-gate:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("fake: %w", ctx.Err())
	}
}

// fakeUnits is systemd.StartUnits.
type fakeUnits struct {
	mu      sync.Mutex
	started [][]string
	err     error
}

func (f *fakeUnits) start(_ context.Context, units ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.started = append(f.started, units)

	return f.err
}

func (f *fakeUnits) calls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.started)
}

// fakeNotifier is the notification server, owned by owner ("" while there
// is none). A replaced notification keeps its id; new ones count up from 1.
// A failed Notify names the owner it tried, as the adapter does. With gate
// set, Notify waits for a value on it; a hung call waits for its ctx.
type fakeNotifier struct {
	feed

	gate chan struct{}

	mu                    sync.Mutex
	owner                 string
	last                  uint32
	posts                 int
	closed                []uint32
	notifyErr, closeErr   error
	hangNotify, hangClose bool
}

func (f *fakeNotifier) Notify(ctx context.Context, replaces uint32, _ core.Notification) (uint32, string, error) {
	if err := waitGate(ctx, f.gate); err != nil {
		return 0, "", err
	}

	f.mu.Lock()
	f.posts++
	owner, hang, err := f.owner, f.hangNotify, f.notifyErr
	f.mu.Unlock()

	switch {
	case hang:
		<-ctx.Done()

		return 0, owner, fmt.Errorf("fake: %w", ctx.Err())
	case err != nil:
		return 0, owner, err
	case replaces != 0:
		return replaces, owner, nil
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.last++

	return f.last, owner, nil
}

func (f *fakeNotifier) Close(ctx context.Context, id uint32) error {
	f.mu.Lock()
	f.closed = append(f.closed, id)
	hang, err := f.hangClose, f.closeErr
	f.mu.Unlock()

	if hang {
		<-ctx.Done()

		return fmt.Errorf("fake: %w", ctx.Err())
	}

	return err
}

// change alters the server while the runner may be calling it.
func (f *fakeNotifier) change(fn func(f *fakeNotifier)) {
	f.mu.Lock()
	defer f.mu.Unlock()

	fn(f)
}

func (f *fakeNotifier) state() (posts int, closed []uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.posts, slices.Clone(f.closed)
}

// published is one SetSnapshot: when, and the snapshot fields tests read.
type published struct {
	at time.Duration
	snap
}

type snap struct {
	Seq      uint64 `json:"seq"`
	UsbGuard string `json:"usbguard"`
	Prompts  []struct {
		Key      string        `json:"key"`
		DeviceID core.DeviceID `json:"deviceId"`
	} `json:"prompts"`
}

func (s snap) prompts() []string {
	var keys []string
	for _, p := range s.Prompts {
		keys = append(keys, p.Key)
	}

	return keys
}

type finished struct {
	req core.RequestID
	ok  bool
	msg string
}

// signal is what a widget receives, in order: a snapshot (the property's
// text) or an AttentionRequested.
type signal struct {
	at        time.Duration
	snapshot  string
	attention core.Key
}

// fakePublisher is the session-bus service.
type fakePublisher struct {
	epoch    time.Time
	requests chan api.Request
	views    chan core.Event

	mu                    sync.Mutex
	snaps                 []published
	attention             []core.Key
	done                  []finished
	received              []signal
	attentionErr, doneErr error
}

func (f *fakePublisher) Requests() <-chan api.Request   { return f.requests }
func (f *fakePublisher) Attachments() <-chan core.Event { return f.views }

func (f *fakePublisher) SetSnapshot(text string) {
	var s snap
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		panic(err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.snaps = append(f.snaps, published{at: time.Since(f.epoch), snap: s})
	f.received = append(f.received, signal{at: time.Since(f.epoch), snapshot: text})
}

func (f *fakePublisher) EmitAttention(key core.Key) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.attention = append(f.attention, key)
	f.received = append(f.received, signal{at: time.Since(f.epoch), attention: key})

	return f.attentionErr
}

func (f *fakePublisher) EmitCommandFinished(req core.RequestID, ok bool, msg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.done = append(f.done, finished{req, ok, msg})

	return f.doneErr
}

func (f *fakePublisher) published() []published {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.snaps)
}

// last is the latest snapshot.
func (f *fakePublisher) last(t *testing.T) snap {
	t.Helper()

	all := f.published()
	if len(all) == 0 {
		t.Fatal("no snapshot published")
	}

	return all[len(all)-1].snap
}

// timeline is what a widget received so far.
func (f *fakePublisher) timeline() []signal {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.received)
}

func (f *fakePublisher) signals() ([]core.Key, []finished) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.attention), slices.Clone(f.done)
}

// fakeHistory is the history file.
type fakeHistory struct {
	epoch time.Time

	mu    sync.Mutex
	saves []saved
	err   error
}

type saved struct {
	at time.Duration
	h  core.History
}

func (f *fakeHistory) Save(h core.History) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.saves = append(f.saves, saved{time.Since(f.epoch), h})

	return f.err
}

func (f *fakeHistory) saved() []saved {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.saves)
}

// recorder is a slog handler that keeps every record as "LEVEL msg k=v …".
type recorder struct {
	mu    sync.Mutex
	lines []string
}

func (r *recorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	var b strings.Builder

	b.WriteString(rec.Level.String() + " " + rec.Message)
	rec.Attrs(func(a slog.Attr) bool {
		b.WriteString(" " + a.String())

		return true
	})

	r.mu.Lock()
	defer r.mu.Unlock()

	r.lines = append(r.lines, b.String())

	return nil
}

func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recorder) WithGroup(string) slog.Handler      { return r }

func (r *recorder) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.lines)
}

// rig is a runner on fakes inside a synctest bubble. Adjust the fakes (and
// the runner) between newRig and start.
type rig struct {
	t     *testing.T
	epoch time.Time
	ug    *fakeUsbGuard
	units *fakeUnits
	n     *fakeNotifier
	p     *fakePublisher
	h     *fakeHistory
	logs  *recorder
	r     *Runner

	cancel context.CancelFunc
	done   chan error

	mu      sync.Mutex
	watches []string // the streams in the order Run started them
}

func newRig(t *testing.T, cfg core.Config) *rig {
	t.Helper()

	now := time.Now()
	g := &rig{
		t:     t,
		epoch: now,
		ug:    &fakeUsbGuard{feed: feed{in: make(chan core.Event)}, listing: rules()},
		units: &fakeUnits{},
		n:     &fakeNotifier{feed: feed{in: make(chan core.Event)}, owner: ownerA},
		p:     &fakePublisher{epoch: now, requests: make(chan api.Request), views: make(chan core.Event)},
		h:     &fakeHistory{epoch: now},
		logs:  &recorder{},
	}
	g.ug.watched = func() { g.watching("usbguard") }
	g.n.watched = func() { g.watching("notifications") }
	g.r = New(cfg, core.New(cfg, core.History{}, now), g.ug, g.units.start, g.n, g.p, g.h, slog.New(g.logs))

	return g
}

func (g *rig) watching(stream string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.watches = append(g.watches, stream)
}

func (g *rig) watched() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	return slices.Clone(g.watches)
}

// start runs the runner and lets it settle.
func (g *rig) start() {
	ctx, cancel := context.WithCancel(g.t.Context())
	g.cancel, g.done = cancel, make(chan error, 1)

	go func() { g.done <- g.r.Run(ctx) }()

	synctest.Wait()
}

// stop cancels the runner and returns what Run returned.
func (g *rig) stop() error {
	g.cancel()

	return <-g.done
}

// usbguard sends events on the USBGuard stream, each handled before the next.
func (g *rig) usbguard(evs ...core.Event) {
	for _, ev := range evs {
		g.ug.in <- ev

		synctest.Wait()
	}
}

// notifier sends an event on the notification stream.
func (g *rig) notifier(ev core.Event) {
	g.n.in <- ev

	synctest.Wait()
}

// view sends an event on the Attachments stream.
func (g *rig) view(ev core.Event) {
	g.p.views <- ev

	synctest.Wait()
}

// submit calls a session API method and returns its reply.
func (g *rig) submit(c core.Command) api.Reply {
	g.t.Helper()

	reply := make(chan api.Reply, 1)
	g.p.requests <- api.Request{Cmd: c, Sender: ":1.42", Reply: reply}

	synctest.Wait()

	select {
	case r := <-reply:
		return r
	default:
		g.t.Fatalf("%s: no reply", c.Kind)

		return api.Reply{}
	}
}

// at is the time since the rig was made, on the bubble's clock.
func (g *rig) at() time.Duration { return time.Since(g.epoch) }

// advance lets d pass on the bubble's fake clock and lets everything due
// run.
func advance(d time.Duration) {
	<-time.After(d)
	synctest.Wait()
}
