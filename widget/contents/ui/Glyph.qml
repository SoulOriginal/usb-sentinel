// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import org.kde.kirigami as Kirigami
import "../code/glyphs.js" as Glyphs

// One symbol of the widget's own icon set (contents/icons), tinted with a
// theme role. `name` is a symbol or a token from the snapshot.
Kirigami.Icon {
    property string name: ""

    source: name === "" ? "" : Qt.resolvedUrl("../icons/" + Glyphs.file(name) + ".svg")
    isMask: true
    color: Kirigami.Theme.textColor
    roundToIconSize: false
    implicitWidth: Kirigami.Units.iconSizes.smallMedium
    implicitHeight: implicitWidth
}
