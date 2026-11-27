// SPDX-License-Identifier: GPL-2.0-or-later

// Command usb-sentinel is the user daemon in front of USBGuard (design
// section 5): it follows USBGuard on the system bus, asks about blocked
// devices through the tray widget and desktop notifications, and serves the
// session API the widget talks to. Run it as a systemd user service; see
// run for the flags and exit codes.
package main

import "os"

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}
