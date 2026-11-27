// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"usbsentinel/internal/api"
	"usbsentinel/internal/core"
	"usbsentinel/internal/usbguard"

	"github.com/godbus/dbus/v5"
)

// The self-check (design section 13.1, step 7) answers whether the
// installation works, for install.sh and for a user: USBGuard reachable over
// D-Bus with its rules readable, its interactive polkit actions present, the
// session API owned by the running service, the widget package installed,
// the notification server reachable. It prints one line per check, "ok" or
// "FAIL", and starts no daemon.

// checkTimeout bounds each check, so a hung service cannot hang the
// installer.
const checkTimeout = 5 * time.Second

const (
	polkitName  = "org.freedesktop.PolicyKit1"
	polkitPath  = dbus.ObjectPath("/org/freedesktop/PolicyKit1/Authority")
	polkitIface = "org.freedesktop.PolicyKit1.Authority"

	// The user service manager, on the session bus.
	unitName       = "usb-sentinel.service"
	systemdName    = "org.freedesktop.systemd1"
	systemdPath    = dbus.ObjectPath("/org/freedesktop/systemd1")
	systemdManager = "org.freedesktop.systemd1.Manager"
	systemdUnit    = "org.freedesktop.systemd1.Unit"
	systemdService = "org.freedesktop.systemd1.Service"
	noSuchUnit     = "org.freedesktop.systemd1.NoSuchUnit"

	propsGet = "org.freedesktop.DBus.Properties.Get"

	notifyName  = "org.freedesktop.Notifications"
	notifyPath  = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifyIface = "org.freedesktop.Notifications"
)

// privilegedActions are the polkit actions of the USBGuard calls that ask
// for a password: every change the widget makes needs them.
var privilegedActions = []string{
	"org.usbguard.Devices1.applyDevicePolicy",
	"org.usbguard.Policy1.appendRule",
	"org.usbguard.Policy1.removeRule",
}

// implicitNames are polkit's implicit authorizations as its policy files
// spell them.
var implicitNames = []string{"no", "auth_self", "auth_admin", "auth_self_keep", "auth_admin_keep", "yes"}

// polkitAction is one entry of polkit's EnumerateActions, a(ssssssuuua{ss}).
type polkitAction struct {
	ID, Description, Message, VendorName, VendorURL, IconName string
	ImplicitAny, ImplicitInactive, ImplicitActive             uint32
	Annotations                                               map[string]string
}

// check is one line of the report: what it checks and how; the detail of
// a pass, or why it failed.
type check struct {
	name string
	run  func(ctx context.Context) (string, error)
}

// selfCheck runs every check and returns exitOK when all passed.
func selfCheck(ctx context.Context, getenv func(string) string, out io.Writer) int {
	sys, sysErr := connect(systemBusAddress(getenv))
	if sysErr != nil {
		sysErr = fmt.Errorf("system bus: %w", sysErr)
	} else {
		defer closeBus(sys)
	}

	sess, sessErr := sessionBus(getenv)
	if sessErr != nil {
		sessErr = fmt.Errorf("session bus: %w", sessErr)
	} else {
		defer closeBus(sess)
	}

	checks := []check{
		{"usbguard", on(sys, sysErr, checkUsbGuard)},
		{"polkit", on(sys, sysErr, checkPolkit)},
		{"session api", on(sess, sessErr, checkSessionAPI)},
		{"widget", func(context.Context) (string, error) { return checkWidget(getenv) }},
		{"notifications", on(sess, sessErr, checkNotifications)},
	}

	code := exitOK

	for _, c := range checks {
		cctx, cancel := context.WithTimeout(ctx, checkTimeout)
		detail, err := c.run(cctx)

		cancel()

		if err != nil {
			say(out, "FAIL  %s: %v\n", c.name, err)

			code = exitError

			continue
		}

		say(out, "ok    %s: %s\n", c.name, detail)
	}

	return code
}

// sessionBus connects to the session bus.
func sessionBus(getenv func(string) string) (*dbus.Conn, error) {
	addr, err := sessionBusAddress(getenv)
	if err != nil {
		return nil, err
	}

	return connect(addr)
}

