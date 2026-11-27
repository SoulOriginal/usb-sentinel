// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/listsync.js" as ListSync
import "../code/model.js" as Model

// "Show activity": the snapshot's recent events, newest first (model.js
// activityList), updated in place like the device list.
PageBase {
    id: page

    readonly property alias listView: list
    readonly property var mirror: []
    readonly property var roles: [["time", "time"], ["text", "text"], ["glyph", "icon"]]

    function apply(entries) {
        // a stable key per entry: time, kind and text (+ a counter for exact repeats)
        const seen = {}
        const items = []
        for (let i = 0; i < entries.length; i++) {
            const e = entries[i]
            const base = e.at + "|" + e.kind + "|" + e.text
            const n = seen[base] === undefined ? 0 : seen[base] + 1
            seen[base] = n
            items.push({key: base + "|" + n, time: e.time, text: e.text, icon: e.icon})
        }
        ListSync.sync(entryModel, page.mirror, items, page.roles)
    }
    function focusPrimary() {
        footer.button.forceActiveFocus(Qt.TabFocusReason)
    }

    objectName: "activityPage"

    ListModel {
        id: entryModel
    }

    ColumnLayout {
        anchors.fill: parent
        anchors.topMargin: Kirigami.Units.smallSpacing
        spacing: 0

        Kirigami.Heading {
            objectName: "heading"
            Layout.fillWidth: true
            Layout.leftMargin: Kirigami.Units.largeSpacing
            Layout.rightMargin: Kirigami.Units.largeSpacing
            Layout.topMargin: 6
            Layout.bottomMargin: Kirigami.Units.largeSpacing
            level: 2
            font.weight: Font.DemiBold
            text: Model.COPY.activityTitle
            textFormat: Text.PlainText
        }
        PlasmaComponents3.ScrollView {
            Layout.fillWidth: true
            Layout.fillHeight: true
            PlasmaComponents3.ScrollBar.horizontal.policy: PlasmaComponents3.ScrollBar.AlwaysOff

            ListView {
                id: list
                objectName: "activityList"
                model: entryModel
                clip: true
                boundsBehavior: Flickable.StopAtBounds
                delegate: RowLayout {
                    id: entry
                    required property int index
                    required property string time
                    required property string text
                    required property string glyph
                    objectName: "entry-" + index
                    width: ListView.view.width
                    spacing: Kirigami.Units.largeSpacing + 2
                    Glyph {
                        Layout.leftMargin: Kirigami.Units.largeSpacing
                        Layout.topMargin: Kirigami.Units.smallSpacing
                        Layout.bottomMargin: Kirigami.Units.smallSpacing
                        name: entry.glyph
                        color: Kirigami.Theme.disabledTextColor
                    }
                    PlasmaComponents3.Label {
                        text: entry.time
                        textFormat: Text.PlainText
                        font.features: {"tnum": 1}
                        color: Kirigami.Theme.disabledTextColor
                    }
                    PlasmaComponents3.Label {
                        objectName: "entryText"
                        Layout.fillWidth: true
                        Layout.rightMargin: Kirigami.Units.largeSpacing
                        text: entry.text
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                    }
                }
                PlasmaComponents3.Label {
                    anchors.centerIn: parent
                    visible: list.count === 0
                    text: Model.COPY.activityNone
                    textFormat: Text.PlainText
                    color: Kirigami.Theme.disabledTextColor
                }
            }
        }
        Footer {
            id: footer
            Layout.fillWidth: true
            horizontalPadding: Kirigami.Units.largeSpacing
            topPadding: Kirigami.Units.largeSpacing
            bottomPadding: Kirigami.Units.smallSpacing
            text: ""
            actionText: Model.COPY.showAllDevices
            onTriggered: page.full.showList()
        }
    }
}
