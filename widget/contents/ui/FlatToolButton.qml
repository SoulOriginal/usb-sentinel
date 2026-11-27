// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Templates as T
import org.kde.kirigami as Kirigami

// Plasma's flat ToolButton (PlasmaComponents3.ToolButton with flat: true),
// rebuilt from the same public parts: its content layout, its padding and its
// hover, pressed and focus frames (with their fades). For a button that the
// answer lock disables. Plasma's own re-styles a dozen themed parts and turns
// on a layer for its background on every enabled change, about 1 ms
// (docs/performance.md, "Answer lock"). Here the frames exist only while they
// show, which a disabled button never does, and the padding comes from the
// page's ButtonStyle. Plasma's mnemonic (Alt + letter) is not repeated.
T.ToolButton {
    id: control

    required property ButtonStyle buttonStyle

    implicitWidth: Math.max(implicitBackgroundWidth + leftInset + rightInset,
                            implicitContentWidth + leftPadding + rightPadding)
    implicitHeight: Math.max(implicitBackgroundHeight + topInset + bottomInset,
                             implicitContentHeight + topPadding + bottomPadding)

    topPadding: buttonStyle.flatMargins.top
    leftPadding: buttonStyle.flatMargins.left
    rightPadding: buttonStyle.flatMargins.right
    bottomPadding: buttonStyle.flatMargins.bottom
    spacing: Kirigami.Units.smallSpacing
    hoverEnabled: !Kirigami.Settings.tabletMode
    flat: true

    // as Plasma's: the disabled text is blended against the Button set
    Kirigami.Theme.inherit: flat
    Kirigami.Theme.colorSet: Kirigami.Theme.Button

    Accessible.onPressAction: clicked()

    contentItem: ButtonContent {
        button: control
        defaultIconSize: Kirigami.Units.iconSizes.smallMedium
    }

    background: Item {
        implicitWidth: Kirigami.Units.gridUnit + control.leftPadding + control.rightPadding
        implicitHeight: Kirigami.Units.gridUnit + control.topPadding + control.bottomPadding

        ButtonFrame {
            prefixes: ["toolbutton-focus", "focus"]
            shown: control.visualFocus && !control.down
            outset: true
        }
        ButtonFrame {
            prefixes: ["toolbutton-hover", "normal"]
            shown: control.enabled && control.hovered
            fades: false
        }
        ButtonFrame {
            prefixes: ["toolbutton-pressed", "pressed"]
            shown: control.checked || control.down
        }
    }
}
