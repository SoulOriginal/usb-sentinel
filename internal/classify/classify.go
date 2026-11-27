// SPDX-License-Identifier: GPL-2.0-or-later

// Package classify turns the interface codes of a USB device into a Mode: the
// functions it offers, a label and a sentence phrase for them, an icon id and
// a risk level. It is pure and imports only the standard library and rule.
package classify

import (
	"slices"
	"strings"
	"usbsentinel/internal/rule"
)

// Function is one thing a USB interface does.
type Function string

// Functions, in the order of the design table.
const (
	FuncMTP       Function = "mtp"
	FuncTethering Function = "tethering"
	FuncSerial    Function = "serial"
	FuncADB       Function = "adb"
	FuncVendor    Function = "vendor"
	FuncMIDI      Function = "midi"
	FuncAudio     Function = "audio"
	FuncStorage   Function = "storage"
	FuncKeyboard  Function = "keyboard"
	FuncMouse     Function = "mouse"
	FuncHID       Function = "hid"
	FuncCamera    Function = "camera"
	FuncHub       Function = "hub"
	FuncPrinter   Function = "printer"
	FuncSmartcard Function = "smartcard"
	FuncBluetooth Function = "bluetooth"
	FuncFirmware  Function = "firmware"
	FuncOther     Function = "other"
)

// RiskLevel orders how much attention a blocked device deserves.
type RiskLevel string

// Risk levels.
const (
	RiskNone    RiskLevel = "none"
	RiskInfo    RiskLevel = "info"
	RiskCaution RiskLevel = "caution"
	RiskDanger  RiskLevel = "danger"
)

// Risk reasons.
const (
	ReasonKeyboard             = "keyboard"
	ReasonKeyboardWithStorage  = "keyboard-with-storage"
	ReasonKeyboardWithNetwork  = "keyboard-with-network"
	ReasonKeyboardWithTransfer = "keyboard-with-file-transfer"
	ReasonKeyboardWithVendor   = "keyboard-with-vendor"
	ReasonNetwork              = "network"
)

// Risk is a level plus the reasons behind it.
type Risk struct {
	Level   RiskLevel
	Reasons []string
}

// Mode is what a device does while it is plugged in with one set of interfaces.
type Mode struct {
	Functions []Function // interface order, deduplicated
	Label     string     // "File transfer (MTP/PTP)", "Mouse and keyboard"
	Phrase    string     // sentence form: "file transfer", "a mouse and keyboard"
	Icon      string     // icon id from icons.svg.html
	Risk      Risk
}

// words holds the wording of one function: label start, label continuation,
// sentence phrase (with its article when it has one) and mode icon.
type words struct {
	label, later, phrase, icon string
}

var wording = map[Function]words{ //nolint:gochecknoglobals // read-only table
	FuncMTP:       {"File transfer (MTP/PTP)", "file transfer (MTP/PTP)", "file transfer", "folder"},
	FuncTethering: {"USB tethering", "USB tethering", "USB tethering", "network"},
	FuncSerial:    {"Modem / serial port", "modem / serial port", "a modem / serial port", defaultIcon},
	FuncADB:       {"Android debugging (ADB)", "Android debugging (ADB)", "Android debugging", "phone"},
	FuncVendor:    {"Vendor-specific", "vendor-specific", "a vendor-specific mode", defaultIcon},
	FuncMIDI:      {"MIDI", "MIDI", "MIDI", defaultIcon},
	FuncAudio:     {"Audio", "audio", "audio", defaultIcon},
	FuncStorage:   {"Storage", "storage", "storage", "drive"},
	FuncKeyboard:  {"Keyboard", "keyboard", "a keyboard", "keyboard"},
	FuncMouse:     {"Mouse", "mouse", "a mouse", "mouse"},
	FuncHID:       {"Input device", "input device", "an input device", "keyboard"},
	FuncCamera:    {"Camera", "camera", "a camera", "camera"},
	FuncHub:       {"Hub", "hub", "a hub", defaultIcon},
	FuncPrinter:   {"Printer", "printer", "a printer", defaultIcon},
	FuncSmartcard: {"Smart card", "smart card", "a smart card", defaultIcon},
	FuncBluetooth: {"Bluetooth", "Bluetooth", "Bluetooth", "bluetooth"},
	FuncFirmware:  {"Firmware update", "firmware update", "firmware update", defaultIcon},
	FuncOther:     {"", "", "an unclassified interface", defaultIcon},
}

// iconPriority picks the mode icon: the first function present wins.
var iconPriority = [...]Function{ //nolint:gochecknoglobals // read-only table
	FuncMouse, FuncKeyboard, FuncHID, FuncMTP, FuncADB, FuncTethering,
	FuncCamera, FuncAudio, FuncMIDI, FuncBluetooth, FuncStorage,
}

const (
	defaultIcon   = "plug"
	unknownLabel  = "Unknown device"
	unknownPhrase = "an unknown device"
)

// byClass maps the classes whose function does not depend on the sub-class.
var byClass = map[string]Function{ //nolint:gochecknoglobals // read-only table
	"06": FuncMTP, "08": FuncStorage, "0e": FuncCamera, "09": FuncHub,
	"07": FuncPrinter, "0b": FuncSmartcard,
}

// functionOf maps one interface to its function.
func functionOf(i rule.Iface) Function {
	if f, ok := byClass[i.Class]; ok {
		return f
	}

	switch i.Class {
	case "02":
		return cdcFunction(i.Sub)
	case "e0":
		return wirelessFunction(i)
	case "ef":
		if i.Sub == "04" && i.Proto == "01" {
			return FuncTethering
		}
	case "ff":
		if i.Sub == "42" && i.Proto == "01" {
			return FuncADB
		}

		return FuncVendor
	case "01":
		if i.Sub == "03" {
			return FuncMIDI
		}

		return FuncAudio
	case "03":
		return hidFunction(i.Proto)
	case "fe":
		if i.Sub == "01" {
			return FuncFirmware
		}
	}

	return FuncOther
}

