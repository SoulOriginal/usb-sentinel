// SPDX-License-Identifier: GPL-2.0-or-later
.pragma library

// The tray icon, drawn by the widget itself in the panel's colours. The three
// glyphs are the text of contents/icons/usbguard-{idle,active,attention}.svg
// (the package's icons; Plasmoid.icon names them); tst_views.qml checks that
// each file is svg(state, DEFAULT_TEXT, DEFAULT_NEUTRAL) byte for byte. The
// compact representation fills in Kirigami.Theme's text and neutral colours
// (lifted while hovered) and shows the result as a data URL, so the icon
// follows the panel in light and dark schemes whether or not an icon loader
// recolours symbolic icons.

// the colours the files carry: Breeze's, as every symbolic icon does
var DEFAULT_TEXT = "#232629"
var DEFAULT_NEUTRAL = "#f67400"

var HEAD = '<?xml version="1.0" encoding="UTF-8"?>\n'
    + '<!-- SPDX-License-Identifier: GPL-2.0-or-later -->\n'
    + '<svg xmlns="http://www.w3.org/2000/svg" width="22" height="22" viewBox="0 0 22 22">\n'
var SHIELD = 'd="M11 2.6l6.9 2.8v4.7c0 4.3-2.8 7.6-6.9 9.3-4.1-1.7-6.9-5-6.9-9.3V5.4z"'
var TRIDENT = 'd="M11 7v8.2M9.7 8.4L11 6.9l1.3 1.5M11 12.9l-2.6-1.6v-1.4M11 11.8l2.6-1.5V9.1"'
var LINE = ' stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"'
// the trident's three tips (a circle, a square and the base), each with attrs
function tips(indent, attrs) {
    return indent + '<circle ' + attrs + ' cx="8.4" cy="9.3" r=".95"/>\n'
        + indent + '<rect ' + attrs + ' x="12.85" y="7.6" width="1.5" height="1.5"/>\n'
        + indent + '<circle ' + attrs + ' cx="11" cy="15.4" r="1.15"/>\n'
}
// every drawn element carries the ColorScheme-Text class, as Breeze's symbolic icons do
var TEXT_CLASS = 'class="ColorScheme-Text"'
function outline(indent) {
    return indent + '<path ' + TEXT_CLASS + ' ' + SHIELD + ' fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/>\n'
        + indent + '<path ' + TEXT_CLASS + ' ' + TRIDENT + ' fill="none" stroke="currentColor"' + LINE + '/>\n'
        + tips(indent, TEXT_CLASS + ' fill="currentColor"')
}

var BODY = {
    idle: '  <!-- tray icon, idle: shield and USB trident outline -->\n'
        + '  <style type="text/css" id="current-color-scheme">.ColorScheme-Text { color:{text}; }</style>\n'
        + outline('  '),
    active: '  <!-- tray icon, active: filled shield with the trident cut out -->\n'
        + '  <style type="text/css" id="current-color-scheme">.ColorScheme-Text { color:{text}; }</style>\n'
        + '  <defs>\n'
        + '    <mask id="cut" maskUnits="userSpaceOnUse" x="0" y="0" width="22" height="22">\n'
        + '      <rect width="22" height="22" fill="#fff"/>\n'
        + '      <path ' + TRIDENT + ' fill="none" stroke="#000"' + LINE + '/>\n'
        + tips('      ', 'fill="#000"')
        + '    </mask>\n'
        + '  </defs>\n'
        + '  <path ' + TEXT_CLASS + ' mask="url(#cut)" ' + SHIELD
        + ' fill="currentColor" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/>\n',
    attention: '  <!-- tray icon, attention: the idle glyph with a ColorScheme-NeutralText badge -->\n'
        + '  <style type="text/css" id="current-color-scheme">.ColorScheme-Text { color:{text}; } .ColorScheme-NeutralText { color:{neutral}; }</style>\n'
        + '  <defs>\n'
        + '    <mask id="badge" maskUnits="userSpaceOnUse" x="0" y="0" width="22" height="22">\n'
        + '      <rect width="22" height="22" fill="#fff"/>\n'
        + '      <circle cx="17" cy="16.6" r="5.2" fill="#000"/>\n'
        + '    </mask>\n'
        + '  </defs>\n'
        + '  <g mask="url(#badge)">\n'
        + outline('    ')
        + '  </g>\n'
        + '  <circle class="ColorScheme-NeutralText" cx="17" cy="16.6" r="3.9" fill="currentColor"/>\n'
}

// "#rrggbb" of a QML colour (the alpha of a theme's text colour is ignored)
function hex(c) {
    if (typeof c === "string")
        return c
    var h = function (v) { return ("0" + Math.round(v * 255).toString(16)).slice(-2) }
    return "#" + h(c.r) + h(c.g) + h(c.b)
}

// A colour as KDE draws it on a hovered icon (KIconEffect::toActive, which
// Kirigami.Icon applies with `active: true`, as Plasma's own tray icons set
// while hovered): each channel gamma-lifted, c -> 255 * (c / 255) ^ (1 / 1.9),
// rounded down. "#rrggbb" out.
function hovered(c) {
    var h = hex(c)
    var out = "#"
    for (var i = 1; i < 7; i += 2) {
        var v = Math.floor(255 * Math.pow(parseInt(h.substr(i, 2), 16) / 255, 1 / 1.9))
        out += ("0" + v.toString(16)).slice(-2)
    }
    return out
}

// The SVG text of state ("idle", "active" or "attention"; anything else is
// idle) in the given text and neutral colours.
function svg(state, text, neutral) {
    var body = BODY[state] !== undefined ? BODY[state] : BODY.idle
    return HEAD + body.replace("{text}", hex(text)).replace("{neutral}", hex(neutral)) + '</svg>\n'
}

// svg() as a data URL for an Image; hover: in the hovered() colours.
function url(state, text, neutral, hover) {
    var t = hover ? hovered(text) : text
    var n = hover ? hovered(neutral) : neutral
    return "data:image/svg+xml;utf8," + encodeURIComponent(svg(state, t, n))
}
