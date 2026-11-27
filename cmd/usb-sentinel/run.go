// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"usbsentinel/internal/api"
	"usbsentinel/internal/core"
	"usbsentinel/internal/history"
	"usbsentinel/internal/notify"
	"usbsentinel/internal/runner"
	"usbsentinel/internal/systemd"
	"usbsentinel/internal/usbguard"

	"github.com/godbus/dbus/v5"
)

// version is stamped by the release build (-ldflags "-X main.version=…").
var version = "dev"

// Exit codes.
const (
	exitOK        = 0 // stopped by SIGTERM or SIGINT; --version, -h, a passing --self-check
	exitError     = 1 // a runtime error, a failing --self-check
	exitUsage     = 2 // bad flags
	exitNameTaken = 3 // another instance owns the session bus name
)

// maxProcs is the daemon's GOMAXPROCS unless the environment sets one. One
// event loop and a few workers that wait on D-Bus gain nothing from more;
// with one P per CPU, a stopped timer coming due wakes a burst of idle
// threads (design section 12, idle cost).
const maxProcs = 2

// defaultSystemBus is the system bus when DBUS_SYSTEM_BUS_ADDRESS is unset.
const defaultSystemBus = "unix:path=/var/run/dbus/system_bus_socket"

// errNoSessionBus: neither DBUS_SESSION_BUS_ADDRESS nor XDG_RUNTIME_DIR says
// where the session bus is.
var errNoSessionBus = errors.New("no session bus address: DBUS_SESSION_BUS_ADDRESS and XDG_RUNTIME_DIR are unset")

// logLevels are the values of --log-level.
var logLevels = map[string]slog.Level{
	"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError,
}

// options is the parsed command line.
type options struct {
	cfg        core.Config
	history    string
	level      slog.Level
	version    bool
	selfCheck  bool
	debugStats bool
}

// run is the whole program: it parses args, then prints the version, runs
// the self-check or runs the daemon until SIGTERM or SIGINT. getenv gives
// the environment (the bus addresses DBUS_SYSTEM_BUS_ADDRESS and
// DBUS_SESSION_BUS_ADDRESS, XDG_RUNTIME_DIR, STATE_DIRECTORY, HOME and the
// XDG directories). The version and the self-check report go to stdout;
// usage, errors and the daemon's log go to stderr, which journald records.
// The result is the exit code: exitOK, exitError, exitUsage or
// exitNameTaken.
func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	return runContext(context.Background(), args, getenv, stdout, stderr)
}

// runContext is run under parent: the daemon also stops when parent ends,
// as on SIGTERM.
func runContext(parent context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	o, err := parseFlags(args, getenv, stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return exitOK
	case err != nil:
		return exitUsage
	case o.version:
		say(stdout, "usb-sentinel %s\n", version)

		return exitOK
	}

	ctx, stop := signal.NotifyContext(parent, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// Once stopping, a second signal ends the process at once.
	context.AfterFunc(ctx, stop)

	if o.selfCheck {
		return selfCheck(ctx, getenv, stdout)
	}

	return daemon(ctx, o, getenv, newLogger(stderr, o.level))
}

// parseFlags parses and checks args. Errors are printed with the usage;
// flag.ErrHelp means -h was given and the usage printed.
func parseFlags(args []string, getenv func(string) string, stderr io.Writer) (options, error) {
	o := options{cfg: core.DefaultConfig()}

	fs := flag.NewFlagSet("usb-sentinel", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		say(stderr, "Usage: usb-sentinel [flags]\n\nAsks before a USB device that USBGuard blocked connects. Runs as a systemd user service.\n\n")
		fs.PrintDefaults()
	}

	policy := fs.String("notify", string(o.cfg.Notify), "desktop notification `policy` for blocked devices: auto (only while no tray widget is shown), always or never")
	fs.DurationVar(&o.cfg.Grace, "grace", o.cfg.Grace, "how long an unplugged device may come back as the same one (a mode switch)")
	fs.DurationVar(&o.cfg.ModeMemory, "mode-memory", o.cfg.ModeMemory, "how long a device that switched modes shows the mode it came from")
	fs.StringVar(&o.history, "history", history.DefaultPath(getenv), "device history `file`")
	level := fs.String("log-level", "info", "log `level`: debug, info, warn or error")
	fs.BoolVar(&o.version, "version", false, "print the version and exit")
	fs.BoolVar(&o.selfCheck, "self-check", false, "check the installation, print one line per check and exit (0: all passed)")
	fs.BoolVar(&o.debugStats, "debug-stats", false, "on SIGUSR1, collect garbage and log one line of heap and goroutine statistics (at level info)")

	if err := fs.Parse(args); err != nil {
		return o, err
	}

	var ok bool

	o.level, ok = logLevels[*level]
	o.cfg.Notify = core.NotifyPolicy(*policy)

	var err error

	switch {
	case fs.NArg() > 0:
		err = fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case o.cfg.Notify != core.NotifyAuto && o.cfg.Notify != core.NotifyAlways && o.cfg.Notify != core.NotifyNever:
		err = fmt.Errorf("invalid --notify %q: want auto, always or never", *policy)
	case o.cfg.Grace <= 0:
		err = errors.New("--grace must be positive")
	case o.cfg.ModeMemory <= 0:
		err = errors.New("--mode-memory must be positive")
	case !ok:
		err = fmt.Errorf("invalid --log-level %q: want debug, info, warn or error", *level)
	case o.history == "" && !o.version && !o.selfCheck:
		err = errors.New("no history file: set HOME or XDG_STATE_HOME, or pass --history")
	}

	if err != nil {
		say(stderr, "usb-sentinel: %v\n", err)
		fs.Usage()
	}

	return o, err
}

// newLogger logs text lines to w without a time: journald adds its own.
func newLogger(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey && len(groups) == 0 {
				return slog.Attr{}
			}

			return a
		},
	}))
}

