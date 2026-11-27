// SPDX-License-Identifier: GPL-2.0-or-later

package classify

import (
	"testing"
	"usbsentinel/internal/rule"
)

func TestDeviceIcon(t *testing.T) {
	t.Parallel()

	mtp := Classify([]rule.Iface{{Class: "06", Sub: "01", Proto: "01"}})
	adb := Classify([]rule.Iface{{Class: "ff", Sub: "42", Proto: "01"}})
	tether := Classify([]rule.Iface{{Class: "02", Sub: "0d", Proto: "00"}})
	input := Classify(ifs("03:01:02", "03:01:01"))
	disk := Classify([]rule.Iface{{Class: "08", Sub: "06", Proto: "50"}})

	tests := []struct {
		name  string
		dev   string
		modes []Mode
		want  string
	}{
		{"mtp is phone", "Nimbus Phone", []Mode{tether, mtp}, "phone"},
		{"adb is phone", "Nimbus Phone", []Mode{adb}, "phone"},
		{"receiver", "Wireless Receiver", []Mode{input}, "receiver"},
		{"receiver lower case", "usb receiver", []Mode{input}, "receiver"},
		{"receiver in a later mode", "Receiver", []Mode{disk, input}, "receiver"},
		{"mouse and keyboard without receiver name", "Combo", []Mode{input}, "mouse"},
		{"receiver name but keyboard only", "Receiver", []Mode{Classify(ifs("03:01:01"))}, "keyboard"},
		{"receiver name but mouse only", "Receiver", []Mode{Classify(ifs("03:01:02"))}, "mouse"},
		{"first mode", "Flash", []Mode{disk, tether}, "drive"},
		{"no modes", "Nothing", nil, "plug"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := DeviceIcon(tt.dev, tt.modes); got != tt.want {
				t.Errorf("DeviceIcon = %q, want %q", got, tt.want)
			}
		})
	}
}

// Every snapshot asks for every device's icon: a device without a mouse and
// keyboard mode costs no allocation.
func TestDeviceIconAllocs(t *testing.T) { //nolint:paralleltest // AllocsPerRun panics in parallel tests
	modes := []Mode{Classify(ifs("08:06:50")), Classify(ifs("03:01:01"))}

	if got := testing.AllocsPerRun(100, func() { _ = DeviceIcon("USB Flash Disk", modes) }); got != 0 {
		t.Fatalf("DeviceIcon allocs = %v, want 0", got)
	}
}
