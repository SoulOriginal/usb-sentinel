// SPDX-License-Identifier: GPL-2.0-or-later
// Click through the tray popup without the daemon: a fixture picker, the
// popup itself, and a fake service that logs every call and plays the
// password dialog (about 1 s), then succeeds, is cancelled or fails.
// Nothing here calls a bus. Run it from the repository root with the session
// bus pointed at nothing (as make widget-test does), so that nothing Qt or
// Plasma loads with it can reach the desktop's services either:
//   DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent/usb-sentinel-widget-test \
//   QT_FORCE_STDERR_LOGGING=1 QML_XHR_ALLOW_FILE_READ=1 qml6 tools/preview/preview.qml
// widget/tests/tst_preview.qml checks that every fixture shows a popup.
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import QtQuick.Window
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../../widget/contents/ui"
import "../../widget/contents/code/model.js" as Model

Window {
    id: win

    // the fake service's snapshot, published to the popup as a fresh copy on every change
    property var service: null
    property int nextRequest: 100
    property var pending: null
    readonly property var fixtures: ["a", "b", "b2", "c", "caution", "d", "e", "e2", "f", "g", "h", "i", "j", "k", "no service"]
    // for widget/tests/tst_preview.qml
    readonly property Item popup: popupLoader.item as Item
    property alias cancelPassword: cancelBox.checked
    property alias failNext: failBox.checked
    property alias narrow: narrowBox.checked
    readonly property int logCount: logModel.count
    readonly property var answers: ({AllowMode: "always-allowed", AllowOnce: "allowed-once", AllowDevice: "device-allowed",
                                     Dismiss: "kept-blocked", BlockMode: "always-blocked", BlockDevice: "device-blocked"})

    function now() {
        return Math.floor(Date.now() / 1000)
    }
    function load(name) {
        if (name === "no service") {
            service = null
        } else {
            const xhr = new XMLHttpRequest()
            xhr.open("GET", Qt.resolvedUrl("../../widget/tests/fixtures/" + name + ".json"), false)
            xhr.send()
            service = JSON.parse(xhr.responseText)
        }
        pending = null
        finishTimer.stop()
        logLine("fixture " + name)
        // a fresh popup, so no view state carries over from the previous fixture
        popupLoader.active = false
        popupLoader.active = true
    }
    function publish() {
        const item = popupLoader.item as FullRepresentation
        if (item)
            item.snapshot = service === null ? null : JSON.parse(JSON.stringify(service))
    }
    function logLine(text) {
        logModel.insert(0, {line: new Date().toLocaleTimeString(Qt.locale(), "HH:mm:ss") + "  " + text})
        if (logModel.count > 100)
            logModel.remove(100)
    }
    function deviceById(id) {
        if (service === null)
            return null
        for (const d of service.devices) {
            if (d.connected && d.connected.id === id)
                return d
        }
        return null
    }
    function markBusy(args, busy) {
        const d = typeof args[0] === "number" ? deviceById(args[0]) : null
        if (d)
            d.connected.busy = busy
    }

    // a call arrives: log it, answer with a request id, show the password wait
    function start(method, args, req) {
        if (method === "Attach" || method === "Refresh" || service === null)
            return
        service.busy = {request: req, step: 1, steps: method === "AllowDevice" ? 2 : 1}
        markBusy(args, true)
        publish()
        pending = {method: method, args: args, request: req}
        finishTimer.restart()
    }
    // the password dialog is closed: cancelled, failed or done
    function finish() {
        const p = pending
        pending = null
        if (p === null || service === null)
            return
        service.busy = null
        markBusy(p.args, false)
        let ok = true
        let message = ""
        if (cancelBox.checked) {
            ok = false
            message = Model.COPY.cancelled
            service.results.unshift({request: p.request, ok: false, cancelled: true, message: message, at: now(), undoable: false, steps: 1, done: 0})
            logLine("← " + p.method + ": password dialog cancelled")
        } else if (failBox.checked) {
            ok = false
            message = "org.usbguard.Error: simulated failure"
            service.results.unshift({request: p.request, ok: false, cancelled: false, message: message, at: now(), undoable: false, steps: 1, done: 0})
            logLine("← " + p.method + ": failed")
        } else {
            succeed(p)
            logLine("← " + p.method + ": done")
        }
        publish()
        const item = popupLoader.item as FullRepresentation
        if (item)
            item.commandFinished(p.request, ok, message)
    }
    // what the real service would change, roughly
    function succeed(p) {
        const how = answers[p.method]
        let undoable = false
        if (how !== undefined) {
            const id = p.args[0]
            const d = deviceById(id)
            if (d) {
                const allowed = how === "always-allowed" || how === "allowed-once" || how === "device-allowed"
                const mode = d.modes.find(m => m.ref === d.connected.modeRef)
                d.connected.state = allowed ? "allowed" : "blocked"
                if (mode && how === "always-allowed") {
                    mode.decision = "always-allowed"
                    mode.ruleId = 90
                } else if (mode && how === "always-blocked") {
                    mode.decision = "always-blocked"
                    mode.ruleId = 91
                } else if (mode && how === "allowed-once") {
                    mode.decision = "allowed-once"
                }
                if (how === "device-allowed")
                    d.deviceRule = {id: 92, target: "allow"}
                if (how === "device-blocked")
                    d.deviceRule = {id: 93, target: "block"}
                service.prompts = service.prompts.filter(x => x.deviceId !== id)
                service.outcomes.push({key: d.key, deviceId: id, kind: "answered", how: how, mode: mode ? mode.label : "",
                                       request: p.request, at: now()})
                service.activity.unshift({at: now(), key: d.key, kind: allowed ? "allowed" : "blocked",
                                          text: d.name + (allowed ? " allowed by you" : " blocked by you")})
                undoable = how !== "kept-blocked"
            }
        } else if (p.method === "BlockNow") {
            const d = deviceById(p.args[0])
            if (d)
                d.connected.state = "blocked"
        } else if (p.method === "StartUsbGuard") {
            service.usbguard = "up"
        } else if (p.method === "ForgetDevice") {
            service.devices = service.devices.filter(d => d.key !== p.args[0] || d.connected)
        } else if (p.method === "RemoveRule") {
            for (const d of service.devices) {
                if (d.deviceRule && d.deviceRule.id === p.args[0])
                    d.deviceRule = null
                for (const m of d.modes) {
                    if (m.ruleId === p.args[0]) {
                        m.decision = "asks"
                        m.ruleId = 0
                    }
                }
            }
        } else if (p.method === "SetModeRule") {
            for (const d of service.devices) {
                for (const m of d.modes) {
                    if (m.ref === p.args[0]) {
                        m.decision = p.args[1] === "allow" ? "always-allowed" : "always-blocked"
                        m.ruleId = 94
                    }
                }
            }
        }
        service.results.unshift({request: p.request, ok: true, cancelled: false, message: "", at: now(), undoable: undoable, steps: 1, done: 1})
    }

    width: 700
    height: 720
    visible: true
    title: "USB Guard popup preview (fake service)"
    color: "#202326"

    Component.onCompleted: load("a")

    // stands in for Backend.qml; nothing here reaches a bus
    QtObject {
        id: fake
        function call(method, signature, args, onReply, onError) {
            const req = win.nextRequest
            win.nextRequest++
            win.logLine("→ " + method + "(" + args.map(a => JSON.stringify(a)).join(", ") + ")   request " + req)
            if (onReply)
                Qt.callLater(function () { onReply(req) })
            win.start(method, args, req)
        }
    }
    Timer {
        id: finishTimer
        interval: 1000
        onTriggered: win.finish()
    }
    ListModel {
        id: logModel
    }

    Item {
        anchors.fill: parent

        // Breeze Dark, set explicitly, as in the tests and screenshots
        Kirigami.Theme.inherit: false
        Kirigami.Theme.colorSet: Kirigami.Theme.Window
        Kirigami.Theme.backgroundColor: "#202326"
        Kirigami.Theme.textColor: "#fcfcfc"
        Kirigami.Theme.disabledTextColor: "#a1a9b1"
        Kirigami.Theme.highlightColor: "#3daee9"
        Kirigami.Theme.negativeTextColor: "#da4453"
        Kirigami.Theme.neutralTextColor: "#f67400"
        Kirigami.Theme.positiveTextColor: "#27ae60"

        ColumnLayout {
            anchors.fill: parent
            spacing: 0

            Flow {
                Layout.fillWidth: true
                Layout.margins: Kirigami.Units.smallSpacing
                spacing: Kirigami.Units.smallSpacing
                PlasmaComponents3.Label {
                    height: Kirigami.Units.gridUnit * 2 - Kirigami.Units.smallSpacing
                    verticalAlignment: Text.AlignVCenter
                    text: "Fixture"
                }
                Repeater {
                    model: win.fixtures
                    delegate: PlasmaComponents3.ToolButton {
                        required property string modelData
                        text: modelData
                        onClicked: win.load(modelData)
                    }
                }
            }
            RowLayout {
                Layout.fillWidth: true
                Layout.leftMargin: Kirigami.Units.smallSpacing
                spacing: Kirigami.Units.largeSpacing
                PlasmaComponents3.CheckBox {
                    id: openBox
                    text: "Popup open"
                    checked: true
                }
                PlasmaComponents3.CheckBox {
                    id: narrowBox
                    text: "400 px wide"
                }
            }
            Kirigami.Separator {
                Layout.fillWidth: true
            }
            // the popup: it takes all the height the controls leave (at least 400 px)
            Item {
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.minimumHeight: 400
                Layout.preferredHeight: 500
                clip: true
                Loader {
                    id: popupLoader
                    active: false
                    width: narrowBox.checked ? 400 : parent.width
                    height: parent.height
                    sourceComponent: FullRepresentation {
                        backend: fake
                        expanded: openBox.checked
                        onShowBuiltinRequested: show => {
                            showBuiltin = show
                            win.logLine("show built-in devices: " + show)
                        }
                    }
                    onLoaded: win.publish()
                }
            }
            Kirigami.Separator {
                Layout.fillWidth: true
            }
            RowLayout {
                Layout.fillWidth: true
                Layout.fillHeight: false
                Layout.preferredHeight: Kirigami.Units.gridUnit * 5
                Layout.maximumHeight: Kirigami.Units.gridUnit * 5
                Layout.margins: Kirigami.Units.smallSpacing
                ListView {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    clip: true
                    model: logModel
                    delegate: PlasmaComponents3.Label {
                        required property string line
                        text: line
                        textFormat: Text.PlainText
                        font.family: "monospace"
                    }
                }
                ColumnLayout {
                    Layout.alignment: Qt.AlignTop
                    PlasmaComponents3.CheckBox {
                        id: cancelBox
                        text: "Cancel password"
                        onToggled: if (checked) failBox.checked = false
                    }
                    PlasmaComponents3.CheckBox {
                        id: failBox
                        text: "Fail"
                        onToggled: if (checked) cancelBox.checked = false
                    }
                }
            }
        }
    }
}
