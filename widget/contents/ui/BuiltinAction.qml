// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import org.kde.plasma.core as PlasmaCore
import "../code/model.js" as Model

// "Show built-in devices", the widget's one contextual action. Plasma's tray
// shows a single action as a checkable button in the popup's header: the
// action's icon on it, its text as the tooltip and accessible name. Without
// an icon that button is an empty square. The icon is the widget's own
// laptop glyph (built into the computer), named by path as the mode menu's
// icons are: Plasma recolours a package path like a theme icon.
PlasmaCore.Action {
    text: Model.COPY.showBuiltinMenu
    icon.name: String(Qt.resolvedUrl("../icons/laptop.svg")).replace(/^file:\/\//, "")
    checkable: true
}
