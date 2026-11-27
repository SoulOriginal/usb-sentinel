// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import org.kde.kirigami as Kirigami
import "../code/model.js" as Model
import "../code/trayicon.js" as TrayIcon

// The tray icon: a shield with the USB trident, idle (outline), active
// (filled) or attention (outline with a neutral badge). It is drawn here, from
// the SVG text of contents/icons/usbguard-<state>.svg with the panel's text
// and neutral colours filled in (trayicon.js), so it follows a light or dark
// panel in every state. A theme icon is recoloured only by an icon loader that
// does so for that theme and path, and on a real Plasma 6.7 panel the
// installed usbguard-<state>-symbolic icon stayed black. While
// the pointer is over it, it lights up as Plasma's tray icons do
// (trayicon.js hovered).
MouseArea {
    id: compact

    // "idle", "active" or "attention" (model.js trayState().icon)
    property string trayIcon: "idle"
    property bool expanded: false
    property bool wasExpanded: false
    // the tooltip's second line ("Nimbus Phone is waiting for your decision")
    property string description: ""
    readonly property alias icon: icon
    signal toggled(bool expand)

    objectName: "compact"
    acceptedButtons: Qt.LeftButton
    hoverEnabled: true
    Accessible.role: Accessible.Button
    Accessible.name: Model.COPY.trayTitle
    Accessible.description: description
    Accessible.onPressAction: compact.toggled(!compact.expanded)

    // a press while open closes the popup; the popup hides on that press first,
    // so the state at the press decides (the usual Plasma applet idiom)
    onPressed: wasExpanded = expanded
    onClicked: toggled(!wasExpanded)

    Image {
        id: icon
        objectName: "trayIcon"
        // a standard icon size, as Kirigami.Icon rounds to, so the strokes stay sharp
        readonly property int size: Kirigami.Units.iconSizes.roundedIconSize(Math.min(compact.width, compact.height))
        anchors.centerIn: parent
        width: size
        height: size
        sourceSize.width: size
        sourceSize.height: size
        fillMode: Image.PreserveAspectFit
        source: TrayIcon.url(compact.trayIcon, Kirigami.Theme.textColor, Kirigami.Theme.neutralTextColor, compact.containsMouse)
    }
}
