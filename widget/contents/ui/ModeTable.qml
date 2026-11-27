// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/model.js" as Model
import "../code/colors.js" as Colors
import "../code/listsync.js" as ListSync

// The modes a device has used: glyph, label, an "in use" marker, what was
// decided, and a ⋮ menu with what can still be changed for that mode alone,
// and "Forget this mode" for one not in use (model.js modeRows). An
// undecided mode can be set without plugging in. New `modes` update a
// ListModel in place, keyed by mode (listsync.js, as the device list does):
// a mode's row is kept with its focus and open menu, only what changed in it
// is set, and its menu is rebuilt only when its entries change (menuSig).
Rectangle {
    id: table

    // model.js modeRows
    property var modes: []
    readonly property alias count: repeater.count
    // ref -> the mode's menu entries, mutated in place; a row reads its own
    // when its menuSig changes
    readonly property var menus: ({})
    readonly property var mirror: []
    readonly property var roles: [["label", "label"], ["glyph", "icon"], ["inUse", "inUse"], ["inUseText", "inUseText"],
                                  ["decision", "decision"], ["decisionText", "decisionText"], ["menuSig", "menuSig"]]

    function sync() {
        const keep = {}
        const items = []
        for (let i = 0; i < modes.length; i++) {
            const m = modes[i]
            table.menus[m.ref] = m.menu
            keep[m.ref] = true
            items.push(Object.assign({key: m.ref, menuSig: Model.menuSig(m.menu)}, m))
        }
        for (const k in table.menus) {
            if (keep[k] !== true)
                delete table.menus[k]
        }
        ListSync.sync(rows, table.mirror, items, table.roles)
    }
    // a menu entry was chosen: {cmd, args, label}
    signal activated(var item)

    function menuButton(index: int): Item {
        const row = repeater.itemAt(index) as ModeRow
        return row ? row.menuButton : null
    }
    function menuAt(index: int): PlasmaComponents3.Menu {
        const row = repeater.itemAt(index) as ModeRow
        return row ? row.menu : null
    }
    // the row (delegate) of a mode
    function modeRowAt(index: int): Item {
        return repeater.itemAt(index)
    }
    // the "in use" / "connected, blocked" label of a mode
    function marker(index: int): Item {
        const row = repeater.itemAt(index) as ModeRow
        return row ? row.marker : null
    }

    // a menu entry: its item of model.js modeRows' menu, and where it is in it
    component ModeMenuItem: PlasmaComponents3.MenuItem {
        required property var modelData
        required property int index
    }

    component ModeRow: ColumnLayout {
        id: modeRow
        required property int index
        required property string key
        required property string label
        required property string glyph
        required property bool inUse
        required property string inUseText
        required property string decision
        required property string decisionText
        required property string menuSig
        readonly property var menuItems: {
            void modeRow.menuSig
            const m = table.menus[modeRow.key]
            return m === undefined ? [] : m
        }
        readonly property alias menuButton: menuButton
        readonly property alias menu: menu
        readonly property alias marker: marker

        Layout.fillWidth: true
        spacing: 0

        Kirigami.Separator {
            Layout.fillWidth: true
            visible: modeRow.index > 0
        }
        RowLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Kirigami.Units.largeSpacing + 2
            Layout.rightMargin: Kirigami.Units.smallSpacing
            Layout.minimumHeight: Kirigami.Units.gridUnit * 2 + Kirigami.Units.smallSpacing
            spacing: Kirigami.Units.largeSpacing + 2

            Glyph {
                name: modeRow.glyph
            }
            // the label at its natural width (elided only when it must), the marker right after it
            Item {
                Layout.fillWidth: true
                implicitHeight: modeLabel.implicitHeight
                PlasmaComponents3.Label {
                    id: modeLabel
                    objectName: "modeLabel"
                    anchors.verticalCenter: parent.verticalCenter
                    width: Math.min(implicitWidth, parent.width - (inUse.visible ? inUse.width + Kirigami.Units.largeSpacing : 0))
                    text: modeRow.label
                    textFormat: Text.PlainText
                    elide: Text.ElideRight
                    maximumLineCount: 1
                }
                RowLayout {
                    id: inUse
                    objectName: "inUse"
                    anchors.verticalCenter: parent.verticalCenter
                    x: modeLabel.width + Kirigami.Units.largeSpacing
                    visible: modeRow.inUse
                    spacing: Kirigami.Units.smallSpacing + 1
                    Rectangle {
                        implicitWidth: 7
                        implicitHeight: 7
                        radius: 3.5
                        color: Kirigami.Theme.highlightColor
                    }
                    PlasmaComponents3.Label {
                        id: marker
                        objectName: "inUseText"
                        text: modeRow.inUseText
                        textFormat: Text.PlainText
                        color: Kirigami.Theme.highlightColor
                    }
                }
            }
            Glyph {
                implicitWidth: Kirigami.Units.iconSizes.small
                name: modeRow.decision === "always-allowed" || modeRow.decision === "allowed-once" ? "check"
                    : modeRow.decision === "always-blocked" ? "block"
                    : modeRow.decision === "custom" ? "info" : "clock"
                color: modeRow.decision === "always-allowed" ? Kirigami.Theme.positiveTextColor
                     : modeRow.decision === "always-blocked" ? Kirigami.Theme.negativeTextColor
                     : Kirigami.Theme.disabledTextColor
            }
            PlasmaComponents3.Label {
                objectName: "decision"
                text: modeRow.decisionText
                textFormat: Text.PlainText
                color: Kirigami.Theme.disabledTextColor
            }
            PlasmaComponents3.ToolButton {
                id: menuButton
                objectName: "modeMenuButton"
                enabled: modeRow.menuItems.length > 0
                opacity: modeRow.menuItems.length > 0 ? 1 : 0
                display: PlasmaComponents3.AbstractButton.IconOnly
                text: Model.COPY.moreChoices
                icon.source: Qt.resolvedUrl("../icons/more.svg")
                Accessible.name: Model.COPY.moreChoices + ": " + modeRow.label
                onClicked: menu.popup(menuButton, 0, menuButton.height)
                PlasmaComponents3.ToolTip.text: text
                PlasmaComponents3.ToolTip.visible: hovered
                PlasmaComponents3.ToolTip.delay: Kirigami.Units.toolTipDelay
            }
            PlasmaComponents3.Menu {
                id: menu
                Instantiator {
                    model: modeRow.menuItems
                    delegate: ModeMenuItem {
                        text: modelData.label
                        // a path in icon.name: Plasma's MenuItem shows icon.source only for names
                        icon.name: String(Qt.resolvedUrl("../icons/" + (modelData.cmd === "ForgetMode" ? "x"
                                                         : modelData.cmd === "RemoveRule" ? "clock"
                                                         : modelData.args[1] === "block" ? "block" : "check") + ".svg"))
                                       .replace(/^file:\/\//, "")
                        onTriggered: table.activated(modelData)
                    }
                    // the Instantiator may add its objects in any order: each goes
                    // before the first item of a later entry
                    onObjectAdded: (index, object) => {
                        let at = 0
                        while (at < menu.count && (menu.itemAt(at) as ModeMenuItem).index < index)
                            at++
                        menu.insertItem(at, object)
                    }
                    onObjectRemoved: (index, object) => menu.removeItem(object)
                }
            }
        }
    }

    onModesChanged: sync()
    Component.onCompleted: sync()
    implicitHeight: column.implicitHeight + 2
    radius: Kirigami.Units.cornerRadius
    color: Kirigami.Theme.backgroundColor
    border.width: 1
    border.color: Colors.mix(Kirigami.Theme.backgroundColor, Kirigami.Theme.textColor, 0.17)

    ColumnLayout {
        id: column
        anchors.fill: parent
        anchors.margins: 1
        spacing: 0

        Repeater {
            id: repeater
            model: ListModel {
                id: rows
            }
            delegate: ModeRow {}
        }
    }
}
