// SPDX-License-Identifier: GPL-2.0-or-later

//go:build race

package core

// raceEnabled: the race detector slows the soak by an order of magnitude, so
// its wall-clock budget is not enforced.
const raceEnabled = true
