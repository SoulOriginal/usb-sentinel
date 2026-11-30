// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import org.kde.plasma.core as PlasmaCore
import "../code/model.js" as Model

// "Hide while no device is connected": only for the applet in a panel of its
// own (main.qml contextualActions, hiddenInPanel).
PlasmaCore.Action {
    text: Model.COPY.hideIdleMenu
    icon.name: "view-hidden"
    checkable: true
}
