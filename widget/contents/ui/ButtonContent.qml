// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as T
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3

// The content of Plasma's buttons (its private ButtonContent, text beside the
// icon): the icon at its own or the default size, then the label, as
// FlatToolButton, RaisedButton and PrimaryButton show them. The label is plain
// text, so Plasma's mnemonic underline (rich text) is not shown, and these
// buttons have no Alt + letter shortcut (docs/performance.md, "Action lock").
RowLayout {
    id: content

    required property T.AbstractButton button
    required property int defaultIconSize
    // the raised button's focused look: highlighted text and a selected icon
    property bool highlighted: false

    readonly property bool iconVisible: button.icon.source.toString() !== ""

    spacing: button.spacing

    GridLayout {
        Layout.fillWidth: true
        Layout.fillHeight: true
        Layout.alignment: Qt.AlignCenter
        columns: 2
        rowSpacing: content.button.spacing
        columnSpacing: rowSpacing

        Kirigami.Icon {
            Layout.alignment: Qt.AlignCenter
            Layout.fillWidth: content.button.text === ""
            Layout.fillHeight: true
            Layout.minimumWidth: Math.min(content.width, content.height, implicitWidth)
            Layout.minimumHeight: Math.min(content.width, content.height, implicitHeight)
            Layout.maximumWidth: content.button.icon.width > 0 ? content.button.icon.width : Number.POSITIVE_INFINITY
            Layout.maximumHeight: content.button.icon.height > 0 ? content.button.icon.height : Number.POSITIVE_INFINITY
            implicitWidth: content.button.icon.width > 0 ? content.button.icon.width : content.defaultIconSize
            implicitHeight: content.button.icon.height > 0 ? content.button.icon.height : content.defaultIconSize
            visible: content.iconVisible
            source: content.button.icon.source
            color: content.button.icon.color
            selected: content.highlighted
        }
        PlasmaComponents3.Label {
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: content.button.text !== ""
            text: content.button.text
            textFormat: Text.PlainText
            font: content.button.font
            color: content.highlighted ? Kirigami.Theme.highlightedTextColor : Kirigami.Theme.textColor
            horizontalAlignment: content.iconVisible ? Text.AlignLeft : Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
            elide: Text.ElideRight
        }
    }
}
