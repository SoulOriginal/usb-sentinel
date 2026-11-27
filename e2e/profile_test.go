// SPDX-License-Identifier: GPL-2.0-or-later

//go:build integration && perf

package e2e

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"usbsentinel/internal/core"
)

// The profiled storm (make profile-daemon): profileBinary is the daemon's
// test binary with the profiling hook (TestProfileDaemon in
// cmd/usb-sentinel), profileDir the directory the profiles go to.
const (
	profileBinary = "PROFILE_DAEMON"
	profileDir    = "PROFILE_DIR"
)

// TestProfileSignalStorm is TestSignalStorm10k's storm against the daemon
// running under the go test profiler: CPU, allocations, blocking and mutex
// contention, written to storm-{cpu,mem,block,mutex}.prof in the profile
// directory when SIGTERM ends the daemon. It checks that the daemon caught
// up and stopped cleanly, not the storm's budgets: the profiler slows it.
func TestProfileSignalStorm(t *testing.T) { //nolint:paralleltest // profiles one process alone
	bin, dir := os.Getenv(profileBinary), os.Getenv(profileDir)
	if bin == "" || dir == "" {
		t.Skip(profileBinary + " and " + profileDir + " are unset; run make profile-daemon")
	}

	prof := func(kind string) string { return filepath.Join(dir, "storm-"+kind+".prof") }
	for _, kind := range []string{"cpu", "mem", "block", "mutex"} {
		_ = os.Remove(prof(kind))
	}

	b := newBuses(t)
	d := startProgram(t, bin, []string{"USB_SENTINEL_PROFILE_ARGS="}, b.sys, b.sess,
		"-test.run=^TestProfileDaemon$", "-test.timeout=0",
		"-test.cpuprofile="+prof("cpu"), "-test.memprofile="+prof("mem"),
		"-test.blockprofile="+prof("block"), "-test.mutexprofile="+prof("mutex"))
	b.waitSnapshot(t, d, "USBGuard is up", usbguardUp)

	rec := record(t, b.client)
	start := time.Now()

	storm(t, b.usbguard, stormSignals)

	sent := time.Since(start)
	want := truth(b.usbguard.Devices())

	final, ok := rec.waitFor(settleBudget, func(s core.Snapshot) bool { return consistent(s, want) })
	if !ok {
		t.Fatalf("the snapshot shows %d devices and %d prompts, the fake %d devices; output:\n%s",
			len(states(final)), len(final.Prompts), len(want), d.stderr)
	}

	settled := time.Since(start)

	if err := d.signal(syscall.SIGTERM); err != nil {
		t.Fatalf("after SIGTERM: %v; output:\n%s", err, d.stderr)
	}

	t.Logf("profiled storm: %d signals sent in %s, consistent after %s; %d PropertiesChanged, %d Notify, %d CloseNotification",
		stormSignals, sent.Round(time.Millisecond), settled.Round(time.Millisecond), len(rec.since(start)),
		len(b.sessMon.Calls(notifyMember)), len(b.sessMon.Calls("org.freedesktop.Notifications.CloseNotification")))

	for _, kind := range []string{"cpu", "mem", "block", "mutex"} {
		if fi, err := os.Stat(prof(kind)); err != nil || fi.Size() == 0 {
			t.Errorf("profile %s: %v; output:\n%s", prof(kind), err, d.stderr)
		}
	}
}