// on runs the check f on conn, or fails with connErr when conn could not
// be opened.
func on(conn *dbus.Conn, connErr error, f func(context.Context, *dbus.Conn) (string, error)) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if connErr != nil {
			return "", connErr
		}

		return f(ctx, conn)
	}
}

// checkUsbGuard lists the rules as the daemon does.
func checkUsbGuard(ctx context.Context, sys *dbus.Conn) (string, error) {
	rules, err := usbguard.New(sys).ListRules(ctx)
	if err != nil {
		return "", fmt.Errorf("listing the rules: %w", err)
	}

	word := "rules"
	if len(rules) == 1 {
		word = "rule"
	}

	return fmt.Sprintf("reachable, %d %s readable", len(rules), word), nil
}

// checkPolkit looks up USBGuard's privileged actions: present, and possible
// for an active session (with a password or without).
func checkPolkit(ctx context.Context, sys *dbus.Conn) (string, error) {
	var actions []polkitAction

	err := sys.Object(polkitName, polkitPath).CallWithContext(ctx, polkitIface+".EnumerateActions", 0, "").Store(&actions)
	if err != nil {
		return "", fmt.Errorf("EnumerateActions: %w", err)
	}

	active := make(map[string]uint32, len(actions))
	for _, a := range actions {
		active[a.ID] = a.ImplicitActive
	}

	details := make([]string, 0, len(privilegedActions))

	for _, id := range privilegedActions {
		auth, ok := active[id]

		switch {
		case !ok:
			return "", fmt.Errorf("action %s is missing: is USBGuard's D-Bus service installed?", id)
		case auth == 0:
			return "", fmt.Errorf("action %s is never allowed in an active session", id)
		}

		details = append(details, id[strings.LastIndex(id, ".")+1:]+" "+implicitName(auth))
	}

	return strings.Join(details, ", "), nil
}

// implicitName spells polkit's implicit authorization v.
func implicitName(v uint32) string {
	if int(v) < len(implicitNames) {
		return implicitNames[v]
	}

	return strconv.FormatUint(uint64(v), 10)
}

// checkSessionAPI finds the service's owner, reads its snapshot and checks
// that the owner is usb-sentinel.service's main process. When the unit is
// not running (a run from a terminal, say), the line says so instead.
func checkSessionAPI(ctx context.Context, sess *dbus.Conn) (string, error) {
	var pid uint32

	err := sess.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetConnectionUnixProcessID", 0, api.BusName).Store(&pid)
	if err != nil {
		return "", fmt.Errorf("%s has no owner: is %s running? (%w)", api.BusName, unitName, err)
	}

	var raw string

	err = sess.Object(api.BusName, api.ObjectPath).CallWithContext(ctx, propsGet, dbus.FlagNoAutoStart,
		api.Interface, "Snapshot").Store(&raw)
	if err != nil {
		return "", fmt.Errorf("reading the Snapshot of %s: %w", api.BusName, err)
	}

	var snap struct {
		Schema   int               `json:"schema"`
		UsbGuard core.ServiceState `json:"usbguard"`
	}

	if json.Unmarshal([]byte(raw), &snap) != nil || snap.Schema != core.SchemaVersion {
		return "", fmt.Errorf("%s published no schema %d snapshot (yet)", api.BusName, core.SchemaVersion)
	}

	mainPID, err := unitMainPID(ctx, sess)

	switch {
	case err != nil:
		return fmt.Sprintf("%s owned by pid %d, not %s (%v), USBGuard %s", api.BusName, pid, unitName, err, snap.UsbGuard), nil
	case mainPID != pid:
		return "", fmt.Errorf("%s is owned by pid %d, not by %s (pid %d)", api.BusName, pid, unitName, mainPID)
	}

	return fmt.Sprintf("%s owned by %s (pid %d), USBGuard %s", api.BusName, unitName, pid, snap.UsbGuard), nil
}

