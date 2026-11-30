// SPDX-License-Identifier: GPL-2.0-or-later
.pragma library

// Pure view-model for the USB Guard widget: daemon Snapshot (design section 8)
// in, plain objects for the views out. No QML types, no timers, no I/O.
// Device-supplied text (names, serials, rule text) is passed through untouched:
// the views render it as plain text and elide it; nothing here truncates.

// ---------------------------------------------------------------- strings
// Every user-visible string. {placeholders} are filled by fmt() in one pass,
// so a device name that contains "{mode}" is never expanded.
var COPY = {
    // answers (the wording of docs/ui/final.html)
    alwaysAllowMode: "Always allow {mode}",
    alwaysAllowBare: "Always allow",
    alwaysAllowModeHint: "{name} connects in this mode from now on",
    alwaysAllowBareHint: "{name} connects from now on",
    allowOnce: "Allow until unplugged",
    allowOnceHint: "Asks again the next time it’s plugged in",
    keepBlocked: "Keep blocked",
    keepBlockedHint: "Nothing is saved, asks again next time",
    keepBlockedDangerHint: "Asks again the next time it’s plugged in",
    alwaysBlockMode: "Always block {mode}",
    alwaysBlockBare: "Always block",
    alwaysBlockModeHint: "Stays blocked in this mode, no more questions",
    alwaysBlockDevice: "Always block this device",
    alwaysBlockExact: "Always block this exact device",
    alwaysBlockDeviceHint: "It won’t be asked about again",
    allowDeviceQuestion: "Always allow every mode of {name}…",
    allowDeviceRow: "Always allow every mode…",
    allowDeviceHint: "Except keyboard and mouse. Asks for your password twice.",
    alwaysAllowDanger: "Always allow",
    pressAgain: "Press again to allow typing",
    showDetails: "Show details",
    copyRuleText: "Copy rule text",
    detailId: "ID {id}",
    detailSerial: "Serial {serial}",
    detailMode: "Mode {mode}",
    moreChoices: "More choices",
    fewerChoices: "Fewer choices",
    gateLabel: "I know this device and trust it to type",
    enterKey: "Enter",
    // question page
    headingMode: "Allow {name} to connect for {mode}?",
    headingBare: "Allow {name} to connect?",
    headingDanger: "{name} says it’s also a keyboard",
    headingUnplugged: "{name} was unplugged",
    consequence: "It’s blocked until you choose. If allowed, this computer can {effect}.",
    consequenceNewMode: "{label} is new for {noun}. If allowed, this computer can {effect}.",
    consequenceDanger: "It reports {reasons}. ID {id} on port {port}.",
    contextAllowedOne: "{modes} is already always allowed for {noun}.",
    contextAllowedMany: "{modes} are already always allowed for {noun}.",
    metaPlugged: "Plugged in at {time}, port {port}",
    metaPort: "Port {port}",
    modeChanged: "Mode changed: {from} → {to}. The previous question was replaced.",
    noteCaution: "It can type. Mice and receivers often do, for macros. Allow it only if it’s yours.",
    noteInfo: "It can route your traffic.",
    noteDangerStorage: "Flash drives don’t type. A device that does can run commands here as if it were you. This is a common attack.",
    noteDangerOther: "Devices like this don’t type. A device that does can run commands here as if it were you. This is a common attack.",
    positionOf: "{n} of {total}",
    alsoConnected: "Also connected: {names}",
    alsoConnectedMore: "{names} and {n} more",
    showAllDevices: "Show all devices",
    showAll: "Show all",
    waitingPassword: "Waiting for your password…",
    waitingPasswordSteps: "Waiting for password {step} of {steps}…",
    waitingPasswordDetail: "Enter it in the dialog that opened. Cancel there to go back.",
    cancelled: "Password dialog closed. Nothing was changed.",
    failed: "Couldn’t save the rule. {name} is still blocked.",
    actionFailed: "Couldn’t change the rules. {name} is as it was.",
    partialFailed: "Couldn’t finish: {done} of {total} rules removed. {name} still has the rest.",
    forgetModeInUse: "Rules removed, but {name} is using this mode now, so it stays in the list.",
    startFailed: "Couldn’t start USBGuard. It is still not running.",
    copied: "Copied",
    requestLost: "The request got no answer. Nothing was changed.",
    tryAgain: "Try again",
    copyErrorDetails: "Copy error details",
    undo: "Undo",
    // effects ("this computer can ...")
    effectFilesPhone: "open the phone’s files and photos",
    effectFiles: "open its files and photos",
    effectPhotos: "import its photos",
    effectNetwork: "send your network traffic through it",
    effectModem: "talk to it as a modem or serial port",
    effectDebug: "run commands and install apps on it",
    effectStorage: "read and write its files",
    effectInput: "use it to type and move the pointer",
    effectAudio: "play and record sound through it",
    effectCamera: "use its camera",
    effectPrinter: "print to it",
    effectBluetooth: "use it as a Bluetooth adapter",
    effectOther: "use it as {mode}",
    effectBare: "connect and use it",
    // risk reasons ("It reports ...")
    reasonStorage: "storage",
    reasonKeyboard: "a keyboard",
    reasonMtp: "file transfer",
    reasonTethering: "network access",
    reasonSerial: "a serial port",
    reasonVendor: "vendor-specific functions",
    // outcome page
    connectedFor: "{name} is connected for {mode}",
    connected: "{name} is connected",
    blockedFor: "{name} is blocked for {mode}",
    blocked: "{name} is blocked",
    staysBlocked: "{name} stays blocked",
    unplugged: "{name} was unplugged",
    outcomeAlways: "Always allowed from now on. Other new modes are still asked about.",
    outcomeOnce: "Allowed until it’s unplugged.",
    outcomeBlocked: "Always blocked. It won’t be asked about again.",
    outcomeKept: "Nothing is saved. It will be asked about again next time.",
    outcomeKeptAllowed: "Blocked for now. This mode is always allowed, so it connects the next time it’s plugged in.",
    outcomeDeviceAllowed: "Every mode is always allowed, except keyboard and mouse.",
    outcomeDeviceBlocked: "Always blocked, in every mode.",
    outcomeElsewhereAllowed: "It was allowed outside this popup, by a rule or the command line.",
    outcomeElsewhereBlocked: "It was blocked outside this popup, by a rule or the command line.",
    switchAllowed: "You always allow this mode for {noun}, so there’s nothing to decide.",
    switchBlocked: "You always block this mode for {noun}, so there’s nothing to decide.",
    switchNote: "Mode changed: {from} → {to}",
    switchDetail: "The {from} question was closed. It will be asked again the next time {the} uses that mode.",
    thisPhone: "this phone",
    thisDevice: "this device",
    thePhone: "the phone",
    theDevice: "the device",
    unknownDevice: "The device",
    modesUsed: "Modes this phone has used",
    modesUsedDevice: "Modes this device has used",
    // list page
    nothingToDecide: "Nothing needs your decision",
    connectedSection: "Connected",
    notConnectedSection: "Not connected",
    blockNow: "Block now",
    blockNowHint: "Until it’s plugged in again",
    forget: "Forget",
    forgetHint: "It will be asked about next time",
    unblock: "Unblock",
    forgetMode: "Forget this mode",
    askEachTime: "Ask each time",
    allowThisMode: "Always allow this mode",
    blockThisMode: "Always block this mode",
    removeCustomRule: "Remove this custom rule",
    removeCustomRuleConfirm: "Press again to remove the rule",
    customRule: "Custom rule",
    inUse: "in use",
    connectedBlocked: "connected, blocked",
    statusBlocked: "blocked",
    statusWaiting: "waiting for you",
    statusAllowed: "allowed",
    modeWord: "{label} mode, {status}",
    labelStatus: "{label}, {status}",
    // decisions: row text, mode table text, short form for summaries
    decisionAlwaysAllowed: "always allowed",
    decisionAlwaysBlocked: "always blocked",
    decisionAllowedOnce: "allowed until unplugged",
    decisionAsks: "asks each time",
    decisionCustom: "decided by a custom rule",
    shortAlwaysAllowed: "always allowed",
    shortAlwaysBlocked: "always blocked",
    shortAllowedOnce: "allowed once",
    shortAsks: "asks",
    shortCustom: "custom rule",
    // empty / down / no service
    emptyHeading: "No USB devices connected",
    emptyBody: "Anything you plug in shows up here, blocked until you decide.",
    showBuiltin: "Show built-in devices ({n})",
    showBuiltinMenu: "Show built-in devices",
    hideIdleMenu: "Hide while no device is connected",
    downHeading: "USBGuard isn’t running",
    downBody: "New USB devices aren’t being checked, and nothing here can be changed until the service starts.",
    downStart: "Start USBGuard",
    downStartHint: "Starting it asks for your password. Your rules are kept and apply again once it’s running.",
    downFooter: "The device list comes back when the service is running.",
    noServiceHeading: "USB Guard isn’t running",
    noServiceBody: "The USB Guard service isn’t available. Start it with: systemctl --user start usb-sentinel",
    badSnapshot: "Unsupported snapshot",
    // settings page
    settingDefaultAnswer: "Default answer for a new device or mode:",
    settingDefaultAnswerNote: "A device that can type, like a keyboard, always starts on Keep blocked.",
    settingNotices: "Device connected notices:",
    settingNoticesKde: "Show KDE’s notices",
    settingNoticesUnknown: "Only for devices USB Guard doesn’t know",
    settingNoticesNever: "Never",
    settingNoticesNote: "Turns KDE’s “USB Device Detected” notice off. Blocked devices still get the question.",
    settingPulse: "When a device waits, pulse the tray icon for:",
    settingPulseOff: "Don’t pulse",
    settingPulseOne: "1 second",
    settingPulseMany: "{n} seconds",
    // tray
    trayTitle: "USB Guard",
    trayNone: "No USB devices connected",
    trayWaiting: "{name} is waiting for your decision",
    trayWaitingMany: "{n} devices are waiting for your decision",
    trayOne: "1 device connected, {state}",
    trayAllAllowed: "{n} devices connected, all allowed",
    trayBlockedSome: "{n} devices connected, {blocked} blocked",
    // footer / activity
    activityNone: "No activity yet",
    activityTitle: "Recent activity",
    showActivity: "Show activity",
    activityLine: "{time}  {text}"
}

