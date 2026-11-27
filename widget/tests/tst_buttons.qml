// SPDX-License-Identifier: GPL-2.0-or-later
// Run: make widget-test (one file by hand: README.md, Development; never on a real session bus)
// (make widget-test runs it once more with the Plasma theme of widget-shots,
// where Plasma's buttons draw their SVG frames)
// FlatToolButton and RaisedButton rebuild Plasma's flat ToolButton and raised
// Button from the theme's public parts (docs/performance.md, "Answer lock"
// and "Error note"). Here each is drawn beside Plasma's own, at rest,
// hovered, pressed, focused and disabled, and the pixels must match, so a
// Plasma update that changes its buttons shows up as a failure.
pragma ComponentBehavior: Bound
import QtQuick
import QtTest
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../contents/ui"

Item {
    id: root

    width: 420
    height: 200

    Rectangle {
        anchors.fill: parent
        color: Kirigami.Theme.backgroundColor
    }
    ButtonStyle {
        id: style
    }

    PlasmaComponents3.ToolButton {
        id: plasmaFlat
        x: 20
        y: 20
        text: "More choices"
        icon.source: Qt.resolvedUrl("../contents/icons/down.svg")
        icon.width: Kirigami.Units.iconSizes.small
        icon.height: Kirigami.Units.iconSizes.small
    }
    FlatToolButton {
        id: ourFlat
        x: 20
        y: 110
        buttonStyle: style
        text: "More choices"
        icon.source: Qt.resolvedUrl("../contents/icons/down.svg")
        icon.width: Kirigami.Units.iconSizes.small
        icon.height: Kirigami.Units.iconSizes.small
    }
    PlasmaComponents3.Button {
        id: plasmaRaised
        x: 220
        y: 20
        text: "Copy error details"
        icon.source: Qt.resolvedUrl("../contents/icons/copy.svg")
    }
    RaisedButton {
        id: ourRaised
        x: 220
        y: 110
        text: "Copy error details"
        icon.source: Qt.resolvedUrl("../contents/icons/copy.svg")
    }

    TestCase {
        name: "buttons"
        when: windowShown

        // fades take Kirigami's short or long duration
        function shot(item) {
            wait(Kirigami.Units.longDuration + 50)
            return grabImage(item)
        }
        // the same states, one button after the other
        function capture(b) {
            const out = {}
            out.rest = shot(b)
            mouseMove(b, b.width / 2, b.height / 2)
            out.hovered = shot(b)
            mousePress(b, b.width / 2, b.height / 2)
            out.pressed = shot(b)
            mouseRelease(b, b.width / 2, b.height / 2)
            mouseMove(root, 1, root.height - 1)
            b.forceActiveFocus(Qt.TabFocusReason)
            out.focused = shot(b)
            root.forceActiveFocus()
            b.enabled = false
            out.disabled = shot(b)
            b.enabled = true
            out.restAgain = shot(b)
            return out
        }
        function test_rebuilt_buttons_look_like_plasmas_data() {
            return [
                {tag: "flat ToolButton", plasma: plasmaFlat, ours: ourFlat},
                {tag: "raised Button", plasma: plasmaRaised, ours: ourRaised}
            ]
        }
        function test_rebuilt_buttons_look_like_plasmas(data) {
            compare(data.ours.implicitWidth, data.plasma.implicitWidth)
            compare(data.ours.implicitHeight, data.plasma.implicitHeight)
            compare(data.ours.leftPadding, data.plasma.leftPadding)
            compare(data.ours.topPadding, data.plasma.topPadding)
            const plasma = capture(data.plasma)
            const ours = capture(data.ours)
            for (const state in plasma)
                verify(ours[state].equals(plasma[state]), data.tag + " " + state + ": the pixels differ")
        }
    }
}
