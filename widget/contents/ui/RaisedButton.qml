// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Templates as T
import org.kde.kirigami as Kirigami
import org.kde.ksvg as KSvg

// Plasma's raised Button (PlasmaComponents3.Button), rebuilt from the same
// public parts: its shadow and frame, the focus, hover, pressed and focused
// backgrounds, its padding and its content. The first time Plasma's own is
// shown it takes about 2 ms with the KDE theme; this one draws only its
// shadow and frame until it is focused, hovered or pressed, and shows in a
// fraction of that (docs/performance.md, "Error note"). Plasma's mnemonic
// (Alt + letter) is not repeated.
T.Button {
    id: control

    readonly property bool showPressed: checked || down
    // a theme may draw a focused button on its own background, with
    // highlighted text; asked of the theme only once the button has focus
    readonly property bool showFocused: visualFocus && buttonSvg.hasElement("focus-background-center")
    readonly property bool highlightedContent: visualFocus && !showPressed
                                               && buttonSvg.hasElement("hint-focus-highlighted-background")
    // Plasma's padding: the margins of the frame that shows
    readonly property var frameMargins: showPressed && pressedFrame.margins ? pressedFrame.margins
                                      : showFocused && focusedFrame.margins ? focusedFrame.margins
                                      : normalFrame.margins

    implicitWidth: Math.max(implicitBackgroundWidth + leftInset + rightInset,
                            implicitContentWidth + leftPadding + rightPadding)
    implicitHeight: Math.max(implicitBackgroundHeight + topInset + bottomInset,
                             implicitContentHeight + topPadding + bottomPadding)

    topPadding: frameMargins.top
    leftPadding: frameMargins.left
    rightPadding: frameMargins.right
    bottomPadding: frameMargins.bottom
    spacing: Kirigami.Units.smallSpacing
    hoverEnabled: !Kirigami.Settings.tabletMode

    Kirigami.Theme.colorSet: Kirigami.Theme.Button
    Kirigami.Theme.inherit: false

    Accessible.onPressAction: clicked()

    KSvg.Svg {
        id: buttonSvg
        imagePath: "widgets/button"
    }

    contentItem: ButtonContent {
        button: control
        defaultIconSize: Kirigami.Units.iconSizes.small
        highlighted: control.highlightedContent
    }

    background: Item {
        implicitWidth: Kirigami.Units.gridUnit + control.leftPadding + control.rightPadding
        implicitHeight: Kirigami.Units.gridUnit + control.topPadding + control.bottomPadding
        opacity: control.enabled ? 1 : 0.5
        layer.enabled: opacity < 1

        KSvg.FrameSvgItem {
            anchors.fill: parent
            anchors.leftMargin: -margins.left
            anchors.topMargin: -margins.top
            anchors.rightMargin: -margins.right
            anchors.bottomMargin: -margins.bottom
            imagePath: "widgets/button"
            prefix: "shadow"
            opacity: control.enabled && !control.showPressed ? 1 : 0
            Behavior on opacity {
                enabled: Kirigami.Units.shortDuration > 0
                NumberAnimation {
                    duration: Kirigami.Units.shortDuration
                    easing.type: Easing.OutQuad
                }
            }
        }
        KSvg.FrameSvgItem {
            id: normalFrame
            anchors.fill: parent
            imagePath: "widgets/button"
            prefix: "normal"
        }
        // below the pressed and focused backgrounds, as in Plasma
        ButtonFrame {
            prefixes: "focus"
            shown: control.visualFocus && !control.down
            outset: true
        }
        ButtonFrame {
            prefixes: "hover"
            shown: control.enabled && control.hovered && !control.down
            fades: false
            outset: true
        }
        ButtonFrame {
            id: pressedFrame
            prefixes: "pressed"
            shown: control.showPressed
        }
        ButtonFrame {
            id: focusedFrame
            prefixes: ["focus-background", "normal"]
            shown: control.showFocused
        }
    }
}