// The buttons of an error note (the answer's on the question page, an
// action's elsewhere). One array for every note: the question page makes its
// note's buttons once and only shows them on an error.
var ERROR_ACTIONS = [{id: "retry", label: COPY.tryAgain, icon: ""},
                     {id: "copy", label: COPY.copyErrorDetails, icon: "copy"}]

// One pass, left to right: a value is never scanned again, so a device name
// containing "{mode}" stays literal. Same result as
// replace(/\{(\w+)\}/g, ...), written as a scan because this runs for every
// row on every snapshot and the regex callback is several times slower in QV4.
function isWordKey(k) {
    if (k.length === 0) return false
    for (var i = 0; i < k.length; i++) {
        var c = k.charCodeAt(i)
        if (!((c >= 48 && c <= 57) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c === 95)) return false
    }
    return true
}

function fmt(template, vars) {
    var t = String(template)
    var out = ""
    var i = 0
    for (;;) {
        var a = t.indexOf("{", i)
        if (a < 0) break
        var b = t.indexOf("}", a + 1)
        if (b < 0) break
        var k = t.substring(a + 1, b)
        if (vars && isWordKey(k) && vars[k] !== undefined) {
            out += t.substring(i, a) + String(vars[k])
            i = b + 1
        } else {
            out += t.substring(i, a + 1)
            i = a + 1
        }
    }
    return out + t.substring(i)
}

// ---------------------------------------------------------------- helpers
function arr(x) { return Array.isArray(x) ? x : [] }

// A label as a button's text: every "&" doubled, so Qt reads none of them as
// a mnemonic (an Alt shortcut that clicks the button). For labels that
// carry a device's name; the button shows the label itself.
function noMnemonic(t) { return String(t).replace(/&/g, "&&") }

function two(n) { return (n < 10 ? "0" : "") + n }

function hhmm(ts) {
    var d = new Date(ts * 1000)
    return two(d.getHours()) + ":" + two(d.getMinutes())
}

function cap(t) { return t ? t.charAt(0).toUpperCase() + t.slice(1) : t }

// "File transfer (MTP/PTP)" -> "File transfer"
function stripParen(label) {
    var t = String(label || "")
    return t.indexOf("(") < 0 ? t : t.replace(/\s*\([^)]*\)\s*$/, "")
}

// Mode label as used inside a sentence: "File transfer (MTP/PTP)" -> "file
// transfer", "USB tethering" stays.
function shortMode(label) {
    var t = stripParen(label)
    var c0 = t.charCodeAt(0), c1 = t.charCodeAt(1)
    return c0 >= 65 && c0 <= 90 && c1 >= 97 && c1 <= 122 ? t.charAt(0).toLowerCase() + t.slice(1) : t
}

function deviceMap(s) {
    var m = {}
    var ds = arr(s.devices)
    for (var i = 0; i < ds.length; i++) m[ds[i].key] = ds[i]
    return m
}

