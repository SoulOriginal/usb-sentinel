// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import QtQuick.Controls as QQC2
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import org.kde.plasma.extras as PlasmaExtras
import "../code/glyphs.js" as Glyphs
import "../code/model.js" as Model
import "../code/guards.js" as Guards

// One device in the list page (a ListView delegate): glyph with a status
// emblem, name, status line, its one likely action, and when expanded its
// mode table plus the rarer actions. Flat values come from ListModel roles;
// the nested parts are read from the page's store only when `sig` changes.
PlasmaExtras.ExpandableListItem {
    id: row

    required index
    required property string key
    required property string rowTitle
    required property string rowSubtitle
    required property string rowIcon
    required property string rowBadge
    required property bool rowBusy
    required property string sig

    // set by the list page: key -> full row (model.js sections), mutated in place
    property var store: ({})
    property bool narrow: false
    // set by the list page: an action waits, for this row's device or another.
    // The row is dimmed (the busy one aside) and the page takes the pointer;
    // its controls stay enabled, and full.run() refuses what keys trigger.
    property bool locked: false
    property string busyKey: ""
    property string copiedId: ""
    readonly property var detail: {
        void row.sig
        const d = row.store[row.key]
        return d === undefined ? null : d
    }
    readonly property var defaultItem: detail ? detail.defaultAction : null
    readonly property alias defaultAction: defaultActionObject

    signal run(var item)
    signal copy(string text, string id)

    objectName: "deviceRow"
    icon: Qt.resolvedUrl("../icons/" + Glyphs.file(rowIcon) + ".svg")
    iconEmblem: rowBadge === "blocked" || rowBadge === "waiting" ? Qt.resolvedUrl("../icons/badge-" + rowBadge + ".svg") : ""
    title: rowTitle
    subtitle: rowSubtitle
    subtitleColor: Kirigami.Theme.disabledTextColor
    isBusy: rowBusy || (busyKey !== "" && busyKey === key)
    defaultActionButtonAction: defaultItem ? defaultActionObject : null
    // at 400 px the default button moves into the expanded part
    defaultActionButtonVisible: !narrow
    // the lock's look, as a disabled control's 45 % (mockup .btn.disabled)
    opacity: locked && !isBusy ? 0.45 : 1

    QQC2.Action {
        id: defaultActionObject
        text: row.defaultItem ? row.defaultItem.label : ""
        onTriggered: row.run(row.defaultItem)
    }

    customExpandedViewContent: Component {
        ColumnLayout {
            objectName: "rowExpansion"
            spacing: Kirigami.Units.largeSpacing

            ModeTable {
                objectName: "modeTable"
                Layout.fillWidth: true
                Layout.leftMargin: Kirigami.Units.iconSizes.medium + Kirigami.Units.smallSpacing
                visible: count > 0
                modes: row.detail ? row.detail.modes : []
                onActivated: item => row.run(item)
            }
            Flow {
                Layout.fillWidth: true
                Layout.leftMargin: Kirigami.Units.iconSizes.medium + Kirigami.Units.smallSpacing - Kirigami.Units.smallSpacing
                spacing: Kirigami.Units.smallSpacing
                visible: (row.narrow && row.defaultItem !== null) || (row.detail !== null && row.detail.extra.length > 0)

                PlasmaComponents3.Button {
                    objectName: "rowDefaultAction"
                    visible: row.narrow && row.defaultItem !== null
                    text: row.defaultItem ? row.defaultItem.label : ""
                    onClicked: row.run(row.defaultItem)
                }
                Repeater {
                    model: row.detail ? row.detail.extra : []
                    delegate: RowLayout {
                        id: extra
                        required property var modelData
                        spacing: Kirigami.Units.smallSpacing

                        // custom rules: the raw text is only ever copied
                        PlasmaComponents3.ToolButton {
                            objectName: "copyRuleText"
                            visible: extra.modelData.text !== undefined
                            text: row.copiedId === "rule:" + extra.modelData.args[0] ? Model.COPY.copied : Model.COPY.copyRuleText
                            icon.source: Qt.resolvedUrl("../icons/copy.svg")
                            icon.width: Kirigami.Units.iconSizes.small
                            icon.height: Kirigami.Units.iconSizes.small
                            onClicked: row.copy(extra.modelData.text, "rule:" + extra.modelData.args[0])
                        }
                        PlasmaComponents3.ToolButton {
                            id: extraButton
                            property bool armed: false
                            property double armedAt: 0
                            readonly property bool confirm: extra.modelData.text !== undefined
                            objectName: "extraAction"
                            text: armed ? Model.COPY.removeCustomRuleConfirm : extra.modelData.label
                            icon.source: Qt.resolvedUrl("../icons/" + (extra.modelData.cmd === "AllowDevice" ? "shield-check" : "x") + ".svg")
                            icon.width: Kirigami.Units.iconSizes.small
                            icon.height: Kirigami.Units.iconSizes.small
                            onClicked: {
                                if (confirm && !armed) {
                                    armed = true
                                    armedAt = Date.now()
                                    disarm.restart()
                                    return
                                }
                                // a double-click is not a second, deliberate press
                                if (confirm && Date.now() - armedAt < Guards.CONFIRM_DELAY)
                                    return
                                armed = false
                                row.run(extra.modelData)
                            }
                            PlasmaComponents3.ToolTip.text: extra.modelData.hint !== undefined ? extra.modelData.hint : ""
                            PlasmaComponents3.ToolTip.visible: hovered && PlasmaComponents3.ToolTip.text !== ""
                            PlasmaComponents3.ToolTip.delay: Kirigami.Units.toolTipDelay
                            Timer {
                                id: disarm
                                interval: 4000
                                onTriggered: extraButton.armed = false
                            }
                        }
                    }
                }
            }
        }
    }
}
