// SPDX-License-Identifier: GPL-2.0-or-later

//go:build perf

package main

import (
	"os"
	"strings"
	"testing"
)

// profileEnv holds the daemon's arguments, one per line, for TestProfileDaemon.
const profileEnv = "USB_SENTINEL_PROFILE_ARGS"

// TestProfileDaemon is the daemon's profiling hook (docs/performance.md,
// make profile-daemon). The daemon runs inside its own test binary, so the
// test framework's -test.cpuprofile, -test.memprofile, -test.blockprofile
// and -test.mutexprofile profile it, and they are written when SIGTERM ends
// it. The release build has no profiling code and no listener for it. Build
// the binary with `go test -c -tags perf ./cmd/usb-sentinel`, set
// profileEnv (it may be empty: the defaults) and run it with
// -test.run=^TestProfileDaemon$ and the profile flags.
func TestProfileDaemon(t *testing.T) { //nolint:paralleltest // the daemon runs in this process, under the profiler
	raw, ok := os.LookupEnv(profileEnv)
	if !ok {
		t.Skip(profileEnv + " is unset: this test only runs the daemon under the profiler")
	}

	var args []string
	if raw != "" {
		args = strings.Split(raw, "\n")
	}

	if code := run(args, os.Getenv, os.Stdout, os.Stderr); code != exitOK {
		t.Errorf("the daemon exited with %d", code)
	}
}