function findDevice(s, key) {
    var ds = arr(s.devices)
    for (var i = 0; i < ds.length; i++) if (ds[i].key === key) return ds[i]
    return null
}

function findMode(dev, ref) {
    var ms = dev ? arr(dev.modes) : []
    for (var i = 0; i < ms.length; i++) if (ms[i].ref === ref) return ms[i]
    return null
}

function findModeByLabel(dev, label) {
    var ms = dev ? arr(dev.modes) : []
    for (var i = 0; i < ms.length; i++) if (ms[i].label === label) return ms[i]
    return null
}

function currentMode(dev) {
    if (!dev) return null
    var ms = arr(dev.modes)
    if (dev.connected) {
        var m = findMode(dev, dev.connected.modeRef)
        if (m) return m
    }
    for (var i = 0; i < ms.length; i++) if (ms[i].inUse) return ms[i]
    return null
}

function noun(dev) { return dev && dev.icon === "phone" ? COPY.thisPhone : COPY.thisDevice }
function theNoun(dev) { return dev && dev.icon === "phone" ? COPY.thePhone : COPY.theDevice }

function nameOf(dev) { return dev ? dev.name : COPY.unknownDevice }

function visibleDevices(s, showBuiltin) {
    return arr(s.devices).filter(function (d) { return showBuiltin || !d.builtin })
}

function connectedCount(s) {
    return visibleDevices(s, false).filter(function (d) { return !!d.connected })
}

function cmdItem(cmd, args, label, hint) {
    var o = {cmd: cmd, args: args, label: label}
    if (hint !== undefined) o.hint = hint
    return o
}

// ---------------------------------------------------------------- parse
function parse(text) {
    var s
    try {
        s = JSON.parse(text)
    } catch (e) {
        return {ok: false, error: "Snapshot is not valid JSON: " + e.message}
    }
    if (s === null || typeof s !== "object" || Array.isArray(s))
        return {ok: false, error: "Snapshot is not an object"}
    if (s.schema !== 1)
        return {ok: false, error: COPY.badSnapshot + " (schema " + s.schema + ")"}
    s.prompts = arr(s.prompts)
    s.devices = arr(s.devices)
    s.activity = arr(s.activity)
    s.results = arr(s.results)
    s.outcomes = arr(s.outcomes)
    if (s.busy === undefined) s.busy = null
    return {ok: true, s: s}
}

// ---------------------------------------------------------------- tray
function trayState(s) {
    if (!s)
        return {status: "passive", icon: "idle", tooltip: COPY.noServiceHeading}
    if (s.usbguard !== "up")
        return {status: "attention", icon: "attention", tooltip: COPY.downHeading}
    var prompts = arr(s.prompts)
    if (prompts.length > 0) {
        var tip
        if (prompts.length === 1) {
            var dev = findDevice(s, prompts[0].key)
            tip = fmt(COPY.trayWaiting, {name: nameOf(dev)})
        } else {
            tip = fmt(COPY.trayWaitingMany, {n: prompts.length})
        }
        return {status: "attention", icon: "attention", tooltip: tip}
    }
    var conn = connectedCount(s)
    var n = conn.length
    if (n === 0)
        return {status: "passive", icon: "idle", tooltip: COPY.trayNone}
    var blocked = conn.filter(function (d) { return d.connected.state === "blocked" }).length
    var text
    if (n === 1)
        text = fmt(COPY.trayOne, {state: blocked ? COPY.statusBlocked : COPY.statusAllowed})
    else if (blocked === 0)
        text = fmt(COPY.trayAllAllowed, {n: n})
    else
        text = fmt(COPY.trayBlockedSome, {n: n, blocked: blocked})
    return {status: "active", icon: "active", tooltip: text}
}

// What needs attention, one mark per cause: each waiting question (key,
// device id and attention sequence, so a question rewritten for a new mode is
// a new mark) and USBGuard not running. The tray icon pulses for a while when
// a mark it hasn't seen appears (AttentionPulse.qml).
function attentionMarks(s) {
    if (!s)
        return []
    if (s.usbguard !== "up")
        return ["usbguard-down"]
    return arr(s.prompts).map(function (p) { return p.key + "#" + p.deviceId + "#" + p.attentionSeq })
}

// ---------------------------------------------------------------- settings
// The values of the two settings the service acts on as well. The widget
// stores them (config/main.xml, whose defaults are these) and sends them as
// they are (SetPreferences); the service knows the same strings.

// "Default answer for a new device or mode" (config defaultAnswer)
var ANSWER_ALLOW_ONCE = "allow-once"  // Allow until unplugged
var ANSWER_ALLOW_MODE = "allow-mode"  // Always allow
// "Device connected notices" (config connectedNotices)
var NOTICES_KDE = "kde"               // KDE's own notice
var NOTICES_UNKNOWN = "unknown"       // USB Guard's, for allowed devices it hasn't seen
var NOTICES_NEVER = "never"

// The allow answer a question offers first and focuses, by default. Keep
// blocked is never a setting: it is the safe answer, and the one a device
// that can type starts on whatever the setting says.
var DEFAULT_ANSWER = ANSWER_ALLOW_ONCE
// Which connected devices get a notice, by default.
var CONNECTED_NOTICES = NOTICES_UNKNOWN
// How long the tray icon pulses for a new question by default (the setting
// config/main.xml attentionSeconds; 0 turns the pulse off)
var PULSE_SECONDS = 3

// A setting's value as every part of the widget reads it: one of its values
// as it is, anything else (a hand-edited or an older config) its default.
function oneOf(value, values, fallback) {
    return values.indexOf(value) >= 0 ? value : fallback
}
function answerSetting(value) {
    return oneOf(value, [ANSWER_ALLOW_ONCE, ANSWER_ALLOW_MODE], DEFAULT_ANSWER)
}
function noticesSetting(value) {
    return oneOf(value, [NOTICES_KDE, NOTICES_UNKNOWN, NOTICES_NEVER], CONNECTED_NOTICES)
}
// "Device connected notices" as the settings page shows it and the service
// gets it. Whether KDE's own notice is on is kded's setting, not the
// widget's (KdeNotices.qml): kdeShown true (on, whether set here or in
// System Settings) makes it KDE's; false leaves the widget's choice between
// USB Guard's notice and none (a "kde" left from when KDE's was on reads as
// the default); null (kded not asked yet, or no answer) the setting as it is.
function connectedNotices(setting, kdeShown) {
    var value = noticesSetting(setting)
    if (kdeShown === true)
        return NOTICES_KDE
    if (kdeShown === false && value === NOTICES_KDE)
        return CONNECTED_NOTICES
    return value
}

