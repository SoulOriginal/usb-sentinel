// SPDX-License-Identifier: GPL-2.0-or-later

// Package rule parses, formats and evaluates USBGuard rule text.
//
// It models the subset of the USBGuard rule language that usb-sentinel reads
// and writes; any attribute it does not model is recorded in Rule.Unsupported
// instead of being dropped silently. The package imports only the standard
// library.
package rule
