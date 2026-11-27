// SPDX-License-Identifier: GPL-2.0-or-later
// The widget's kded calls on a real kded, through the real
// org.kde.plasma.workspace.dbus: KdeNotices.qml and the settings page
// (ConfigGeneral.qml with its own bus and watcher, as Plasma creates it).
// Only kded-it.sh runs this, inside the test container on its private bus;
// widget-test never does. Starts and ends with KDE's notice on.
pragma ComponentBehavior: Bound
import QtQuick
import QtTest
import org.kde.plasma.workspace.dbus as DBus
import "../../widget/contents/ui"
import "../../widget/contents/code/names.js" as Names

Item {
    id: root

    width: 650
    height: 500

    DBus.DBusServiceWatcher {
        id: watcher
        busType: DBus.BusType.Session
        watchedService: Names.KDED_SERVICE
    }
    Component {
        id: noticesComp
        KdeNotices {
            send: message => DBus.SessionBus.asyncCall(message)
            kdedUp: watcher.registered
        }
    }
    Component {
        id: pageComp
        ConfigGeneral {
            width: 600
            height: 500
        }
    }

    TestCase {
        name: "kded_live"
        when: windowShown

        // fn() true within ms, events processed meanwhile
        function until(fn, ms) {
            const start = Date.now()
            while (!fn()) {
                if (Date.now() - start > ms)
                    return false
                wait(50)
            }
            return true
        }
        // kded's answer, asked past the widget's code
        function answer(message) {
            const r = DBus.SessionBus.asyncCall(message)
            verify(until(() => r.isFinished, 5000), message.member + " answered")
            verify(!r.isError, message.member + ": " + (r.isError ? r.error.name + ": " + r.error.message : ""))
            return r
        }
        function autoloaded() {
            const b = Names.kdedReplyBool(answer(Names.kdedMessage("isModuleAutoloaded")))
            verify(b !== null, "isModuleAutoloaded answered a bool")
            return b
        }
        function loaded() {
            const v = answer({service: Names.KDED_SERVICE, path: Names.KDED_PATH, iface: Names.KDED_INTERFACE,
                              member: "loadedModules", arguments: [], signature: ""}).value
            // never an empty or missing list: "not loaded" must come from kded
            verify(v !== null && v !== undefined && v.length > 0, "loadedModules answered a list")
            for (let i = 0; i < v.length; i++) {
                if (v[i] === Names.KDED_NOTICE_MODULE)
                    return true
            }
            return false
        }
        function kdedHas(on) {
            return until(() => autoloaded() === on && loaded() === on, 5000)
        }

        function initTestCase() {
            verify(until(() => watcher.registered, 5000), "kded on the bus")
            verify(kdedHas(true), "KDE's notice on at the start")
        }
        function test_kde_notices() {
            failOnWarning(/.*/)
            const k = createTemporaryObject(noticesComp, root)
            verify(until(() => k.shown === true, 5000), "reads kded's setting: on")
            k.show(false)
            verify(kdedHas(false), "kded's setting off and the module unloaded")
            compare(k.shown, false)
            const again = createTemporaryObject(noticesComp, root)
            verify(until(() => again.shown === false, 5000), "a new start reads it: off")
            k.show(true)
            verify(kdedHas(true), "kded's setting on and the module loaded")
            again.refresh()
            verify(until(() => again.shown === true, 5000))
        }
        function test_settings_page() {
            failOnWarning(/.*/)
            const page = createTemporaryObject(pageComp, root, {cfg_connectedNotices: "unknown"})
            const kde = findChild(page, "noticesKde"), never = findChild(page, "noticesNever")
            verify(until(() => kde.checked, 5000), "KDE's on in kded: shown, though the widget's setting is only unknown")
            mouseClick(never)
            verify(never.checked)
            verify(page.unsavedChanges)
            verify(autoloaded(), "nothing switched before Apply")
            page.saveConfig()
            verify(kdedHas(false), "Apply: kded's setting off, the module unloaded")
            verify(never.checked)
            verify(!page.unsavedChanges)
            const reopened = createTemporaryObject(pageComp, root, {cfg_connectedNotices: "never"})
            verify(until(() => reopened.kded.shown === false, 5000))
            verify(findChild(reopened, "noticesNever").checked)
            mouseClick(findChild(reopened, "noticesKde"))
            reopened.saveConfig()
            verify(kdedHas(true), "Apply: kded's setting on, the module loaded")
        }
    }
}
