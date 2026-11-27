// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import QtQuick.Templates as T
import org.kde.kirigami as Kirigami
import "../code/colors.js" as Colors

// The one recovery action of a page, filled like the mockup's primary button
// (Start USBGuard): the button colour tinted with the highlight, a highlight
// frame, and the focus ring outside it. It draws its own background, so it is
// a T.Button with Plasma's button content rather than Plasma's Button, which
// would also build (and on every enabled change re-style) a background it
// never shows (docs/performance.md, "Answer lock"). Plasma's mnemonic (Alt +
// letter) is not repeated.
T.Button {
    id: button

    implicitWidth: Math.max(implicitBackgroundWidth + leftInset + rightInset,
                            implicitContentWidth + leftPadding + rightPadding)
    spacing: Kirigami.Units.smallSpacing
    hoverEnabled: !Kirigami.Settings.tabletMode

    Kirigami.Theme.colorSet: Kirigami.Theme.Button
    Kirigami.Theme.inherit: false

    Accessible.onPressAction: clicked()

    contentItem: ButtonContent {
        button: button
        defaultIconSize: Kirigami.Units.iconSizes.small
    }

    // the mockup's .btn: 12 px sides, 32 px tall (Plasma's frame margins don't apply to this background)
    leftPadding: 12
    rightPadding: 12
    topPadding: 6
    bottomPadding: 6
    implicitHeight: Math.max(implicitContentHeight + topPadding + bottomPadding, Kirigami.Units.gridUnit * 2 - Kirigami.Units.smallSpacing)

    background: Rectangle {
        implicitHeight: Kirigami.Units.gridUnit * 2 - Kirigami.Units.smallSpacing
        implicitWidth: implicitHeight
        radius: Kirigami.Units.cornerRadius - 1
        color: Colors.mix(Kirigami.Theme.backgroundColor, Kirigami.Theme.highlightColor, button.down ? 0.40 : 0.28)
        border.width: 1
        border.color: Kirigami.Theme.highlightColor
        opacity: button.enabled ? 1 : 0.45

        Rectangle {
            anchors.fill: parent
            anchors.margins: -4
            radius: parent.radius + 4
            color: "transparent"
            border.width: 2
            border.color: Kirigami.Theme.highlightColor
            // keyboard focus the keys reach (as AnswerButton's ring)
            visible: button.activeFocus && button.Window.active
                     && (button.visualFocus || button.focusReason === Qt.ActiveWindowFocusReason)
        }
    }
}
