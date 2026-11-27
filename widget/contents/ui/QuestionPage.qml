// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/model.js" as Model

// The popup while a device waits (mockups a, b2, c, e, e2, h, j, k): the
// question as a heading, what allowing means, the answers (primary first),
// "More choices" in place, and the footer. Renders model.js question(); a
// snapshot that keeps the same prompt updates the page in place.
PageBase {
    id: page

    readonly property var q: full.question
    readonly property bool narrow: full.narrow
    // counts drive the Repeaters, so the buttons survive snapshots (and keep focus)
    readonly property int answerCount: q ? q.answers.length : 0
    readonly property int gatedCount: q ? q.answers.filter(a => a.gated).length : 0
    readonly property int plainCount: answerCount - gatedCount
    readonly property int moreCount: q ? q.more.length : 0
    readonly property int toolCount: q ? q.tools.length : 0
    property bool moreOpen: false
    property bool gateChecked: false
    // set when More choices opens; the reveal follows the layout until the user scrolls
    property bool revealPending: false
    readonly property var resultNote: full.resultNote
    // from the data, never from the boxes' own visible (an invisible parent hides them)
    readonly property bool hasModeNote: q !== null && q.note !== null
    readonly property bool hasRiskNote: q !== null && q.riskNote !== null
    readonly property bool hasResultNote: resultNote !== null && resultNote.kind !== "ok" && full.noteKind === "answer"
    readonly property bool hasGate: q !== null && q.gate !== null

    // the answer that keeps keyboard focus: the primary one
    function focusPrimary() {
        for (let i = 0; i < plainRepeater.count; i++) {
            const b = plainRepeater.itemAt(i) as AnswerButton
            if (b && b.primary) {
                b.forceActiveFocus(Qt.TabFocusReason)
                return
            }
        }
    }
    function focusAnswer(list: string, index: int) {
        const rep = list === "more" ? moreRepeater : (index < plainCount ? plainRepeater : gatedRepeater)
        const i = list === "more" || index < plainCount ? index : index - plainCount
        const b = rep.itemAt(i) as AnswerButton
        if (b && b.enabled) {
            // a keyboard-style focus, so the ring shows where Enter will act (mockup j)
            if (b.activeFocus)
                b.focus = false
            b.forceActiveFocus(Qt.TabFocusReason)
        } else {
            focusPrimary()
        }
    }
    function answerButton(list: string, index: int): AnswerButton {
        const rep = list === "more" ? moreRepeater : (index < plainCount ? plainRepeater : gatedRepeater)
        const i = list === "more" || index < plainCount ? index : index - plainCount
        return rep.itemAt(i) as AnswerButton
    }
    function focusResultAction() {
        const b = resultBox.actionButton("retry")
        if (b) b.forceActiveFocus(Qt.TabFocusReason)
    }
    function reset() {
        moreOpen = false
        gateChecked = false
        scroll.contentItem.contentY = 0
    }
    // after "More choices": the revealed answers and tools are the end of the
    // page, so scroll to the end (the content height grows before the layout
    // places the section, so follow the height until the user scrolls)
    function revealMore() {
        const flick = scroll.contentItem as Flickable
        if (!flick || !moreOpen || !revealPending)
            return
        flick.contentY = Math.max(0, flick.contentHeight - flick.height)
    }

    // the mode-change message fades in, no slide (nothing when animations are off)
    onHasModeNoteChanged: if (hasModeNote && Kirigami.Units.longDuration > 0) modeFade.restart()

    onMoreOpenChanged: {
        revealPending = moreOpen
        if (moreOpen)
            Qt.callLater(revealMore)
    }

    NumberAnimation {
        id: modeFade
        target: modeNote
        property: "opacity"
        from: 0
        to: 1
        duration: Kirigami.Units.longDuration
    }

    Connections {
        target: scroll.contentItem as Flickable
        function onContentHeightChanged() {
            page.revealMore()
        }
        function onMovementStarted() {
            page.revealPending = false
        }
    }

    objectName: "questionPage"

    // the lockable buttons' colours and frame margins, outside them (see ButtonStyle.qml)
    ButtonStyle {
        id: buttonStyle
    }

    PlasmaComponents3.ScrollView {
        id: scroll
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.bottom: footer.visible ? footer.top : parent.bottom
        contentWidth: availableWidth
        PlasmaComponents3.ScrollBar.horizontal.policy: PlasmaComponents3.ScrollBar.AlwaysOff

        ColumnLayout {
            id: content
            width: scroll.availableWidth
            spacing: 0

            // ---- heading block: icon with badge, question, what it means, context
            RowLayout {
                Layout.fillWidth: true
                Layout.topMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.largeSpacing + Kirigami.Units.smallSpacing
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                spacing: page.narrow ? 12 : Kirigami.Units.gridUnit - 2

                DeviceIcon {
                    objectName: "deviceIcon"
                    Layout.alignment: Qt.AlignTop
                    Layout.topMargin: 2
                    size: page.narrow ? 40 : Kirigami.Units.iconSizes.large
                    name: page.full.questionIcon
                    badge: page.q && page.q.risk === "danger" ? "danger" : "waiting"
                }
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 0
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Kirigami.Units.largeSpacing
                        Kirigami.Heading {
                            objectName: "heading"
                            Layout.fillWidth: true
                            level: 1
                            font.pointSize: Kirigami.Theme.defaultFont.pointSize * (page.narrow ? 1.35 : 1.5)
                            font.weight: Font.DemiBold
                            text: page.q ? page.q.heading : ""
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                        }
                        PlasmaComponents3.Label {
                            objectName: "position"
                            Layout.alignment: Qt.AlignTop
                            visible: text !== ""
                            text: page.q ? page.q.positionText : ""
                            textFormat: Text.PlainText
                            color: Kirigami.Theme.disabledTextColor
                        }
                    }
                    PlasmaComponents3.Label {
                        objectName: "consequence"
                        Layout.fillWidth: true
                        Layout.topMargin: Kirigami.Units.smallSpacing
                        visible: text !== ""
                        text: page.q ? page.q.consequence : ""
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: Kirigami.Theme.disabledTextColor
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.topMargin: Kirigami.Units.smallSpacing + 2
                        visible: context.text !== ""
                        spacing: Kirigami.Units.smallSpacing + 2
                        Glyph {
                            Layout.alignment: Qt.AlignTop
                            Layout.topMargin: 1
                            implicitWidth: Kirigami.Units.iconSizes.small
                            name: "check"
                            color: Kirigami.Theme.positiveTextColor
                        }
                        PlasmaComponents3.Label {
                            id: context
                            objectName: "context"
                            Layout.fillWidth: true
                            text: page.q ? page.q.context : ""
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            color: Kirigami.Theme.disabledTextColor
                        }
                    }
                }
            }

            // ---- notes: mode switch, risk, result of the last answer
            ColumnLayout {
                id: notes
                Layout.fillWidth: true
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                Layout.topMargin: page.hasModeNote || page.hasRiskNote || page.hasResultNote ? 14 : 0
                visible: page.hasModeNote || page.hasRiskNote || page.hasResultNote
                spacing: Kirigami.Units.largeSpacing

                Note {
                    id: modeNote
                    objectName: "modeNote"
                    Layout.fillWidth: true
                    visible: page.hasModeNote
                    kind: "info"
                    iconName: "swap"
                    text: page.hasModeNote ? page.q.note.text : ""
                }
                Note {
                    id: riskBox
                    objectName: "riskNote"
                    Layout.fillWidth: true
                    visible: page.hasRiskNote
                    kind: !page.hasRiskNote ? "info" : page.q.riskNote.kind === "danger" ? "error" : page.q.riskNote.kind === "caution" ? "warning" : "info"
                    iconName: kind === "info" ? "info" : "warning"
                    text: page.hasRiskNote ? page.q.riskNote.text : ""
                }
                Note {
                    id: resultBox
                    objectName: "resultNote"
                    Layout.fillWidth: true
                    visible: page.hasResultNote
                    kind: page.hasResultNote && page.resultNote.kind === "error" ? "error" : "info"
                    iconName: kind === "error" ? "warning" : "info"
                    text: page.hasResultNote ? page.resultNote.text : ""
                    copiedAction: page.full.copiedId === "answerError" ? "copy" : ""
                    actions: Model.ERROR_ACTIONS
                    actionsShown: page.hasResultNote && page.resultNote.kind === "error"
                    onActionTriggered: id => {
                        if (id === "retry")
                            page.full.tryAgain()
                        else
                            page.full.copy(page.resultNote.details, "answerError")
                    }
                }
            }

            // ---- answers
            ColumnLayout {
                Layout.fillWidth: true
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                Layout.topMargin: page.hasModeNote || page.hasRiskNote || page.hasResultNote ? 12 : (page.narrow ? 14 : Kirigami.Units.gridUnit - 2)
                spacing: Kirigami.Units.largeSpacing

                Repeater {
                    id: plainRepeater
                    model: page.plainCount
                    delegate: AnswerButton {
                        required property int index
                        readonly property var a: page.q ? page.q.answers[index] : null
                        objectName: "answer-" + index
                        Layout.fillWidth: true
                        colors: buttonStyle
                        title: a ? a.label : ""
                        hint: a ? a.hint : ""
                        primary: a ? a.primary : false
                        // "Enter" on the answer that has the keyboard (AnswerButton.keyFocus)
                        showKeyHint: !page.narrow
                        confirmTwice: a ? a.confirmTwice : false
                        confirmLabel: a ? a.confirmLabel : ""
                        busy: page.full.spinnerList === "answers" && page.full.spinnerIndex === index
                        busyText: page.full.busyText
                        busyDetail: page.full.busyDetail
                        enabled: !page.full.answersLocked || busy || (page.full.pressedList === "answers" && page.full.pressedIndex === index)
                        onActivated: page.full.answer(a, "answers", index)
                    }
                }
            }

            // ---- danger: the checkbox gate, then the allow answers side by side
            PlasmaComponents3.CheckBox {
                objectName: "gate"
                Layout.fillWidth: true
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                Layout.topMargin: 10
                visible: page.hasGate
                text: page.hasGate ? page.q.gate.label : ""
                checked: page.gateChecked
                // locked only where it shows: an enabled change re-styles a Plasma control
                enabled: !page.hasGate || !page.full.answersLocked
                onToggled: page.gateChecked = checked
            }
            GridLayout {
                Layout.fillWidth: true
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                Layout.topMargin: Kirigami.Units.smallSpacing
                visible: page.gatedCount > 0
                columns: page.narrow ? 1 : 2
                columnSpacing: Kirigami.Units.largeSpacing
                rowSpacing: Kirigami.Units.largeSpacing

                Repeater {
                    id: gatedRepeater
                    model: page.gatedCount
                    delegate: AnswerButton {
                        required property int index
                        readonly property int answerIndex: page.plainCount + index
                        readonly property var a: page.q ? page.q.answers[answerIndex] : null
                        objectName: "answer-" + answerIndex
                        Layout.fillWidth: true
                        Layout.preferredWidth: 1
                        colors: buttonStyle
                        compact: true
                        title: a ? a.label : ""
                        hint: a ? a.hint : ""
                        busy: page.full.spinnerList === "answers" && page.full.spinnerIndex === answerIndex
                        busyText: page.full.busyText
                        busyDetail: page.full.busyDetail
                        enabled: page.gateChecked && (!page.full.answersLocked || busy
                                                      || (page.full.pressedList === "answers" && page.full.pressedIndex === answerIndex))
                        onActivated: page.full.answer(a, "answers", answerIndex)
                    }
                }
            }

            // ---- More choices, in place, and where it is plugged in
            RowLayout {
                Layout.fillWidth: true
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                Layout.topMargin: Kirigami.Units.largeSpacing
                visible: page.moreCount > 0
                spacing: Kirigami.Units.largeSpacing

                // Plasma's flat ToolButton, rebuilt: the answer lock disables it (FlatToolButton.qml)
                FlatToolButton {
                    id: moreToggle
                    objectName: "moreToggle"
                    buttonStyle: buttonStyle
                    Layout.leftMargin: -Kirigami.Units.smallSpacing
                    text: page.moreOpen ? Model.COPY.fewerChoices : Model.COPY.moreChoices
                    icon.source: Qt.resolvedUrl("../icons/" + (page.moreOpen ? "up" : "down") + ".svg")
                    icon.width: Kirigami.Units.iconSizes.small
                    icon.height: Kirigami.Units.iconSizes.small
                    enabled: !page.full.answersLocked
                    onClicked: page.moreOpen = !page.moreOpen
                }
                PlasmaComponents3.Label {
                    objectName: "meta"
                    Layout.fillWidth: true
                    horizontalAlignment: Text.AlignRight
                    text: page.q ? page.q.meta : ""
                    textFormat: Text.PlainText
                    elide: Text.ElideRight
                    maximumLineCount: 1
                    color: Kirigami.Theme.disabledTextColor
                }
            }
            ColumnLayout {
                id: moreSection
                Layout.fillWidth: true
                Layout.leftMargin: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
                Layout.rightMargin: Layout.leftMargin
                Layout.topMargin: Kirigami.Units.smallSpacing + 2
                visible: page.moreOpen && page.moreCount > 0
                spacing: Kirigami.Units.largeSpacing

                Repeater {
                    id: moreRepeater
                    model: page.moreCount
                    delegate: AnswerButton {
                        required property int index
                        readonly property var a: page.q ? page.q.more[index] : null
                        objectName: "more-" + index
                        Layout.fillWidth: true
                        colors: buttonStyle
                        showKeyHint: !page.narrow
                        title: a ? a.label : ""
                        hint: a ? a.hint : ""
                        confirmTwice: a ? a.confirmTwice : false
                        confirmLabel: a ? a.confirmLabel : ""
                        busy: page.full.spinnerList === "more" && page.full.spinnerIndex === index
                        busyText: page.full.busyText
                        busyDetail: page.full.busyDetail
                        enabled: !page.full.answersLocked || busy || (page.full.pressedList === "more" && page.full.pressedIndex === index)
                        onActivated: page.full.answer(a, "more", index)
                    }
                }
                Flow {
                    Layout.fillWidth: true
                    Layout.leftMargin: -Kirigami.Units.smallSpacing
                    Layout.topMargin: 2
                    spacing: Kirigami.Units.smallSpacing
                    Repeater {
                        model: page.toolCount
                        delegate: PlasmaComponents3.ToolButton {
                            required property int index
                            readonly property var tool: page.q ? page.q.tools[index] : null
                            objectName: "tool-" + (tool ? tool.id : "")
                            text: !tool ? "" : page.full.copiedId === "tool-" + tool.id ? Model.COPY.copied : tool.label
                            icon.source: Qt.resolvedUrl("../icons/" + (tool && tool.id === "copyRule" ? "copy" : "info") + ".svg")
                            icon.width: Kirigami.Units.iconSizes.small
                            icon.height: Kirigami.Units.iconSizes.small
                            onClicked: page.full.copy(tool.text, "tool-" + tool.id)
                        }
                    }
                }
            }
            Item {
                Layout.preferredHeight: Kirigami.Units.largeSpacing
            }
        }
    }

    Footer {
        id: footer
        objectName: "footer"
        // the suspicious-device page keeps to the decision (mockup c)
        visible: page.q === null || page.q.risk !== "danger"
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        horizontalPadding: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.gridUnit - 2
        topPadding: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.largeSpacing + 2
        bottomPadding: page.narrow ? Kirigami.Units.largeSpacing : Kirigami.Units.largeSpacing + 4
        iconName: "shield-check"
        iconColor: Kirigami.Theme.positiveTextColor
        text: page.q ? page.q.also : ""
        actionText: page.narrow ? Model.COPY.showAll : Model.COPY.showAllDevices
        onTriggered: page.full.showList()
    }
}
