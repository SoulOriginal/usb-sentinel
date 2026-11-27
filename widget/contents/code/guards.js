// SPDX-License-Identifier: GPL-2.0-or-later
.pragma library

// Timing guards shared by the views (milliseconds).

// A confirming second press must come at least this long after the first:
// a double-click or a held key is not a second, deliberate press.
var CONFIRM_DELAY = 450

// Answers are ignored for this long after a question appears or is rewritten,
// so a click aimed at the previous one can't land on the new one.
var PROMPT_GUARD = 400

// A request whose service is idle (no busy) and has no result for it after
// this long will never get one: the lock is released with a calm note.
var STALE_AFTER = 5000

// A popup a device opened and nobody touched shows how its question ended
// without the user this long, then closes itself.
var AUTO_CLOSE = 2000
