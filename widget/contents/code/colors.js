// SPDX-License-Identifier: GPL-2.0-or-later
.pragma library

// mix(a, b, t): a and b blended per sRGB channel, t = share of b (0..1), like
// CSS color-mix(in srgb, b t%, a). The tinted surfaces of the design (answer
// buttons, message frames, the current row) are theme roles mixed this way.
function mix(a, b, t) {
    return Qt.rgba(a.r + (b.r - a.r) * t, a.g + (b.g - a.g) * t, a.b + (b.b - a.b) * t, a.a + (b.a - a.a) * t)
}
