// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import org.kde.kirigami as Kirigami
import "../code/model.js" as Model

// A device symbol with an optional status badge on its lower right corner
// (a role-coloured disc with the glyph cut out). The badge is never the only
// signal: the text next to it says the status in words.
Item {
    id: deviceIcon

    property string name: ""
    property color color: Kirigami.Theme.textColor
    // "", "none", "waiting", "allowed", "blocked" or "danger"
    property string badge: ""
    property int size: Kirigami.Units.iconSizes.large
    // disc diameter; the file adds a 2 px ring in the background colour
    property int badgeSize: 22
    // how far the badge hangs over the right and bottom edges
    property int overhangX: 6
    property int overhangY: 4

    implicitWidth: size
    implicitHeight: size

    Glyph {
        anchors.fill: parent
        name: deviceIcon.name
        color: deviceIcon.color
    }

    Kirigami.Icon {
        objectName: "badge"
        visible: deviceIcon.badge !== "" && deviceIcon.badge !== "none"
        width: deviceIcon.badgeSize * 26 / 22
        height: width
        x: deviceIcon.size + deviceIcon.overhangX - width + (width - deviceIcon.badgeSize) / 2
        y: deviceIcon.size + deviceIcon.overhangY - height + (height - deviceIcon.badgeSize) / 2
        roundToIconSize: false
        Accessible.name: deviceIcon.badge === "allowed" ? Model.COPY.statusAllowed
                       : deviceIcon.badge === "waiting" ? Model.COPY.statusWaiting : Model.COPY.statusBlocked
        Accessible.description: Accessible.name
        source: deviceIcon.badge !== "" && deviceIcon.badge !== "none" ? Qt.resolvedUrl("../icons/badge-" + deviceIcon.badge + ".svg") : ""
    }
}
