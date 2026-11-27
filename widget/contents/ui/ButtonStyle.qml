// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import org.kde.kirigami as Kirigami
import org.kde.ksvg as KSvg

// What the question page's lockable buttons need from the theme, read in one
// place that is never disabled: Kirigami's Button colour set for the answers,
// and the margins of Plasma's flat button frame for FlatToolButton.
//
// Every attached Kirigami.Theme and every KSvg frame re-resolves its colours
// when the enabled state of its item changes, even a hidden one. Locking the
// answers on a press disables all but one of them, so buttons that carry
// these parts pay that for every part (docs/performance.md, "Answer lock").
// Read here instead, a disabled answer is dimmed by its 45 % opacity alone
// (mockup c).
Item {
    Kirigami.Theme.colorSet: Kirigami.Theme.Button
    Kirigami.Theme.inherit: false

    readonly property color textColor: Kirigami.Theme.textColor
    readonly property color disabledTextColor: Kirigami.Theme.disabledTextColor
    readonly property color highlightColor: Kirigami.Theme.highlightColor
    readonly property color backgroundColor: Kirigami.Theme.backgroundColor
    readonly property font smallFont: Kirigami.Theme.smallFont
    // the padding of a flat Plasma button: its hover frame's margins
    readonly property var flatMargins: flatFrame.margins

    KSvg.FrameSvgItem {
        id: flatFrame
        visible: false
        imagePath: "widgets/button"
        prefix: ["toolbutton-hover", "normal"]
    }
}
