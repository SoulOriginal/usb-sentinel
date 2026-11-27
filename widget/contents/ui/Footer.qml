// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3

// The line at the bottom of every page: a glyph, one elided line of text and
// at most one flat button, under a separator.
ColumnLayout {
    id: footer

    property string iconName: "info"
    property color iconColor: Kirigami.Theme.disabledTextColor
    property string text: ""
    property string actionText: ""
    property int horizontalPadding: Kirigami.Units.gridUnit - 2
    property int topPadding: Kirigami.Units.largeSpacing + 2
    property int bottomPadding: Kirigami.Units.largeSpacing + 4
    readonly property alias button: actionButton
    signal triggered()

    spacing: 0

    Kirigami.Separator {
        Layout.fillWidth: true
    }
    RowLayout {
        Layout.fillWidth: true
        Layout.leftMargin: footer.horizontalPadding
        Layout.rightMargin: footer.horizontalPadding - Kirigami.Units.smallSpacing
        Layout.topMargin: footer.topPadding
        Layout.bottomMargin: footer.bottomPadding
        Layout.minimumHeight: footer.actionText !== "" ? Kirigami.Units.gridUnit * 2 - Kirigami.Units.smallSpacing : 0
        spacing: Kirigami.Units.largeSpacing + 2

        Glyph {
            name: footer.iconName
            color: footer.iconColor
            visible: footer.text !== ""
        }
        PlasmaComponents3.Label {
            objectName: "footerText"
            Layout.fillWidth: true
            text: footer.text
            textFormat: Text.PlainText
            elide: Text.ElideRight
            maximumLineCount: 1
            color: Kirigami.Theme.disabledTextColor
        }
        PlasmaComponents3.ToolButton {
            id: actionButton
            objectName: "footerAction"
            visible: footer.actionText !== ""
            text: footer.actionText
            onClicked: footer.triggered()
        }
    }
}
