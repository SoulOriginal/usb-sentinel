// SPDX-License-Identifier: GPL-2.0-or-later
.pragma library

// Icon names used inside the popup -> files in contents/icons (the custom
// symbolic set from docs/ui/src/icons.svg.html). Tokens from the snapshot
// (device icon hints, mode icons, activity kinds) map onto the set; anything
// unknown shows the plug.
var SYMBOLS = ["phone", "mouse", "keyboard", "receiver", "drive", "camera", "bluetooth", "laptop",
               "shield", "shield-check", "check", "block", "clock", "lock", "warning", "info",
               "down", "up", "right", "left", "more", "copy", "undo", "x", "plug", "unplug", "swap",
               "folder", "network", "history", "key", "play", "hand"]

var ALIASES = {
    // device and mode hints from the daemon's classifier
    storage: "drive", hid: "receiver", input: "receiver", tethering: "network", modem: "network",
    serial: "plug", mtp: "folder", photo: "camera", audio: "play", midi: "play", usb: "plug",
    // activity kinds (model.js ACTIVITY_ICONS)
    "switch": "swap", allowed: "check", blocked: "block", forget: "x"
}

var KNOWN = {}
for (var i = 0; i < SYMBOLS.length; i++) KNOWN[SYMBOLS[i]] = true

function file(name) {
    if (KNOWN[name] === true) return name
    var a = ALIASES[name]
    return a !== undefined ? a : "plug"
}
