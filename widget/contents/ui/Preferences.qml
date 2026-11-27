// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import "../code/model.js" as Model
import "../code/names.js" as Names

// The widget's settings that the service acts on (SetPreferences, design
// section 8): sent whenever the widget is attached to a service (on start
// and each time the service comes back) and whenever one of them changes.
// A value the widget doesn't know goes out as the setting's default, as the
// popup and the settings page read it (model.js answerSetting,
// noticesSetting); a refusal is logged.
QtObject {
    // Backend.qml (or a stand-in): call() and attached
    required property var backend
    // the settings as stored (config/main.xml defaultAnswer, connectedNotices)
    property string defaultAnswer: Model.DEFAULT_ANSWER
    property string connectedNotices: Model.CONNECTED_NOTICES

    readonly property bool attached: backend !== null && backend.attached
    readonly property var values: {
        const v = {}
        v[Names.PREF_DEFAULT_ANSWER] = Model.answerSetting(defaultAnswer)
        v[Names.PREF_CONNECTED_NOTICES] = Model.noticesSetting(connectedNotices)
        return v
    }

    function send() {
        if (!attached)
            return
        const sent = values
        backend.call("SetPreferences", Names.SIGNATURES.SetPreferences, [sent], null, (name, message) => {
            console.warn("usb-sentinel refused the settings " + JSON.stringify(sent) + ": " + name + ": " + message)
        })
    }

    onAttachedChanged: send()
    onValuesChanged: send()
}
