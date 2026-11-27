// SPDX-License-Identifier: GPL-2.0-or-later

package testbus

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// Monitor records every method call crossing the bus, header flags included,
// and when it arrived.
type Monitor struct {
	mu    sync.Mutex
	calls []*dbus.Message
	at    []time.Time // of each call in calls
	done  chan struct{}
}

// NewMonitor turns a fresh connection into a bus monitor and records method
// calls until the test ends.
func NewMonitor(tb testing.TB, addr string) *Monitor {
	tb.Helper()

	conn := Connect(tb, addr)
	m := &Monitor{done: make(chan struct{})}
	ch := make(chan *dbus.Message, 4096)
	stop := make(chan struct{})

	rules := []string{"type='method_call'"}
	if call := conn.BusObject().Call("org.freedesktop.DBus.Monitoring.BecomeMonitor", 0, rules, uint32(0)); call.Err != nil {
		tb.Fatalf("testbus: BecomeMonitor: %v", call.Err)
	}

	// Eavesdrop must come after BecomeMonitor: once set, it also swallows
	// the reply to our own call.
	conn.Eavesdrop(ch)

	go func() {
		defer close(m.done)

		for {
			var msg *dbus.Message

			select {
			case <-stop:
				return
			case got, ok := <-ch:
				if !ok {
					return
				}

				msg = got
			}

			at := time.Now()

			if msg.Type != dbus.TypeMethodCall {
				continue
			}

			m.mu.Lock()
			m.calls = append(m.calls, msg)
			m.at = append(m.at, at)
			m.mu.Unlock()
		}
	}()

	// godbus v5.1.0's Close closes the eavesdrop channel but leaves it set,
	// so a message read after that panics with "send on closed channel".
	// Detach the channel first, then stop the goroutine through its own
	// channel (ch may already be closed by a lost connection) and wait for
	// it so no goroutine outlives the test. Runs before Connect's own
	// cleanup (LIFO), hence the explicit close.
	tb.Cleanup(func() {
		conn.Eavesdrop(nil)
		close(stop)

		<-m.done

		_ = conn.Close()
	})

	return m
}

// Calls returns the method calls seen so far, oldest first. member is either
// a bare member name ("listDevices") or interface-qualified
// ("org.usbguard.Devices1.listDevices"); a qualified name also matches the
// interface, which tells apart same-named methods of different services.
// Each message exposes its Flags, Headers and Body.
func (m *Monitor) Calls(member string) []*dbus.Message {
	calls, _ := m.matching(member)

	return calls
}

// CallTimes returns when each call matching member (see Calls) reached the
// monitor, oldest first. The bus sends a monitor its copy as it routes the
// call, so this is when the destination gets it too, within the time godbus
// takes to decode it (tens of microseconds). For latency measurements: wait
// with WaitCalls, then read the times.
func (m *Monitor) CallTimes(member string) []time.Time {
	_, at := m.matching(member)

	return at
}

func (m *Monitor) matching(member string) ([]*dbus.Message, []time.Time) {
	iface, name := "", member
	if i := strings.LastIndex(member, "."); i >= 0 {
		iface, name = member[:i], member[i+1:]
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var (
		calls []*dbus.Message
		at    []time.Time
	)

	for i, msg := range m.calls {
		gotName, _ := msg.Headers[dbus.FieldMember].Value().(string)
		gotIface, _ := msg.Headers[dbus.FieldInterface].Value().(string)

		if gotName == name && (iface == "" || gotIface == iface) {
			calls, at = append(calls, msg), append(at, m.at[i])
		}
	}

	return calls, at
}

// WaitCalls waits up to two seconds for at least n calls matching member (see
// Calls) and returns what was seen. Monitor delivery is asynchronous, so use
// it after a call returned and before asserting on Calls.
func (m *Monitor) WaitCalls(member string, n int) []*dbus.Message {
	waitUntil(func() bool { return len(m.Calls(member)) >= n })

	return m.Calls(member)
}
