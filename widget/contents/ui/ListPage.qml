// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as T
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import org.kde.plasma.extras as PlasmaExtras
import "../code/listsync.js" as ListSync
import "../code/colors.js" as Colors
import "../code/model.js" as Model

// The popup when nothing waits (mockups d and f): a status line, Connected
// and Not connected sections of ExpandableListItem rows, the last activity.
// Snapshots update the ListModel in place, keyed by device (model.js
// listRows + listsync.js): rows are never recreated, so expanded rows stay
// expanded and focus and scroll position are kept.
PageBase {
    id: page

    readonly property bool empty: full.view.page === "empty"
    readonly property var status: full.listStatus
    readonly property alias listView: list
    // key -> full row (modes, menus, actions); mutated in place, never reassigned
    readonly property var store: ({})
    // model.js listRows cache: a snapshot rebuilds only the rows that changed
    readonly property var rowCache: ({})
    readonly property var mirror: []
    readonly property var roles: [["section", "section"], ["rowTitle", "title"], ["rowSubtitle", "subtitle"],
                                  ["rowIcon", "icon"], ["rowBadge", "badge"], ["rowBusy", "busy"], ["sig", "sig"]]

    function apply(items) {
        // the nested parts first: a row whose signature changes reads them at once
        const keep = {}
        for (let i = 0; i < items.length; i++) {
            page.store[items[i].key] = items[i].row
            keep[items[i].key] = true
        }
        for (const k in page.store) {
            if (keep[k] !== true)
                delete page.store[k]
        }
        ListSync.sync(rows, page.mirror, items, page.roles)
    }
    function rowAt(index: int): DeviceRow {
        return list.itemAtIndex(index) as DeviceRow
    }
    // the first row, or the current one; the view hands focus to its current
    // row, also when that row is only created on the next layout
    function focusRetry() {
        actionStatus.focusRetry()
    }
    function focusPrimary() {
        if (list.count === 0)
            return
        if (list.currentIndex < 0)
            list.currentIndex = 0
        list.forceActiveFocus(Qt.TabFocusReason)
    }

    objectName: "listPage"

    ListModel {
        id: rows
    }

    ColumnLayout {
        id: column
        anchors.fill: parent
        anchors.topMargin: Kirigami.Units.smallSpacing
        spacing: 0

        // ---- what needs attention: nothing, or the waiting device (back to its question)
        RowLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Kirigami.Units.largeSpacing
            Layout.rightMargin: Kirigami.Units.largeSpacing
            Layout.topMargin: 6
            Layout.bottomMargin: Kirigami.Units.smallSpacing
            visible: !page.empty && page.status !== null && page.status.kind === "ok"
            spacing: Kirigami.Units.largeSpacing + 2
            Glyph {
                name: "shield-check"
                color: Kirigami.Theme.positiveTextColor
            }
            Kirigami.Heading {
                objectName: "status"
                Layout.fillWidth: true
                level: 2
                font.weight: Font.DemiBold
                text: page.status ? page.status.text : ""
                textFormat: Text.PlainText
                elide: Text.ElideRight
            }
        }
        T.AbstractButton {
            id: waiting
            objectName: "waitingStatus"
            Layout.fillWidth: true
            visible: page.status !== null && page.status.kind === "waiting"
            hoverEnabled: true
            implicitWidth: implicitContentWidth + leftPadding + rightPadding
            implicitHeight: implicitContentHeight + topPadding + bottomPadding
            padding: Kirigami.Units.largeSpacing
            topPadding: 6
            bottomPadding: Kirigami.Units.smallSpacing + 2
            // the line names the device: its "&" must not become an Alt
            // shortcut (AnswerButton.label); the heading shows the line
            readonly property string label: page.status ? page.status.text : ""
            text: Model.noMnemonic(label)
            Accessible.name: label
            onClicked: page.full.showQuestion()
            background: Rectangle {
                radius: Kirigami.Units.cornerRadius
                color: waiting.hovered || waiting.visualFocus
                       ? Colors.mix(Kirigami.Theme.backgroundColor, Kirigami.Theme.highlightColor, 0.15)
                       : "transparent"
            }
            contentItem: RowLayout {
                spacing: Kirigami.Units.largeSpacing + 2
                Glyph {
                    name: "lock"
                    color: Kirigami.Theme.neutralTextColor
                }
                Kirigami.Heading {
                    objectName: "status"
                    Layout.fillWidth: true
                    level: 2
                    font.weight: Font.DemiBold
                    text: waiting.label
                    textFormat: Text.PlainText
                    elide: Text.ElideRight
                }
                Glyph {
                    name: "right"
                }
            }
        }
        StatusPage {
            Layout.fillWidth: true
            Layout.preferredHeight: implicitHeight
            visible: page.empty
            full: page.full
            kind: "empty"
        }
        ActionStatus {
            id: actionStatus
            Layout.fillWidth: true
            Layout.leftMargin: Kirigami.Units.largeSpacing
            Layout.rightMargin: Kirigami.Units.largeSpacing
            Layout.topMargin: Kirigami.Units.smallSpacing
            Layout.bottomMargin: Kirigami.Units.smallSpacing
            full: page.full
        }

        PlasmaComponents3.ScrollView {
            id: scroll
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.topMargin: page.empty ? Kirigami.Units.largeSpacing + 4 : 0
            PlasmaComponents3.ScrollBar.horizontal.policy: PlasmaComponents3.ScrollBar.AlwaysOff

            ListView {
                id: list
                objectName: "deviceList"
                model: rows
                clip: true
                focus: true
                currentIndex: -1
                boundsBehavior: Flickable.StopAtBounds
                keyNavigationEnabled: true
                highlight: PlasmaExtras.Highlight {}
                // nothing animates on keyboard moves; rows still grow with Kirigami's animation
                highlightMoveDuration: 0
                highlightResizeDuration: Kirigami.Units.shortDuration
                section.property: "section"
                section.delegate: PlasmaExtras.ListSectionHeader {
                    required property string section
                    width: ListView.view.width
                    label: section
                }
                delegate: DeviceRow {
                    id: deviceRow
                    store: page.store
                    narrow: page.full.narrow
                    locked: page.locked
                    busyKey: page.full.actionKey
                    copiedId: page.full.copiedId
                    onRun: item => page.full.run(item, deviceRow.key)
                    onCopy: (text, id) => page.full.copy(text, id)
                }
            }
        }

        Footer {
            Layout.fillWidth: true
            objectName: "footer"
            horizontalPadding: Kirigami.Units.largeSpacing
            topPadding: Kirigami.Units.largeSpacing
            bottomPadding: Kirigami.Units.smallSpacing
            iconName: page.full.footerInfo ? page.full.footerInfo.icon : "info"
            text: page.full.footerInfo ? page.full.footerInfo.text : ""
            actionText: page.full.footerInfo && page.full.footerInfo.action ? page.full.footerInfo.action.label : ""
            onTriggered: page.full.showActivity()
        }
    }

    // The lock (docs/performance.md, "Action lock"): while an action waits,
    // the rows are dimmed and this takes the pointer over the list, so nothing
    // there is hovered or pressed; the wheel still scrolls. Keys still reach
    // the rows, and full.run() refuses what they trigger.
    MouseArea {
        objectName: "lockShield"
        x: column.x + scroll.x
        y: column.y + scroll.y
        width: scroll.width
        height: scroll.height
        z: 1
        enabled: page.locked
        hoverEnabled: true
        acceptedButtons: Qt.AllButtons
    }
}
