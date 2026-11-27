// SPDX-License-Identifier: GPL-2.0-or-later
// Run: make widget-test (one file by hand: README.md, Development; never on a real session bus)
// The widget's settings and what follows from them, outside the popup: the
// settings page (ConfigGeneral), the values sent to the service
// (Preferences), KDE's own notice switched through kded (KdeNotices) and the
// tray icon's pulse (AttentionPulse). How a setting shows in the popup is in
// tst_views.qml.
pragma ComponentBehavior: Bound
import QtQuick
import QtTest
import org.kde.kirigami as Kirigami
import "../contents/ui"
import "../contents/code/model.js" as Model

Item {
    id: root

    width: 650
    height: 500

    // Breeze Dark, set explicitly: an offscreen run doesn't load the Plasma colour scheme
    Kirigami.Theme.inherit: false
    Kirigami.Theme.colorSet: Kirigami.Theme.Window
    Kirigami.Theme.backgroundColor: "#202326"
    Kirigami.Theme.textColor: "#fcfcfc"
    Kirigami.Theme.disabledTextColor: "#a1a9b1"
    Kirigami.Theme.highlightColor: "#3daee9"
    Kirigami.Theme.negativeTextColor: "#da4453"
    Kirigami.Theme.neutralTextColor: "#f67400"
    Kirigami.Theme.positiveTextColor: "#27ae60"

    Rectangle {
        anchors.fill: parent
        color: Kirigami.Theme.backgroundColor
    }

    Component {
        id: prefsComp
        Preferences {}
    }
    Component {
        id: pulseComp
        AttentionPulse {}
    }
    // kded for KDE's "USB Device Detected" (KdeNotices, the settings page):
    // a stand-in in place of the session bus (FakeKded.qml)
    FakeKded {
        id: kded
    }
    Component {
        id: kdeNoticesComp
        KdeNotices {
            send: message => kded.send(message)
        }
    }
    Component {
        id: settingsComp
        ConfigGeneral {
            width: 600
            height: 500
            // never the session bus
            kdedSend: message => kded.send(message)
            kdedUp: true
        }
    }
    // main.qml's wiring of the two: the service is told KDE's notices
    // whenever kded has them on
    Component {
        id: wiredComp
        Item {
            id: wired
            property string setting: "unknown"
            readonly property alias kdeNotices: notices
            KdeNotices {
                id: notices
                send: message => kded.send(message)
                kdedUp: true
            }
            Preferences {
                backend: prefsBackend
                connectedNotices: Model.connectedNotices(wired.setting, notices.shown)
            }
        }
    }
    // stands in for the service the preferences go to (FakeBackend.qml)
    FakeBackend {
        id: prefsBackend
    }

    TestCase {
        id: tc
        name: "settings"
        when: windowShown

        // ---------------------------------------------------------------- helpers
        function raw(name) {
            const xhr = new XMLHttpRequest()
            xhr.open("GET", Qt.resolvedUrl("fixtures/" + name + ".json"), false)
            xhr.send()
            return xhr.responseText
        }
        function fx(name) {
            const r = Model.parse(raw(name))
            verify(r.ok, "fixture " + name + ": " + r.error)
            return r.s
        }
        function clickItem(item) {
            verify(item !== null, "item to click")
            verify(item.visible, "visible: " + item.objectName)
            mouseClick(item)
            wait(0)
        }

        // ---------------------------------------------------------------- the service, the default answer
        function test_preferences_go_to_the_service_on_attach_and_on_change() {
            prefsBackend.reset()
            prefsBackend.attached = false
            const p = createTemporaryObject(prefsComp, root, {backend: prefsBackend, defaultAnswer: "allow-mode"})
            compare(prefsBackend.calls.length, 0, "nothing before the service is attached")
            prefsBackend.attached = true
            compare(prefsBackend.calls.length, 1)
            compare(prefsBackend.calls[0].method, "SetPreferences")
            compare(prefsBackend.calls[0].signature, "a{sv}")
            compare(prefsBackend.calls[0].args[0].defaultAnswer, "allow-mode")
            compare(prefsBackend.calls[0].args[0].connectedNotices, "unknown")
            p.defaultAnswer = "allow-once"
            compare(prefsBackend.calls.length, 2)
            compare(prefsBackend.calls[1].args[0].defaultAnswer, "allow-once")
            p.connectedNotices = "never"
            compare(prefsBackend.calls.length, 3)
            compare(prefsBackend.calls[2].args[0].connectedNotices, "never")
            prefsBackend.calls = prefsBackend.calls.slice(0, 2)
            // the service restarts: attached again, sent again
            prefsBackend.attached = false
            prefsBackend.attached = true
            compare(prefsBackend.calls.length, 3)
            compare(prefsBackend.calls[2].args[0].defaultAnswer, "allow-once")
        }
        // a value the widget doesn't know (a hand-edited config) goes out as the
        // setting's default, as the popup and the settings page read it
        function test_preferences_send_known_values_only() {
            prefsBackend.reset()
            prefsBackend.attached = false
            createTemporaryObject(prefsComp, root, {backend: prefsBackend, defaultAnswer: "dismiss", connectedNotices: "sometimes"})
            prefsBackend.attached = true
            compare(prefsBackend.calls.length, 1)
            compare(prefsBackend.calls[0].args[0].defaultAnswer, "allow-once")
            compare(prefsBackend.calls[0].args[0].connectedNotices, "unknown")
        }
        // the service refuses them (an older daemon, say): it is logged, not dropped
        function test_preferences_refused_is_logged() {
            prefsBackend.reset()
            prefsBackend.failWith = {name: "io.github.usbsentinel.Sentinel1.Error.BadPreference", message: "Unknown preference value"}
            ignoreWarning('usb-sentinel refused the settings {"defaultAnswer":"allow-mode","connectedNotices":"never"}: '
                          + "io.github.usbsentinel.Sentinel1.Error.BadPreference: Unknown preference value")
            prefsBackend.attached = false
            createTemporaryObject(prefsComp, root, {backend: prefsBackend, defaultAnswer: "allow-mode", connectedNotices: "never"})
            prefsBackend.attached = true
            compare(prefsBackend.calls.length, 1)
            wait(0)
        }
        function test_settings_page_default_answer() {
            const page = createTemporaryObject(settingsComp, root)
            verify(page !== null)
            compare(page.cfg_defaultAnswer, "allow-once")
            const once = findChild(page, "answerAllowOnce"), always = findChild(page, "answerAllowMode")
            compare(once.text, "Allow until unplugged")
            compare(always.text, "Always allow")
            verify(once.checked && !always.checked)
            // Keep blocked is never a choice: it is the safe answer
            verify(findChild(page, "answerDismiss") === null)
            compare(findChild(page, "answerNote").text,
                    "A device that can type, like a keyboard, always starts on Keep blocked.")
            compare(findChild(page, "answerNote").textFormat, Text.PlainText)
            clickItem(always)
            compare(page.cfg_defaultAnswer, "allow-mode")
            verify(!once.checked)
            page.cfg_defaultAnswer = "allow-once"
            verify(once.checked && !always.checked)
            // a value it doesn't know reads as the default
            page.cfg_defaultAnswer = "dismiss"
            verify(once.checked && !always.checked)
        }
        // ---------------------------------------------------------------- tray pulse
        function test_tray_icon_pulses_only_for_the_set_time() {
            const p = createTemporaryObject(pulseComp, root, {seconds: 0.3})
            verify(!p.pulsing)
            p.snapshot = fx("a")
            verify(p.pulsing, "a new question pulses")
            tryVerify(function () { return !p.pulsing }, 2000)
            // the same question again (another snapshot): no new pulse
            p.snapshot = fx("a")
            verify(!p.pulsing)
            // a new question (rewritten for a new mode) pulses again
            p.snapshot = fx("b2")
            verify(p.pulsing)
            // nothing waits any more: no pulse
            p.snapshot = fx("d")
            verify(!p.pulsing)
            // USBGuard stopped: pulse
            p.snapshot = fx("g")
            verify(p.pulsing)
            tryVerify(function () { return !p.pulsing }, 2000)
        }
        function test_tray_icon_pulse_can_be_off() {
            const p = createTemporaryObject(pulseComp, root, {seconds: 0})
            p.snapshot = fx("a")
            verify(!p.pulsing)
        }
        // how long a pulse lasts: still on half way, over by itself, and not
        // before the set time (less 10 %: a coarse timer may fire up to 5 % early)
        function test_tray_icon_pulse_lasts_the_set_time() {
            const ms = 600
            const p = createTemporaryObject(pulseComp, root, {seconds: ms / 1000})
            let endedAt = 0
            p.pulsingChanged.connect(function () {
                if (!p.pulsing)
                    endedAt = Date.now()
            })
            const start = Date.now()
            p.snapshot = fx("a")
            verify(p.pulsing)
            wait(ms / 2)
            // (a wait that overran on a loaded machine proves nothing here; the end time below still does)
            if (Date.now() - start < ms * 0.9)
                verify(p.pulsing, "still pulsing half way")
            tryVerify(function () { return !p.pulsing }, 5000)
            verify(endedAt - start >= ms * 0.9, "the pulse lasted " + (endedAt - start) + " ms of " + ms)
        }
        // the setting turned to "Don't pulse" while the icon pulses: it stops at once
        function test_tray_icon_pulse_stops_when_turned_off() {
            const p = createTemporaryObject(pulseComp, root, {seconds: 5})
            p.snapshot = fx("a")
            verify(p.pulsing)
            p.seconds = 0
            verify(!p.pulsing, "stopped by the setting")
            // nor does a new question start one
            p.snapshot = fx("b2")
            verify(!p.pulsing)
        }
        function test_settings_page_pulse() {
            const page = createTemporaryObject(settingsComp, root)
            const spin = findChild(page, "pulseSeconds")
            // a screen reader says what the number is: the form label is not its name
            compare(spin.Accessible.name, "When a device waits, pulse the tray icon for:")
            compare(page.cfg_attentionSeconds, 3)
            compare(spin.value, 3)
            compare(spin.textFromValue(3), "3 seconds")
            compare(spin.textFromValue(1), "1 second")
            compare(spin.textFromValue(0), "Don’t pulse")
            compare(spin.from, 0)
            compare(spin.to, 60)
            spin.increase()
            spin.valueModified()
            compare(page.cfg_attentionSeconds, 4)
            page.cfg_attentionSeconds = 0
            compare(spin.value, 0)
        }
        // ---------------------------------------------------------------- connected notices
        // KDE's notice is kded's own autoload setting for devicenotifications
        // (System Settings > Background Services); the widget reads it when it
        // starts and when kded comes up, and switches it only when the user
        // picks an option on the settings page.
        function readFailed(member) {
            return "usb-sentinel: kded6 " + member + '("devicenotifications") failed: org.freedesktop.DBus.Error.NoReply: no answer'
        }
        function test_settings_page_connected_notices() {
            kded.reset()
            kded.autoload = false
            const page = createTemporaryObject(settingsComp, root)
            compare(page.cfg_connectedNotices, "unknown")
            const kde = findChild(page, "noticesKde"), unknown = findChild(page, "noticesUnknown"),
                  never = findChild(page, "noticesNever")
            compare(kde.text, "Show KDE’s notices")
            compare(unknown.text, "Only for devices USB Guard doesn’t know")
            compare(never.text, "Never")
            verify(unknown.checked && !kde.checked && !never.checked)
            compare(findChild(page, "noticesNote").text,
                    "Turns KDE’s “USB Device Detected” notice off. Blocked devices still get the question.")
            compare(kded.calls.join(" "), "isModuleAutoloaded(devicenotifications)", "read when the page opens")
            clickItem(kde)
            compare(page.cfg_connectedNotices, "kde")
            verify(kde.checked && !unknown.checked)
            verify(page.unsavedChanges, "Apply offered: kded's setting is to change")
            clickItem(never)
            compare(page.cfg_connectedNotices, "never")
            verify(never.checked && !kde.checked)
            verify(!page.unsavedChanges, "kded's setting as it is: only the widget's own setting changed")
            compare(kded.writes().length, 0, "nothing switched before Apply")
            page.cfg_connectedNotices = "unknown"
            verify(unknown.checked && !never.checked)
            // a value it doesn't know reads as the default
            page.cfg_connectedNotices = "sometimes"
            verify(unknown.checked && !kde.checked && !never.checked)
        }
        // the radio shows KDE's notices exactly when kded has them on, whatever
        // the widget's own setting says (a change in System Settings shows here)
        function test_settings_page_shows_kdeds_setting_data() {
            return [
                {tag: "on in kded, the widget's setting only unknown", autoload: true, cfg: "unknown", want: "noticesKde"},
                {tag: "on in kded, the widget's setting never", autoload: true, cfg: "never", want: "noticesKde"},
                {tag: "off in kded, the widget's setting KDE's", autoload: false, cfg: "kde", want: "noticesUnknown"},
                {tag: "off in kded, the widget's setting never", autoload: false, cfg: "never", want: "noticesNever"},
                {tag: "off in kded, the widget's setting only unknown", autoload: false, cfg: "unknown", want: "noticesUnknown"},
                {tag: "kded doesn't answer: the widget's setting", autoload: null, cfg: "kde", want: "noticesKde"}
            ]
        }
        function test_settings_page_shows_kdeds_setting(data) {
            kded.reset()
            kded.autoload = data.autoload
            if (data.autoload === null)
                ignoreWarning(readFailed("isModuleAutoloaded"))
            const page = createTemporaryObject(settingsComp, root, {cfg_connectedNotices: data.cfg})
            for (const name of ["noticesKde", "noticesUnknown", "noticesNever"])
                compare(findChild(page, name).checked, name === data.want, name)
            compare(page.cfg_connectedNotices, data.cfg, "the widget's own setting as it was")
            verify(!page.unsavedChanges)
            compare(kded.writes().length, 0, "opening the page switches nothing")
        }
        // a pick switches kded on Apply (or OK): Plasma calls saveConfig() first
        function test_settings_page_applies_a_pick_data() {
            const off = "setModuleAutoloading(devicenotifications, false) unloadModule(devicenotifications)"
            const on = "setModuleAutoloading(devicenotifications, true) loadModule(devicenotifications)"
            return [
                {tag: "KDE's on", autoload: false, cfg: "unknown", pick: "noticesKde", cfg2: "kde", want: on},
                {tag: "KDE's off, only unknown", autoload: true, cfg: "kde", pick: "noticesUnknown", cfg2: "unknown", want: off},
                {tag: "KDE's off, never", autoload: true, cfg: "kde", pick: "noticesNever", cfg2: "never", want: off},
                // turned on in System Settings while the widget's setting stayed
                // "unknown": picking that turns KDE's off, though the widget's
                // own setting doesn't change
                {tag: "KDE's off, the widget's setting as it was", autoload: true, cfg: "unknown", pick: "noticesUnknown", cfg2: "unknown", want: off},
                // between the two that leave KDE's off: kded isn't touched
                {tag: "only unknown to never", autoload: false, cfg: "unknown", pick: "noticesNever", cfg2: "never", want: ""},
                {tag: "never to only unknown", autoload: false, cfg: "never", pick: "noticesUnknown", cfg2: "unknown", want: ""},
                // kded's setting couldn't be read: the pick is written
                {tag: "kded unread: switched as picked", autoload: null, cfg: "unknown", pick: "noticesNever", cfg2: "never", want: off}
            ]
        }
        function test_settings_page_applies_a_pick(data) {
            kded.reset()
            kded.autoload = data.autoload
            kded.loaded = data.autoload === true
            if (data.autoload === null)
                ignoreWarning(readFailed("isModuleAutoloaded"))
            const page = createTemporaryObject(settingsComp, root, {cfg_connectedNotices: data.cfg})
            const picked = findChild(page, data.pick)
            clickItem(picked)
            compare(page.cfg_connectedNotices, data.cfg2)
            compare(page.unsavedChanges, data.want !== "")
            compare(kded.writes().length, 0, "nothing before Apply")
            page.saveConfig()
            compare(kded.writes().join(" "), data.want)
            verify(picked.checked, "the pick stays shown")
            verify(!page.unsavedChanges)
            if (data.want !== "")
                compare(kded.autoload, data.pick === "noticesKde")
            // OK after Apply: nothing more to switch
            page.saveConfig()
            compare(kded.writes().join(" "), data.want)
        }
        // Cancel: the page goes away unsaved, kded is never touched
        function test_settings_page_cancel_switches_nothing() {
            kded.reset()
            const page = createTemporaryObject(settingsComp, root)
            clickItem(findChild(page, "noticesNever"))
            verify(page.unsavedChanges)
            page.destroy()
            wait(0)
            compare(kded.writes().length, 0)
        }

        // The widget starts: it reads kded's setting and switches nothing,
        // whatever its own setting says
        function test_kde_notices_start_reads_only_data() {
            return [
                {tag: "KDE's on", autoload: true, want: true},
                {tag: "KDE's off", autoload: false, want: false},
                {tag: "kded doesn't answer", autoload: null, want: null}
            ]
        }
        function test_kde_notices_start_reads_only(data) {
            kded.reset()
            kded.autoload = data.autoload
            if (data.autoload === null)
                ignoreWarning(readFailed("isModuleAutoloaded"))
            const k = createTemporaryObject(kdeNoticesComp, root, {kdedUp: true})
            compare(kded.calls.join(" "), "isModuleAutoloaded(devicenotifications)")
            compare(k.shown, data.want)
            compare(kded.autoload, data.autoload, "kded's setting untouched")
            verify(kded.loaded, "the module untouched")
        }
        function test_kde_notices_wait_for_kded() {
            kded.reset()
            const k = createTemporaryObject(kdeNoticesComp, root, {kdedUp: false})
            compare(kded.calls.length, 0, "nothing while kded isn't on the bus (a call would start it)")
            compare(k.shown, null)
            k.refresh()
            compare(kded.calls.length, 0)
            kded.autoload = false
            k.kdedUp = true
            compare(kded.calls.join(" "), "isModuleAutoloaded(devicenotifications)")
            compare(k.shown, false)
            // kded restarts, and the user turned KDE's on in System Settings meanwhile
            kded.autoload = true
            k.kdedUp = false
            compare(k.shown, false, "the last answer stays while kded is away")
            k.kdedUp = true
            compare(k.shown, true)
            compare(kded.writes().length, 0, "never switched back")
        }
        // the user picks: kded's own setting, then the running module, once each
        function test_kde_notices_show_data() {
            return [
                {tag: "off", on: false, want: "setModuleAutoloading(devicenotifications, false) unloadModule(devicenotifications)"},
                {tag: "on", on: true, want: "setModuleAutoloading(devicenotifications, true) loadModule(devicenotifications)"}
            ]
        }
        function test_kde_notices_show(data) {
            kded.reset()
            kded.autoload = !data.on
            kded.loaded = !data.on
            const k = createTemporaryObject(kdeNoticesComp, root, {kdedUp: true})
            failOnWarning(/.*/)
            k.show(data.on)
            compare(kded.writes().join(" "), data.want)
            compare(kded.autoload, data.on)
            compare(kded.loaded, data.on)
            compare(k.shown, data.on)
            compare(kded.calls.length, 3, "read once, at start; nothing else")
        }
        // unloadModule answers false for a module that wasn't running: nothing wrong
        function test_kde_notices_off_when_not_running() {
            kded.reset()
            kded.loaded = false
            const k = createTemporaryObject(kdeNoticesComp, root, {kdedUp: true})
            failOnWarning(/.*/)
            k.show(false)
            compare(kded.writes().join(" "), "setModuleAutoloading(devicenotifications, false) unloadModule(devicenotifications)")
            compare(k.shown, false)
        }
        // a failed answer is logged, and kded is asked again what it has
        function test_kde_notices_logs_failed_calls_data() {
            const noReply = {isError: true, error: {name: "org.freedesktop.DBus.Error.NoReply", message: "no answer"}}
            return [
                {tag: "setModuleAutoloading fails", on: false, member: "setModuleAutoloading", reply: noReply,
                 warning: 'usb-sentinel: kded6 setModuleAutoloading("devicenotifications", false) failed: org.freedesktop.DBus.Error.NoReply: no answer'},
                {tag: "unloadModule fails", on: false, member: "unloadModule", reply: noReply,
                 warning: readFailed("unloadModule")},
                {tag: "loadModule fails", on: true, member: "loadModule", reply: noReply,
                 warning: readFailed("loadModule")},
                {tag: "loadModule answers false", on: true, member: "loadModule", reply: {value: false},
                 warning: 'usb-sentinel: kded6 loadModule("devicenotifications") returned false'}
            ]
        }
        function test_kde_notices_logs_failed_calls(data) {
            kded.reset()
            kded.autoload = !data.on
            const k = createTemporaryObject(kdeNoticesComp, root, {kdedUp: true})
            const r = kded.reply(Object.assign({isFinished: false}, data.reply))
            const replies = {}
            replies[data.member] = r
            kded.replies = replies
            k.show(data.on)
            compare(k.shown, data.on, "shown as picked while kded hasn't answered")
            kded.autoload = !data.on // what kded has after all, say
            ignoreWarning(data.warning)
            r.isFinished = true
            r.finished()
            compare(k.shown, !data.on, "read again after the failure")
            compare(kded.calls[kded.calls.length - 1], "isModuleAutoloaded(devicenotifications)")
        }
        // only the newest read counts: an answer that arrives late is dropped,
        // and a read sent before a pick doesn't undo it
        function test_kde_notices_newest_answer_counts() {
            kded.reset()
            const first = kded.reply({isFinished: false, value: false})
            kded.replies = {isModuleAutoloaded: first}
            const k = createTemporaryObject(kdeNoticesComp, root, {kdedUp: true})
            compare(k.shown, null)
            k.refresh()
            compare(k.shown, true)
            first.isFinished = true
            first.finished()
            compare(k.shown, true, "the late answer to the first read is dropped")
            const late = kded.reply({isFinished: false, value: true})
            kded.replies = {isModuleAutoloaded: late}
            k.refresh()
            k.show(false)
            late.isFinished = true
            late.finished()
            compare(k.shown, false)
        }
        // kded isn't on the bus when the user picks: nothing is sent (a call
        // would start kded), and the log says so
        function test_kde_notices_show_without_kded() {
            kded.reset()
            const k = createTemporaryObject(kdeNoticesComp, root, {kdedUp: false})
            ignoreWarning("usb-sentinel: kded6 is not on the session bus: KDE’s “USB Device Detected” notice stays as it is")
            k.show(false)
            compare(kded.calls.length, 0)
            compare(k.shown, null)
        }
        // what the service is told (SetPreferences): KDE's whenever kded has
        // them on (no notice of its own, no double notice), else the widget's
        // own choice
        function test_preferences_follow_kdeds_setting() {
            kded.reset()
            prefsBackend.reset()
            prefsBackend.attached = false
            const last = () => prefsBackend.calls[prefsBackend.calls.length - 1].args[0].connectedNotices
            const w = createTemporaryObject(wiredComp, root, {setting: "never"})
            compare(w.kdeNotices.shown, true)
            prefsBackend.attached = true
            compare(last(), "kde")
            w.kdeNotices.show(false)
            compare(last(), "never")
            w.setting = "unknown"
            compare(last(), "unknown")
            // turned on in System Settings, read when kded comes back
            kded.autoload = true
            w.kdeNotices.kdedUp = false
            w.kdeNotices.kdedUp = true
            compare(last(), "kde")
            // the widget's own setting left on KDE's when kded has it off: the default
            w.setting = "kde"
            kded.autoload = false
            w.kdeNotices.refresh()
            compare(last(), "unknown")
        }
    }
}
