// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.kcmutils as KCM
import org.kde.plasma.workspace.dbus as DBus
import "../code/model.js" as Model
import "../code/names.js" as Names

// The widget's settings page ("General", config/config.qml). Plasma sets and
// saves the cfg_ properties, one per entry of config/main.xml.
//
// "Device connected notices" shows KDE's notices as picked exactly when kded
// has them on (KdeNotices.qml, read when the page opens), whatever the
// widget's own setting says; that setting keeps the choice between USB
// Guard's notice and none. A pick switches kded's setting on Apply or OK
// (saveConfig, which Plasma calls first), and only when it changes it.
KCM.SimpleKCM {
    id: page

    property string cfg_defaultAnswer: Model.DEFAULT_ANSWER
    property string cfg_defaultAnswerDefault: Model.DEFAULT_ANSWER
    property string cfg_connectedNotices: Model.CONNECTED_NOTICES
    property string cfg_connectedNoticesDefault: Model.CONNECTED_NOTICES
    property int cfg_attentionSeconds: Model.PULSE_SECONDS
    property int cfg_attentionSecondsDefault: Model.PULSE_SECONDS
    // the settings of config/main.xml that have no control on this page
    property bool cfg_showBuiltin: false
    property bool cfg_showBuiltinDefault: false
    property bool cfg_hideInPanelWhenIdle: false
    property bool cfg_hideInPanelWhenIdleDefault: false

    // kded on the session bus; the tests put a stand-in here
    property var kdedSend: message => DBus.SessionBus.asyncCall(message)
    property bool kdedUp: kdedWatcher.registered
    readonly property DBus.DBusServiceWatcher kdedWatcher: DBus.DBusServiceWatcher {
        busType: DBus.BusType.Session
        watchedService: Names.KDED_SERVICE
    }
    readonly property KdeNotices kded: KdeNotices {
        send: page.kdedSend
        kdedUp: page.kdedUp
    }
    // the user's pick for KDE's notice (true: on), null until one is picked
    property var kdePicked: null
    readonly property string noticesShown: Model.connectedNotices(page.cfg_connectedNotices,
                                                                  page.kdePicked !== null ? page.kdePicked : page.kded.shown)
    // read by Plasma: Apply is offered for a pick that changes kded's setting
    readonly property bool unsavedChanges: kdePicked !== null && kdePicked !== kded.shown

    function pickNotices(value: string) {
        cfg_connectedNotices = value
        kdePicked = value === Model.NOTICES_KDE
    }
    // Plasma calls it on Apply and OK, before it saves the cfg_ properties
    function saveConfig() {
        if (unsavedChanges)
            kded.show(kdePicked)
        kdePicked = null
    }

    Kirigami.FormLayout {
        QQC2.ButtonGroup {
            id: answers
        }
        QQC2.RadioButton {
            objectName: "answerAllowOnce"
            Kirigami.FormData.label: Model.COPY.settingDefaultAnswer
            text: Model.COPY.allowOnce
            QQC2.ButtonGroup.group: answers
            checked: Model.answerSetting(page.cfg_defaultAnswer) === Model.ANSWER_ALLOW_ONCE
            onToggled: if (checked) page.cfg_defaultAnswer = Model.ANSWER_ALLOW_ONCE
        }
        QQC2.RadioButton {
            objectName: "answerAllowMode"
            text: Model.COPY.alwaysAllowBare
            QQC2.ButtonGroup.group: answers
            checked: Model.answerSetting(page.cfg_defaultAnswer) === Model.ANSWER_ALLOW_MODE
            onToggled: if (checked) page.cfg_defaultAnswer = Model.ANSWER_ALLOW_MODE
        }
        QQC2.Label {
            objectName: "answerNote"
            Layout.fillWidth: true
            Layout.maximumWidth: Kirigami.Units.gridUnit * 20
            text: Model.COPY.settingDefaultAnswerNote
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            font: Kirigami.Theme.smallFont
            color: Kirigami.Theme.disabledTextColor
        }

        Item {
            Kirigami.FormData.isSection: true
        }
        QQC2.ButtonGroup {
            id: notices
        }
        QQC2.RadioButton {
            objectName: "noticesKde"
            Kirigami.FormData.label: Model.COPY.settingNotices
            text: Model.COPY.settingNoticesKde
            QQC2.ButtonGroup.group: notices
            checked: page.noticesShown === Model.NOTICES_KDE
            onToggled: if (checked) page.pickNotices(Model.NOTICES_KDE)
        }
        QQC2.RadioButton {
            objectName: "noticesUnknown"
            text: Model.COPY.settingNoticesUnknown
            QQC2.ButtonGroup.group: notices
            checked: page.noticesShown === Model.NOTICES_UNKNOWN
            onToggled: if (checked) page.pickNotices(Model.NOTICES_UNKNOWN)
        }
        QQC2.RadioButton {
            objectName: "noticesNever"
            text: Model.COPY.settingNoticesNever
            QQC2.ButtonGroup.group: notices
            checked: page.noticesShown === Model.NOTICES_NEVER
            onToggled: if (checked) page.pickNotices(Model.NOTICES_NEVER)
        }
        QQC2.Label {
            objectName: "noticesNote"
            Layout.fillWidth: true
            Layout.maximumWidth: Kirigami.Units.gridUnit * 20
            text: Model.COPY.settingNoticesNote
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            font: Kirigami.Theme.smallFont
            color: Kirigami.Theme.disabledTextColor
        }

        Item {
            Kirigami.FormData.isSection: true
        }
        QQC2.SpinBox {
            objectName: "pulseSeconds"
            Kirigami.FormData.label: Model.COPY.settingPulse
            // the form label is drawn beside it, not read as its name
            Accessible.name: Model.COPY.settingPulse
            from: 0
            to: 60
            value: page.cfg_attentionSeconds
            textFromValue: (value, locale) => value === 0 ? Model.COPY.settingPulseOff
                                             : value === 1 ? Model.COPY.settingPulseOne
                                             : Model.fmt(Model.COPY.settingPulseMany, {n: value})
            onValueModified: page.cfg_attentionSeconds = value
        }
    }
}