// unitMainPID asks the user service manager on the session bus for the
// main process of usb-sentinel.service; an error says why there is none.
func unitMainPID(ctx context.Context, sess *dbus.Conn) (uint32, error) {
	var path dbus.ObjectPath

	err := sess.Object(systemdName, systemdPath).CallWithContext(ctx, systemdManager+".GetUnit", dbus.FlagNoAutoStart, unitName).Store(&path)

	var derr dbus.Error

	switch {
	case errors.As(err, &derr) && derr.Name == noSuchUnit:
		return 0, err
	case err != nil:
		return 0, fmt.Errorf("no user service manager: %w", err)
	}

	unit := sess.Object(systemdName, path)

	var state string
	if err := unit.CallWithContext(ctx, propsGet, dbus.FlagNoAutoStart, systemdUnit, "ActiveState").Store(&state); err != nil {
		return 0, fmt.Errorf("ActiveState of %s: %w", unitName, err)
	}

	if state != "active" {
		return 0, fmt.Errorf("%s is %s", unitName, state)
	}

	var pid uint32
	if err := unit.CallWithContext(ctx, propsGet, dbus.FlagNoAutoStart, systemdService, "MainPID").Store(&pid); err != nil {
		return 0, fmt.Errorf("MainPID of %s: %w", unitName, err)
	}

	return pid, nil
}

// checkWidget looks for the widget package where Plasma looks: the user's
// data directory first (kpackagetool6 installs there), then the system's.
func checkWidget(getenv func(string) string) (string, error) {
	dirs := dataDirs(getenv)

	for _, d := range dirs {
		dir := filepath.Join(d, "plasma", "plasmoids", api.PlasmoidID)

		data, err := os.ReadFile(filepath.Join(dir, "metadata.json")) //nolint:gosec // a fixed name under the XDG data directories
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return "", err
		}

		var md struct {
			KPlugin struct {
				ID      string `json:"Id"`
				Version string `json:"Version"`
			} `json:"KPlugin"`
		}

		if err := json.Unmarshal(data, &md); err != nil {
			return "", fmt.Errorf("%s: %w", dir, err)
		}

		if md.KPlugin.ID != api.PlasmoidID {
			return "", fmt.Errorf("found %q instead of %s in %s", md.KPlugin.ID, api.PlasmoidID, dir)
		}

		return fmt.Sprintf("%s %s in %s", api.PlasmoidID, md.KPlugin.Version, dir), nil
	}

	return "", fmt.Errorf("%s is not installed (looked in %s)", api.PlasmoidID, strings.Join(dirs, ", "))
}

// dataDirs are the XDG data directories in search order: XDG_DATA_HOME (or
// ~/.local/share), then XDG_DATA_DIRS (or /usr/local/share:/usr/share).
// Relative paths are ignored, as the XDG Base Directory spec says.
func dataDirs(getenv func(string) string) []string {
	var dirs []string

	if home := getenv("XDG_DATA_HOME"); filepath.IsAbs(home) {
		dirs = append(dirs, home)
	} else if h := getenv("HOME"); filepath.IsAbs(h) {
		dirs = append(dirs, filepath.Join(h, ".local", "share"))
	}

	var system []string

	for d := range strings.SplitSeq(getenv("XDG_DATA_DIRS"), ":") {
		if filepath.IsAbs(d) {
			system = append(system, d)
		}
	}

	if len(system) == 0 {
		system = []string{"/usr/local/share", "/usr/share"}
	}

	return append(dirs, system...)
}

// checkNotifications asks the notification server who it is.
func checkNotifications(ctx context.Context, sess *dbus.Conn) (string, error) {
	var name, vendor, ver, spec string

	err := sess.Object(notifyName, notifyPath).CallWithContext(ctx, notifyIface+".GetServerInformation", dbus.FlagNoAutoStart).
		Store(&name, &vendor, &ver, &spec)
	if err != nil {
		return "", fmt.Errorf("GetServerInformation: %w", err)
	}

	return fmt.Sprintf("%s %s (%s)", name, ver, vendor), nil
}
