// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import org.kde.kirigami as Kirigami
import org.kde.ksvg as KSvg

// One of Plasma's button frames (widgets/button in the Plasma theme), made
// only while it shows or fades out. A frame item costs time whenever its
// button is shown for the first time or changes its enabled state, even
// while it is hidden, and most frames (hover, focus, pressed) show only now
// and then (docs/performance.md, "Answer lock" and "Error note"). It fades in
// and out over Kirigami's short duration, as Plasma's do, unless fades is
// false.
Loader {
    id: frame

    required property var prefixes
    required property bool shown
    property bool fades: true
    // drawn around the button by its own margins (focus, hover)
    property bool outset: false
    // the frame's margins while it is made, else null
    readonly property var margins: (item as KSvg.FrameSvgItem)?.margins ?? null
    // the prefix the theme had, while the frame is made
    readonly property string usedPrefix: (item as KSvg.FrameSvgItem)?.usedPrefix ?? ""
    // hidden, but still fading out
    property bool fadingOut: false

    anchors.fill: parent
    active: shown || fadingOut
    // (a frame still at opacity 0, shown and hidden at once, has nothing to fade)
    onShownChanged: fadingOut = !shown && fades && ((item as Item)?.opacity ?? 0) > 0 && Kirigami.Units.shortDuration > 0
    sourceComponent: KSvg.FrameSvgItem {
        anchors.fill: parent
        anchors.leftMargin: frame.outset ? -margins.left : 0
        anchors.topMargin: frame.outset ? -margins.top : 0
        anchors.rightMargin: frame.outset ? -margins.right : 0
        anchors.bottomMargin: frame.outset ? -margins.bottom : 0
        imagePath: "widgets/button"
        prefix: frame.prefixes
        opacity: frame.fades ? 0 : 1
        // from 0, so that the Behavior fades it in
        Component.onCompleted: opacity = Qt.binding(() => frame.shown ? 1 : 0)
        onOpacityChanged: {
            if (opacity === 0)
                frame.fadingOut = false
        }
        Behavior on opacity {
            enabled: frame.fades && Kirigami.Units.shortDuration > 0
            NumberAnimation {
                duration: Kirigami.Units.shortDuration
                easing.type: Easing.OutQuad
            }
        }
    }
}
