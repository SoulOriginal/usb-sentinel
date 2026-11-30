// SPDX-License-Identifier: GPL-2.0-or-later
// Run: make widget-test (one file by hand: README.md, Development; never on a real session bus)
// (the env var lets the tests read fixtures/*.json through XMLHttpRequest)
import QtQuick
import QtTest
import "../contents/code/model.js" as Model
import "../contents/code/names.js" as Names
import "../contents/code/guards.js" as Guards

TestCase {
    id: tc
    name: "model"

    readonly property string phoneKey: "1a2b%00NP7EXAMPLE001"

    function raw(name) {
        var xhr = new XMLHttpRequest()
        xhr.open("GET", Qt.resolvedUrl("fixtures/" + name + ".json"), false)
        xhr.send()
        return xhr.responseText
    }
    function fx(name) {
        var r = Model.parse(raw(name))
        verify(r.ok, "fixture " + name + " must parse: " + r.error)
        return r.s
    }
    // A recorded sequence (internal/runner TestRecordedSequences): what a
    // widget attached to the daemon received, step by step.
    function recording(name) {
        return JSON.parse(raw(name)).steps
    }
    // Replays a recording as the widget does: every snapshot through
    // nextView; an AttentionRequested opens the popup 400 ms later (main.qml).
    // Returns the frames: the page, its heading and its device icon.
    function replay(steps) {
        var frames = []
        var view = null
        var s = null
        var expanded = false
        var openAt = -1
        var show = function (at) {
            view = Model.nextView(view, s, expanded)
            var f = {at: at, page: view.page, seq: s.seq, heading: "", icon: ""}
            if (view.page === "question") {
                var p = s.prompts.filter(function (x) { return x.key === view.key })[0]
                var d = Model.findDevice(s, view.key)
                f.heading = Model.question(s, p).heading
                f.icon = d ? d.icon : ""
            } else if (view.page === "outcome") {
                var o = Model.outcome(s, Model.latestOutcome(s, view.key), view)
                f.heading = o.heading
                f.icon = o.icon
            }
            frames.push(f)
        }
        for (var i = 0; i < steps.length; i++) {
            var st = steps[i]
            if (!expanded && openAt >= 0 && st.at >= openAt && s !== null) {
                expanded = true
                show(openAt)
            }
            if (st.attention !== undefined) {
                if (openAt < 0)
                    openAt = st.at + 400
                continue
            }
            var r = Model.parse(JSON.stringify(st.snapshot))
            verify(r.ok, r.error)
            s = r.s
            show(st.at)
        }
        return frames
    }
    function labels(list) {
        return list.map(function (x) { return x.label })
    }
    function byCmd(list, cmd) {
        for (var i = 0; i < list.length; i++)
            if (list[i].cmd === cmd) return list[i]
        return null
    }
    function hhmm(ts) {
        var d = new Date(ts * 1000)
        return ("0" + d.getHours()).slice(-2) + ":" + ("0" + d.getMinutes()).slice(-2)
    }

    // ---- parse ----
    function test_parse() {
        var r = Model.parse(raw("a"))
        compare(r.ok, true)
        compare(r.s.schema, 1)
        compare(r.s.prompts.length, 1)
        compare(r.s.prompts[0].key, phoneKey)
        verify(!Model.parse("{not json").ok)
        verify(Model.parse("{not json").error.length > 0)
        verify(!Model.parse("").ok)
        verify(!Model.parse("[1]").ok)
        verify(!Model.parse("null").ok)
        verify(!Model.parse(undefined).ok)
        var bad = Model.parse('{"schema":2}')
        compare(bad.ok, false)
        // missing lists are filled in so views never meet undefined
        var min = Model.parse('{"schema":1,"usbguard":"up"}')
        compare(min.ok, true)
        compare(min.s.devices.length, 0)
        compare(min.s.prompts.length, 0)
        compare(min.s.outcomes.length, 0)
    }

    // ---- trayState ----
    function test_trayState() {
        var t = Model.trayState(fx("a"))
        compare(t.status, "attention")
        compare(t.icon, "attention")
        compare(t.tooltip, "Nimbus Phone is waiting for your decision")

        t = Model.trayState(fx("d"))
        compare(t.status, "active")
        compare(t.icon, "active")
        compare(t.tooltip, "2 devices connected, all allowed")

        t = Model.trayState(fx("f"))
        compare(t.status, "passive")
        compare(t.icon, "idle")
        compare(t.tooltip, "No USB devices connected")

        t = Model.trayState(fx("g"))
        compare(t.status, "attention")
        compare(t.tooltip, "USBGuard isn’t running")

        t = Model.trayState(null)
        compare(t.status, "passive")
        compare(t.tooltip, "USB Guard isn’t running")

        var s = fx("d")
        s.devices = [s.devices[0]]
        compare(Model.trayState(s).tooltip, "1 device connected, allowed")

        s = fx("a")
        s.prompts.push({key: "x", deviceId: 9, kind: "question"})
        compare(Model.trayState(s).tooltip, "2 devices are waiting for your decision")

        // a connected, blocked device that nobody is asked about
        s = fx("a")
        s.prompts = []
        compare(Model.trayState(s).status, "active")
        compare(Model.trayState(s).tooltip, "2 devices connected, 1 blocked")
    }

    // ---- nextView ----
    function test_nextView_prompt_is_question() {
        var s = fx("a")
        var v = Model.nextView(null, s, false)
        compare(v.page, "question")
        compare(v.key, phoneKey)
        compare(v.deviceId, 27)
        compare(Model.nextView(null, s, true).page, "question")
    }
    function test_nextView_prompt_vanishes_while_expanded_gives_outcome() {
        var q = Model.nextView(null, fx("a"), true)
        var v = Model.nextView(q, fx("i"), true)
        compare(v.page, "outcome")
        compare(v.key, phoneKey)
        // and it stays while the popup stays open, snapshot after snapshot
        var v2 = Model.nextView(v, fx("i"), true)
        compare(v2.page, "outcome")
        var v3 = Model.nextView(v2, fx("d"), true)
        compare(v3.page, "list")          // outcome gone from the snapshot: falls back to the list
    }
    function test_nextView_mode_switch_outcome() {
        var q = Model.nextView(null, fx("a"), true)
        var v = Model.nextView(q, fx("b"), true)
        compare(v.page, "outcome")
    }
    function test_nextView_collapse_returns_to_list() {
        var q = Model.nextView(null, fx("a"), true)
        var o = Model.nextView(q, fx("i"), true)
        compare(o.page, "outcome")
        var v = Model.nextView(o, fx("i"), false)
        compare(v.page, "list")
    }
    function test_nextView_vanish_while_collapsed_is_list() {
        var q = Model.nextView(null, fx("a"), false)
        compare(Model.nextView(q, fx("i"), false).page, "list")
    }
    function test_nextView_vanish_without_outcome_is_list() {
        var q = Model.nextView(null, fx("a"), true)
        var s = fx("d")
        compare(Model.nextView(q, s, true).page, "list")
    }
    function test_nextView_new_prompt_beats_outcome() {
        var q = Model.nextView(null, fx("a"), true)
        var o = Model.nextView(q, fx("i"), true)
        var s = fx("i")
        s.prompts = [{key: "3c4d%00WR5EXAMPLE001", deviceId: 33, kind: "question"}]
        var v = Model.nextView(o, s, true)
        compare(v.page, "question")
        compare(v.deviceId, 33)
    }
    function test_nextView_same_key_new_prompt_beats_outcome() {
        var q = Model.nextView(null, fx("a"), true)
        var o = Model.nextView(q, fx("i"), true)
        compare(o.page, "outcome")
        var s = fx("b2")                       // same phone key, new device id and attention seq
        var v = Model.nextView(o, s, true)
        compare(v.page, "question")
        compare(v.key, phoneKey)
        compare(v.deviceId, 29)
    }
    function test_nextView_outcome_kept_while_queue_waits() {
        // two prompts; the first is answered; its outcome shows, the queue waits behind it
        var s2 = fx("a")
        s2.prompts.push({key: "3c4d%00WR5EXAMPLE001", deviceId: 12, kind: "question"})
        var q = Model.nextView(null, s2, true)
        compare(q.key, phoneKey)
        var s3 = fx("i")
        s3.prompts = [{key: "3c4d%00WR5EXAMPLE001", deviceId: 12, kind: "question"}]
        var o = Model.nextView(q, s3, true)
        compare(o.page, "outcome")
        compare(Model.nextView(o, s3, true).page, "outcome")
        compare(Model.nextView(null, s3, true).page, "question")
    }
    function test_nextView_list_empty_down_noservice() {
        compare(Model.nextView(null, fx("d"), true).page, "list")
        compare(Model.nextView(null, fx("f"), true).page, "empty")
        compare(Model.nextView(null, fx("g"), true).page, "down")
        compare(Model.nextView(null, null, true).page, "no-service")
        compare(Model.nextView({page: "question", key: "x"}, null, true).page, "no-service")
        // down beats a lingering outcome page
        var o = {page: "outcome", key: phoneKey, pending: []}
        compare(Model.nextView(o, fx("g"), true).page, "down")
        // only built-in devices: empty, unless built-ins are shown
        var f = fx("f")
        compare(Model.nextView(null, f, true, true).page, "list")
    }
    function test_nextView_activity_is_sticky_while_expanded() {
        var a = {page: "activity", key: null, deviceId: 0}
        compare(Model.nextView(a, fx("d"), true).page, "activity")
        compare(Model.nextView(a, fx("d"), false).page, "list")
        compare(Model.nextView(a, fx("a"), true).page, "question")
    }

    // ---- question ----
    function test_question_normal() {
        var s = fx("a")
        var q = Model.question(s, s.prompts[0], "allow-mode")
        compare(q.heading, "Allow Nimbus Phone to connect for file transfer?")
        compare(q.consequence, "It’s blocked until you choose. If allowed, this computer can open the phone’s files and photos.")
        compare(q.context, "USB tethering is already always allowed for this phone.")
        compare(q.meta, "Plugged in at " + hhmm(1764061140) + ", port 1-3")
        compare(q.risk, "none")
        compare(q.positionText, "")
        compare(q.also, "Also connected: Wireless Receiver")
        compare(q.answers.length, 3)
        var a0 = q.answers[0]
        compare(a0.cmd, "AllowMode")
        compare(a0.args[0], 27)
        compare(a0.label, "Always allow file transfer")
        compare(a0.hint, "Nimbus Phone connects in this mode from now on")
        compare(a0.primary, true)
        compare(a0.gated, false)
        compare(a0.confirmTwice, false)
        compare(q.answers[1].cmd, "AllowOnce")
        compare(q.answers[1].label, "Allow until unplugged")
        compare(q.answers[1].hint, "Asks again the next time it’s plugged in")
        compare(q.answers[1].primary, false)
        compare(q.answers[2].cmd, "Dismiss")
        compare(q.answers[2].label, "Keep blocked")
        compare(q.answers[2].hint, "Nothing is saved, asks again next time")
        compare(q.more.length, 2)
        compare(q.more[0].cmd, "BlockMode")
        compare(q.more[0].label, "Always block file transfer")
        compare(q.more[0].hint, "Stays blocked in this mode, no more questions")
        compare(q.more[1].cmd, "AllowDevice")
        compare(q.more[1].label, "Always allow every mode of Nimbus Phone…")
        compare(q.more[1].hint, "Except keyboard and mouse. Asks for your password twice.")
        compare(q.gate, null)
        compare(q.note, null)
        compare(q.busy, null)
    }
    function test_question_mode_switch_to_undecided() {
        var s = fx("b2")
        var q = Model.question(s, s.prompts[0], "allow-mode")
        compare(q.heading, "Allow Nimbus Phone to connect for photo transfer?")
        compare(q.consequence, "Photo transfer (PTP) is new for this phone. If allowed, this computer can import its photos.")
        compare(q.note.kind, "info")
        compare(q.note.text, "Mode changed: File transfer → Photo transfer. The previous question was replaced.")
        compare(q.answers[0].label, "Always allow photo transfer")
        compare(q.context, "USB tethering is already always allowed for this phone.")
    }
    // ---- the default answer setting ----
    function cmds(list) {
        return list.map(function (a) { return a.cmd + (a.primary ? "*" : "") }).join(",")
    }
    function test_question_default_answer_data() {
        return [
            {tag: "no setting: until unplugged", answer: undefined, want: "AllowOnce*,AllowMode,Dismiss"},
            {tag: "until unplugged", answer: "allow-once", want: "AllowOnce*,AllowMode,Dismiss"},
            {tag: "always allow", answer: "allow-mode", want: "AllowMode*,AllowOnce,Dismiss"},
            {tag: "an unknown value: until unplugged", answer: "dismiss", want: "AllowOnce*,AllowMode,Dismiss"}
        ]
    }
    function test_question_default_answer(data) {
        compare(Model.DEFAULT_ANSWER, "allow-once")
        var s = fx("a")
        var q = Model.question(s, s.prompts[0], data.answer)
        // the chosen answer first and focused, the others in their order
        compare(cmds(q.answers), data.want)
        compare(q.answers.filter(function (a) { return a.primary }).length, 1)
        // what More choices holds does not change
        compare(cmds(q.more), "BlockMode,AllowDevice")
    }
    function test_question_default_answer_never_beats_the_risk_rules_data() {
        return [
            {tag: "caution, until unplugged", fixture: "caution", answer: "allow-once", want: "AllowMode,AllowOnce,Dismiss*"},
            {tag: "caution, always allow", fixture: "caution", answer: "allow-mode", want: "AllowMode,AllowOnce,Dismiss*"},
            {tag: "danger, until unplugged", fixture: "c", answer: "allow-once", want: "Dismiss*,BlockDevice,AllowOnce,AllowMode"},
            {tag: "danger, always allow", fixture: "c", answer: "allow-mode", want: "Dismiss*,BlockDevice,AllowOnce,AllowMode"}
        ]
    }
    function test_question_default_answer_never_beats_the_risk_rules(data) {
        var s = fx(data.fixture)
        compare(cmds(Model.question(s, s.prompts[0], data.answer).answers), data.want)
    }
    // ---- what makes the tray icon pulse (the pulse setting) ----
    function test_attention_marks() {
        compare(Model.attentionMarks(null).length, 0)
        compare(Model.attentionMarks(fx("d")).length, 0)
        compare(Model.attentionMarks(fx("a")).join("|"), "1a2b%00NP7EXAMPLE001#27#5")
        // a question rewritten for a new mode is a new question
        verify(Model.attentionMarks(fx("b2"))[0] !== Model.attentionMarks(fx("a"))[0])
        // USBGuard not running needs attention too
        compare(Model.attentionMarks(fx("g")).join("|"), "usbguard-down")
        compare(Model.PULSE_SECONDS, 3)
    }
    // ---- the settings' values (one normaliser, one set of constants) ----
    function test_setting_values_data() {
        return [
            {tag: "until unplugged", fn: "answerSetting", value: "allow-once", want: "allow-once"},
            {tag: "always allow", fn: "answerSetting", value: "allow-mode", want: "allow-mode"},
            {tag: "keep blocked is no default answer", fn: "answerSetting", value: "dismiss", want: "allow-once"},
            {tag: "an empty answer", fn: "answerSetting", value: "", want: "allow-once"},
            {tag: "no answer", fn: "answerSetting", value: undefined, want: "allow-once"},
            {tag: "KDE's notices", fn: "noticesSetting", value: "kde", want: "kde"},
            {tag: "only unknown devices", fn: "noticesSetting", value: "unknown", want: "unknown"},
            {tag: "never", fn: "noticesSetting", value: "never", want: "never"},
            {tag: "notices it doesn't know", fn: "noticesSetting", value: "sometimes", want: "unknown"},
            {tag: "no notices value", fn: "noticesSetting", value: undefined, want: "unknown"}
        ]
    }
    function test_setting_values(data) {
        compare(Model[data.fn](data.value), data.want)
    }
    function test_setting_constants() {
        compare(Model.ANSWER_ALLOW_ONCE, "allow-once")
        compare(Model.ANSWER_ALLOW_MODE, "allow-mode")
        compare(Model.NOTICES_KDE, "kde")
        compare(Model.NOTICES_UNKNOWN, "unknown")
        compare(Model.NOTICES_NEVER, "never")
        compare(Model.DEFAULT_ANSWER, Model.ANSWER_ALLOW_ONCE)
        compare(Model.CONNECTED_NOTICES, Model.NOTICES_UNKNOWN)
    }
    // config/main.xml keeps its own literals: its defaults must be model.js's
    function test_config_defaults_match_the_model() {
        var xhr = new XMLHttpRequest()
        xhr.open("GET", Qt.resolvedUrl("../contents/config/main.xml"), false)
        xhr.send()
        var xml = xhr.responseText
        function entryDefault(name) {
            var m = new RegExp('<entry name="' + name + '"[^>]*>[\\s\\S]*?<default>([^<]*)</default>').exec(xml)
            verify(m !== null, "main.xml has " + name)
            return m[1]
        }
        compare(entryDefault("defaultAnswer"), Model.DEFAULT_ANSWER)
        compare(entryDefault("connectedNotices"), Model.CONNECTED_NOTICES)
        compare(entryDefault("attentionSeconds"), String(Model.PULSE_SECONDS))
        compare(entryDefault("showBuiltin"), "false")
        compare(entryDefault("hideInPanelWhenIdle"), "false")
    }
    // ---- KDE's notice: what the widget shows and sends ----
    // kdeShown: kded's autoload setting for devicenotifications, null while unknown
    function test_connected_notices_data() {
        return [
            {tag: "on in kded: KDE's, whatever the setting", setting: "never", shown: true, want: "kde"},
            {tag: "on in kded, setting only unknown", setting: "unknown", shown: true, want: "kde"},
            {tag: "on in kded, setting KDE's", setting: "kde", shown: true, want: "kde"},
            {tag: "off in kded: the setting's choice, only unknown", setting: "unknown", shown: false, want: "unknown"},
            {tag: "off in kded: the setting's choice, never", setting: "never", shown: false, want: "never"},
            {tag: "off in kded, the setting still KDE's: the default", setting: "kde", shown: false, want: "unknown"},
            {tag: "off in kded, a setting it doesn't know: the default", setting: "sometimes", shown: false, want: "unknown"},
            {tag: "kded unknown: the setting", setting: "kde", shown: null, want: "kde"},
            {tag: "kded unknown, setting never", setting: "never", shown: null, want: "never"},
            {tag: "kded unknown, no setting", setting: undefined, shown: null, want: "unknown"}
        ]
    }
    function test_connected_notices(data) {
        compare(Model.connectedNotices(data.setting, data.shown), data.want)
    }
    // ---- KDE's notice: the kded calls and their answers (KdeNotices.qml) ----
    function test_kded_message_data() {
        return [{tag: "read", member: "isModuleAutoloaded"}, {tag: "off now", member: "unloadModule"},
                {tag: "on now", member: "loadModule"}]
    }
    function test_kded_message(data) {
        var m = Names.kdedMessage(data.member)
        compare(m.service, "org.kde.kded6")
        compare(m.path, "/kded")
        compare(m.iface, "org.kde.kded6")
        compare(m.member, data.member)
        compare(m.signature, "(s)")
        compare(m.arguments.length, 1)
        compare(m.arguments[0], "devicenotifications")
    }
    function test_kded_autoload_message_data() {
        return [{tag: "off", autoload: false}, {tag: "on", autoload: true}]
    }
    function test_kded_autoload_message(data) {
        var m = Names.kdedAutoloadMessage(data.autoload)
        compare(m.service, "org.kde.kded6")
        compare(m.path, "/kded")
        compare(m.iface, "org.kde.kded6")
        compare(m.member, "setModuleAutoloading")
        compare(m.signature, "(sb)")
        compare(m.arguments.length, 2)
        compare(m.arguments[0], "devicenotifications")
        compare(m.arguments[1], data.autoload)
        compare(typeof m.arguments[1], "boolean")
    }
    function test_kded_reply_bool_data() {
        return [
            {tag: "true", reply: {isError: false, value: true}, want: true},
            {tag: "false", reply: {isError: false, value: false}, want: false},
            {tag: "true, wrapped", reply: {isError: false, value: {value: true}}, want: true},
            {tag: "false, wrapped", reply: {isError: false, value: {value: false}}, want: false},
            {tag: "not a bool", reply: {isError: false, value: "true"}, want: null},
            {tag: "nothing", reply: {isError: false, value: undefined}, want: null},
            {tag: "an error", reply: {isError: true, error: {name: "org.freedesktop.DBus.Error.NoReply", message: "no answer"}}, want: null}
        ]
    }
    function test_kded_reply_bool(data) {
        compare(Names.kdedReplyBool(data.reply), data.want)
    }
    function test_kded_reply_problem_data() {
        var gone = {isError: true, error: {name: "org.freedesktop.DBus.Error.ServiceUnknown", message: "kded6 is gone"}}
        return [
            {tag: "read: true", message: Names.kdedMessage("isModuleAutoloaded"), reply: {isError: false, value: true}, want: ""},
            {tag: "read: false", message: Names.kdedMessage("isModuleAutoloaded"), reply: {isError: false, value: {value: false}}, want: ""},
            {tag: "read: not a bool", message: Names.kdedMessage("isModuleAutoloaded"), reply: {isError: false, value: "yes"},
             want: 'usb-sentinel: kded6 isModuleAutoloaded("devicenotifications") returned yes'},
            {tag: "read: an error", message: Names.kdedMessage("isModuleAutoloaded"), reply: gone,
             want: 'usb-sentinel: kded6 isModuleAutoloaded("devicenotifications") failed: org.freedesktop.DBus.Error.ServiceUnknown: kded6 is gone'},
            // setModuleAutoloading answers nothing
            {tag: "set: done", message: Names.kdedAutoloadMessage(false), reply: {isError: false, value: undefined}, want: ""},
            {tag: "set: an error", message: Names.kdedAutoloadMessage(true), reply: gone,
             want: 'usb-sentinel: kded6 setModuleAutoloading("devicenotifications", true) failed: org.freedesktop.DBus.Error.ServiceUnknown: kded6 is gone'},
            {tag: "load: done", message: Names.kdedMessage("loadModule"), reply: {isError: false, value: {value: true}}, want: ""},
            {tag: "load: false", message: Names.kdedMessage("loadModule"), reply: {isError: false, value: false},
             want: 'usb-sentinel: kded6 loadModule("devicenotifications") returned false'},
            {tag: "load: an error", message: Names.kdedMessage("loadModule"), reply: gone,
             want: 'usb-sentinel: kded6 loadModule("devicenotifications") failed: org.freedesktop.DBus.Error.ServiceUnknown: kded6 is gone'},
            // unloadModule's false says only that the module wasn't running
            {tag: "unload: done", message: Names.kdedMessage("unloadModule"), reply: {isError: false, value: true}, want: ""},
            {tag: "unload: wasn't running", message: Names.kdedMessage("unloadModule"), reply: {isError: false, value: false}, want: ""},
            {tag: "unload: an error", message: Names.kdedMessage("unloadModule"), reply: gone,
             want: 'usb-sentinel: kded6 unloadModule("devicenotifications") failed: org.freedesktop.DBus.Error.ServiceUnknown: kded6 is gone'}
        ]
    }
    function test_kded_reply_problem(data) {
        compare(Names.kdedReplyProblem(data.message, data.reply), data.want)
    }
    // ---- the views' timing guards (guards.js) ----
    function test_guards() {
        compare(Guards.CONFIRM_DELAY, 450)
        compare(Guards.PROMPT_GUARD, 400)
        // a request the idle service has no result for is given up after 5 s
        compare(Guards.STALE_AFTER, 5000)
        // an untouched auto-open shows how its question ended for 2 s, then closes
        compare(Guards.AUTO_CLOSE, 2000)
    }
    function test_names_argument_types() {
        compare(Names.argTypes("").length, 0)
        compare(Names.argTypes("u").join("|"), "u")
        compare(Names.argTypes("ss").join("|"), "s|s")
        compare(Names.argTypes("a{sv}").join("|"), "a{sv}")
        compare(Names.argTypes("sa{sv}b").join("|"), "s|a{sv}|b")
        compare(Names.SIGNATURES.SetPreferences, "a{sv}")
        compare(Names.SIGNATURES.Show, "")
        compare(Names.PREF_DEFAULT_ANSWER, "defaultAnswer")
    }
    function test_question_caution() {
        var s = fx("caution")
        var q = Model.question(s, s.prompts[0])
        compare(q.risk, "caution")
        compare(q.heading, "Allow Wireless Receiver to connect for mouse and keyboard?")
        compare(q.riskNote.kind, "caution")
        compare(q.riskNote.text, "It can type. Mice and receivers often do, for macros. Allow it only if it’s yours.")
        compare(q.gate, null)
        var allows = q.answers.filter(function (a) { return a.cmd === "AllowMode" || a.cmd === "AllowOnce" })
        compare(allows.length, 2)
        allows.forEach(function (a) {
            compare(a.confirmTwice, true)
            compare(a.gated, false)
            compare(a.confirmLabel, "Press again to allow typing")
        })
        var keep = byCmd(q.answers, "Dismiss")
        compare(keep.confirmTwice, false)
        compare(keep.primary, true)          // focus never lands on an allow for a typing device
        compare(byCmd(q.answers, "AllowMode").primary, false)
        // receivers have a keyboard interface: no whole-device allow
        compare(byCmd(q.more, "AllowDevice"), null)
        compare(byCmd(q.more, "BlockMode").confirmTwice, false)
        // single-mode device: bare label (Copy table)
        compare(byCmd(q.answers, "AllowMode").label, "Always allow")
        compare(byCmd(q.answers, "AllowMode").hint, "Wireless Receiver connects from now on")
    }
    function test_question_danger() {
        var s = fx("c")
        var q = Model.question(s, s.prompts[0])
        compare(q.risk, "danger")
        compare(q.heading, "USB Flash Disk says it’s also a keyboard")
        compare(q.consequence, "It reports storage and a keyboard. ID 1234:5678 on port 1-2.")
        compare(q.riskNote.kind, "danger")
        compare(q.riskNote.text, "Flash drives don’t type. A device that does can run commands here as if it were you. This is a common attack.")
        compare(q.gate.label, "I know this device and trust it to type")
        // safe answers first
        compare(q.answers.map(function (a) { return a.cmd }).join(","), "Dismiss,BlockDevice,AllowOnce,AllowMode")
        compare(q.answers[0].label, "Keep blocked")
        compare(q.answers[0].hint, "Asks again the next time it’s plugged in")
        compare(q.answers[0].primary, true)
        compare(q.answers[1].label, "Always block this device")
        compare(q.answers[1].hint, "It won’t be asked about again")
        compare(q.answers[1].gated, false)
        compare(q.answers[2].label, "Allow until unplugged")
        compare(q.answers[2].gated, true)
        compare(q.answers[3].label, "Always allow")
        compare(q.answers[3].gated, true)
        compare(q.answers[0].gated, false)
        compare(q.answers.filter(function (a) { return a.primary }).length, 1)
        compare(q.more.length, 0)
        compare(byCmd(q.answers, "AllowDevice"), null)
        compare(q.context, "")
    }
    function test_question_danger_without_serial_blocks_exact_mode() {
        var s = fx("c")
        s.devices[0].serial = ""
        var q = Model.question(s, s.prompts[0])
        compare(q.answers[1].cmd, "BlockMode")
        compare(q.answers[1].label, "Always block this exact device")
    }
    function test_question_info_note() {
        var s = fx("a")
        s.devices[0].connected.risk = {level: "info", reasons: []}
        var q = Model.question(s, s.prompts[0])
        compare(q.risk, "info")
        compare(q.riskNote.kind, "info")
        compare(q.riskNote.text, "It can route your traffic.")
        compare(q.answers[0].confirmTwice, false)
        compare(q.answers[0].primary, true)
    }
    function test_question_queue() {
        var s = fx("a")
        s.prompts.push({key: "3c4d%00WR5EXAMPLE001", deviceId: 12, kind: "question"})
        compare(Model.question(s, s.prompts[0]).positionText, "1 of 2")
        compare(Model.question(s, s.prompts[1]).positionText, "2 of 2")
    }
    function test_question_busy_and_two_steps() {
        var s = fx("h")
        var q = Model.question(s, s.prompts[0])
        compare(q.busy.text, "Waiting for your password…")
        compare(q.busy.detail, "Enter it in the dialog that opened. Cancel there to go back.")
        s.busy = {request: 4, step: 1, steps: 2}
        compare(Model.question(s, s.prompts[0]).busy.text, "Waiting for password 1 of 2…")
        s.busy = null
        compare(Model.question(s, s.prompts[0]).busy, null)
    }
    function test_question_unplugged_while_lingering() {
        var s = fx("a")
        s.devices[0].connected = null
        var q = Model.question(s, s.prompts[0])
        compare(q.answers.length, 0)
        compare(q.heading, "Nimbus Phone was unplugged")
    }
    function test_question_unknown_mode_uses_bare_labels() {
        var s = fx("a")
        s.devices[0].modes = []
        var q = Model.question(s, s.prompts[0])
        compare(q.heading, "Allow Nimbus Phone to connect?")
        compare(byCmd(q.answers, "AllowMode").label, "Always allow")
    }
    function test_resultNote() {
        var j = fx("j")
        var n = Model.resultNote(j, 3, "Nimbus Phone")
        compare(n.kind, "cancelled")
        compare(n.text, "Password dialog closed. Nothing was changed.")
        compare(n.retry, false)
        var k = fx("k")
        n = Model.resultNote(k, 3, "Nimbus Phone")
        compare(n.kind, "error")
        compare(n.text, "Couldn’t save the rule. Nimbus Phone is still blocked.")
        compare(n.details, "org.usbguard.Error: Cannot append rule")
        compare(n.retry, true)
        compare(Model.resultNote(k, 99, "x"), null)
        compare(Model.resultNote(fx("i"), 3, "x").kind, "ok")
    }

    // ---- outcome ----
    function test_outcome_answered() {
        var s = fx("i")
        var o = Model.outcome(s, s.outcomes[0])
        compare(o.heading, "Nimbus Phone is connected for file transfer")
        compare(o.note, "Always allowed from now on. Other new modes are still asked about.")
        compare(o.actions.length, 1)
        compare(o.actions[0].cmd, "Undo")
        compare(o.actions[0].args[0], 3)
        compare(o.actions[0].label, "Undo")
        compare(o.modes.length, 2)
        compare(o.modes[1].label, "File transfer (MTP/PTP)")
        compare(o.modes[1].inUse, true)
        compare(o.modes[1].decisionText, "Always allowed")
        // no Undo when the result is no longer undoable
        s.results[0].undoable = false
        compare(Model.outcome(s, s.outcomes[0]).actions.length, 0)
    }
    function test_outcome_answered_variants() {
        var s = fx("i")
        var o = JSON.parse(JSON.stringify(s.outcomes[0]))
        o.how = "allowed-once"
        compare(Model.outcome(s, o).note, "Allowed until it’s unplugged.")
        o.how = "always-blocked"
        compare(Model.outcome(s, o).heading, "Nimbus Phone is blocked for file transfer")
        compare(Model.outcome(s, o).note, "Always blocked. It won’t be asked about again.")
        // kept blocked in a mode without a rule (fixture a: file transfer asks)
        var a = fx("a")
        o.how = "kept-blocked"
        compare(Model.outcome(a, o).heading, "Nimbus Phone stays blocked")
        compare(Model.outcome(a, o).note, "Nothing is saved. It will be asked about again next time.")
        compare(Model.outcome(a, o).actions.length, 0)
        o.how = "device-allowed"
        compare(Model.outcome(s, o).note, "Every mode is always allowed, except keyboard and mouse.")
    }
    function test_outcome_mode_switched() {
        var s = fx("b")
        var o = Model.outcome(s, s.outcomes[0])
        compare(o.heading, "Nimbus Phone is connected for USB tethering")
        compare(o.body, "You always allow this mode for this phone, so there’s nothing to decide.")
        compare(o.note, "Mode changed: File transfer → USB tethering")
        compare(o.detail, "The file transfer question was closed. It will be asked again the next time the phone uses that mode.")
        compare(o.actions.length, 2)
        compare(o.actions[0].cmd, "BlockNow")
        compare(o.actions[0].args[0], 28)
        compare(o.actions[0].label, "Block now")
        compare(o.actions[1].cmd, "RemoveRule")
        compare(o.actions[1].args[0], 9)
        // the mode is in use: its rule can go (asked about again), the mode stays remembered
        compare(o.actions[1].label, "Ask each time")
    }
    function test_outcome_resolved_elsewhere_and_unplugged() {
        var s = fx("i")
        var o = {key: s.outcomes[0].key, deviceId: 27, kind: "resolved-elsewhere", how: "allowed", mode: "File transfer (MTP/PTP)", request: 0, at: 1}
        var r = Model.outcome(s, o)
        compare(r.heading, "Nimbus Phone is connected for file transfer")
        compare(r.note, "It was allowed outside this popup, by a rule or the command line.")
        compare(r.actions[0].cmd, "BlockNow")
        o.how = "blocked"
        r = Model.outcome(s, o)
        compare(r.heading, "Nimbus Phone is blocked for file transfer")
        compare(r.actions.length, 0)
        o = {key: s.outcomes[0].key, deviceId: 27, kind: "unplugged", how: "", mode: "", request: 0, at: 1}
        r = Model.outcome(s, o)
        compare(r.heading, "Nimbus Phone was unplugged")
        compare(r.actions.length, 0)
        // device no longer in the snapshot
        o.key = "9999%00nobody"
        compare(Model.outcome(s, o).heading, "The device was unplugged")
    }

    // The daemon's own sequence for a blocked phone unplugged while it is asked
    // about (recorded: fixtures/unplug-sequence.json). The phone has no rule,
    // so the snapshot with its outcome no longer lists it; the outcome page
    // still names it and shows its icon, from the question it was showing.
    function test_recorded_unplug_outcome_names_the_device() {
        var frames = replay(recording("unplug-sequence"))
        compare(frames.map(function (f) { return f.page }).join(","), "list,question,question,question,outcome")
        var lingering = frames[3]
        compare(lingering.heading, "Nimbus Phone was unplugged")
        compare(lingering.icon, "phone")
        var out = frames[4]
        compare(out.heading, "Nimbus Phone was unplugged")
        compare(out.icon, "phone")
    }
    function test_outcome_of_a_device_nothing_is_known_about() {
        var s = fx("i")
        var o = {key: "9999%00nobody", deviceId: 27, kind: "unplugged", how: "", mode: "", request: 0, at: 1}
        var none = [undefined, null, {page: "outcome", key: "9999%00nobody", name: "", icon: ""}]
        for (var i = 0; i < none.length; i++) {
            compare(Model.outcome(s, o, none[i]).heading, "The device was unplugged")
            compare(Model.outcome(s, o, none[i]).icon, "")
        }
        // a listed device wins over what the view remembers of it
        o.key = phoneKey
        var r = Model.outcome(s, o, {page: "outcome", key: phoneKey, name: "Old Name", icon: "drive"})
        compare(r.heading, "Nimbus Phone was unplugged")
        compare(r.icon, "phone")
    }
    function test_nextView_remembers_the_device_of_its_question() {
        var a = fx("a")
        var q = Model.nextView(null, a, true)
        compare(q.name, "Nimbus Phone")
        compare(q.icon, "phone")
        // the outcome's snapshot no longer lists the device: the view keeps it
        var gone = fx("i")
        gone.devices = gone.devices.filter(function (d) { return d.key !== phoneKey })
        var o = Model.nextView(q, gone, true)
        compare(o.page, "outcome")
        compare(o.name, "Nimbus Phone")
        compare(o.icon, "phone")
        // and keeps it while the outcome stays
        var o2 = Model.nextView(o, gone, true)
        compare(o2.name, "Nimbus Phone")
        compare(o2.icon, "phone")
        // another device's question remembers that device, not this one
        var other = fx("a")
        other.prompts = [{key: "3c4d%00WR5EXAMPLE001", deviceId: 12, kind: "question", attentionSeq: 9}]
        var q2 = Model.nextView(o2, other, true)
        compare(q2.page, "question")
        compare(q2.name, "Wireless Receiver")
        // a page without a device remembers none
        var l = Model.nextView(null, fx("d"), true)
        compare(l.name, "")
        compare(l.icon, "")
    }

    // An auto-opened popup nobody touched closes itself on the outcome of a
    // question that ended without the user, once nothing else waits
    // (FullRepresentation keeps the rest: who opened it, whether it was touched).
    function test_closesItself_data() {
        return [
            {tag: "unplugged", kind: "unplugged", how: "", want: true},
            {tag: "allowed elsewhere", kind: "resolved-elsewhere", how: "allowed", want: true},
            {tag: "blocked elsewhere", kind: "resolved-elsewhere", how: "blocked", want: true},
            {tag: "switched to a decided mode", kind: "mode-switched", how: "always-allowed", want: true},
            {tag: "answered: Undo stays reachable", kind: "answered", how: "always-allowed", want: false},
            {tag: "kept blocked by the user", kind: "answered", how: "kept-blocked", want: false},
            {tag: "another question waits", kind: "unplugged", how: "", waiting: true, want: false},
            {tag: "on the question page", kind: "unplugged", how: "", page: "question", want: false},
            {tag: "on the list", kind: "unplugged", how: "", page: "list", want: false},
            {tag: "no outcome for its device", kind: "unplugged", how: "", key: "9999%00nobody", want: false}
        ]
    }
    function test_closesItself(data) {
        var s = fx("i")
        s.outcomes[0].kind = data.kind
        s.outcomes[0].how = data.how
        if (data.waiting)
            s.prompts = [{key: "3c4d%00WR5EXAMPLE001", deviceId: 12, kind: "question", attentionSeq: 9}]
        var v = {page: data.page || "outcome", key: data.key || phoneKey, deviceId: 27, pending: [], sigs: []}
        compare(Model.closesItself(v, s), data.want)
    }
    function test_closesItself_without_a_view_or_snapshot() {
        var v = {page: "outcome", key: phoneKey, deviceId: 27, pending: [], sigs: []}
        var s = fx("i")
        s.outcomes[0].kind = "unplugged"
        compare(Model.closesItself(null, s), false)
        compare(Model.closesItself(v, null), false)
        compare(Model.closesItself(v, s), true)
    }
    // The recorded unplug: the outcome page is one that closes itself.
    function test_recorded_unplug_outcome_closes_itself() {
        var steps = recording("unplug-sequence")
        var view = null
        var closes = []
        for (var i = 0; i < steps.length; i++) {
            if (steps[i].snapshot === undefined)
                continue
            var s = Model.parse(JSON.stringify(steps[i].snapshot)).s
            view = Model.nextView(view, s, true)
            closes.push(view.page + ":" + Model.closesItself(view, s))
        }
        compare(closes.join(","), "list:false,question:false,question:false,outcome:true")
    }

    // ---- sections ----
    function test_sections_overview() {
        var sec = Model.sections(fx("d"), false)
        compare(sec.length, 2)
        compare(sec[0].title, "Connected")
        compare(sec[1].title, "Not connected")
        compare(sec[0].rows.length, 2)
        compare(sec[1].rows.length, 2)

        var phone = sec[0].rows[0]
        compare(phone.key, phoneKey)
        compare(phone.title, "Nimbus Phone")
        compare(phone.subtitle, "USB tethering mode, always allowed")
        compare(phone.icon, "phone")
        compare(phone.badge, "allowed")
        compare(phone.defaultAction.cmd, "BlockNow")
        compare(phone.defaultAction.args[0], 28)
        compare(phone.defaultAction.label, "Block now")
        compare(phone.defaultAction.hint, "Until it’s plugged in again")

        var rec = sec[0].rows[1]
        compare(rec.title, "Wireless Receiver")
        compare(rec.subtitle, "Mouse and keyboard, always allowed")
        compare(rec.defaultAction.cmd, "BlockNow")

        var mouse = sec[1].rows[0]
        compare(mouse.title, "Gaming Mouse")
        compare(mouse.subtitle, "Mouse, always allowed")
        compare(mouse.badge, "allowed")
        compare(mouse.defaultAction.cmd, "ForgetDevice")
        compare(mouse.defaultAction.args[0], "3c4d%00GM3EXAMPLE001")
        compare(mouse.defaultAction.label, "Forget")
        compare(mouse.defaultAction.hint, "It will be asked about next time")

        var flash = sec[1].rows[1]
        compare(flash.title, "USB Flash Disk")
        compare(flash.subtitle, "Storage and keyboard, always blocked")
        compare(flash.badge, "blocked")
        compare(flash.defaultAction.cmd, "RemoveRule")
        compare(flash.defaultAction.args[0], 14)
        compare(flash.defaultAction.label, "Unblock")
    }
    function test_sections_phone_modes() {
        var phone = Model.sections(fx("d"), false)[0].rows[0]
        compare(phone.modes.length, 2)
        var tet = phone.modes[0]
        compare(tet.label, "USB tethering")
        compare(tet.inUse, true)
        compare(tet.decisionText, "Always allowed")
        compare(tet.icon, "network")
        compare(tet.ref, "1a2b:0002:Ef56Gh78")
        // in use: its own rule can go, the mode can't be forgotten
        compare(labels(tet.menu).join("|"), "Ask each time")
        compare(tet.menu[0].cmd, "RemoveRule")
        compare(tet.menu[0].args[0], 9)
        var mtp = phone.modes[1]
        compare(mtp.label, "File transfer (MTP/PTP)")
        compare(mtp.inUse, false)
        compare(mtp.decisionText, "Asks each time")
        compare(labels(mtp.menu).join("|"), "Always allow this mode|Always block this mode|Forget this mode")
        compare(mtp.menu[0].cmd, "SetModeRule")
        compare(mtp.menu[0].args.join(","), "1a2b:0001:Ab12Cd34,allow")
        compare(mtp.menu[1].args.join(","), "1a2b:0001:Ab12Cd34,block")
        compare(mtp.menu[2].cmd, "ForgetMode")
        compare(mtp.menu[2].args.join(","), "1a2b%00NP7EXAMPLE001,1a2b:0001:Ab12Cd34")
        // "Always allow every mode..." on an allowed, connected phone
        compare(phone.extra.length, 1)
        compare(phone.extra[0].cmd, "AllowDevice")
        compare(phone.extra[0].args[0], 28)
        compare(phone.extra[0].label, "Always allow every mode…")
        compare(phone.extra[0].hint, "Except keyboard and mouse. Asks for your password twice.")
    }
    function test_sections_mode_menu_under_device_rule() {
        var s = fx("d")
        var p = s.devices[0]
        p.deviceRule = {id: 20, target: "allow"}
        p.modes[0].ruleId = 20                        // covered by the device rule, no rule of its own
        p.modes[1].decision = "always-allowed"
        p.modes[1].ruleId = 20
        p.modes[1].canSetRule = true
        var row = Model.sections(s, false)[0].rows[0]
        compare(labels(row.modes[1].menu).join("|"), "Always block this mode|Forget this mode")
        compare(row.modes[1].menu[0].args[1], "block")
        // the device rule itself is never removed through a mode menu
        compare(byCmd(row.modes[0].menu, "RemoveRule"), null)
        // a block exception that has its own rule: back to the device rule, or forgotten
        p.modes[1].decision = "always-blocked"
        p.modes[1].ruleId = 21
        row = Model.sections(s, false)[0].rows[0]
        compare(labels(row.modes[1].menu).join("|"), "Ask each time|Forget this mode")
        compare(row.modes[1].decisionText, "Always blocked")
        // no extra "every mode" once a device rule exists
        compare(row.extra.length, 0)
    }
    // a connected mode that the kernel keeps blocked is not "in use"
    function test_sections_in_use_text_follows_connected_state() {
        var s = fx("d")
        var row = Model.sections(s, false)[0].rows[0]
        compare(row.modes[0].inUseText, "in use")
        compare(row.modes[1].inUseText, "")
        s.devices[0].connected.state = "blocked"
        row = Model.sections(s, false)[0].rows[0]
        compare(row.modes[0].inUse, true)
        compare(row.modes[0].inUseText, "connected, blocked")
        compare(row.modes[1].inUseText, "")
    }
    // a mode menu's signature (ModeTable keeps a mode's menu while it is equal):
    // equal for equal menus, different when an entry changes
    function test_menu_signature() {
        var s = fx("d")
        var rows = Model.modeRows(s.devices[0])
        var sig = function (r) { return Model.menuSig(r.menu) }
        compare(sig(Model.modeRows(fx("d").devices[0])[1]), sig(rows[1]))
        verify(sig(rows[0]) !== sig(rows[1]))
        // the other mode blocked: this mode's menu is the same
        s.devices[0].modes[0].decision = "always-blocked"
        compare(sig(Model.modeRows(s.devices[0])[1]), sig(rows[1]))
        // its own rule removed: its menu changes
        var t = fx("d")
        t.devices[0].modes[0].ruleId = 0
        verify(sig(Model.modeRows(t.devices[0])[0]) !== sig(rows[0]))
        compare(Model.menuSig([]), "")
    }
    // a mode marked in use on a device without a connected record (the core
    // never sends one: in use means connected) reads "in use", and nothing breaks
    function test_in_use_text_without_a_connected_record() {
        var dev = {connected: null, modes: [{ref: "a", inUse: true}, {ref: "b", inUse: false}]}
        compare(Model.inUseText(dev, dev.modes[0]), "in use")
        compare(Model.inUseText(dev, dev.modes[1]), "")
        var s = fx("d")
        s.devices[0].connected = null
        var rows = Model.modeRows(s.devices[0])
        compare(rows[0].inUse, true)
        compare(rows[0].inUseText, "in use")
        compare(rows[1].inUseText, "")
    }
    function test_sections_mode_menu_custom_and_once() {
        var s = fx("d")
        var m = s.devices[0].modes[1]
        m.decision = "custom"
        m.canSetRule = false
        var row = Model.sections(s, false)[0].rows[0]
        compare(row.modes[1].decisionText, "Decided by a custom rule")
        // a custom rule is not the mode's own: only the memory of the mode can go
        compare(labels(row.modes[1].menu).join("|"), "Forget this mode")
        m.decision = "allowed-once"
        m.canSetRule = true
        m.inUse = true
        row = Model.sections(s, false)[0].rows[0]
        compare(row.modes[1].decisionText, "Allowed until unplugged")
        compare(labels(row.modes[1].menu).join("|"), "Always allow this mode|Always block this mode")
    }
    // ---- a mode row's menu by state (Ask each time, Forget this mode) ----
    function test_mode_menu_by_state_data() {
        return [
            {tag: "asks, not in use", decision: "asks", ruleId: 0, inUse: false, canSetRule: true,
             want: "Always allow this mode|Always block this mode|Forget this mode"},
            {tag: "asks, in use", decision: "asks", ruleId: 0, inUse: true, canSetRule: true,
             want: "Always allow this mode|Always block this mode"},
            {tag: "own allow rule, not in use", decision: "always-allowed", ruleId: 9, inUse: false, canSetRule: false,
             want: "Ask each time|Forget this mode"},
            {tag: "own block rule, in use", decision: "always-blocked", ruleId: 9, inUse: true, canSetRule: false,
             want: "Ask each time"},
            {tag: "custom, in use", decision: "custom", ruleId: 30, inUse: true, canSetRule: false, want: ""},
            {tag: "nothing known, not in use", decision: "asks", ruleId: 0, inUse: false, canSetRule: false,
             want: "Forget this mode"}
        ]
    }
    function test_mode_menu_by_state(data) {
        var s = fx("d")
        var dev = s.devices[0]
        var m = dev.modes[1]
        m.decision = data.decision
        m.ruleId = data.ruleId
        m.inUse = data.inUse
        m.canSetRule = data.canSetRule
        var menu = Model.sections(s, false)[0].rows[0].modes[1].menu
        compare(labels(menu).join("|"), data.want)
        var ask = byCmd(menu, "RemoveRule")
        if (ask)
            compare(ask.args[0], data.ruleId)
        var forget = byCmd(menu, "ForgetMode")
        if (forget)
            compare(forget.args.join(","), dev.key + "," + m.ref)
        compare(Names.SIGNATURES.ForgetMode, "ss")
    }
    function test_sections_empty_and_builtin() {
        var f = fx("f")
        var hidden = Model.sections(f, false)
        compare(hidden.length, 1)
        compare(hidden[0].title, "Not connected")
        compare(hidden[0].rows.length, 3)
        compare(hidden[0].rows[0].title, "Nimbus Phone")
        compare(hidden[0].rows[0].subtitle, "USB tethering always allowed, file transfer asks")
        compare(hidden[0].rows[0].defaultAction.cmd, "ForgetDevice")
        var shown = Model.sections(f, true)
        compare(shown.length, 2)
        compare(shown[0].title, "Connected")
        compare(shown[0].rows.length, 2)
        compare(shown[0].rows[0].title, "Built-in Camera")
        compare(Model.hiddenBuiltinCount(f), 2)
        compare(Model.hiddenBuiltinCount(fx("d")), 0)
    }
    function test_sections_blocked_and_waiting() {
        var a = Model.sections(fx("a"), false)
        var phone = a[0].rows[0]
        compare(phone.badge, "waiting")
        compare(phone.subtitle, "File transfer mode, waiting for you")
        compare(phone.defaultAction, null)
        var s = fx("a")
        s.prompts = []
        phone = Model.sections(s, false)[0].rows[0]
        compare(phone.badge, "blocked")
        compare(phone.subtitle, "File transfer mode, blocked")
    }
    function test_sections_busy_and_custom_rules() {
        var s = fx("h")
        compare(Model.sections(s, false)[0].rows[0].busy, true)
        s = fx("d")
        s.devices[2].customRules = [{id: 31, text: "allow with-interface 08:*:*"}]
        var row = Model.sections(s, false)[1].rows[0]
        compare(row.extra.length, 1)
        compare(row.extra[0].cmd, "RemoveRule")
        compare(row.extra[0].args[0], 31)
        compare(row.extra[0].text, "allow with-interface 08:*:*")
    }
    function test_sections_synthetic_custom_rule_device() {
        var s = fx("d")
        s.devices.push({key: "rule%0031", name: "08:*:*", vendorId: "", serial: "", icon: "usb", builtin: false,
                        connected: null, modes: [], deviceRule: null,
                        customRules: [{id: 31, text: "allow with-interface 08:*:*"}]})
        var rows = Model.sections(s, false)[1].rows
        var r = rows[rows.length - 1]
        compare(r.title, "08:*:*")
        compare(r.subtitle, "Custom rule")
        compare(r.defaultAction, null)
        compare(r.extra[0].cmd, "RemoveRule")
    }
    function test_long_name_unchanged() {
        var long = ""
        for (var i = 0; i < 40; i++) long += "Very Long Device Name "
        var s = fx("a")
        s.devices[0].name = long
        var q = Model.question(s, s.prompts[0])
        compare(q.heading, "Allow " + long + " to connect for file transfer?")
        compare(Model.sections(s, false)[0].rows[0].title, long)
        compare(Model.trayState(s).tooltip, long + " is waiting for your decision")
        // markup-looking and invalid names pass through as data
        s.devices[0].name = "<b>x</b> �"
        compare(Model.sections(s, false)[0].rows[0].title, "<b>x</b> �")
    }

    // ---- footer, activity, alsoConnected ----
    function test_footer() {
        var f = Model.footer(fx("d"))
        compare(f.text, hhmm(1764061140 + 60) + "  Nimbus Phone switched to USB tethering, allowed by your rule")
        compare(f.action.label, "Show activity")
        compare(f.action.id, "activity")
        verify(f.icon.length > 0)
        var e = Model.footer(fx("g"))
        compare(e.text, hhmm(1764061140) + "  USBGuard stopped")
        var s = fx("d")
        s.activity = []
        f = Model.footer(s)
        compare(f.text, "No activity yet")
        compare(f.action, null)
    }
    function test_footer_picks_newest() {
        var s = fx("d")
        s.activity = [{at: 100, key: "", kind: "connected", text: "old"}, {at: 300, key: "", kind: "unplugged", text: "newest"},
                      {at: 200, key: "", kind: "connected", text: "mid"}]
        compare(Model.footer(s).text.indexOf("newest") > 0, true)
        var l = Model.activityList(s)
        compare(l.map(function (x) { return x.text }).join(","), "newest,mid,old")
    }

    // ---- strings ----
    function test_copy_is_complete_and_plain() {
        var n = 0
        for (var k in Model.COPY) {
            n++
            var v = Model.COPY[k]
            verify(typeof v === "string" || typeof v === "function", "COPY." + k)
        }
        verify(n > 40)
        compare(Model.COPY.keepBlocked, "Keep blocked")
        compare(Model.COPY.blockNow, "Block now")
    }
    function test_names() {
        // names.js is a separate library; check it loads and holds the agreed constants
        var xhr = new XMLHttpRequest()
        xhr.open("GET", Qt.resolvedUrl("../contents/code/names.js"), false)
        xhr.send()
        verify(xhr.responseText.indexOf("io.github.usbsentinel.Sentinel") >= 0)
        verify(xhr.responseText.indexOf("/io/github/usbsentinel/Sentinel") >= 0)
        verify(xhr.responseText.indexOf("io.github.usbsentinel.Sentinel1") >= 0)
        verify(xhr.responseText.indexOf("io.github.usbsentinel.tray") >= 0)
        verify(xhr.responseText.indexOf("SPDX-License-Identifier: GPL-2.0-or-later") === 3)
    }

    // ---- pages the user opens ----
    function test_nextView_list_is_sticky_while_browsing() {
        // "Show all devices" on a question page: the list stays while the popup is open
        var s = fx("a")
        var q = Model.nextView(null, s, true)
        var browse = {page: "list", key: "", deviceId: 0, pending: q.pending, sigs: q.sigs}
        var v = Model.nextView(browse, s, true)
        compare(v.page, "list")
        compare(Model.nextView(v, s, true).page, "list")
        // a new prompt takes over again
        compare(Model.nextView(v, fx("b2"), true).page, "question")
        // closing the popup returns to the question
        compare(Model.nextView(v, s, false).page, "question")
        // nothing connected any more: the sticky list becomes the empty page
        compare(Model.nextView(v, fx("f"), true).page, "empty")
    }
    function test_nextView_activity_survives_a_waiting_prompt() {
        var s = fx("a")
        var q = Model.nextView(null, s, true)
        var act = {page: "activity", key: "", deviceId: 0, pending: q.pending, sigs: q.sigs}
        compare(Model.nextView(act, s, true).page, "activity")
        compare(Model.nextView(act, s, false).page, "question")
    }
    function test_listStatus() {
        var st = Model.listStatus(fx("d"))
        compare(st.kind, "ok")
        compare(st.text, "Nothing needs your decision")
        st = Model.listStatus(fx("a"))
        compare(st.kind, "waiting")
        compare(st.text, "Nimbus Phone is waiting for your decision")
    }
    function test_question_tools_carry_their_text() {
        var s = fx("a")
        var q = Model.question(s, s.prompts[0])
        // no rule text in the snapshot: only the details
        compare(labels(q.tools).join("|"), "Show details")
        compare(q.tools[0].id, "details")
        compare(q.tools[0].text, "Nimbus Phone\nID 1a2b:0001\nSerial NP7EXAMPLE001\nMode File transfer (MTP/PTP)\nPlugged in at "
                + hhmm(1764061140) + ", port 1-3")
        s.devices[0].connected.ruleText = "block id 1a2b:0001 serial \"NP7EXAMPLE001\""
        q = Model.question(s, s.prompts[0])
        compare(labels(q.tools).join("|"), "Show details|Copy rule text")
        compare(q.tools[1].id, "copyRule")
        compare(q.tools[1].text, "block id 1a2b:0001 serial \"NP7EXAMPLE001\"")
    }
    function test_outcome_badge_and_modes_title() {
        var s = fx("i")
        var o = Model.outcome(s, s.outcomes[0])
        compare(o.badge, "allowed")
        compare(o.modesTitle, "Modes this phone has used")
        var b = fx("b")
        var ob = Model.outcome(b, b.outcomes[0])
        compare(ob.badge, "allowed")
        compare(ob.modesTitle, "")                       // mode switch: the note says it all
        var x = JSON.parse(JSON.stringify(s.outcomes[0]))
        x.how = "always-blocked"
        compare(Model.outcome(s, x).badge, "blocked")
        x.how = "kept-blocked"
        compare(Model.outcome(s, x).badge, "blocked")
        x = {key: s.outcomes[0].key, deviceId: 27, kind: "unplugged", how: "", mode: "", request: 0, at: 1}
        compare(Model.outcome(s, x).badge, "none")
        // a device that isn't a phone
        s.devices[0].icon = "storage"
        compare(Model.outcome(s, s.outcomes[0]).modesTitle, "Modes this device has used")
        // a single mode: no table
        s.devices[0].modes = [s.devices[0].modes[1]]
        compare(Model.outcome(s, s.outcomes[0]).modesTitle, "")
    }
    function test_mode_rows_carry_the_decision() {
        var phone = Model.sections(fx("d"), false)[0].rows[0]
        compare(phone.modes[0].decision, "always-allowed")
        compare(phone.modes[1].decision, "asks")
    }
    function test_footer_uses_the_history_icon() {
        compare(Model.footer(fx("d")).icon, "history")
        var s = fx("d")
        s.activity = []
        compare(Model.footer(s).icon, "info")
    }
    function test_downDetails() {
        var t = Model.downDetails(fx("g"))
        verify(t.indexOf("usbguard: down") === 0, t)
        verify(t.indexOf("USBGuard stopped") > 0, t)
        var s = fx("g")
        s.results = [{request: 9, ok: false, cancelled: false, message: "org.freedesktop.systemd1.NoSuchUnit", at: 1764061150,
                      undoable: false, steps: 1, done: 0}]
        verify(Model.downDetails(s).indexOf("org.freedesktop.systemd1.NoSuchUnit") > 0)
    }

    function test_fmt_single_pass() {
        compare(Model.fmt("{name} at {mode}", {name: "{mode}", mode: "x"}), "{mode} at x")
        compare(Model.fmt("{a b} {{x}} {missing}", {x: 1}), "{a b} {1} {missing}")
        compare(Model.fmt("no braces", {}), "no braces")
        compare(Model.fmt("{x", {x: 1}), "{x")
        compare(Model.fmt("{x}{x}", {x: "y"}), "yy")
        compare(Model.fmt("{x}", null), "{x}")
    }
    function test_listRows_flat_with_signatures() {
        var rows = Model.listRows(fx("d"), false)
        compare(rows.map(function (r) { return r.section + ":" + r.title }).join("|"),
                "Connected:Nimbus Phone|Connected:Wireless Receiver|Not connected:Gaming Mouse|Not connected:USB Flash Disk")
        compare(rows[0].subtitle, "USB tethering mode, always allowed")
        compare(rows[0].icon, "phone")
        compare(rows[3].badge, "blocked")
        compare(rows[0].row.defaultAction.cmd, "BlockNow")
        // equal snapshots give equal signatures; a changed mode changes only its row's
        var again = Model.listRows(fx("d"), false)
        for (var i = 0; i < rows.length; i++) compare(again[i].sig, rows[i].sig)
        var s = fx("d")
        s.devices[0].modes[1].decision = "always-blocked"
        s.devices[0].modes[1].ruleId = 40
        var changed = Model.listRows(s, false)
        verify(changed[0].sig !== rows[0].sig)
        compare(changed[1].sig, rows[1].sig)
        compare(changed[0].subtitle, rows[0].subtitle)
    }

    function test_question_danger_note_follows_the_risk_reasons_not_the_icon() {
        // the core's danger tokens: keyboard-with-storage, -network, -file-transfer, -vendor;
        // the icon is only a hint and never picks the note
        var s = fx("c")
        compare(s.devices[0].connected.risk.reasons.join(","), "keyboard-with-storage")
        s.devices[0].icon = "keyboard"
        var q = Model.question(s, s.prompts[0])
        compare(q.consequence, "It reports storage and a keyboard. ID 1234:5678 on port 1-2.")
        compare(q.riskNote.text, "Flash drives don’t type. A device that does can run commands here as if it were you. This is a common attack.")
        var cases = [["keyboard-with-file-transfer", "file transfer"], ["keyboard-with-network", "network access"],
                     ["keyboard-with-vendor", "vendor-specific functions"]]
        s.devices[0].icon = "drive"
        for (var i = 0; i < cases.length; i++) {
            s.devices[0].connected.risk.reasons = [cases[i][0]]
            q = Model.question(s, s.prompts[0])
            compare(q.consequence, "It reports " + cases[i][1] + " and a keyboard. ID 1234:5678 on port 1-2.")
            compare(q.riskNote.text, "Devices like this don’t type. A device that does can run commands here as if it were you. This is a common attack.")
        }
        // several functions with one keyboard
        s.devices[0].connected.risk.reasons = ["keyboard-with-file-transfer", "keyboard-with-network"]
        q = Model.question(s, s.prompts[0])
        compare(q.consequence, "It reports file transfer, network access and a keyboard. ID 1234:5678 on port 1-2.")
        // no core token is ever shown raw
        var all = ["keyboard-with-storage", "keyboard-with-network", "keyboard-with-file-transfer", "keyboard-with-vendor"]
        s.devices[0].connected.risk.reasons = all
        q = Model.question(s, s.prompts[0])
        compare(q.consequence, "It reports storage, network access, file transfer, vendor-specific functions and a keyboard. ID 1234:5678 on port 1-2.")
        verify(q.consequence.indexOf("keyboard-with") < 0 && q.consequence.indexOf("file-transfer") < 0, q.consequence)
    }
    // a Forget that removed some of the device's rules and then stopped: the note
    // says how far it got (results[].done), never "as it was"
    // A two-step answer whose second step was cancelled or failed: the rule
    // is saved, but the device stays as it is until it is plugged in again.
    // The service says so (design 7.5); it is no failure, so no Try again.
    function test_resultNote_partial_success_data() {
        return [
            {tag: "Always allow", cmd: "AllowMode", message: "Rule saved; the device stays blocked until you replug it."},
            {tag: "every mode", cmd: "AllowDevice", message: "Rule saved; the device stays blocked until you replug it."},
            {tag: "a mode menu", cmd: "SetModeRule", message: "Rule saved; the device stays allowed until you unplug it."}
        ]
    }
    function test_resultNote_partial_success(data) {
        var s = fx("a")
        s.results.push({request: 5, ok: true, cancelled: false, message: data.message, at: 1, undoable: false, steps: 2, done: 1})
        var n = Model.resultNote(s, 5, "Nimbus Phone", data.cmd)
        compare(n.kind, "partial")
        compare(n.text, data.message)
        compare(n.details, "")
        compare(n.retry, false)
        // a success without a message has nothing to say
        s.results[0].message = ""
        compare(Model.resultNote(s, 5, "Nimbus Phone", data.cmd).kind, "ok")
    }
    // Keep blocked in a mode that is always allowed (a partial success saved
    // its rule): it connects the next time, so nothing is "not saved"
    function test_outcome_kept_blocked_in_an_allowed_mode() {
        var s = fx("i")
        s.devices[0].connected.state = "blocked"
        var o = JSON.parse(JSON.stringify(s.outcomes[0]))
        o.how = "kept-blocked"
        var r = Model.outcome(s, o)
        compare(r.heading, "Nimbus Phone stays blocked")
        compare(r.note, "Blocked for now. This mode is always allowed, so it connects the next time it’s plugged in.")
        compare(r.badge, "blocked")
        compare(r.actions.length, 0)
        // without the outcome's mode, the mode it is plugged in with
        o.mode = ""
        compare(Model.outcome(s, o).note, "Blocked for now. This mode is always allowed, so it connects the next time it’s plugged in.")
        // another mode's rule doesn't count (fixture a: tethering is always allowed)
        var a = fx("a")
        o.mode = "File transfer (MTP/PTP)"
        compare(Model.outcome(a, o).note, "Nothing is saved. It will be asked about again next time.")
        // a device the snapshot no longer lists: nothing is known about a rule
        compare(Model.outcome({devices: [], results: []}, o, {name: "Nimbus Phone", icon: "phone"}).note,
                "Nothing is saved. It will be asked about again next time.")
    }
    function test_resultNote_partial_removal_data() {
        var removed = "Removed 1 of 2 rules. Password dialog closed."
        return [
            {tag: "Forget, 1 of 2 removed", cmd: "ForgetDevice", steps: 2, done: 1, message: removed,
             want: "Couldn’t finish: 1 of 2 rules removed. Gaming Mouse still has the rest."},
            {tag: "Forget this mode, 2 of 3 removed", cmd: "ForgetMode", steps: 3, done: 2, message: "Removed 2 of 3 rules. x.",
             want: "Couldn’t finish: 2 of 3 rules removed. Gaming Mouse still has the rest."},
            {tag: "Forget, none removed", cmd: "ForgetDevice", steps: 2, done: 0, message: "org.usbguard.Error: x",
             want: "Couldn’t change the rules. Gaming Mouse is as it was."},
            {tag: "no done in the result", cmd: "ForgetDevice", steps: 2, done: undefined, message: "org.usbguard.Error: x",
             want: "Couldn’t change the rules. Gaming Mouse is as it was."},
            // the rest of a multi-step request is no rule removal
            {tag: "Undo, 1 of 2 done", cmd: "Undo", steps: 2, done: 1, message: "Step 2 of 2 failed: x. The steps before it were applied.",
             want: "Couldn’t change the rules. Gaming Mouse is as it was."},
            // Forget this mode removed every rule, but the device came back in that
            // mode meanwhile, so the mode wasn't forgotten
            {tag: "Forget this mode, all removed, mode in use", cmd: "ForgetMode", steps: 1, done: 1,
             message: "Removed 1 of 1 rules. The device is using this mode now.",
             want: "Rules removed, but Gaming Mouse is using this mode now, so it stays in the list."},
            {tag: "Forget this mode, both removed, mode in use", cmd: "ForgetMode", steps: 2, done: 2,
             message: "Removed 2 of 2 rules. The device is using this mode now.",
             want: "Rules removed, but Gaming Mouse is using this mode now, so it stays in the list."},
            // only Forget this mode ends failed with every step done
            {tag: "Forget, all removed, failed", cmd: "ForgetDevice", steps: 2, done: 2, message: "x",
             want: "Couldn’t change the rules. Gaming Mouse is as it was."}
        ]
    }
    function test_resultNote_partial_removal(data) {
        var s = fx("d")
        var r = {request: 20, ok: false, cancelled: false, message: data.message, at: 3, undoable: false, steps: data.steps}
        if (data.done !== undefined)
            r.done = data.done
        s.results.push(r)
        var n = Model.resultNote(s, 20, "Gaming Mouse", data.cmd)
        compare(n.kind, "error")
        compare(n.text, data.want)
        compare(n.details, data.message)
        verify(n.retry)
    }
    function test_resultNote_for_actions_and_waiting_text() {
        var s = fx("i")
        s.results.push({request: 10, ok: false, cancelled: true, message: "Password dialog closed. Nothing was changed.", at: 1, undoable: false, steps: 1, done: 0})
        s.results.push({request: 11, ok: false, cancelled: false, message: "org.usbguard.Error: x", at: 2, undoable: false, steps: 1, done: 0})
        compare(Model.resultNote(s, 10, "Nimbus Phone", "Undo").kind, "cancelled")
        var e = Model.resultNote(s, 11, "Nimbus Phone", "Undo")
        compare(e.kind, "error")
        compare(e.text, "Couldn’t change the rules. Nimbus Phone is as it was.")
        compare(e.details, "org.usbguard.Error: x")
        compare(Model.resultNote(s, 11, "", "StartUsbGuard").text, "Couldn’t start USBGuard. It is still not running.")
        // answers keep their wording
        compare(Model.resultNote(s, 11, "Nimbus Phone", "AllowMode").text, "Couldn’t save the rule. Nimbus Phone is still blocked.")
        compare(Model.resultNote(s, 11, "Nimbus Phone").text, "Couldn’t save the rule. Nimbus Phone is still blocked.")
        // the password wait, with steps from the snapshot's busy for that request
        var w = Model.waitingText(s, 12)
        compare(w.text, "Waiting for your password…")
        compare(w.detail, "Enter it in the dialog that opened. Cancel there to go back.")
        s.busy = {request: 12, step: 2, steps: 2}
        compare(Model.waitingText(s, 12).text, "Waiting for password 2 of 2…")
        compare(Model.waitingText(s, 13).text, "Waiting for your password…")
        compare(Model.COPY.copied, "Copied")
        // a request that never got an answer reads as calm, not as an error
        var lost = Model.resultNote({results: [{request: -1, ok: false, cancelled: true, message: Model.COPY.requestLost}]}, -1, "x", "Undo")
        compare(lost.kind, "cancelled")
        compare(lost.text, "The request got no answer. Nothing was changed.")
    }
    function test_question_risk_only_for_blocked_devices() {
        // snapshots carry risk on allowed devices too (tethering = info); only blocked ones show it
        var s = fx("a")
        s.devices[0].connected.risk = {level: "info", reasons: []}
        s.devices[0].connected.state = "allowed"
        var q = Model.question(s, s.prompts[0])
        compare(q.risk, "none")
        compare(q.riskNote, null)
        s.devices[0].connected.risk = {level: "caution", reasons: ["keyboard"]}
        q = Model.question(s, s.prompts[0])
        compare(q.riskNote, null)
        compare(byCmd(q.answers, "AllowMode").confirmTwice, false)
        s.devices[0].connected.state = "blocked"
        compare(Model.question(s, s.prompts[0]).risk, "caution")
    }
    function test_activity_keeps_the_daemons_newest_first_order_for_ties() {
        var s = fx("d")
        s.activity = [{at: 200, key: "", kind: "allowed", text: "second, same second"},
                      {at: 200, key: "", kind: "connected", text: "first, same second"},
                      {at: 100, key: "", kind: "connected", text: "older"}]
        compare(Model.activityList(s).map(function (x) { return x.text }).join("|"),
                "second, same second|first, same second|older")
        compare(Model.footer(s).text, hhmm(200) + "  second, same second")
    }

    function test_listRows_cache_rebuilds_only_changed_devices() {
        var cache = {}
        var a = Model.listRows(fx("d"), false, cache)
        var b = Model.listRows(fx("d"), false, cache)
        compare(b.length, 4)
        for (var i = 0; i < b.length; i++) verify(b[i] === a[i], "row " + i + " reused")
        var s = fx("d")
        s.devices[1].connected.state = "blocked"
        s.devices[1].modes[0].decision = "asks"
        var c = Model.listRows(s, false, cache)
        verify(c[0] === a[0])
        verify(c[1] !== a[1])
        compare(c[1].subtitle, "Mouse and keyboard, blocked")
        // the same rows as without a cache
        var fresh = Model.listRows(s, false)
        compare(JSON.stringify(c.map(function (x) { return x.row })), JSON.stringify(fresh.map(function (x) { return x.row })))
        compare(JSON.stringify(Model.sections(s, false)[0].rows), JSON.stringify([fresh[0].row, fresh[1].row]))
        // a prompt for a device changes its row too
        s.prompts = [{key: s.devices[1].key, deviceId: 12, kind: "question", attentionSeq: 9}]
        var d = Model.listRows(s, false, cache)
        compare(d[1].subtitle, "Mouse and keyboard, waiting for you")
        // devices that went away leave the cache
        s.devices.pop()
        Model.listRows(s, false, cache)
        compare(Object.keys(cache).length, 3)
    }

    function test_keys_are_opaque_and_round_trip() {
        // the daemon percent-encodes physical keys (NUL as %00, % as %25): D-Bus strings can't hold NUL.
        // The widget never decodes them; it hands them back as they came.
        var s = fx("d")
        var key = "3c4d%00GM3%2500EXAMPLE001"
        s.devices[2].key = key
        var rows = Model.listRows(s, false)
        compare(rows[2].key, key)
        compare(rows[2].row.defaultAction.cmd, "ForgetDevice")
        compare(rows[2].row.defaultAction.args[0], key)
        compare(Model.sections(s, false)[1].rows[0].defaultAction.args[0], key)
        // and for a prompt and its outcome
        var a = fx("a")
        compare(a.prompts[0].key, "1a2b%00NP7EXAMPLE001")
        compare(Model.nextView(null, a, true).key, "1a2b%00NP7EXAMPLE001")
        compare(Model.question(a, a.prompts[0]).key, "1a2b%00NP7EXAMPLE001")
    }

    // ---- every fixture loads and renders without throwing ----
    function test_all_fixtures_render() {
        var names = ["a", "b", "b2", "c", "caution", "d", "e", "e2", "f", "g", "h", "i", "j", "k"]
        var expectPage = {a: "question", b: "list", b2: "question", c: "question", caution: "question", d: "list",
                          e: "question", e2: "question", f: "empty", g: "down", h: "question", i: "list", j: "question", k: "question"}
        names.forEach(function (n) {
            var s = fx(n)
            var v = Model.nextView(null, s, true)
            compare(v.page, expectPage[n], n)
            Model.trayState(s)
            Model.sections(s, true)
            Model.footer(s)
            s.prompts.forEach(function (p) { Model.question(s, p) })
            s.outcomes.forEach(function (o) { Model.outcome(s, o) })
        })
    }
}