// ---------------------------------------------------------------- pages
function latestOutcome(s, key) {
    var best = null
    var os = arr(s.outcomes)
    for (var i = 0; i < os.length; i++)
        if (os[i].key === key && (best === null || os[i].at >= best.at)) best = os[i]
    return best
}

function hasKey(list, key) {
    for (var i = 0; i < list.length; i++) if (list[i] === key) return true
    return false
}

// A question or outcome page remembers the name and icon of its device as it
// last saw it (name, icon; "" for none): the snapshot that ends a prompt may
// no longer list the device (one unplugged without a rule leaves the list
// with its grace period), and the outcome is still about it.
function withDevice(v, prev, s) {
    var d = findDevice(s, v.key)
    var kept = prev && prev.key === v.key && (prev.page === "question" || prev.page === "outcome")
    v.name = d ? d.name : kept && prev.name ? prev.name : ""
    v.icon = d ? d.icon : kept && prev.icon ? prev.icon : ""
    return v
}

// prev: the view returned last time (or null); expanded: popup is open.
// An outcome page is view state: it appears when the prompt being shown
// vanishes while the popup is open and stays until the popup collapses.
function nextView(prev, s, expanded, showBuiltin) {
    if (!s)
        return {page: "no-service", key: "", deviceId: 0, pending: [], sigs: [], name: "", icon: ""}
    if (s.usbguard !== "up")
        return {page: "down", key: "", deviceId: 0, pending: [], sigs: [], name: "", icon: ""}
    var prompts = arr(s.prompts)
    var pending = prompts.map(function (p) { return p.key })
    // a prompt's identity for "is this a new question": key + device id + attention seq
    var sigs = prompts.map(function (p) { return p.key + "#" + p.deviceId + "#" + p.attentionSeq })
    var prevSigs = prev && prev.sigs ? prev.sigs : []

    if (expanded && prev && prev.page === "outcome") {
        var cur = latestOutcome(s, prev.key)
        var fresh = sigs.some(function (g) { return !hasKey(prevSigs, g) })
        if (cur && !fresh)
            return withDevice({page: "outcome", key: prev.key, deviceId: cur.deviceId, pending: pending, sigs: sigs}, prev, s)
    }
    if (expanded && prev && prev.page === "question" && !hasKey(pending, prev.key)) {
        var o = latestOutcome(s, prev.key)
        if (o)
            return withDevice({page: "outcome", key: prev.key, deviceId: o.deviceId, pending: pending, sigs: sigs}, prev, s)
    }
    var any = visibleDevices(s, !!showBuiltin).some(function (d) { return !!d.connected })
    // A page the user opened (the list through "Show all devices", the
    // activity page) stays while the popup is open; only a new prompt
    // replaces it. The caller builds that prev from the current view's sigs.
    if (expanded && prev && (prev.page === "list" || prev.page === "activity")
            && !sigs.some(function (g) { return !hasKey(prevSigs, g) })) {
        var page = prev.page === "activity" ? "activity" : (any ? "list" : "empty")
        return {page: page, key: "", deviceId: 0, pending: pending, sigs: sigs, name: "", icon: ""}
    }
    if (prompts.length > 0)
        return withDevice({page: "question", key: prompts[0].key, deviceId: prompts[0].deviceId, pending: pending, sigs: sigs}, prev, s)
    return {page: any ? "list" : "empty", key: "", deviceId: 0, pending: pending, sigs: sigs, name: "", icon: ""}
}

// Whether a popup a device opened and nobody touched since closes itself on
// view (FullRepresentation keeps who opened it and whether it was touched):
// the outcome page of a question that ended without the user (unplugged,
// decided elsewhere, switched to a decided mode), with no other question
// waiting. The user's own answer keeps it open, for its Undo.
function closesItself(view, s) {
    if (!view || !s || view.page !== "outcome" || arr(s.prompts).length > 0)
        return false
    var o = latestOutcome(s, view.key)
    return o !== null && (o.kind === "unplugged" || o.kind === "resolved-elsewhere" || o.kind === "mode-switched")
}

// Status line at the top of the list page.
function listStatus(s) {
    if (arr(s.prompts).length > 0)
        return {kind: "waiting", text: trayState(s).tooltip}
    return {kind: "ok", text: COPY.nothingToDecide}
}

// ---------------------------------------------------------------- question
function effectOf(label, dev) {
    var l = String(label || "").toLowerCase()
    if (!l) return COPY.effectBare
    if (/photo/.test(l)) return COPY.effectPhotos
    if (/file transfer|mtp/.test(l)) return dev && dev.icon === "phone" ? COPY.effectFilesPhone : COPY.effectFiles
    if (/tether|network/.test(l)) return COPY.effectNetwork
    if (/modem|serial/.test(l)) return COPY.effectModem
    if (/adb|debugging/.test(l)) return COPY.effectDebug
    if (/storage/.test(l)) return COPY.effectStorage
    if (/keyboard|mouse|input/.test(l)) return COPY.effectInput
    if (/audio|midi/.test(l)) return COPY.effectAudio
    if (/camera/.test(l)) return COPY.effectCamera
    if (/printer/.test(l)) return COPY.effectPrinter
    if (/bluetooth/.test(l)) return COPY.effectBluetooth
    return fmt(COPY.effectOther, {mode: shortMode(label)})
}

function reasonText(r) {
    // the core sends keyboard-with-storage, -network, -file-transfer and -vendor
    var map = {storage: COPY.reasonStorage, keyboard: COPY.reasonKeyboard, "file-transfer": COPY.reasonMtp,
               mtp: COPY.reasonMtp, network: COPY.reasonTethering, tethering: COPY.reasonTethering,
               serial: COPY.reasonSerial, vendor: COPY.reasonVendor}
    return map[r] !== undefined ? map[r] : String(r)
}

// Risk reasons as function tokens: the core's "keyboard-with-storage" is
// storage plus a keyboard; plain tokens ("storage", "keyboard") pass as they are.
function reasonParts(reasons) {
    var out = []
    var add = function (t) { if (out.indexOf(t) < 0) out.push(t) }
    arr(reasons).forEach(function (r) {
        var t = String(r)
        if (t.indexOf("keyboard-with-") === 0) {
            add(t.slice(14))
            add("keyboard")
        } else {
            add(t)
        }
    })
    return out
}

// The storage-specific danger note: storage that also reports a keyboard.
function storageWithKeyboard(reasons) {
    var parts = reasonParts(reasons)
    return parts.indexOf("storage") >= 0 && parts.indexOf("keyboard") >= 0
}

function joinAnd(list) {
    if (list.length <= 1) return list.join("")
    return list.slice(0, -1).join(", ") + " and " + list[list.length - 1]
}

