// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as T
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/model.js" as Model
import "../code/guards.js" as Guards
import "../code/colors.js" as Colors

// A two-line answer on the question page: what it does (semibold) and what it
// causes (secondary). The primary one is highlighted; the one that has the
// keyboard shows the "Enter" hint and the focus ring. While its request waits for the password it shows a spinner and says
// where to look. With confirmTwice the first press only arms it ("Press again
// to allow typing" for confirmWindow ms); the second press answers.
//
// Nothing inside carries a Kirigami.Theme or a Plasma control while the
// answer is idle: locking the answers on a press disables all but one, and
// every attached theme under a disabled item re-resolves its colours. The
// colours come from the page's ButtonStyle, the labels are the T.Label that
// Plasma's Label wraps, and the spinner is only made while it spins
// (docs/performance.md, "Answer lock").
T.AbstractButton {
    id: answer

    property string title: ""
    property string hint: ""
    property bool primary: false
    property bool showKeyHint: false
    // one line, no hint (the gated pair under the checkbox)
    property bool compact: false
    property bool confirmTwice: false
    property string confirmLabel: ""
    property int confirmWindow: 4000
    // the confirming press must come at least this long after arming: a
    // double-click or a held key is not a second, deliberate press
    property int confirmDelay: Guards.CONFIRM_DELAY
    property double armedAt: 0
    readonly property bool armed: armTimer.running
    property bool busy: false
    property string busyText: ""
    property string busyDetail: ""
    // the page's Button colour set; a disabled answer is dimmed by its 45 %
    // opacity alone (mockup c), so its colours stay those of an enabled one
    required property ButtonStyle colors
    readonly property color titleColor: colors.textColor
    readonly property color secondaryColor: colors.disabledTextColor
    readonly property color hintColor: primary ? Colors.mix(colors.highlightColor, colors.textColor, 0.78) : secondaryColor
    // keyboard focus that keys really reach: this answer's, in the active window
    // (an item keeps its focus while another window has the keyboard)
    readonly property bool keyFocus: activeFocus && Window.active
    // the focus ring: keyboard focus that came from the keyboard, or that the
    // window gave back when it became active again (a click into the popup, or
    // Meta and the tray), never a mouse press
    readonly property bool focusShown: keyFocus && (visualFocus || focusReason === Qt.ActiveWindowFocusReason)

    // the answer was chosen (after the second press for confirmTwice)
    signal activated()

    // Up and Down move between answers, skipping everything else
    function step(forward: bool) {
        let it = answer.nextItemInFocusChain(forward)
        for (let i = 0; i < 64 && it && it !== answer; i++) {
            if ((it as AnswerButton) !== null) {
                it.forceActiveFocus(Qt.TabFocusReason)
                return
            }
            it = it.nextItemInFocusChain(forward)
        }
    }

    // what the answer says. The button's own text is that with every "&"
    // doubled: Qt takes "&x" in a button's text as an Alt+X shortcut that
    // clicks it, and a device's name is in some answers ("Always allow every
    // mode of <name>…"). Only the labels below show text.
    readonly property string label: armed ? confirmLabel : title
    text: Model.noMnemonic(label)
    Accessible.name: busy ? busyText : label
    Accessible.description: busy ? busyDetail : hint

    focusPolicy: Qt.StrongFocus
    activeFocusOnTab: enabled
    hoverEnabled: true
    topPadding: 10
    bottomPadding: 10
    leftPadding: 14
    rightPadding: 14
    implicitWidth: implicitContentWidth + leftPadding + rightPadding
    implicitHeight: Math.max(implicitContentHeight + topPadding + bottomPadding,
                             compact ? Kirigami.Units.gridUnit * 2 : Kirigami.Units.gridUnit * 3)
    opacity: enabled || busy ? 1 : 0.45

    // a held Enter repeats; only the first press answers
    Keys.onReturnPressed: event => {
        if (!event.isAutoRepeat)
            answer.clicked()
    }
    Keys.onEnterPressed: event => {
        if (!event.isAutoRepeat)
            answer.clicked()
    }
    Keys.onUpPressed: answer.step(false)
    Keys.onDownPressed: answer.step(true)
    // Escape backs out of an armed confirmation; otherwise it closes the popup as usual
    Keys.onEscapePressed: event => {
        if (armTimer.running) {
            armTimer.stop()
            event.accepted = true
        } else {
            event.accepted = false
        }
    }

    onClicked: {
        if (busy)
            return
        if (confirmTwice && !armTimer.running) {
            armTimer.restart()
            armedAt = Date.now()
            return
        }
        if (confirmTwice && Date.now() - armedAt < confirmDelay)
            return
        armTimer.stop()
        activated()
    }

    Timer {
        id: armTimer
        interval: answer.confirmWindow
    }

    background: Rectangle {
        radius: Kirigami.Units.cornerRadius
        color: answer.primary
            ? Colors.mix(answer.colors.backgroundColor, answer.colors.highlightColor, answer.down ? 0.32 : 0.20)
            : Colors.mix(answer.colors.backgroundColor, answer.colors.textColor, answer.down ? 0.10 : 0)
        border.width: 1
        border.color: answer.primary || (answer.hovered && answer.enabled)
            ? answer.colors.highlightColor
            : Colors.mix(answer.colors.backgroundColor, answer.colors.textColor, 0.36)

        // keyboard focus: a 2 px ring, 2 px outside the frame
        Rectangle {
            objectName: "focusRing"
            anchors.fill: parent
            anchors.margins: -4
            radius: parent.radius + 4
            color: "transparent"
            border.width: 2
            border.color: answer.colors.highlightColor
            visible: answer.focusShown
        }
    }

    contentItem: RowLayout {
        spacing: 12

        Loader {
            Layout.preferredWidth: Kirigami.Units.iconSizes.smallMedium
            Layout.preferredHeight: Kirigami.Units.iconSizes.smallMedium
            active: answer.busy
            visible: active
            sourceComponent: PlasmaComponents3.BusyIndicator {
                objectName: "spinner"
                running: true
            }
        }
        ColumnLayout {
            Layout.fillWidth: true
            spacing: 0
            AnswerLabel {
                objectName: "answerTitle"
                Layout.fillWidth: true
                text: answer.busy ? answer.busyText : answer.label
                wrapMode: Text.Wrap
                font.weight: Font.DemiBold
                color: answer.titleColor
            }
            AnswerLabel {
                objectName: "answerHint"
                Layout.fillWidth: true
                visible: text !== "" && !answer.compact
                text: answer.busy ? answer.busyDetail : answer.hint
                wrapMode: Text.Wrap
                color: answer.hintColor
            }
        }
        AnswerLabel {
            objectName: "keyHint"
            visible: answer.showKeyHint && answer.keyFocus && !answer.busy
            text: Model.COPY.enterKey
            font: answer.colors.smallFont
            color: answer.hintColor
        }
    }

    // Plasma's Label without its Kirigami.Theme: the T.Label it wraps, set up
    // the same way (the button's 45 % is the only dimming)
    component AnswerLabel: T.Label {
        horizontalAlignment: Text.AlignLeft
        textFormat: Text.PlainText
        activeFocusOnTab: false
        Accessible.role: Accessible.StaticText
        Accessible.name: text
    }
}
