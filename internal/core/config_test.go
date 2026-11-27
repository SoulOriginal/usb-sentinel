// SPDX-License-Identifier: GPL-2.0-or-later

package core

import (
	"testing"
	"time"
)

func TestDefaultConfig(t *testing.T) {
	t.Parallel()

	want := Config{
		Grace: 4 * time.Second, ModeMemory: 60 * time.Second, UndoWindow: 60 * time.Second,
		OutcomeTTL: 5 * time.Minute, CoalesceDelay: 50 * time.Millisecond, AutoOpenDelay: 400 * time.Millisecond,
		Notify:     NotifyAuto,
		QueueLimit: 4, ActivityLimit: 50, ActivityInSnapshot: 20, ResultsLimit: 5, OutcomesLimit: 10,
		HistoryDevices: 64, HistoryModes: 16,
	}

	if got := DefaultConfig(); got != want {
		t.Errorf("DefaultConfig() = %+v, want %+v", got, want)
	}

	for p, want := range map[NotifyPolicy]string{NotifyAuto: "auto", NotifyAlways: "always", NotifyNever: "never"} {
		if string(p) != want {
			t.Errorf("notify policy %q, want %q", p, want)
		}
	}
}