function dangerReasons(reasons) {
    var parts = reasonParts(reasons)
    var rs = parts.filter(function (r) { return r !== "keyboard" })
    if (parts.indexOf("keyboard") >= 0) rs.push("keyboard")
    return joinAnd(rs.map(reasonText))
}

function alsoConnected(s, key) {
    var names = visibleDevices(s, false)
        .filter(function (d) { return d.connected && d.key !== key })
        .map(function (d) { return d.name })
    if (names.length === 0) return ""
    var shown = names.slice(0, 3).join(", ")
    if (names.length > 3)
        shown = fmt(COPY.alsoConnectedMore, {names: shown, n: names.length - 3})
    return fmt(COPY.alsoConnected, {names: shown})
}

function answer(cmd, id, label, hint, o) {
    var a = {cmd: cmd, args: [id], label: label, hint: hint, primary: false, gated: false,
             confirmTwice: false, confirmLabel: ""}
    for (var k in o) a[k] = o[k]
    return a
}

// defaultAnswer: the "Default answer" setting (answerSetting reads it): the
// allow answer the question offers first and focuses.
function question(s, prompt, defaultAnswer) {
    var dev = findDevice(s, prompt.key)
    var c = dev ? dev.connected : null
    var name = nameOf(dev)
    var tools = []
    var pos = ""
    var ps = arr(s.prompts)
    if (ps.length > 1) {
        for (var i = 0; i < ps.length; i++)
            if (ps[i].key === prompt.key) pos = fmt(COPY.positionOf, {n: i + 1, total: ps.length})
    }
    var q = {heading: "", consequence: "", context: "", meta: "", risk: "none", positionText: pos,
             answers: [], more: [], tools: tools, gate: null, note: null, riskNote: null,
             busy: null, also: alsoConnected(s, prompt.key), key: prompt.key, deviceId: prompt.deviceId}
    if (!c) {
        q.heading = fmt(COPY.headingUnplugged, {name: name})
        return q
    }
    // risk is shown for blocked devices only (design section 6); allowed ones were decided
    var risk = c.state === "blocked" && c.risk ? c.risk.level : "none"
    q.risk = risk
    var mode = findMode(dev, c.modeRef)
    var label = mode ? mode.label : ""
    tools.push({id: "details", label: COPY.showDetails, text: detailsText(dev, c, label)})
    if (typeof c.ruleText === "string" && c.ruleText !== "")
        tools.push({id: "copyRule", label: COPY.copyRuleText, text: c.ruleText})
    var short = shortMode(label)
    var id = c.id

    // mode-switch note
    var prevLabel = c.previousMode ? c.previousMode.label : (typeof prompt.previousMode === "string" ? prompt.previousMode : "")
    if (prevLabel && label)
        q.note = {kind: "info", text: fmt(COPY.modeChanged, {from: cap(stripParen(prevLabel)), to: cap(stripParen(label))})}

    // context line: the device's other modes that already have an allow rule
    var others = arr(dev.modes).filter(function (m) { return m.ref !== c.modeRef && m.decision === "always-allowed" })
        .map(function (m) { return cap(stripParen(m.label)) })
    if (others.length > 0 && risk !== "danger")
        q.context = fmt(others.length === 1 ? COPY.contextAllowedOne : COPY.contextAllowedMany,
                        {modes: joinAnd(others), noun: noun(dev)})

    if (c.busy && s.busy) {
        var steps = s.busy.steps || 1
        q.busy = {request: s.busy.request, step: s.busy.step || 1, steps: steps,
                  text: steps > 1 ? fmt(COPY.waitingPasswordSteps, {step: s.busy.step || 1, steps: steps}) : COPY.waitingPassword,
                  detail: COPY.waitingPasswordDetail}
    }

    var blockDeviceCmd = dev.serial
        ? answer("BlockDevice", id, COPY.alwaysBlockDevice, COPY.alwaysBlockDeviceHint, {})
        : answer("BlockMode", id, COPY.alwaysBlockExact, COPY.alwaysBlockDeviceHint, {})

    if (risk === "danger") {
        q.heading = fmt(COPY.headingDanger, {name: name})
        q.consequence = fmt(COPY.consequenceDanger, {reasons: dangerReasons(c.risk.reasons),
                            id: dev.vendorId + ":" + c.productId, port: c.port})
        q.riskNote = {kind: "danger", text: storageWithKeyboard(c.risk.reasons) ? COPY.noteDangerStorage : COPY.noteDangerOther}
        q.gate = {label: COPY.gateLabel}
        q.answers = [
            answer("Dismiss", id, COPY.keepBlocked, COPY.keepBlockedDangerHint, {primary: true}),
            blockDeviceCmd,
            answer("AllowOnce", id, COPY.allowOnce, COPY.allowOnceHint, {gated: true}),
            answer("AllowMode", id, COPY.alwaysAllowDanger, short ? fmt(COPY.alwaysAllowModeHint, {name: name}) : fmt(COPY.alwaysAllowBareHint, {name: name}), {gated: true})
        ]
        q.meta = metaLine(c)
        return q
    }

    q.heading = short ? fmt(COPY.headingMode, {name: name, mode: short}) : fmt(COPY.headingBare, {name: name})
    var effect = effectOf(label, dev)
    q.consequence = prevLabel && label
        ? fmt(COPY.consequenceNewMode, {label: label, noun: noun(dev), effect: effect})
        : fmt(COPY.consequence, {effect: effect})
    q.meta = metaLine(c)
    if (risk === "caution") q.riskNote = {kind: "caution", text: COPY.noteCaution}
    else if (risk === "info") q.riskNote = {kind: "info", text: COPY.noteInfo}

    var twice = risk === "caution"
    var tw = twice ? {confirmTwice: true, confirmLabel: COPY.pressAgain} : {}
    // Copy table: "Always allow" alone for single-mode devices
    var single = arr(dev.modes).length === 1
    var allowLabel = short && !single ? fmt(COPY.alwaysAllowMode, {mode: short}) : COPY.alwaysAllowBare
    var allowHint = short && !single ? fmt(COPY.alwaysAllowModeHint, {name: name}) : fmt(COPY.alwaysAllowBareHint, {name: name})
    var allowMode = answer("AllowMode", id, allowLabel, allowHint, tw)
    var allowOnce = answer("AllowOnce", id, COPY.allowOnce, COPY.allowOnceHint, tw)
    var keep = answer("Dismiss", id, COPY.keepBlocked, COPY.keepBlockedHint, {})
    // a device that can type never gets initial focus on an allow, and its
    // answers stay in their order; otherwise the chosen answer comes first
    if (twice) {
        keep.primary = true
        q.answers = [allowMode, allowOnce, keep]
    } else if (answerSetting(defaultAnswer) === ANSWER_ALLOW_MODE) {
        allowMode.primary = true
        q.answers = [allowMode, allowOnce, keep]
    } else {
        allowOnce.primary = true
        q.answers = [allowOnce, allowMode, keep]
    }

    q.more.push(answer("BlockMode", id, short ? fmt(COPY.alwaysBlockMode, {mode: short}) : COPY.alwaysBlockBare, COPY.alwaysBlockModeHint, {}))
    if (c.canAllowDevice)
        q.more.push(answer("AllowDevice", id, fmt(COPY.allowDeviceQuestion, {name: name}), COPY.allowDeviceHint, tw))
    return q
}

