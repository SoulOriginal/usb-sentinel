// SPDX-License-Identifier: GPL-2.0-or-later

//go:build perf

package perf

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"usbsentinel/internal/testbus"
)

// Idle budgets over one minute (design section 12).
const (
	settle      = 5 * time.Second
	idleFor     = 60 * time.Second
	maxCPU      = 10 * time.Millisecond
	maxSwitches = 20
	maxRSS      = 12 << 20 // bytes

	// userHZ is the unit of utime and stime in /proc/PID/stat: USER_HZ,
	// 100 on every Linux architecture Go supports here.
	userHZ = 100
)

// Fictional devices (design section 13: no personal data), allowed by
// their rules, as on a desktop at rest.
var devices = []struct{ device, rule string }{
	{
		`allow id 4e5f:0101 serial "KB1EXAMPLE001" name "Desk Keyboard" hash "S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5MDA=" parent-hash "SHViSHViSHViSHViSHViSHViSHViSHViSHViSHViMDA=" via-port "1-1" with-interface { 03:01:01 } with-connect-type "hotplug"`,
		`allow id 4e5f:0101 serial "KB1EXAMPLE001" name "Desk Keyboard" hash "S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5S2V5MDA=" with-interface { 03:01:01 }`,
	},
	{
		`allow id 4e5f:0202 serial "MS1EXAMPLE001" name "Desk Mouse" hash "TW91TW91TW91TW91TW91TW91TW91TW91TW91TW91MDA=" parent-hash "SHViSHViSHViSHViSHViSHViSHViSHViSHViSHViMDA=" via-port "1-2" with-interface { 03:01:02 } with-connect-type "hotplug"`,
		`allow id 4e5f:0202 serial "MS1EXAMPLE001" name "Desk Mouse" hash "TW91TW91TW91TW91TW91TW91TW91TW91TW91TW91MDA=" with-interface { 03:01:02 }`,
	},
	{
		`allow id 3c4d:0101 serial "WR5EXAMPLE001" name "Wireless Receiver" hash "UmVjUmVjUmVjUmVjUmVjUmVjUmVjUmVjUmVjUmVjMDA=" parent-hash "SHViSHViSHViSHViSHViSHViSHViSHViSHViSHViMDA=" via-port "1-4" with-interface { 03:01:02 03:01:01 03:00:00 } with-connect-type "hotplug"`,
		`allow id 3c4d:0101 serial "WR5EXAMPLE001" name "Wireless Receiver" hash "UmVjUmVjUmVjUmVjUmVjUmVjUmVjUmVjUmVjUmVjMDA=" with-interface { 03:01:02 03:01:01 03:00:00 }`,
	},
}

// sample is what the kernel says about the process at one moment.
type sample struct {
	ticks    int64         // utime + stime, all threads (/proc/PID/stat)
	cpu      time.Duration // time on CPU, summed over threads (/proc/PID/task/*/schedstat)
	switches int64         // voluntary context switches of the main thread (/proc/PID/status)
	allVol   int64         // voluntary context switches summed over threads
	allInvol int64         // involuntary ones
	threads  int
	rss      int64 // bytes (VmRSS = RssAnon + RssFile + RssShmem)
	anon     int64 // heap, stacks and the like (RssAnon)
	file     int64 // pages mapped from files on disk: the binary, when it is on disk (RssFile)
	shmem    int64 // pages of tmpfs files: the binary, when it is on tmpfs (RssShmem)
	// Of those, what transparent huge pages hold (/proc/PID/smaps_rollup):
	// with THP set to "always", heap and binary text can come in 2 MB pages.
	anonHuge int64 // AnonHugePages
	fileHuge int64 // FilePmdMapped: binary text in huge pages of the page cache
}

