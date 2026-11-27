// SPDX-License-Identifier: GPL-2.0-or-later

package classify

import (
	"reflect"
	"testing"
	"usbsentinel/internal/rule"
)

func ifs(codes ...string) []rule.Iface {
	out := make([]rule.Iface, 0, len(codes))
	for _, c := range codes {
		out = append(out, rule.Iface{Class: c[0:2], Sub: c[3:5], Proto: c[6:8]})
	}

	return out
}

func TestClassify(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		ifaces    []rule.Iface
		functions []Function
		label     string
		phrase    string
		icon      string
		risk      RiskLevel
		reasons   []string
	}{
		{"mtp", ifs("06:01:01"), []Function{FuncMTP}, "File transfer (MTP/PTP)", "file transfer", "folder", RiskNone, nil},
		{"tethering rndis", ifs("02:06:00", "0a:00:00"), []Function{FuncTethering}, "USB tethering", "USB tethering", "network", RiskInfo, []string{"network"}},
		{"tethering ncm", ifs("02:0d:00", "0a:00:01"), []Function{FuncTethering}, "USB tethering", "USB tethering", "network", RiskInfo, []string{"network"}},
		{"tethering eem", ifs("02:0c:07"), []Function{FuncTethering}, "USB tethering", "USB tethering", "network", RiskInfo, []string{"network"}},
		{"tethering e0", ifs("e0:01:03"), []Function{FuncTethering}, "USB tethering", "USB tethering", "network", RiskInfo, []string{"network"}},
		{"tethering ef", ifs("ef:04:01"), []Function{FuncTethering}, "USB tethering", "USB tethering", "network", RiskInfo, []string{"network"}},
		{"serial", ifs("02:02:01", "0a:00:00"), []Function{FuncSerial}, "Modem / serial port", "a modem / serial port", "plug", RiskInfo, []string{"network"}},
		{"cdc data alone", ifs("0a:00:00"), []Function{FuncOther}, "Class 0a", "an unclassified interface", "plug", RiskNone, nil},
		{"adb", ifs("ff:42:01"), []Function{FuncADB}, "Android debugging (ADB)", "Android debugging", "phone", RiskNone, nil},
		{"vendor", ifs("ff:00:00"), []Function{FuncVendor}, "Vendor-specific", "a vendor-specific mode", "plug", RiskNone, nil},
		{"midi", ifs("01:03:00"), []Function{FuncMIDI}, "MIDI", "MIDI", "plug", RiskNone, nil},
		{"audio", ifs("01:01:00", "01:02:00"), []Function{FuncAudio}, "Audio", "audio", "plug", RiskNone, nil},
		{"storage", ifs("08:06:50"), []Function{FuncStorage}, "Storage", "storage", "drive", RiskNone, nil},
		{"keyboard", ifs("03:01:01"), []Function{FuncKeyboard}, "Keyboard", "a keyboard", "keyboard", RiskCaution, []string{"keyboard"}},
		{"mouse", ifs("03:01:02"), []Function{FuncMouse}, "Mouse", "a mouse", "mouse", RiskNone, nil},
		// A HID interface without the boot keyboard protocol can still type:
		// its report descriptor decides, and USBGuard cannot see it.
		{"hid", ifs("03:00:00"), []Function{FuncHID}, "Input device", "an input device", "keyboard", RiskCaution, []string{"keyboard"}},
		{"hid other protocol", ifs("03:01:00"), []Function{FuncHID}, "Input device", "an input device", "keyboard", RiskCaution, []string{"keyboard"}},
		{"camera", ifs("0e:01:00"), []Function{FuncCamera}, "Camera", "a camera", "camera", RiskNone, nil},
		{"hub", ifs("09:00:00"), []Function{FuncHub}, "Hub", "a hub", "plug", RiskNone, nil},
		{"printer", ifs("07:01:02"), []Function{FuncPrinter}, "Printer", "a printer", "plug", RiskNone, nil},
		{"smartcard", ifs("0b:00:00"), []Function{FuncSmartcard}, "Smart card", "a smart card", "plug", RiskNone, nil},
		{"bluetooth", ifs("e0:01:01"), []Function{FuncBluetooth}, "Bluetooth", "Bluetooth", "bluetooth", RiskNone, nil},
		{"firmware", ifs("fe:01:01"), []Function{FuncFirmware}, "Firmware update", "firmware update", "plug", RiskNone, nil},
		{"other", ifs("55:01:02"), []Function{FuncOther}, "Class 55", "an unclassified interface", "plug", RiskNone, nil},
		{"other ef", ifs("ef:02:01"), []Function{FuncOther}, "Class ef", "an unclassified interface", "plug", RiskNone, nil},
		{"other fe", ifs("fe:02:00"), []Function{FuncOther}, "Class fe", "an unclassified interface", "plug", RiskNone, nil},
		{"other e0", ifs("e0:02:00"), []Function{FuncOther}, "Class e0", "an unclassified interface", "plug", RiskNone, nil},
		{"wildcards", []rule.Iface{{Class: "02", Sub: "*", Proto: "*"}, {Class: "*", Sub: "*", Proto: "*"}}, []Function{FuncSerial, FuncOther}, "Modem / serial port and class *", "a modem / serial port and an unclassified interface", "plug", RiskInfo, []string{"network"}},
		{"empty", nil, nil, "Unknown device", "an unknown device", "plug", RiskNone, nil},
		{"nimbus tethering", ifs("02:0d:00", "0a:00:01", "0a:00:01"), []Function{FuncTethering}, "USB tethering", "USB tethering", "network", RiskInfo, []string{"network"}},
		{"wireless receiver", ifs("03:01:02", "03:01:01", "03:00:00"), []Function{FuncMouse, FuncKeyboard, FuncHID}, "Mouse and keyboard", "a mouse and keyboard", "mouse", RiskCaution, []string{"keyboard"}},
		{"gaming mouse", ifs("03:01:02", "03:00:00"), []Function{FuncMouse, FuncHID}, "Mouse", "a mouse", "mouse", RiskCaution, []string{"keyboard"}},
		{"hid with cdc-acm", ifs("02:02:01", "0a:00:00", "03:00:00"), []Function{FuncSerial, FuncHID}, "Modem / serial port and input device", "a modem / serial port and an input device", "keyboard", RiskDanger, []string{"keyboard-with-network"}},
		{"hid with storage", ifs("03:00:00", "08:06:50"), []Function{FuncHID, FuncStorage}, "Input device and storage", "an input device and storage", "keyboard", RiskDanger, []string{"keyboard-with-storage"}},
		{"hid with vendor", ifs("03:00:00", "ff:00:00"), []Function{FuncHID, FuncVendor}, "Input device and vendor-specific", "an input device and a vendor-specific mode", "keyboard", RiskDanger, []string{"keyboard-with-vendor"}},
		{"mouse with storage", ifs("03:01:02", "08:06:50"), []Function{FuncMouse, FuncStorage}, "Mouse and storage", "a mouse and storage", "mouse", RiskNone, nil},
		{"flash disk with keyboard", ifs("08:06:50", "03:01:01"), []Function{FuncStorage, FuncKeyboard}, "Storage and keyboard", "storage and a keyboard", "keyboard", RiskDanger, []string{"keyboard-with-storage"}},
		{"phone with keyboard", ifs("06:01:01", "03:01:01"), []Function{FuncMTP, FuncKeyboard}, "File transfer (MTP/PTP) and keyboard", "file transfer and a keyboard", "keyboard", RiskDanger, []string{"keyboard-with-file-transfer"}},
		{"tethering with keyboard", ifs("02:06:00", "03:01:01"), []Function{FuncTethering, FuncKeyboard}, "USB tethering and keyboard", "USB tethering and a keyboard", "keyboard", RiskDanger, []string{"keyboard-with-network"}},
		{"vendor with keyboard", ifs("ff:00:00", "03:01:01"), []Function{FuncVendor, FuncKeyboard}, "Vendor-specific and keyboard", "a vendor-specific mode and a keyboard", "keyboard", RiskDanger, []string{"keyboard-with-vendor"}},
		{"keyboard with mouse and hid", ifs("03:01:01", "03:01:02", "03:00:00"), []Function{FuncKeyboard, FuncMouse, FuncHID}, "Keyboard and mouse", "a keyboard and mouse", "mouse", RiskCaution, []string{"keyboard"}},
		{"everything", ifs("08:06:50", "06:01:01", "02:06:00", "02:02:01", "ff:00:00", "03:01:01"), []Function{FuncStorage, FuncMTP, FuncTethering, FuncSerial, FuncVendor, FuncKeyboard}, "Storage, file transfer (MTP/PTP), USB tethering, modem / serial port, vendor-specific and keyboard", "storage, file transfer, USB tethering, a modem / serial port, a vendor-specific mode and a keyboard", "keyboard", RiskDanger, []string{"keyboard-with-storage", "keyboard-with-file-transfer", "keyboard-with-network", "keyboard-with-vendor"}},
		{"webcam with firmware update", ifs("0e:01:00", "0e:02:00", "fe:01:01"), []Function{FuncCamera, FuncFirmware}, "Camera and firmware update", "a camera and firmware update", "camera", RiskNone, nil},
		{"adb with keyboard is danger", ifs("ff:42:01", "03:01:01"), []Function{FuncADB, FuncKeyboard}, "Android debugging (ADB) and keyboard", "Android debugging and a keyboard", "keyboard", RiskDanger, []string{"keyboard-with-vendor"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := Classify(tt.ifaces)

			if !reflect.DeepEqual(got.Functions, tt.functions) {
				t.Errorf("Functions = %v, want %v", got.Functions, tt.functions)
			}

			if got.Label != tt.label {
				t.Errorf("Label = %q, want %q", got.Label, tt.label)
			}

			if got.Phrase != tt.phrase {
				t.Errorf("Phrase = %q, want %q", got.Phrase, tt.phrase)
			}

			if got.Icon != tt.icon {
				t.Errorf("Icon = %q, want %q", got.Icon, tt.icon)
			}

			if got.Risk.Level != tt.risk {
				t.Errorf("Risk.Level = %q, want %q", got.Risk.Level, tt.risk)
			}

			if !reflect.DeepEqual(got.Risk.Reasons, tt.reasons) {
				t.Errorf("Risk.Reasons = %v, want %v", got.Risk.Reasons, tt.reasons)
			}
		})
	}
}

func TestLabelJoin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		ifaces []rule.Iface
		label  string
		phrase string
	}{
		{"one", ifs("08:06:50"), "Storage", "storage"},
		{"two", ifs("08:06:50", "0e:01:00"), "Storage and camera", "storage and a camera"},
		{"three", ifs("08:06:50", "0e:01:00", "07:01:02"), "Storage, camera and printer", "storage, a camera and a printer"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := Classify(tt.ifaces)

			if got.Label != tt.label || got.Phrase != tt.phrase {
				t.Errorf("got %q / %q, want %q / %q", got.Label, got.Phrase, tt.label, tt.phrase)
			}
		})
	}
}
