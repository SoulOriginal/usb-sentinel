// SPDX-License-Identifier: GPL-2.0-or-later

// Command usb-sentinel here is a stub for the installer tests
// (tests/installer, scenario "build"): it lets install.sh build a Go binary
// from vendored sources without the real daemon. It answers --version and
// --self-check like the real binary and never runs as a daemon.
package main

import (
	"fmt"
	"os"
)

// version is stamped by install.sh through -ldflags "-X main.version=...".
var version = "unstamped"

func main() {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--version":
			fmt.Println("usb-sentinel", version, "installer-test-go-stub")
			return
		case "--self-check":
			fmt.Println("ok    build: Go stub, not checked")
			return
		}
	}
	fmt.Fprintln(os.Stderr, "usb-sentinel Go stub: only --version and --self-check are implemented")
	os.Exit(2)
}
