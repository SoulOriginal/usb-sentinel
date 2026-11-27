// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// offline is an environment whose buses do not exist, so a test that gets
// past the flags cannot reach a real bus. kv sets more variables in pairs; a
// value of "" unsets one.
func offline(t *testing.T, kv ...string) func(string) string {
	t.Helper()

	env := map[string]string{
		"DBUS_SYSTEM_BUS_ADDRESS":  "unix:path=" + filepath.Join(t.TempDir(), "no-system-bus"),
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(t.TempDir(), "no-session-bus"),
		"HOME":                     t.TempDir(),
	}

	for i := 0; i+1 < len(kv); i += 2 {
		env[kv[i]] = kv[i+1]
	}

	return func(key string) string { return env[key] }
}

func TestRunUsage(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		args []string
		env  []string
		code int
		want string
	}{
		{"unknown flag", []string{"--bogus"}, nil, exitUsage, "flag provided but not defined: -bogus"},
		{"argument", []string{"extra"}, nil, exitUsage, `unexpected argument "extra"`},
		{"notify policy", []string{"--notify=sometimes"}, nil, exitUsage, `invalid --notify "sometimes": want auto, always or never`},
		{"grace not a duration", []string{"--grace=soon"}, nil, exitUsage, `invalid value "soon" for flag -grace`},
		{"grace zero", []string{"--grace=0s"}, nil, exitUsage, "--grace must be positive"},
		{"mode memory negative", []string{"--mode-memory=-1s"}, nil, exitUsage, "--mode-memory must be positive"},
		{"log level", []string{"--log-level=loud"}, nil, exitUsage, `invalid --log-level "loud": want debug, info, warn or error`},
		{"no history path", nil, []string{"HOME", "", "XDG_STATE_HOME", ""}, exitUsage, "no history file: set HOME or XDG_STATE_HOME, or pass --history"},
		{"help", []string{"-h"}, nil, exitOK, "  -self-check"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			if code := run(tt.args, offline(t, tt.env...), &stdout, &stderr); code != tt.code {
				t.Errorf("run(%q) = %d, want %d; stderr:\n%s", tt.args, code, tt.code, &stderr)
			}

			if !strings.Contains(stderr.String(), tt.want) || !strings.Contains(stderr.String(), "Usage: usb-sentinel [flags]") || stdout.Len() != 0 {
				t.Errorf("run(%q): stdout %q, stderr:\n%s\nwant nothing on stdout, %q and the usage on stderr", tt.args, &stdout, &stderr, tt.want)
			}
		})
	}
}

func TestRunVersion(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer

	if code := run([]string{"--version"}, offline(t), &stdout, &stderr); code != exitOK || stdout.String() != "usb-sentinel dev\n" || stderr.Len() != 0 {
		t.Errorf("run(--version) = %d, stdout %q, stderr %q; want 0, %q on stdout", code, &stdout, &stderr, "usb-sentinel dev\n")
	}
}

// TestRunRuntimeErrors: what fails before the daemon takes its name exits 1
// and says why.
func TestRunRuntimeErrors(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		args []string
		env  []string
		want string
	}{
		{"system bus unreachable", nil, nil, `level=ERROR msg="connecting to the system bus failed"`},
		{"no session bus", nil, []string{"DBUS_SESSION_BUS_ADDRESS", "", "XDG_RUNTIME_DIR", ""}, `level=ERROR msg="finding the session bus failed"`},
		{"history unreadable", []string{"--history=" + t.TempDir()}, nil, `level=ERROR msg="reading the device history failed"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			if code := run(tt.args, offline(t, tt.env...), &stdout, &stderr); code != exitError {
				t.Errorf("run = %d, want %d; stderr:\n%s", code, exitError, &stderr)
			}

			if !strings.Contains(stderr.String(), tt.want) || stdout.Len() != 0 {
				t.Errorf("stdout %q, stderr:\n%s\nwant the log line %q on stderr only", &stdout, &stderr, tt.want)
			}
		})
	}
}

func TestSystemBusAddress(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, env, want string
	}{
		{"from the environment", "unix:path=/tmp/test-system-bus", "unix:path=/tmp/test-system-bus"},
		{"default", "", "unix:path=/var/run/dbus/system_bus_socket"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := map[string]string{"DBUS_SYSTEM_BUS_ADDRESS": tt.env}
			if got := systemBusAddress(func(k string) string { return env[k] }); got != tt.want {
				t.Errorf("systemBusAddress = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSessionBusAddress(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, addr, runtime string
		want                string
		err                 error
	}{
		{"from the environment", "unix:path=/tmp/test-session-bus", "/run/user/1000", "unix:path=/tmp/test-session-bus", nil},
		{"autolaunch means unset", "autolaunch:", "/run/user/1000", "unix:path=/run/user/1000/bus", nil},
		{"runtime dir", "", "/run/user/1000", "unix:path=/run/user/1000/bus", nil},
		{"runtime dir escaped", "", "/run/user/a b", "unix:path=/run/user/a%20b/bus", nil},
		{"runtime dir relative", "", "run/user/1000", "", errNoSessionBus},
		{"nothing", "", "", "", errNoSessionBus},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := map[string]string{"DBUS_SESSION_BUS_ADDRESS": tt.addr, "XDG_RUNTIME_DIR": tt.runtime}

			got, err := sessionBusAddress(func(k string) string { return env[k] })
			if got != tt.want || !errors.Is(err, tt.err) {
				t.Errorf("sessionBusAddress = %q, %v; want %q, %v", got, err, tt.want, tt.err)
			}
		})
	}
}