func take(t *testing.T, pid int) sample {
	t.Helper()

	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}

	// The fields after the command name, which is in parentheses and may
	// hold spaces; utime and stime are fields 14 and 15.
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	utime, _ := strconv.ParseInt(fields[11], 10, 64)
	stime, _ := strconv.ParseInt(fields[12], 10, 64)

	main := status(t, fmt.Sprintf("/proc/%d/status", pid))
	s := sample{
		ticks: utime + stime, switches: main["voluntary_ctxt_switches"],
		rss: main["VmRSS"] << 10, anon: main["RssAnon"] << 10, file: main["RssFile"] << 10, shmem: main["RssShmem"] << 10,
	}

	rollup := status(t, fmt.Sprintf("/proc/%d/smaps_rollup", pid))
	s.anonHuge, s.fileHuge = rollup["AnonHugePages"]<<10, rollup["FilePmdMapped"]<<10

	tasks, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*", pid))
	if err != nil {
		t.Fatal(err)
	}

	for _, task := range tasks {
		st := status(t, filepath.Join(task, "status"))
		s.allVol += st["voluntary_ctxt_switches"]
		s.allInvol += st["nonvoluntary_ctxt_switches"]
		s.threads++

		if sched, err := os.ReadFile(filepath.Join(task, "schedstat")); err == nil { //nolint:gosec // a /proc path of the process under test
			ns, _ := strconv.ParseInt(strings.Fields(string(sched))[0], 10, 64)
			s.cpu += time.Duration(ns)
		}
	}

	return s
}

// status reads the numeric fields of a /proc status file (kB for sizes).
func status(t *testing.T, path string) map[string]int64 {
	t.Helper()

	data, err := os.ReadFile(path) //nolint:gosec // a /proc path of the process under test
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]int64{}

	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(line, ":")
		if fields := strings.Fields(value); len(fields) > 0 {
			if v, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
				out[key] = v
			}
		}
	}

	return out
}

func mb(b int64) float64 { return float64(b) / (1 << 20) }

// TestIdleCost starts the release build on private buses with a few
// allowed devices and the widget attached, lets it settle, and measures one
// idle minute.
func TestIdleCost(t *testing.T) { //nolint:paralleltest // measures one process alone
	sys, sess := testbus.Start(t), testbus.Start(t)
	ug := testbus.NewFakeUsbGuard(t, sys)
	testbus.NewFakeNotifications(t, sess)
	widget := testbus.Connect(t, sess)

	for _, d := range devices {
		ug.AddRule(d.rule)
		ug.Insert(d.device)
	}

	d := start(t, sys, sess)
	waitOwner(t, widget)
	attach(t, widget)

	time.Sleep(settle)

	before := take(t, d.cmd.Process.Pid)

	time.Sleep(idleFor)

	after := take(t, d.cmd.Process.Pid)

	if err := d.stop(); err != nil {
		t.Errorf("after SIGTERM: %v; output:\n%s", err, d.stderr)
	}

	cpu := time.Duration(after.ticks-before.ticks) * time.Second / userHZ
	precise := after.cpu - before.cpu
	switches := after.allVol - before.allVol

	t.Logf("idle %s at load average %s, environment from the unit %q: CPU %s (utime+stime), %s (schedstat, all threads)",
		idleFor, loadAvg(), unitEnv(t), cpu, precise)
	t.Logf("voluntary context switches: %d all threads (%d threads), %d main thread; involuntary %d",
		switches, after.threads, after.switches-before.switches, after.allInvol-before.allInvol)
	t.Logf("RSS: %.1f MB before, %.1f MB after (%.1f MB anonymous, %.1f MB file-backed, %.1f MB shmem); in huge pages %.1f MB anonymous, %.1f MB file; binary %s",
		mb(before.rss), mb(after.rss), mb(after.anon), mb(after.file), mb(after.shmem), mb(after.anonHuge), mb(after.fileHuge), binary)

	if cpu > maxCPU || precise > maxCPU {
		t.Errorf("CPU %s / %s over the idle minute, want at most %s", cpu, precise, maxCPU)
	}

	if switches > maxSwitches {
		t.Errorf("%d voluntary context switches over the idle minute, want at most %d", switches, maxSwitches)
	}

	if after.rss >= maxRSS {
		t.Errorf("RSS %d bytes, want under %d", after.rss, maxRSS)
	}
}
