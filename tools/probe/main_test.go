// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration

package main

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
	"usbsentinel/internal/testbus"

	"github.com/godbus/dbus/v5"
)

// output is a stdout that tests can wait on.
type output struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	changed chan struct{}
}

func newOutput() *output { return &output{changed: make(chan struct{}, 1)} }

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	select {
	case o.changed <- struct{}{}:
	default:
	}

	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.buf.String()
}

// waitFor waits until the output contains s.
func (o *output) waitFor(t *testing.T, s string) {
	t.Helper()

	timeout := time.After(5 * time.Second)

	for !strings.Contains(o.String(), s) {
		select {
		case <-o.changed:
		case <-timeout:
			t.Fatalf("output never contained %q:\n%s", s, o.String())
		}
	}
}

const phone = `allow id 1a2b:3c4d serial "N1" name "Nimbus Phone" hash "h-phone"`

func TestProbeFullRun(t *testing.T) {
	addr := testbus.Start(t)
	mon := testbus.NewMonitor(t, addr)
	fake := testbus.NewFakeUsbGuard(t, addr)
	fake.AddRule(`allow id 1a2b:*`)
	out := newOutput()
	code := make(chan int, 1)

	go func() {
		code <- run([]string{"-watch", "1m", "-signals", "2"}, strings.NewReader("y\n"), out, testbus.Connect(t, addr))
	}()

	out.waitFor(t, "watching")
	fake.Insert(phone)
	out.waitFor(t, "DevicePolicyApplied")

	if strings.Contains(out.String(), "NameAcquired") {
		t.Errorf("printed a bus daemon signal:\n%s", out)
	}

	if got := <-code; got != 0 {
		t.Fatalf("exit %d:\n%s", got, out)
	}

	for _, want := range []string{
		"/org/usbguard1/Devices: org.usbguard.Devices1.DevicePresenceChanged (",
		"org.usbguard.Devices1.DevicePolicyApplied (",
		`"Nimbus Phone`,
		"appendRule: id 2",
		"2: " + probeRule,
		"RootID inserts at the top: true",
		"removeRule: ok",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	if rules := fake.Rules(); len(rules) != 1 || rules[0].Text != `allow id 1a2b:*` {
		t.Errorf("policy not restored: %v", rules)
	}

	const both = dbus.FlagNoAutoStart | dbus.FlagAllowInteractiveAuthorization
	for _, member := range []string{"appendRule", "removeRule"} {
		for _, m := range mon.WaitCalls(member, 1) {
			if m.Flags&both != both {
				t.Errorf("%s flags %#x", member, m.Flags)
			}
		}
	}
}

func TestProbeOutcomes(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		stdin string
		fail  [][3]string // method, error name, message
		code  int
		want  []string
	}{
		{"declined", nil, "n\n", nil, 0, []string{"skipped"}},
		{"no answer", nil, "", nil, 0, []string{"skipped"}},
		{"bad flag", []string{"-bogus"}, "", nil, 2, nil},
		{
			"append cancelled", nil, "yes\n",
			[][3]string{{"appendRule", "org.freedesktop.PolicyKit1.Error.Cancelled", "dismissed"}},
			1, []string{"appendRule failed", "D-Bus error: org.freedesktop.PolicyKit1.Error.Cancelled", "counts as cancel: true"},
		},
		{
			"list fails, rule still removed", nil, "y\n",
			[][3]string{{"listRules", "org.freedesktop.DBus.Error.Failed", "busy"}},
			1, []string{"listRules failed", "counts as cancel: false", "removeRule: ok"},
		},
		{
			"remove fails", nil, "y\n",
			[][3]string{{"removeRule", "org.freedesktop.DBus.Error.AccessDenied", "denied"}},
			1, []string{"removeRule failed", "counts as cancel: true", "rule 1 is still in the policy", "usbguard remove-rule 1"},
		},
		{
			"remove fails without cancel", nil, "y\n",
			[][3]string{{"removeRule", "org.freedesktop.DBus.Error.Failed", "rule file locked"}},
			1, []string{"counts as cancel: false", "usbguard remove-rule 1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := testbus.Start(t)
			fake := testbus.NewFakeUsbGuard(t, addr)

			for _, f := range tt.fail {
				fake.FailNext(f[0], f[1], f[2])
			}

			out := newOutput()
			args := append([]string{"-watch", "1ms"}, tt.args...)

			if got := run(args, strings.NewReader(tt.stdin), out, testbus.Connect(t, addr)); got != tt.code {
				t.Fatalf("exit %d, want %d:\n%s", got, tt.code, out)
			}

			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestProbeWatchErrors(t *testing.T) {
	t.Run("closed connection", func(t *testing.T) {
		conn := testbus.Connect(t, testbus.Start(t))
		_ = conn.Close()

		if got := run(nil, strings.NewReader(""), newOutput(), conn); got != 1 {
			t.Fatalf("exit %d, want 1", got)
		}
	})

	t.Run("connection lost while watching", func(t *testing.T) {
		conn := testbus.Connect(t, testbus.Start(t))
		out := newOutput()
		code := make(chan int, 1)

		go func() { code <- run([]string{"-watch", "1m"}, strings.NewReader(""), out, conn) }()

		out.waitFor(t, "watching")
		_ = conn.Close()

		if got := <-code; got != 1 {
			t.Fatalf("exit %d, want 1:\n%s", got, out)
		}
	})
}