func cdcFunction(sub string) Function {
	if sub == "06" || sub == "0c" || sub == "0d" {
		return FuncTethering
	}

	return FuncSerial
}

func wirelessFunction(i rule.Iface) Function {
	switch {
	case i.Sub == "01" && i.Proto == "03":
		return FuncTethering
	case i.Sub == "01" && i.Proto == "01":
		return FuncBluetooth
	}

	return FuncOther
}

func hidFunction(proto string) Function {
	switch proto {
	case "01":
		return FuncKeyboard
	case "02":
		return FuncMouse
	}

	return FuncHID
}

// Classify derives the Mode of a device from its interfaces. CDC data
// interfaces (class 0a) belong to the tethering or serial function next to
// them and add nothing of their own; on their own they are "other".
func Classify(ifaces []rule.Iface) Mode {
	funcs := make([]Function, 0, len(ifaces))
	parts := make([]part, 0, len(ifaces))

	for _, i := range ifaces {
		if i.Class == "0a" {
			continue
		}

		funcs, parts = addPart(funcs, parts, functionOf(i), i)
	}

	if len(funcs) == 0 && len(ifaces) > 0 { // CDC data only
		funcs, parts = addPart(funcs, parts, FuncOther, ifaces[0])
	}

	if len(funcs) == 0 {
		funcs = nil
	}

	m := Mode{Functions: funcs, Icon: defaultIcon, Risk: riskOf(funcs)}
	m.Label, m.Phrase = join(parts, funcs)

	for _, f := range iconPriority {
		if slices.Contains(funcs, f) {
			m.Icon = wording[f].icon

			break
		}
	}

	return m
}

type part struct {
	fn    Function
	label string // set for "other" only: "Class 55"
}

// addPart records f once; "other" parts are kept per class.
func addPart(funcs []Function, parts []part, f Function, i rule.Iface) ([]Function, []part) {
	label := ""
	if f == FuncOther {
		label = "Class " + i.Class
	}

	for _, p := range parts {
		if p.fn == f && p.label == label {
			return funcs, parts
		}
	}

	if !slices.Contains(funcs, f) {
		funcs = append(funcs, f)
	}

	return funcs, append(parts, part{fn: f, label: label})
}

func isInput(f Function) bool {
	return f == FuncKeyboard || f == FuncMouse || f == FuncHID
}

// join builds the label and the phrase. A generic input device is left out
// when a keyboard or mouse already names the input; consecutive input parts
// share one article ("a mouse and keyboard").
func join(parts []part, funcs []Function) (label, phrase string) {
	skipHID := slices.Contains(funcs, FuncKeyboard) || slices.Contains(funcs, FuncMouse)
	shown := make([]part, 0, len(parts))

	for _, p := range parts {
		if p.fn != FuncHID || !skipHID {
			shown = append(shown, p)
		}
	}

	if len(shown) == 0 {
		return unknownLabel, unknownPhrase
	}

	var lb, pb strings.Builder

	for k, p := range shown {
		w := wording[p.fn]
		lbl, ph := w.label, w.phrase

		if k > 0 {
			lbl = w.later
			if p.fn == FuncOther {
				lbl = strings.ToLower(p.label[:1]) + p.label[1:]
			}

			if isInput(p.fn) && isInput(shown[k-1].fn) {
				ph = strings.TrimPrefix(strings.TrimPrefix(ph, "an "), "a ")
			}

			sep := ", "
			if k == len(shown)-1 {
				sep = " and "
			}

			lb.WriteString(sep)
			pb.WriteString(sep)
		} else if p.fn == FuncOther {
			lbl = p.label
		}

		lb.WriteString(lbl)
		pb.WriteString(ph)
	}

	return lb.String(), pb.String()
}

// canType reports whether a function can send keystrokes: a boot keyboard,
// and any other HID interface but a boot mouse. Whether a HID interface types
// is up to its report descriptor, which USBGuard does not see; the boot
// protocol only says what a BIOS may use (DIY BadUSB boards declare 03:00:00).
func canType(f Function) bool { return f == FuncKeyboard || f == FuncHID }

// riskOf applies the risk rules to the functions present.
func riskOf(funcs []Function) Risk {
	if slices.ContainsFunc(funcs, canType) {
		var reasons []string

		for _, c := range [...]struct {
			fn     Function
			reason string
		}{
			{FuncStorage, ReasonKeyboardWithStorage},
			{FuncMTP, ReasonKeyboardWithTransfer},
			{FuncTethering, ReasonKeyboardWithNetwork},
			{FuncSerial, ReasonKeyboardWithNetwork},
			{FuncVendor, ReasonKeyboardWithVendor},
			{FuncADB, ReasonKeyboardWithVendor},
		} {
			if slices.Contains(funcs, c.fn) && !slices.Contains(reasons, c.reason) {
				reasons = append(reasons, c.reason)
			}
		}

		if len(reasons) > 0 {
			return Risk{Level: RiskDanger, Reasons: reasons}
		}

		return Risk{Level: RiskCaution, Reasons: []string{ReasonKeyboard}}
	}

	if slices.Contains(funcs, FuncTethering) || slices.Contains(funcs, FuncSerial) {
		return Risk{Level: RiskInfo, Reasons: []string{ReasonNetwork}}
	}

	return Risk{Level: RiskNone}
}
