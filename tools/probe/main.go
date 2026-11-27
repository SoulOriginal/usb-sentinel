// SPDX-License-Identifier: GPL-2.0-or-later

// Command probe checks facts about the real USBGuard daemon that tests can
// only assume: it prints org.usbguard1's signals for a while (gdbus
// monitor style), then — only after a "y" on stdin — appends one harmless
// rule at RootID, lists the rules to show where it landed, and removes it
// again. A failed call prints its D-Bus error name, to be recorded in
// internal/usbguard/errors.go. Run it on the system bus only with the user
// present: appendRule and removeRule ask for the password.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"usbsentinel/internal/core"
	"usbsentinel/internal/usbguard"

	"github.com/godbus/dbus/v5"
)

// probeRule blocks a device id no real device has.
const probeRule = `block id 0000:0001`

func main() {
	conn, err := dbus.ConnectSystemBus(dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
	if err != nil {
		fmt.Fprintln(os.Stderr, "probe:", err)
		os.Exit(1)
	}

	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, conn))
}

// run is the whole probe; exit code 0 ok, 1 a call failed, 2 usage.
func run(args []string, stdin io.Reader, stdout io.Writer, conn *dbus.Conn) int {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	fs.SetOutput(stdout)
	watch := fs.Duration("watch", 30*time.Second, "how long to print org.usbguard1 signals")
	limit := fs.Int("signals", 0, "stop watching after this many signals (0: no limit)")

	if fs.Parse(args) != nil {
		return 2
	}

	if err := watchSignals(conn, stdout, *watch, *limit); err != nil {
		say(stdout, "watch: %v\n", err)

		return 1
	}

	say(stdout, "Append %q at the top (RootID), list the rules and remove it again? [y/N] ", probeRule)

	answer, _ := bufio.NewReader(stdin).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		say(stdout, "skipped\n")

		return 0
	}

	return probeRules(context.Background(), usbguard.New(conn), stdout)
}

// watchSignals prints the signals of org.usbguard1's objects until d passes
// or limit signals (when non-zero) were printed.
func watchSignals(conn *dbus.Conn, out io.Writer, d time.Duration, limit int) error {
	sigs := make(chan *dbus.Signal, 16)

	conn.Signal(sigs)
	defer conn.RemoveSignal(sigs)

	match := []dbus.MatchOption{dbus.WithMatchSender("org.usbguard1")}
	if err := conn.AddMatchSignal(match...); err != nil {
		return err
	}

	defer func() { _ = conn.RemoveMatchSignal(match...) }()

	say(out, "watching org.usbguard1 signals for %s\n", d)

	timer := time.NewTimer(d)
	defer timer.Stop()

	for n := 0; limit == 0 || n < limit; {
		select {
		case <-timer.C:
			return nil
		case sig, ok := <-sigs:
			if !ok {
				return dbus.ErrClosed
			}

			// Directed signals such as NameAcquired bypass the match.
			if !strings.HasPrefix(string(sig.Path), "/org/usbguard1/") {
				continue
			}

			n++

			args := make([]string, len(sig.Body))
			for i, v := range sig.Body {
				args[i] = dbus.MakeVariant(v).String()
			}

			say(out, "%s: %s (%s) from %s\n", sig.Path, sig.Name, strings.Join(args, ", "), sig.Sender)
		}
	}

	return nil
}

// probeRules appends probeRule at RootID, shows where it landed and removes
// it; removal is attempted even when listing fails.
func probeRules(ctx context.Context, c *usbguard.Client, out io.Writer) int {
	res, err := c.Run(ctx, core.Call{Kind: core.CallAppend, RuleText: probeRule, Parent: core.RootID})
	if err != nil {
		report(out, "appendRule", err)

		return 1
	}

	say(out, "appendRule: id %d\n", res.RuleID)

	code := 0

	rules, err := c.ListRules(ctx)
	if err != nil {
		report(out, "listRules", err)

		code = 1
	} else {
		for _, r := range rules {
			say(out, "  %d: %s\n", r.ID, r.Rule)
		}

		say(out, "RootID inserts at the top: %t\n", len(rules) > 0 && rules[0].ID == res.RuleID)
	}

	if _, err = c.Run(ctx, core.Call{Kind: core.CallRemove, Rule: res.RuleID}); err != nil {
		report(out, "removeRule", err)
		say(out, "rule %d is still in the policy; remove it with:\n  usbguard remove-rule %d\n", res.RuleID, res.RuleID)

		return 1
	}

	say(out, "removeRule: ok\n")

	return code
}

// report prints a failed call with its D-Bus error name.
func report(out io.Writer, method string, err error) {
	name := "(not a D-Bus error)"

	var derr dbus.Error
	if errors.As(err, &derr) {
		name = derr.Name
	}

	say(out, "%s failed: %v\n  D-Bus error: %s\n  counts as cancel: %t\n",
		method, err, name, errors.Is(err, core.ErrCancelled))
}

// say prints to the probe's output; a failing stdout is not worth reporting.
func say(out io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(out, format, args...)
}
