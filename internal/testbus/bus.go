// SPDX-License-Identifier: GPL-2.0-or-later

// Package testbus is test-only infrastructure: a private dbus-daemon plus
// fakes of USBGuard, the notification server and systemd. Only _test files
// may import it.
package testbus

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const busConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:dir=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
    <allow user="*"/>
  </policy>
</busconfig>
`

// Start launches a private dbus-daemon with a permissive configuration and
// returns its address. The daemon is stopped by tb.Cleanup.
func Start(tb testing.TB) (addr string) {
	tb.Helper()

	// A short path: unix socket paths are capped near 108 bytes, which a long
	// tb.TempDir() would exceed.
	dir, err := os.MkdirTemp("", "testbus") //nolint:usetesting // see above
	if err != nil {
		tb.Fatalf("testbus: temp dir: %v", err)
	}

	tb.Cleanup(func() { _ = os.RemoveAll(dir) })

	cfg := filepath.Join(dir, "bus.conf")
	if err = os.WriteFile(cfg, fmt.Appendf(nil, busConfig, dir), 0o600); err != nil {
		tb.Fatalf("testbus: write config: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "dbus-daemon", "--nofork", "--print-address", "--config-file="+cfg) //nolint:gosec // fixed binary, test-only
	// Nothing can be activated on this bus (no service directories; TestBusActivatesNothing).
	// Should that ever change, a service it started would still see only this
	// directory as its home and runtime dir, never the user's.
	cmd.Env = []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir}

	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		tb.Fatalf("testbus: stdout pipe: %v", err)
	}

	if err = cmd.Start(); err != nil {
		cancel()
		tb.Fatalf("testbus: start dbus-daemon: %v", err)
	}

	tb.Cleanup(func() {
		cancel()

		_ = cmd.Wait()
	})

	type result struct {
		line string
		err  error
	}

	res := make(chan result, 1)

	go func() {
		line, rerr := bufio.NewReader(out).ReadString('\n')
		res <- result{line, rerr}
	}()

	var line string

	select {
	case r := <-res:
		if r.err != nil {
			tb.Fatalf("testbus: read bus address: %v", r.err)
		}

		line = r.line
	case <-time.After(10 * time.Second):
		tb.Fatalf("testbus: dbus-daemon printed no address within 10s")
	}

	return strings.TrimSpace(line)
}

// Connect opens an authenticated, greeted connection to the bus at addr and
// closes it on cleanup.
func Connect(tb testing.TB, addr string) *dbus.Conn {
	tb.Helper()

	// The default signal handler delivers each signal in its own goroutine and
	// may reorder them; tests assert ordering, so use the sequential one.
	conn, err := dbus.Dial(addr, dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
	if err != nil {
		tb.Fatalf("testbus: dial %s: %v", addr, err)
	}

	if err = conn.Auth(nil); err != nil {
		_ = conn.Close()

		tb.Fatalf("testbus: auth: %v", err)
	}

	if err = conn.Hello(); err != nil {
		_ = conn.Close()

		tb.Fatalf("testbus: hello: %v", err)
	}

	tb.Cleanup(func() { _ = conn.Close() })

	return conn
}

// ownName claims name on conn or fails the test.
func ownName(tb testing.TB, conn *dbus.Conn, name string) {
	tb.Helper()

	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		tb.Fatalf("testbus: request name %s: reply %v, err %v", name, reply, err)
	}
}

// waitUntil polls cond until it holds or two seconds pass.
func waitUntil(cond func() bool) bool { return WaitUntil(2*time.Second, cond) }

// WaitUntil calls cond every few milliseconds until it holds or timeout
// passes, and reports whether it held. For state that another process
// changes and that no signal announces, such as a fake's records or a bus
// name owner.
func WaitUntil(timeout time.Duration, cond func() bool) bool {
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()

	expired := time.After(timeout)

	for !cond() {
		select {
		case <-tick.C:
		case <-expired:
			return cond()
		}
	}

	return true
}
