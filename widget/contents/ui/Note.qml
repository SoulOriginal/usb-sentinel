// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/model.js" as Model
import "../code/colors.js" as Colors

// An inline message in the Kirigami.InlineMessage look: a role-coloured
// frame, a tinted surface, a glyph, an optional bold first line, the text
// and optional buttons. Built here because Kirigami.InlineMessage renders its
// text as AutoText, and these messages carry device names.
Rectangle {
    id: note

    // "info", "positive", "warning" or "error"
    property string kind: "info"
    property string iconName: "info"
    property string title: ""
    property string text: ""
    // buttons at the end: [{id, label, icon}]
    property var actions: []
    // whether they show. A note whose buttons come and go can keep them made
    // and hide them: making two Plasma buttons takes about 2.5 ms, showing
    // them about 0.04 ms (docs/performance.md, "Error note"). Shown again, they
    // are placed in the next frame's polish, like any item that reappears.
    property bool actionsShown: true
    // a spinner in place of the glyph (waiting for a password)
    property bool busy: false
    // the action button that just copied something says "Copied"
    property string copiedAction: ""
    readonly property color roleColor: kind === "error" ? Kirigami.Theme.negativeTextColor
                                     : kind === "warning" ? Kirigami.Theme.neutralTextColor
                                     : kind === "positive" ? Kirigami.Theme.positiveTextColor
                                     : Kirigami.Theme.highlightColor
    signal actionTriggered(string id)

    function actionButton(id: string): Item {
        for (let i = 0; i < actionRepeater.count; i++) {
            const b = actionRepeater.itemAt(i) as ActionButton
            if (b && b.actionId === id)
                return b
        }
        return null
    }

    // Plasma's raised Button, rebuilt: shown for the first time in a fraction
    // of the time (RaisedButton.qml)
    component ActionButton: RaisedButton {
        required property var modelData
        readonly property string actionId: modelData.id
        objectName: "noteAction-" + modelData.id
        Layout.alignment: Qt.AlignVCenter
        text: note.copiedAction === actionId ? Model.COPY.copied : modelData.label
        icon.source: modelData.icon ? Qt.resolvedUrl("../icons/" + modelData.icon + ".svg") : ""
        onClicked: note.actionTriggered(actionId)
    }

    implicitHeight: row.implicitHeight + 2 * Kirigami.Units.largeSpacing
    implicitWidth: row.implicitWidth + 2 * (Kirigami.Units.largeSpacing + 2)
    radius: Kirigami.Units.cornerRadius
    color: Colors.mix(Kirigami.Theme.backgroundColor, roleColor, 0.14)
    border.width: 1
    border.color: roleColor

    // the buttons sit after the text, or under it when the note is narrow
    readonly property bool stacked: width < Kirigami.Units.gridUnit * 30

    GridLayout {
        id: row
        anchors.fill: parent
        anchors.leftMargin: Kirigami.Units.largeSpacing + 2
        anchors.rightMargin: Kirigami.Units.largeSpacing + 2
        anchors.topMargin: Kirigami.Units.largeSpacing
        anchors.bottomMargin: Kirigami.Units.largeSpacing
        columns: note.stacked ? 2 : 3
        columnSpacing: Kirigami.Units.largeSpacing
        rowSpacing: Kirigami.Units.largeSpacing

        Item {
            Layout.alignment: Qt.AlignTop
            implicitWidth: Kirigami.Units.iconSizes.smallMedium
            implicitHeight: implicitWidth
            Glyph {
                anchors.fill: parent
                visible: !note.busy
                name: note.iconName
                color: note.roleColor
            }
            Loader {
                anchors.fill: parent
                active: note.busy
                sourceComponent: PlasmaComponents3.BusyIndicator {
                    objectName: "noteSpinner"
                    running: true
                }
            }
        }
        ColumnLayout {
            Layout.fillWidth: true
            Layout.alignment: Qt.AlignVCenter
            spacing: 0
            PlasmaComponents3.Label {
                objectName: "noteTitle"
                Layout.fillWidth: true
                visible: text !== ""
                text: note.title
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                font.weight: Font.DemiBold
            }
            PlasmaComponents3.Label {
                objectName: "noteText"
                Layout.fillWidth: true
                visible: text !== ""
                text: note.text
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
            }
        }
        Item {
            // the icon column, when the buttons go on their own row
            visible: note.stacked && note.actionsShown && note.actions.length > 0
            implicitWidth: 1
        }
        Flow {
            Layout.alignment: Qt.AlignVCenter
            Layout.fillWidth: note.stacked
            visible: note.actionsShown && note.actions.length > 0
            spacing: Kirigami.Units.smallSpacing + 2
            Repeater {
                id: actionRepeater
                model: note.actions
                delegate: ActionButton {}
            }
        }
    }
}
