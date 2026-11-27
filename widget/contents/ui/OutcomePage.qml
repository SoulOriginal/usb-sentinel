// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/model.js" as Model

// What became of the question the popup was showing (mockups b and i): the
// heading turns into a statement in the same place, the badge changes, and
// the actions that still make sense follow (Undo after the user's own
// answer, Block now / Forget this mode after a mode switch). Renders
// model.js outcome().
PageBase {
    id: page

    readonly property var o: full.outcome
    readonly property bool narrow: full.narrow
    // a mode switch explains itself in a framed note; the actions go under it
    readonly property bool framed: o !== null && o.detail !== ""
    readonly property int actionCount: o ? o.actions.length : 0

    function actionButton(index: int): Item {
        const flow = (framed ? outerActions : innerActions).item as Flow
        if (!flow)
            return null
        for (let i = 0; i < flow.children.length; i++) {
            if (flow.children[i].objectName === "action-" + index)
                return flow.children[i]
        }
        return null
    }
    function focusPrimary() {
        const b = actionButton(0)
        if (b)
            b.forceActiveFocus(Qt.TabFocusReason)
    }
    function focusRetry() {
        actionStatus.focusRetry()
    }

    objectName: "outcomePage"

    PlasmaComponents3.ScrollView {
        id: scroll
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.bottom: footer.top
        contentWidth: availableWidth
        PlasmaComponents3.ScrollBar.horizontal.policy: PlasmaComponents3.ScrollBar.AlwaysOff

        ColumnLayout {
            width: scroll.availableWidth
            spacing: 0

            RowLayout {
                Layout.fillWidth: true
                Layout.topMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.largeSpacing + Kirigami.Units.smallSpacing
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                spacing: page.narrow ? 12 : Kirigami.Units.gridUnit - 2

                DeviceIcon {
                    objectName: "deviceIcon"
                    Layout.alignment: Qt.AlignTop
                    Layout.topMargin: 2
                    size: page.narrow ? 40 : Kirigami.Units.iconSizes.large
                    name: page.full.outcomeIcon
                    badge: page.o ? page.o.badge : ""
                }
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 0
                    Kirigami.Heading {
                        objectName: "heading"
                        Layout.fillWidth: true
                        level: 1
                        font.pointSize: Kirigami.Theme.defaultFont.pointSize * (page.narrow ? 1.35 : 1.5)
                        font.weight: Font.DemiBold
                        text: page.o ? page.o.heading : ""
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                    }
                    PlasmaComponents3.Label {
                        objectName: "lede"
                        Layout.fillWidth: true
                        Layout.topMargin: Kirigami.Units.smallSpacing
                        visible: text !== ""
                        text: !page.o ? "" : page.o.body !== "" ? page.o.body : (page.framed ? "" : page.o.note)
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: Kirigami.Theme.disabledTextColor
                    }
                    Loader {
                        id: innerActions
                        Layout.fillWidth: true
                        Layout.topMargin: 14
                        active: !page.framed && page.actionCount > 0
                        visible: active
                        sourceComponent: actionRow
                    }
                    PlasmaComponents3.Label {
                        objectName: "modesTitle"
                        Layout.fillWidth: true
                        Layout.topMargin: 22
                        Layout.bottomMargin: 6
                        visible: text !== ""
                        text: page.o ? page.o.modesTitle : ""
                        textFormat: Text.PlainText
                        color: Kirigami.Theme.disabledTextColor
                    }
                    ModeTable {
                        objectName: "modeTable"
                        Layout.fillWidth: true
                        visible: page.o !== null && page.o.modesTitle !== ""
                        modes: page.o !== null && page.o.modesTitle !== "" ? page.o.modes : []
                        opacity: page.locked ? 0.45 : 1
                        onActivated: item => page.full.run(item, page.full.view.key)
                    }
                }
            }
            Note {
                objectName: "switchNote"
                Layout.fillWidth: true
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                Layout.topMargin: Kirigami.Units.gridUnit - 2
                visible: page.framed
                kind: "info"
                iconName: "swap"
                title: page.framed ? page.o.note : ""
                text: page.framed ? page.o.detail : ""
            }
            Loader {
                id: outerActions
                Layout.fillWidth: true
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                Layout.topMargin: 14
                active: page.framed && page.actionCount > 0
                visible: active
                sourceComponent: actionRow
            }
            ActionStatus {
                id: actionStatus
                Layout.fillWidth: true
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                Layout.topMargin: 14
                full: page.full
            }
        }
    }

    Component {
        id: actionRow
        Flow {
            spacing: Kirigami.Units.largeSpacing
            // the lock's look, as a disabled control's 45 % (mockup .btn.disabled)
            opacity: page.locked ? 0.45 : 1
            Repeater {
                model: page.actionCount
                delegate: PlasmaComponents3.Button {
                    required property int index
                    readonly property var item: page.o ? page.o.actions[index] : null
                    objectName: "action-" + index
                    text: item ? item.label : ""
                    icon.source: item && item.cmd === "Undo" ? Qt.resolvedUrl("../icons/undo.svg") : ""
                    icon.width: Kirigami.Units.iconSizes.small
                    icon.height: Kirigami.Units.iconSizes.small
                    onClicked: page.full.run(item, page.full.view.key)
                }
            }
        }
    }

    // The lock (docs/performance.md, "Action lock"): while an action waits,
    // the actions and the mode table are dimmed and this takes the pointer
    // over the page, so nothing there is hovered or pressed; the wheel still
    // scrolls. Keys still reach the buttons, and full.run() refuses them.
    MouseArea {
        objectName: "lockShield"
        anchors.fill: scroll
        z: 1
        enabled: page.locked
        hoverEnabled: true
        acceptedButtons: Qt.AllButtons
    }

    Footer {
        id: footer
        objectName: "footer"
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        horizontalPadding: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
        topPadding: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.largeSpacing + 2
        bottomPadding: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.largeSpacing + 4
        iconName: "shield-check"
        iconColor: Kirigami.Theme.positiveTextColor
        text: page.full.alsoConnected
        actionText: page.narrow ? Model.COPY.showAll : Model.COPY.showAllDevices
        onTriggered: page.full.showList()
    }
}