// daemon wires the adapters to the core and runs the event loop until ctx
// ends.
func daemon(ctx context.Context, o options, getenv func(string) string, log *slog.Logger) int {
	// Before the bus name is taken: whoever sees the daemon on the bus may
	// send SIGUSR1 at once, and a signal that arrives before this handler
	// exists is missed (the runtime ignores it, it doesn't end the process).
	if o.debugStats {
		defer statsOn(log, syscall.SIGUSR1)()
	}

	store := history.NewStore(o.history, nil)

	hist, err := store.Load()
	switch {
	case errors.Is(err, history.ErrCorrupt):
		log.Warn("the device history file is corrupt; starting with an empty history",
			"path", o.history, "copy", o.history+".bad", "err", err)
	case err != nil:
		return fail(log, "reading the device history failed", err)
	}

	sessAddr, err := sessionBusAddress(getenv)
	if err != nil {
		return fail(log, "finding the session bus failed", err)
	}

	sys, err := connect(systemBusAddress(getenv))
	if err != nil {
		return fail(log, "connecting to the system bus failed", err)
	}
	defer closeBus(sys)

	sess, err := connect(sessAddr)
	if err != nil {
		return fail(log, "connecting to the session bus failed", err)
	}
	defer closeBus(sess)

	svc, err := api.Export(sess)
	if err != nil {
		return fail(log, "taking the session bus name failed", err)
	}

	m := core.New(o.cfg, hist, time.Now())
	ug := usbguard.New(sys)
	units := func(ctx context.Context, names ...string) error { return systemd.StartUnits(ctx, sys, names...) }
	r := runner.New(o.cfg, m, ug, units, notify.New(sess), svc, store, log)
	// Run starts the adapter's Watch, which logs through Logf: set it first.
	ug.Logf = r.LogUsbGuard

	if getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(maxProcs)
	}

	log.Info("started", "version", version, "notify", string(o.cfg.Notify), "history", o.history)

	if err := r.Run(ctx); err != nil {
		return fail(log, "stopped on an error", err)
	}

	log.Info("stopped")

	return exitOK
}

// statsOn logs runtime statistics (logStats) each time sig arrives, until
// the returned stop is called (--debug-stats; docs/performance.md). Nothing
// listens anywhere: the statistics go to the log.
func statsOn(log *slog.Logger, sig os.Signal) (stop func()) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, sig)

	done, ended := make(chan struct{}), make(chan struct{})

	go func() {
		defer close(ended)

		for {
			select {
			case <-sigs:
				logStats(log)
			case <-done:
				return
			}
		}
	}()

	return func() {
		signal.Stop(sigs)
		close(done)
		<-ended
	}
}

// logStats collects garbage, then logs the heap and the goroutines in one
// line: heap_inuse is then what is live (and the spans it sits in).
func logStats(log *slog.Logger) {
	runtime.GC()

	var ms runtime.MemStats

	runtime.ReadMemStats(&ms)
	log.LogAttrs(context.Background(), slog.LevelInfo, "stats",
		slog.Uint64("heap_inuse", ms.HeapInuse), slog.Uint64("heap_alloc", ms.HeapAlloc),
		slog.Uint64("heap_objects", ms.HeapObjects), slog.Uint64("heap_sys", ms.HeapSys),
		slog.Uint64("stack_inuse", ms.StackInuse), slog.Uint64("sys", ms.Sys),
		slog.Uint64("gc", uint64(ms.NumGC)), slog.Int("goroutines", runtime.NumGoroutine()))
}

// fail logs why the daemon cannot go on and returns its exit code.
func fail(log *slog.Logger, msg string, err error) int {
	if errors.Is(err, api.ErrNameTaken) {
		log.Error(msg+": another instance owns "+api.BusName, "err", err)

		return exitNameTaken
	}

	log.Error(msg, "err", err)

	return exitError
}

// systemBusAddress is DBUS_SYSTEM_BUS_ADDRESS, else the standard socket.
func systemBusAddress(getenv func(string) string) string {
	if addr := getenv("DBUS_SYSTEM_BUS_ADDRESS"); addr != "" {
		return addr
	}

	return defaultSystemBus
}

// sessionBusAddress is DBUS_SESSION_BUS_ADDRESS, else the user bus socket in
// XDG_RUNTIME_DIR (where systemd's user manager puts it). A daemon never
// autolaunches a bus, so "autolaunch:" counts as unset.
func sessionBusAddress(getenv func(string) string) (string, error) {
	if addr := getenv("DBUS_SESSION_BUS_ADDRESS"); addr != "" && addr != "autolaunch:" {
		return addr, nil
	}

	if dir := getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) {
		return "unix:path=" + dbus.EscapeBusAddressValue(filepath.Join(dir, "bus")), nil
	}

	return "", errNoSessionBus
}

// connect opens a connection that delivers signals in order, as the
// adapters need (USBGuard sends Insert before PolicyApplied).
func connect(addr string) (*dbus.Conn, error) {
	return dbus.Connect(addr, dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
}

// closeBus closes a connection at exit; there is nobody to tell if that fails.
func closeBus(conn *dbus.Conn) { _ = conn.Close() }

// say writes to an output; a failed write cannot be reported anywhere else.
func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