// Plain text for "Show details" (copied, never shown as a block).
function detailsText(dev, c, label) {
    var lines = [dev.name, fmt(COPY.detailId, {id: dev.vendorId + ":" + c.productId})]
    if (dev.serial) lines.push(fmt(COPY.detailSerial, {serial: dev.serial}))
    if (label) lines.push(fmt(COPY.detailMode, {mode: label}))
    lines.push(metaLine(c))
    return lines.join("\n")
}

function metaLine(c) {
    return c.connectedAt
        ? fmt(COPY.metaPlugged, {time: hhmm(c.connectedAt), port: c.port})
        : fmt(COPY.metaPort, {port: c.port})
}

var ANSWERS = {AllowMode: true, AllowOnce: true, AllowDevice: true, Dismiss: true, BlockMode: true, BlockDevice: true}
// the actions whose every step removes one rule
var REMOVALS = {ForgetDevice: true, ForgetMode: true}

// Inline note for a finished request that this view sent. cmd (optional) is
// the method: answers to a question say the device is still blocked, other
// actions (Undo, Block now, Forget, ...) that nothing changed, a Forget
// that removed some of the rules before it stopped (results[].done) how far
// it got, and a Forget this mode that removed them all but failed (the device
// came back in that mode meanwhile) that the mode stays. A success with a
// message is a partial one (design section 7.5): the rule is saved, but a
// later step was cancelled or failed, and the service's message says what
// that leaves ("partial", no Try again).
function resultNote(s, request, name, cmd) {
    var rs = arr(s.results)
    for (var i = 0; i < rs.length; i++) {
        var r = rs[i]
        if (r.request !== request) continue
        if (r.ok) return {kind: r.message ? "partial" : "ok", text: r.message || "", details: "", retry: false}
        if (r.cancelled) return {kind: "cancelled", text: r.message || COPY.cancelled, details: "", retry: false}
        var done = typeof r.done === "number" ? r.done : 0
        var text = cmd === undefined || ANSWERS[cmd] === true ? fmt(COPY.failed, {name: name})
                 : cmd === "StartUsbGuard" ? COPY.startFailed
                 : REMOVALS[cmd] === true && done >= 1 && done < r.steps
                   ? fmt(COPY.partialFailed, {done: done, total: r.steps, name: name})
                 : cmd === "ForgetMode" && done >= 1 && done === r.steps
                   ? fmt(COPY.forgetModeInUse, {name: name})
                 : fmt(COPY.actionFailed, {name: name})
        return {kind: "error", text: text, details: r.message || "", retry: true}
    }
    return null
}

// What the control that sent `request` says while the password dialog is up.
function waitingText(s, request) {
    var b = s ? s.busy : null
    var steps = b && b.request === request ? (b.steps || 1) : 1
    return {text: steps > 1 ? fmt(COPY.waitingPasswordSteps, {step: b.step || 1, steps: steps}) : COPY.waitingPassword,
            detail: COPY.waitingPasswordDetail}
}

// ---------------------------------------------------------------- outcome
function undoAction(s, request) {
    var rs = arr(s.results)
    for (var i = 0; i < rs.length; i++)
        if (rs[i].request === request && rs[i].ok && rs[i].undoable)
            return [{cmd: "Undo", args: [request], label: COPY.undo}]
    return []
}

// seen: what the view remembers of the device (nextView's name and icon), for
// a device the snapshot no longer lists; "The device" when nothing is known.
function outcome(s, o, seen) {
    var dev = findDevice(s, o.key)
    var name = dev ? dev.name : seen && seen.name ? seen.name : COPY.unknownDevice
    var c = dev ? dev.connected : null
    var mode = o.mode || (currentMode(dev) ? currentMode(dev).label : "")
    var short = shortMode(mode)
    var r = {heading: "", body: "", note: "", detail: "", actions: [], modes: dev ? modeRows(dev) : [],
             badge: "none", modesTitle: "", icon: dev ? dev.icon : seen && seen.icon ? seen.icon : ""}
    var connectedHeading = short ? fmt(COPY.connectedFor, {name: name, mode: short}) : fmt(COPY.connected, {name: name})
    var blockedHeading = short ? fmt(COPY.blockedFor, {name: name, mode: short}) : fmt(COPY.blocked, {name: name})

    if (o.kind === "answered") {
        var undo = undoAction(s, o.request)
        switch (o.how) {
        case "always-allowed": r.heading = connectedHeading; r.note = COPY.outcomeAlways; r.actions = undo; break
        case "allowed-once": r.heading = connectedHeading; r.note = COPY.outcomeOnce; r.actions = undo; break
        case "always-blocked": r.heading = blockedHeading; r.note = COPY.outcomeBlocked; r.actions = undo; break
        case "device-allowed": r.heading = fmt(COPY.connected, {name: name}); r.note = COPY.outcomeDeviceAllowed; r.actions = undo; break
        case "device-blocked": r.heading = fmt(COPY.blocked, {name: name}); r.note = COPY.outcomeDeviceBlocked; r.actions = undo; break
        default:
            // kept blocked: nothing is saved, unless the mode already has an
            // allow rule (an Always allow that saved its rule, then couldn't
            // apply it), which lets it in the next time
            var kept = dev ? findModeByLabel(dev, o.mode) || currentMode(dev) : null
            r.heading = fmt(COPY.staysBlocked, {name: name})
            r.note = kept && kept.decision === "always-allowed" ? COPY.outcomeKeptAllowed : COPY.outcomeKept
        }
    } else if (o.kind === "resolved-elsewhere") {
        if (o.how === "allowed") {
            r.heading = connectedHeading
            r.note = COPY.outcomeElsewhereAllowed
            if (c && c.state === "allowed") r.actions = [cmdItem("BlockNow", [c.id], COPY.blockNow)]
        } else {
            r.heading = blockedHeading
            r.note = COPY.outcomeElsewhereBlocked
        }
    } else if (o.kind === "mode-switched") {
        var m = findModeByLabel(dev, o.mode)
        var blocked = m && m.decision === "always-blocked"
        r.heading = blocked ? blockedHeading : connectedHeading
        r.body = fmt(blocked ? COPY.switchBlocked : COPY.switchAllowed, {noun: noun(dev)})
        var prevLabel = c && c.previousMode ? c.previousMode.label : ""
        if (prevLabel) {
            r.note = fmt(COPY.switchNote, {from: cap(stripParen(prevLabel)), to: cap(stripParen(mode))})
            r.detail = fmt(COPY.switchDetail, {from: shortMode(prevLabel), the: theNoun(dev)})
        }
        if (c && c.state === "allowed") r.actions.push(cmdItem("BlockNow", [c.id], COPY.blockNow))
        if (m && m.ruleId > 0 && !(dev.deviceRule && dev.deviceRule.id === m.ruleId))
            r.actions.push(cmdItem("RemoveRule", [m.ruleId], COPY.askEachTime))
    } else {
        // unplugged, or a kind this version doesn't know
        r.heading = fmt(COPY.unplugged, {name: name})
    }
    // the badge on the device icon: green check or red block; none once unplugged
    if (o.kind === "mode-switched")
        r.badge = r.heading === blockedHeading ? "blocked" : "allowed"
    else if (o.kind === "answered" || o.kind === "resolved-elsewhere")
        r.badge = /^(always-allowed|allowed-once|device-allowed|allowed)$/.test(o.how) ? "allowed" : "blocked"
    // the mode table after an answer, when the device has more than one mode
    if (o.kind === "answered" && dev && arr(dev.modes).length > 1)
        r.modesTitle = dev.icon === "phone" ? COPY.modesUsed : COPY.modesUsedDevice
    return r
}

