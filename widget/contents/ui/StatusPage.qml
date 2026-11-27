// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/model.js" as Model

// The popup when there is nothing to list or nothing can be done:
// "empty" (mockup f; a block at the top of the list page, which keeps the
// remembered devices under it), "down" (mockup g, USBGuard isn't running)
// and "no-service" (the usb-sentinel service isn't on the bus).
PageBase {
    id: page

    property string kind: "down"
    readonly property bool narrow: full.narrow
    readonly property bool block: kind === "empty"

    function focusRetry() {
        actionStatus.focusRetry()
    }
    function focusPrimary() {
        if (startButton.visible)
            startButton.forceActiveFocus(Qt.TabFocusReason)
        else if (builtinButton.visible)
            builtinButton.forceActiveFocus(Qt.TabFocusReason)
    }

    objectName: block ? "emptyBlock" : "statusPage"
    implicitHeight: block ? emptyBlock.implicitHeight : 0

    // ---- empty: icon, heading, what will happen, the hidden built-ins
    RowLayout {
        id: emptyBlock
        visible: page.block
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.leftMargin: Kirigami.Units.largeSpacing
        anchors.rightMargin: Kirigami.Units.largeSpacing
        anchors.topMargin: Kirigami.Units.largeSpacing
        spacing: Kirigami.Units.largeSpacing + 2

        Glyph {
            Layout.alignment: Qt.AlignTop
            name: "shield"
        }
        ColumnLayout {
            Layout.fillWidth: true
            spacing: 2
            Kirigami.Heading {
                objectName: page.block ? "heading" : ""
                Layout.fillWidth: true
                level: 2
                font.weight: Font.DemiBold
                text: Model.COPY.emptyHeading
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
            }
            PlasmaComponents3.Label {
                Layout.fillWidth: true
                text: Model.COPY.emptyBody
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                color: Kirigami.Theme.disabledTextColor
            }
            PlasmaComponents3.Button {
                id: builtinButton
                objectName: "builtinButton"
                Layout.topMargin: Kirigami.Units.largeSpacing + 2
                visible: page.block && page.full.hiddenBuiltin > 0
                text: Model.fmt(Model.COPY.showBuiltin, {n: page.full.hiddenBuiltin})
                onClicked: page.full.showBuiltinRequested(true)
            }
        }
    }

    // ---- down / no service: the question page's layout, one recovery action
    PlasmaComponents3.ScrollView {
        id: scroll
        visible: !page.block
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.bottom: footer.visible ? footer.top : parent.bottom
        contentWidth: availableWidth
        PlasmaComponents3.ScrollBar.horizontal.policy: PlasmaComponents3.ScrollBar.AlwaysOff

        RowLayout {
            width: scroll.availableWidth
            spacing: page.narrow ? 12 : Kirigami.Units.gridUnit - 2

            Glyph {
                Layout.alignment: Qt.AlignTop
                Layout.topMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.largeSpacing + Kirigami.Units.smallSpacing + 2
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                implicitWidth: page.narrow ? 40 : Kirigami.Units.iconSizes.large
                name: "warning"
                color: Kirigami.Theme.negativeTextColor
            }
            ColumnLayout {
                Layout.fillWidth: true
                Layout.topMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.largeSpacing + Kirigami.Units.smallSpacing
                Layout.rightMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                spacing: 0
                Kirigami.Heading {
                    objectName: page.block ? "" : "heading"
                    Layout.fillWidth: true
                    level: 1
                    font.pointSize: Kirigami.Theme.defaultFont.pointSize * (page.narrow ? 1.35 : 1.5)
                    font.weight: Font.DemiBold
                    text: page.kind === "down" ? Model.COPY.downHeading : Model.COPY.noServiceHeading
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                }
                PlasmaComponents3.Label {
                    objectName: "body"
                    Layout.fillWidth: true
                    Layout.topMargin: Kirigami.Units.smallSpacing
                    text: page.kind === "down" ? Model.COPY.downBody
                        : page.full.snapshotError !== "" ? page.full.snapshotError : Model.COPY.noServiceBody
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: Kirigami.Theme.disabledTextColor
                }
                Flow {
                    Layout.fillWidth: true
                    Layout.topMargin: 14
                    visible: page.kind === "down"
                    spacing: Kirigami.Units.largeSpacing
                    PrimaryButton {
                        id: startButton
                        objectName: "startButton"
                        visible: page.kind === "down"
                        enabled: !page.locked
                        text: Model.COPY.downStart
                        onClicked: page.full.run({cmd: "StartUsbGuard", args: [], label: Model.COPY.downStart}, "")
                    }
                    // Plasma's raised Button, rebuilt: shown for the first time in a fraction of the time
                    RaisedButton {
                        objectName: "copyButton"
                        text: page.full.copiedId === "down" ? Model.COPY.copied : Model.COPY.copyErrorDetails
                        icon.source: Qt.resolvedUrl("../icons/copy.svg")
                        icon.width: Kirigami.Units.iconSizes.small
                        icon.height: Kirigami.Units.iconSizes.small
                        onClicked: page.full.copy(page.full.downDetails, "down")
                    }
                }
                PlasmaComponents3.Label {
                    Layout.fillWidth: true
                    Layout.topMargin: 12
                    visible: page.kind === "down"
                    text: Model.COPY.downStartHint
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: Kirigami.Theme.disabledTextColor
                }
                ActionStatus {
                    id: actionStatus
                    Layout.fillWidth: true
                    Layout.topMargin: 14
                    full: page.full
                }
            }
        }
    }

    Footer {
        id: footer
        visible: page.kind === "down"
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        iconName: "info"
        text: Model.COPY.downFooter
    }
}
