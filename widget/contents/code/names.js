// SPDX-License-Identifier: GPL-2.0-or-later
.pragma library

// One definition of the D-Bus names the widget talks to. Keep in sync with
// internal/api/names.go and the install.sh header.
var BUS_NAME = "io.github.usbsentinel.Sentinel"
var OBJECT_PATH = "/io/github/usbsentinel/Sentinel"
var INTERFACE = "io.github.usbsentinel.Sentinel1"
var PLASMOID_ID = "io.github.usbsentinel.tray"
// Plasma's system tray (a plugin id, not a D-Bus name): the containment the
// widget usually sits in (main.qml reads its pin and whether its popup shows)
var SYSTEM_TRAY = "org.kde.plasma.systemtray"

// Method signatures of the session API (design section 8), keyed by member.
// Backend.call wraps each argument by its type (argTypes): "u" as a D-Bus
// uint32, "a{sv}" as a dict, "s" as a string.
var SIGNATURES = {
    Attach: "", Detach: "",
    AllowMode: "u", AllowOnce: "u", AllowDevice: "u", Dismiss: "u",
    BlockNow: "u", BlockMode: "u", BlockDevice: "u",
    RemoveRule: "u", ForgetDevice: "s", ForgetMode: "ss", SetModeRule: "ss", Undo: "u",
    StartUsbGuard: "", Refresh: "",
    SetPreferences: "a{sv}",
    // not called by the widget: another applet calls it to open this popup,
    // which ShowRequested then does (main.qml)
    Show: ""
}

// The keys of SetPreferences(a{sv}); every value is a string.
var PREF_DEFAULT_ANSWER = "defaultAnswer"       // model.js ANSWER_*
var PREF_CONNECTED_NOTICES = "connectedNotices" // model.js NOTICES_*

// kded, whose devicenotifications module shows KDE's "USB Device Detected".
// Whether that notice is on is kded's own autoload setting for the module,
// the switch System Settings shows under Background Services: kded keeps it
// in its config file and honours it whenever it loads its modules
// (KdeNotices.qml; install.sh sets it at install time).
var KDED_SERVICE = "org.kde.kded6"
var KDED_PATH = "/kded"
var KDED_INTERFACE = "org.kde.kded6"
var KDED_NOTICE_MODULE = "devicenotifications"

function kdedCall(member, args, signature) {
    return {service: KDED_SERVICE, path: KDED_PATH, iface: KDED_INTERFACE, member: member,
            arguments: args, signature: signature}
}

// A call about KDED_NOTICE_MODULE, as org.kde.plasma.workspace.dbus's
// asyncCall takes it: member "isModuleAutoloaded" (its autoload setting),
// "loadModule" or "unloadModule" (the running module); each returns a bool.
function kdedMessage(member) {
    return kdedCall(member, [KDED_NOTICE_MODULE], "(s)")
}

// The call that changes KDED_NOTICE_MODULE's autoload setting
// (setModuleAutoloading, returns nothing); kded writes it to its own file.
function kdedAutoloadMessage(autoload) {
    return kdedCall("setModuleAutoloading", [KDED_NOTICE_MODULE, autoload === true], "(sb)")
}

// The bool in a finished reply, or null when it is an error or holds no
// bool. A bool may arrive wrapped as {value: b}.
function kdedReplyBool(reply) {
    if (reply.isError)
        return null
    var v = reply.value
    if (v !== null && typeof v === "object" && v.value !== undefined)
        v = v.value
    return typeof v === "boolean" ? v : null
}

// What went wrong with kded's answer to message (kdedMessage,
// kdedAutoloadMessage), for the log, or "" when nothing did. reply: the
// finished pending reply (isError, error.name, error.message, value).
// setModuleAutoloading answers nothing, and unloadModule's false says only
// that the module wasn't running.
function kdedReplyProblem(message, reply) {
    var call = "usb-sentinel: kded6 " + message.member + "("
             + message.arguments.map(function (a) { return JSON.stringify(a) }).join(", ") + ")"
    if (reply.isError)
        return call + " failed: " + reply.error.name + ": " + reply.error.message
    if (message.member === "setModuleAutoloading" || message.member === "unloadModule")
        return ""
    var b = kdedReplyBool(reply)
    if (b === null || (message.member === "loadModule" && b !== true)) {
        var v = reply.value
        if (v !== null && typeof v === "object" && v.value !== undefined)
            v = v.value
        return call + " returned " + v
    }
    return ""
}

// The complete type of each argument of a signature: "sa{sv}b" -> ["s",
// "a{sv}", "b"]. Basic types and a{sv} are all the session API uses.
function argTypes(signature) {
    var out = []
    for (var i = 0; i < signature.length; ) {
        var t = signature.substr(i, 5) === "a{sv}" ? "a{sv}" : signature.charAt(i)
        out.push(t)
        i += t.length
    }
    return out
}