// ---------------------------------------------------------------- sections
function decisionLower(d) {
    switch (d) {
    case "always-allowed": return COPY.decisionAlwaysAllowed
    case "always-blocked": return COPY.decisionAlwaysBlocked
    case "allowed-once": return COPY.decisionAllowedOnce
    case "custom": return COPY.decisionCustom
    default: return COPY.decisionAsks
    }
}

function decisionShort(d) {
    switch (d) {
    case "always-allowed": return COPY.shortAlwaysAllowed
    case "always-blocked": return COPY.shortAlwaysBlocked
    case "allowed-once": return COPY.shortAllowedOnce
    case "custom": return COPY.shortCustom
    default: return COPY.shortAsks
    }
}

// A mode row's ⋮ menu: what can still be changed for that mode alone, then
// "Forget this mode" (its own rule and its memory, ForgetMode) unless it is
// the mode the device is plugged in with.
function modeMenu(dev, m) {
    var items = modeRuleMenu(dev, m)
    if (!m.inUse)
        items.push(cmdItem("ForgetMode", [dev.key, m.ref], COPY.forgetMode))
    return items
}

// The rule part of a mode's menu: allow or block an undecided mode, an
// exception to the device rule, or "Ask each time" (remove the mode's own rule).
function modeRuleMenu(dev, m) {
    var covered = dev.deviceRule && m.ruleId === dev.deviceRule.id
    var allow = cmdItem("SetModeRule", [m.ref, "allow"], COPY.allowThisMode)
    var block = cmdItem("SetModeRule", [m.ref, "block"], COPY.blockThisMode)
    if (m.decision === "always-allowed" || m.decision === "always-blocked") {
        if (covered) {
            if (!m.canSetRule) return []
            return [m.decision === "always-allowed" ? block : allow]   // an exception to the device rule
        }
        return m.ruleId > 0 ? [cmdItem("RemoveRule", [m.ruleId], COPY.askEachTime)] : []
    }
    if (m.decision === "custom") return []
    return m.canSetRule ? [allow, block] : []
}

var DECISION_TEXT = {}
function decisionText(d) {
    var k = d || "asks"
    var t = DECISION_TEXT[k]
    if (t === undefined) {
        t = cap(decisionLower(d))
        DECISION_TEXT[k] = t
    }
    return t
}

// The marker of the mode the device is connected with: "in use" while the
// device is allowed, "connected, blocked" while the kernel keeps it blocked.
function inUseText(dev, m) {
    if (!m.inUse) return ""
    return dev.connected && dev.connected.state !== "allowed" ? COPY.connectedBlocked : COPY.inUse
}

function modeRows(dev) {
    return arr(dev.modes).map(function (m) {
        return {ref: m.ref, label: m.label, icon: m.icon, inUse: !!m.inUse, inUseText: inUseText(dev, m), decision: m.decision || "asks",
                decisionText: decisionText(m.decision), menu: modeMenu(dev, m)}
    })
}

// A mode menu's entries (modeMenu) as one string: equal strings, equal menus.
// ModeTable rebuilds a mode's menu only when it changes; computed there, for
// the tables that show, not for every row of the list.
function menuSig(menu) {
    var p = ""
    for (var i = 0; i < menu.length; i++) p += menu[i].cmd + "\n" + menu[i].args.join("\n") + "\n" + menu[i].label + "|"
    return p
}

function hasRule(dev, target) {
    if (dev.deviceRule && dev.deviceRule.target === target) return true
    var want = target === "allow" ? "always-allowed" : "always-blocked"
    return arr(dev.modes).some(function (m) { return m.decision === want })
}

function rowSubtitle(dev, prompted) {
    var ms = arr(dev.modes)
    var c = dev.connected
    if (ms.length === 0)
        return arr(dev.customRules).length > 0 ? COPY.customRule : ""
    if (c) {
        var m = currentMode(dev)
        var status
        if (c.state === "blocked" && prompted) status = COPY.statusWaiting
        else if (c.state === "blocked" && (!m || m.decision === "asks")) status = COPY.statusBlocked
        else if (m) status = decisionLower(m.decision)
        else status = c.state === "allowed" ? COPY.statusAllowed : COPY.statusBlocked
        if (!m) return cap(status)
        return fmt(ms.length > 1 ? COPY.modeWord : COPY.labelStatus, {label: stripParen(m.label), status: status})
    }
    if (ms.length === 1)
        return fmt(COPY.labelStatus, {label: stripParen(ms[0].label), status: decisionLower(ms[0].decision)})
    return ms.map(function (m, i) {
        var l = i === 0 ? cap(shortMode(m.label)) : shortMode(m.label)
        return l + " " + decisionShort(m.decision)
    }).join(", ")
}

function rowBadge(dev, prompted) {
    var c = dev.connected
    if (c) {
        if (c.state === "allowed") return "allowed"
        return prompted ? "waiting" : "blocked"
    }
    if (hasRule(dev, "allow")) return "allowed"
    if (hasRule(dev, "block")) return "blocked"
    return "none"
}

function unblockAction(dev) {
    if (dev.deviceRule && dev.deviceRule.target === "block")
        return cmdItem("RemoveRule", [dev.deviceRule.id], COPY.unblock)
    var blocked = arr(dev.modes).filter(function (m) { return m.decision === "always-blocked" && m.ruleId > 0 })
    if (blocked.length === 1)
        return cmdItem("RemoveRule", [blocked[0].ruleId], COPY.unblock)
    return cmdItem("ForgetDevice", [dev.key], COPY.unblock)
}

function defaultAction(dev, prompted) {
    var c = dev.connected
    if (c) {
        if (c.state === "allowed") return cmdItem("BlockNow", [c.id], COPY.blockNow, COPY.blockNowHint)
        if (!prompted && hasRule(dev, "block")) return unblockAction(dev)
        return null
    }
    if (hasRule(dev, "allow")) return cmdItem("ForgetDevice", [dev.key], COPY.forget, COPY.forgetHint)
    if (hasRule(dev, "block")) return unblockAction(dev)
    return null
}

function rowExtra(dev) {
    var extra = []
    var c = dev.connected
    if (c && c.state === "allowed" && c.canAllowDevice && !dev.deviceRule)
        extra.push(cmdItem("AllowDevice", [c.id], COPY.allowDeviceRow, COPY.allowDeviceHint))
    arr(dev.customRules).forEach(function (r) {
        var it = cmdItem("RemoveRule", [r.id], COPY.removeCustomRule)
        it.text = r.text
        extra.push(it)
    })
    return extra
}

function buildRow(dev, p) {
    return {key: dev.key, icon: dev.icon, badge: rowBadge(dev, p), title: dev.name,
            subtitle: rowSubtitle(dev, p), defaultAction: defaultAction(dev, p),
            modes: modeRows(dev), extra: rowExtra(dev), busy: !!(dev.connected && dev.connected.busy),
            builtin: !!dev.builtin}
}

function promptedKeys(s) {
    var prompted = {}
    var ps = arr(s.prompts)
    for (var i = 0; i < ps.length; i++) prompted[ps[i].key] = true
    return prompted
}

function sections(s, showBuiltin) {
    var prompted = promptedKeys(s)
    var conn = [], off = []
    visibleDevices(s, showBuiltin).forEach(function (dev) {
        var row = buildRow(dev, prompted[dev.key] === true)
        ;(dev.connected ? conn : off).push(row)
    })
    var out = []
    if (conn.length) out.push({title: COPY.connectedSection, rows: conn})
    if (off.length) out.push({title: COPY.notConnectedSection, rows: off})
    return out
}

function hiddenBuiltinCount(s) {
    return arr(s.devices).filter(function (d) { return d.builtin && d.connected }).length
}

// Everything a list row is built from (model.js buildRow), as one string:
// equal strings, equal rows. Built from the device's own fields, which is much
// cheaper than building the row.
function rowSig(dev, prompted) {
    var c = dev.connected
    var p = (prompted ? "P" : "-") + (dev.builtin ? "B" : "-") + dev.icon + "\n" + dev.name + "\n"
        + (c ? c.id + c.state + (c.canAllowDevice ? 1 : 0) + (c.busy ? 1 : 0) + c.modeRef : "x")
    if (dev.deviceRule) p += "R" + dev.deviceRule.id + dev.deviceRule.target
    var ms = arr(dev.modes)
    for (var i = 0; i < ms.length; i++) {
        var m = ms[i]
        p += "|" + m.ref + m.decision + m.ruleId + (m.inUse ? 1 : 0) + (m.canSetRule ? 1 : 0) + m.icon + "\n" + m.label
    }
    var cr = arr(dev.customRules)
    for (var k = 0; k < cr.length; k++) p += "#" + cr[k].id + "\n" + cr[k].text
    return p
}

// The list page as one flat, ordered list for a keyed ListModel diff: the
// section, the flat values rows bind to, a signature and the full row (read
// by a row only when its signature changes). Same rows as sections().
// cache (optional, owned by the caller, starts as {}): the previous call's
// items by key; a device whose signature is unchanged keeps its item object,
// so a snapshot that changes one device rebuilds one row.
function listRows(s, showBuiltin, cache) {
    var prompted = promptedKeys(s)
    var conn = [], off = []
    var seen = {}
    var ds = visibleDevices(s, showBuiltin)
    for (var i = 0; i < ds.length; i++) {
        var dev = ds[i]
        var p = prompted[dev.key] === true
        var sig = rowSig(dev, p)
        var item = cache ? cache[dev.key] : undefined
        if (item === undefined || item.sig !== sig) {
            var r = buildRow(dev, p)
            item = {section: dev.connected ? COPY.connectedSection : COPY.notConnectedSection, key: r.key,
                    title: r.title, subtitle: r.subtitle, icon: r.icon, badge: r.badge, busy: r.busy, sig: sig, row: r}
            if (cache) cache[dev.key] = item
        }
        seen[dev.key] = true
        ;(dev.connected ? conn : off).push(item)
    }
    if (cache) {
        for (var k in cache) if (seen[k] !== true) delete cache[k]
    }
    return conn.concat(off)
}

// ---------------------------------------------------------------- activity
var ACTIVITY_ICONS = {
    "connected": "plug", "unplugged": "unplug", "mode-switched": "switch", "allowed": "allowed",
    "blocked": "blocked", "rule-removed": "forget", "usbguard-down": "warning", "usbguard-up": "shield"
}

function activityList(s) {
    var list = arr(s.activity).map(function (a, i) {
        return {at: a.at, i: i, key: a.key || "", kind: a.kind, time: hhmm(a.at), text: a.text,
                icon: ACTIVITY_ICONS[a.kind] || "info"}
    })
    // newest first; the daemon sends them newest first, so equal times keep its order
    list.sort(function (x, y) { return y.at - x.at || x.i - y.i })
    return list
}

function footer(s) {
    var l = activityList(s)
    if (l.length === 0)
        return {icon: "info", text: COPY.activityNone, action: null}
    return {icon: "history", text: fmt(COPY.activityLine, {time: l[0].time, text: l[0].text}),
            action: {id: "activity", label: COPY.showActivity}}
}

// Plain text for "Copy error details" on the USBGuard-down page: the state,
// failed results (newest first) and the USBGuard activity lines.
function downDetails(s) {
    var lines = ["usbguard: " + s.usbguard]
    arr(s.results).slice().sort(function (x, y) { return y.at - x.at })
        .forEach(function (r) { if (!r.ok && r.message) lines.push(hhmm(r.at) + "  " + r.message) })
    activityList(s).forEach(function (a) {
        if (/^usbguard-/.test(a.kind)) lines.push(fmt(COPY.activityLine, {time: a.time, text: a.text}))
    })
    return lines.join("\n")
}
