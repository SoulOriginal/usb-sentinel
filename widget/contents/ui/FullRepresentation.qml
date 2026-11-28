// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import QtQuick.Controls as QQC2
import org.kde.kirigami as Kirigami
import org.kde.plasma.extras as PlasmaExtras
import "../code/model.js" as Model
import "../code/names.js" as Names
import "../code/guards.js" as Guards

// The popup. Snapshot in, model.js decides the page (nextView) and what it
// shows; this file keeps the view state model.js asks the caller to keep
// (the previous view, the answer this popup sent and its request) and swaps
// pages in a StackView with a 150 ms cross-fade. A snapshot that keeps the
// page updates it in place. Each page is created once (the others are
// preloaded in the background) and reused, so a swap costs no creation.
PlasmaExtras.Representation {
    id: full

    // ---- inputs (main.qml, or a test)
    // call(method, signature, args, onReply(value), onError(name, message))
    property var backend: null
    // parsed snapshot (model.js parse().s), or null when the service is gone.
    // Bind or assign it; as an initial property of createObject() it would go
    // through a QVariantMap and its arrays would stop being arrays.
    property var snapshot: null
    property string snapshotError: ""
    property bool expanded: false
    // the user opened the popup (tray click or keyboard), not a device: only
    // then does it ask for its window to be activated (see claimWindow)
    property bool userOpened: false
    property bool showBuiltin: false
    // the "Default answer" setting: the allow answer a question offers first
    // and focuses, as stored (model.js answerSetting reads it, question() uses it)
    property string defaultAnswer: Model.DEFAULT_ANSWER
    // a device opened the popup (main.qml's auto-open) and it has stayed open since
    property bool autoOpened: false
    // the system tray's Keep Open pin is on (main.qml reads it)
    property bool pinned: false
    // the applet sits in the system tray, whose popup closes when another
    // window takes the focus (see held); and that popup is showing, this
    // applet or another one (main.qml reads both from the tray)
    property bool inTray: false
    property bool trayOpen: false
    signal showBuiltinRequested(bool show)
    // the popup closes itself (main.qml collapses it)
    signal collapseRequested()
    // the popup a password dialog closed should show again (main.qml expands it)
    signal reopenRequested()

    // ---- view state
    property var view: ({page: "", key: "", deviceId: 0, pending: [], sigs: [], name: "", icon: ""})
    readonly property string pageName: view.page
    readonly property bool narrow: width < Kirigami.Units.gridUnit * 28
    // 150 ms at the default animation speed, nothing when animations are off
    readonly property int fadeDuration: Kirigami.Units.longDuration > 0 ? Math.round(Kirigami.Units.longDuration * 0.75) : 0
    readonly property Item currentPage: stack.currentItem
    property string pageId: ""
    property string promptId: ""
    // page kind -> instance, and the incubators of pages still being preloaded
    property var pages: ({})
    property var incubators: ({})

    // ---- what the pages render, computed once per change in refresh()
    property var question: null
    property string questionIcon: ""
    property int questionPrimary: 0
    property var outcome: null
    property string outcomeIcon: ""
    property string alsoConnected: ""
    property var listStatus: null
    property var footerInfo: null
    property int hiddenBuiltin: 0
    property string downDetails: ""

    // ---- the one request this popup has in flight (an answer on the question
    // page, or an action on another page), and how it ended. One at a time:
    // while it waits, the controls that could send another are locked, so a
    // second password dialog can't be opened from here.
    // pressed: {kind: "answer"|"action", key, deviceId, name, cmd, args, list, index}
    property var pressed: null
    property var lastPressed: null
    property int request: 0
    property var callError: null
    property var signalResult: null
    property bool signalSettled: false
    property bool spinnerShown: false
    property var resultNote: null
    // the request will get no answer (service gone, or idle without a result)
    property bool requestLost: false
    property int staleAfter: Guards.STALE_AFTER
    // which kind of request the note is about ("answer" or "action")
    readonly property string noteKind: lastPressed !== null ? lastPressed.kind : ""
    readonly property bool answersLocked: pageName === "question"
                                          && (pressed !== null || (question !== null && question.busy !== null))
    readonly property bool actionsLocked: pressed !== null || (snapshot !== null && snapshot.busy !== null)
    readonly property bool answerPressed: pressed !== null && pressed.kind === "answer"
    readonly property string spinnerList: answerPressed ? (spinnerShown ? pressed.list : "")
                                        : (question !== null && question.busy !== null ? "answers" : "")
    readonly property int spinnerIndex: answerPressed ? pressed.index : questionPrimary
    // the answer this popup pressed; it stays enabled (and focused) while it waits
    readonly property string pressedList: answerPressed ? pressed.list : ""
    readonly property int pressedIndex: answerPressed ? pressed.index : -1
    readonly property string busyText: question !== null && question.busy !== null ? question.busy.text : Model.COPY.waitingPassword
    readonly property string busyDetail: question !== null && question.busy !== null ? question.busy.detail : Model.COPY.waitingPasswordDetail
    // an action waiting for the password (shown after 100 ms), and for which device row
    readonly property bool actionWaiting: pressed !== null && pressed.kind === "action" && spinnerShown
    readonly property string actionKey: pressed !== null && pressed.kind === "action" ? pressed.key : ""
    readonly property var actionWaitingText: Model.waitingText(snapshot, request)

    // ---- safety: a click aimed at the previous question can't land on a new one
    property int promptGuard: Guards.PROMPT_GUARD
    property double promptShownAt: 0

    // ---- "Copied" on the button that copied, for a moment
    property string copiedId: ""

    // ---- an auto-open nobody touched closes itself (design section 10): when
    // its question ended without the user (model.js closesItself), it shows
    // that for closeDelay ms, then asks to collapse. A hover, a press or a key
    // in the popup since it opened keeps it open, and so does the pin: a
    // pinned popup never closes itself, and pinning or unpinning it is a touch.
    property bool touched: false
    property int closeDelay: Guards.AUTO_CLOSE
    readonly property bool closesItself: expanded && autoOpened && !touched && !pinned && Model.closesItself(view, snapshot)
    readonly property bool closing: closeTimer.running
    function touch() {
        if (expanded)
            touched = true
    }
    // AttentionRequested (main.qml): a new question is on its way, and it
    // shows instead
    function attentionRequested() {
        closeTimer.stop()
    }
    // ShowRequested (main.qml): another applet asked for this popup on the
    // user's behalf. main.qml has made it the user's own (userOpened, not
    // autoOpened) and then expands it; a closed popup opens as from a tray
    // click, one already showing gets no expandedChanged and asks for the
    // keyboard here.
    function showRequested() {
        claimWindow()
    }
    onPinnedChanged: touch()
    onClosesItselfChanged: {
        if (closesItself)
            closeTimer.restart()
        else
            closeTimer.stop()
    }

    // ---- the system tray and the password dialog. The tray shows its
    // applets in a popup of its own, which hides when another window takes
    // the focus unless the tray is pinned, and then collapses the applet
    // (plasma-workspace applets/systemtray: main.qml's AppletPopup and
    // SystemTrayState; libplasma Dialog::focusOutEvent); the applet's
    // hideOnWindowDeactivate isn't asked. The polkit agent's password dialog
    // is such a window. A popup closed so while its request waits (held) keeps
    // its page as if it were open: the question turns into its outcome with
    // Undo, a note stays. When the request has ended it asks to be opened
    // again. Whatever the user does to close it or to use the tray meanwhile
    // ends the hold: the tray icon (userClosed), Escape, the global shortcut,
    // another applet's icon (those collapse the applet while the tray's popup
    // is still showing), opening something in the tray, opening it again.
    property bool held: false
    // Escape went up to the tray, which closes its popup on it
    property bool escapeClosing: false
    readonly property bool reopenDue: held && !actionsLocked
    // the user closed it with the tray icon (main.qml)
    function userClosed() {
        release()
    }
    onTrayOpenChanged: {
        if (trayOpen && !expanded)
            release()
    }
    // the hold ends without opening: from now on it is closed like any other
    function release() {
        if (!held)
            return
        held = false
        refresh()
    }
    onReopenDueChanged: {
        if (reopenDue)
            Qt.callLater(reopen)
    }
    // out of the binding that made it due: that may be in the middle of refresh()
    function reopen() {
        if (!reopenDue || expanded)
            return
        held = false
        reopenRequested()
    }

    function promptFor(s, key: string) {
        const ps = s ? s.prompts : []
        for (let i = 0; i < ps.length; i++) {
            if (ps[i].key === key)
                return ps[i]
        }
        return null
    }
    function deviceIcon(s, key: string): string {
        const d = s ? Model.findDevice(s, key) : null
        return d ? d.icon : ""
    }

    // Snapshot, expansion or filter changed (or the user moved): recompute and
    // update the current page, replacing it only when the page itself changes.
    // Data of hidden pages is left as it was, so they don't rebuild for nothing.
    function refresh() {
        const s = snapshot
        // a held popup goes on as if open
        const v = Model.nextView(view, s, expanded || held, showBuiltin)
        view = v
        const page = v.page
        const listLike = page === "list" || page === "empty"
        const pid = page === "question" ? v.key + "#" + v.deviceId : ""
        const newPrompt = pid !== promptId
        if (newPrompt) {
            clearAnswer()
            if (pid !== "")
                promptShownAt = Date.now()
        }
        promptId = pid

        if (page === "question") {
            const p = promptFor(s, v.key)
            question = p ? Model.question(s, p, defaultAnswer) : null
            questionIcon = deviceIcon(s, v.key)
            let primary = 0
            if (question) {
                for (let i = 0; i < question.answers.length; i++) {
                    if (question.answers[i].primary)
                        primary = i
                }
            }
            questionPrimary = primary
        }
        if (page === "outcome") {
            // the view remembers the device: the snapshot may no longer list it
            outcome = Model.outcome(s, Model.latestOutcome(s, v.key), v)
            outcomeIcon = outcome.icon
            alsoConnected = Model.alsoConnected(s, v.key)
        }
        if (listLike) {
            listStatus = Model.listStatus(s)
            hiddenBuiltin = Model.hiddenBuiltinCount(s)
        }
        if (s)
            footerInfo = Model.footer(s)
        if (page === "down")
            downDetails = Model.downDetails(s)
        // a finished action's note belongs to the page it was sent from
        if (pageIdOf(v) !== pageId && pressed === null && lastPressed !== null && lastPressed.kind === "action")
            clearAnswer()
        updateResultNote()

        const item = pageFor(page)
        if (page === "down" || page === "no-service")
            (item as StatusPage).kind = page
        if (listLike) {
            const list = item as ListPage
            list.apply(Model.listRows(s, showBuiltin, list.rowCache))
        } else if (page === "activity") {
            (item as ActivityPage).apply(Model.activityList(s))
        }
        if (newPrompt && page === "question")
            (item as PageBase).reset()
        const replaced = showPage(v, item)
        if (!replaced && newPrompt && page === "question")
            focusLater()     // same page, another prompt for the same device: rewritten in place
    }

    // The page instance for a kind: made once, then reused.
    function pageFor(page: string): Item {
        const kind = page === "empty" ? "list" : page === "no-service" ? "down" : page
        let item = pages[kind]
        if (item)
            return item
        const inc = incubators[kind]
        if (inc) {
            inc.forceCompletion()
            item = inc.object
        } else {
            item = componentFor(kind).createObject(shelf, {full: full})
        }
        pages[kind] = item
        return item
    }
    function componentFor(kind: string): Component {
        return kind === "question" ? questionPage
             : kind === "outcome" ? outcomePage
             : kind === "list" ? listPage
             : kind === "activity" ? activityPage
             : statusPage
    }
    // the pages not shown yet are built in the background, a little at a time
    function preload() {
        const kinds = ["question", "outcome", "list", "activity", "down"]
        for (let i = 0; i < kinds.length; i++) {
            const kind = kinds[i]
            if (pages[kind] || incubators[kind])
                continue
            const inc = componentFor(kind).incubateObject(shelf, {full: full}, Qt.Asynchronous)
            incubators[kind] = inc
            const take = function () {
                if (inc.status === Component.Ready && full.pages && !full.pages[kind])
                    full.pages[kind] = inc.object
            }
            if (inc.status === Component.Ready)
                take()
            else
                inc.onStatusChanged = take
        }
    }

    function pageIdOf(v): string {
        const page = v.page
        return page === "question" || page === "outcome" ? page + "#" + v.key
             : page === "empty" ? "list" : page
    }
    function showPage(v, item: Item): bool {
        const id = pageIdOf(v)
        if (id === pageId)
            return false
        pageId = id
        if (stack.currentItem !== item) {
            if (stack.depth === 0)
                stack.push(item, {}, QQC2.StackView.Immediate)
            else
                stack.replace(null, item, {}, fadeDuration > 0 ? QQC2.StackView.ReplaceTransition : QQC2.StackView.Immediate)
        }
        focusLater()
        return true
    }

    // deferred work runs on timers owned by the popup, so it dies with it
    property var deferredFocus: null
    // the popup has just opened: focus its page's default control, then claimWindow()
    property bool openPending: false
    // a page shown: its default control gets the focus (a pending focus
    // belonged to the page before)
    function focusLater() {
        deferredFocus = null
        if (expanded)
            focusTimer.restart()
    }
    // a note's control (Try again, the answer to press again); a closed (held)
    // popup keeps it for when it shows again
    function focusLaterOn(fn) {
        deferredFocus = fn
        if (expanded)
            focusTimer.restart()
    }
    function focusCurrent() {
        const item = stack.currentItem as PageBase
        if (item && expanded)
            item.focusPrimary()
    }
    // Keys reach the popup only while its window is active. Plasma's tray
    // activates its popup when it appears; one that was already showing (Disks
    // & Devices opens for the same phone) or that the compositor's focus
    // stealing prevention kept inactive is asked again, but only when the user
    // opened it: a device plugged in while the user types elsewhere must not
    // take their keyboard. Either way the page's default control has the
    // focus, so the first click into the popup, or Meta and the tray, lands
    // there.
    function claimWindow() {
        const w = Window.window
        if (w && userOpened && expanded && !w.active)
            w.requestActivate()
    }

    // ---- answers on the question page
    function answer(a, list: string, index: int) {
        if (a === null || answersLocked || backend === null)
            return
        // a press within promptGuard ms of a new or rewritten question was aimed at the old one
        if (Date.now() - promptShownAt < promptGuard)
            return
        const d = snapshot ? Model.findDevice(snapshot, view.key) : null
        const p = {kind: "answer", key: view.key, deviceId: view.deviceId, name: d ? d.name : Model.COPY.unknownDevice,
                   cmd: a.cmd, args: a.args, list: list, index: index}
        lastPressed = p
        send(p)
    }
    // ---- actions on the other pages (Undo, Block now, Forget, Unblock, a mode
    // menu, Start USBGuard, ...): the same lock, wait and notes as answers.
    // key: the device the action is about ("" for Start USBGuard).
    function run(item, key: string) {
        if (!item || backend === null || actionsLocked)
            return
        const d = key !== "" && snapshot ? Model.findDevice(snapshot, key) : null
        const p = {kind: "action", key: key, deviceId: 0, name: d ? d.name : Model.COPY.unknownDevice,
                   cmd: item.cmd, args: item.args, list: "", index: -1}
        lastPressed = p
        send(p)
    }
    function tryAgain() {
        if (lastPressed === null || pressed !== null || backend === null)
            return
        const p = Object.assign({}, lastPressed)
        lastPressed = p
        send(p)
    }
    function send(p) {
        pressed = p
        request = 0
        callError = null
        signalResult = null
        signalSettled = false
        resultNote = null
        requestLost = false
        spinnerShown = false
        staleTimer.stop()
        spinnerTimer.restart()
        backend.call(p.cmd, Names.SIGNATURES[p.cmd], p.args, function (value) {
            if (full.pressed !== p)
                return
            const id = Number(value)
            // a reply without a usable request id can never be matched to a result
            if (id > 0)
                full.request = id
            else
                full.callError = "The service answered without a request id (" + value + ")."
            full.updateResultNote()
        }, function (name, message) {
            if (full.pressed !== p)
                return
            full.callError = message !== "" ? message : name
            full.updateResultNote()
        })
    }
    function clearAnswer() {
        pressed = null
        lastPressed = null
        request = 0
        callError = null
        signalResult = null
        signalSettled = false
        spinnerShown = false
        resultNote = null
        requestLost = false
        spinnerTimer.stop()
        settleTimer.stop()
        staleTimer.stop()
    }
    // How the request this popup sent ended: the snapshot's results first
    // (they know a cancelled password dialog), CommandFinished as a fallback.
    function updateResultNote() {
        if (lastPressed === null)
            return
        const s = snapshot
        const name = lastPressed.name
        const cmd = lastPressed.cmd
        let note = null
        if (callError !== null)
            note = Model.resultNote({results: [{request: -1, ok: false, cancelled: false, message: callError}]}, -1, name, cmd)
        else if (requestLost)
            note = Model.resultNote({results: [{request: -1, ok: false, cancelled: true, message: Model.COPY.requestLost}]},
                                    -1, name, cmd)
        else if (request > 0 && s)
            note = Model.resultNote(s, request, name, cmd)
        if (note === null && request > 0 && signalResult !== null && signalSettled)
            note = Model.resultNote({results: [{request: request, ok: signalResult.ok, cancelled: false,
                                                message: signalResult.message}]}, request, name, cmd)
        // A request that will never be answered must not keep the controls locked:
        // the service went away (no snapshot), or it is idle (no busy) and has no
        // result for it after staleAfter ms (it restarted, or dropped the request).
        if (note === null && pressed !== null) {
            if (s === null) {
                requestLost = true
                note = Model.resultNote({results: [{request: -1, ok: false, cancelled: true, message: Model.COPY.requestLost}]},
                                        -1, name, cmd)
            } else if (request > 0 && s.busy === null) {
                if (!staleTimer.running)
                    staleTimer.start()
            } else {
                staleTimer.stop()
            }
        } else {
            staleTimer.stop()
        }
        resultNote = note
        if (note !== null && pressed !== null) {
            const p = pressed
            pressed = null
            spinnerShown = false
            spinnerTimer.stop()
            if (p.kind === "answer") {
                const item = stack.currentItem as QuestionPage
                if (item) {
                    if (note.kind === "error")
                        focusLaterOn(() => item.focusResultAction())
                    else if (note.kind === "cancelled")
                        focusLaterOn(() => item.focusAnswer(p.list, p.index))
                }
            } else if (note.kind === "error") {
                const page = stack.currentItem as PageBase
                if (page)
                    focusLaterOn(() => page.focusRetry())
            }
        }
    }
    // CommandFinished(request, ok, message) from the service
    function commandFinished(req: int, ok: bool, message: string) {
        if (req === 0 || req !== request)
            return
        signalResult = {ok: ok, message: message}
        settleTimer.restart()
    }

    // ---- everything else the pages can do
    // copy(text, id): id names the button, which says "Copied" for a moment
    function copy(text: string, id: string) {
        clipboard.copy(text)
        copiedId = id
        copiedTimer.restart()
    }
    function userPage(page: string) {
        view = {page: page, key: "", deviceId: 0, pending: view.pending, sigs: view.sigs, name: "", icon: ""}
        refresh()
    }
    function showList() {
        userPage("list")
    }
    function showActivity() {
        userPage("activity")
    }
    function showQuestion() {
        view = {page: "", key: "", deviceId: 0, pending: [], sigs: [], name: "", icon: ""}
        refresh()
    }

    collapseMarginsHint: true
    Layout.minimumWidth: Kirigami.Units.gridUnit * 22
    Layout.minimumHeight: Kirigami.Units.gridUnit * 20
    Layout.preferredWidth: Kirigami.Units.gridUnit * 36
    Layout.preferredHeight: Kirigami.Units.gridUnit * 28
    objectName: "full"

    onSnapshotChanged: refresh()
    onShowBuiltinChanged: refresh()
    onDefaultAnswerChanged: refresh()
    onExpandedChanged: {
        // closed while a request waits, by the tray (see held), or opened
        held = !expanded && inTray && !pinned && !trayOpen && !escapeClosing && actionsLocked
        escapeClosing = false
        // a new opening: not touched yet, unless the pointer is already in it
        touched = expanded && hoverWatch.hovered
        refresh()
        openPending = expanded
        // opened again after a hold: the focus its note asked for, if the page is the same
        if (expanded && deferredFocus !== null)
            focusTimer.restart()
        else
            focusLater()
    }
    Component.onCompleted: {
        refresh()
        preloadTimer.start()
    }
    Component.onDestruction: {
        // pages still being built in the background go with the popup
        for (const kind in incubators) {
            const inc = incubators[kind]
            if (inc.status === Component.Loading)
                inc.forceCompletion()
        }
    }

    Timer {
        id: spinnerTimer
        interval: 100
        onTriggered: full.spinnerShown = true
    }
    Timer {
        id: staleTimer
        interval: full.staleAfter
        onTriggered: {
            if (full.pressed !== null) {
                full.requestLost = true
                full.updateResultNote()
            }
        }
    }
    Timer {
        id: focusTimer
        interval: 0
        onTriggered: {
            const fn = full.deferredFocus
            full.deferredFocus = null
            if (fn)
                fn()
            else
                full.focusCurrent()
            if (full.openPending) {
                full.openPending = false
                full.claimWindow()
            }
        }
    }
    Timer {
        id: preloadTimer
        interval: 0
        onTriggered: full.preload()
    }
    Timer {
        id: copiedTimer
        interval: 1500
        onTriggered: full.copiedId = ""
    }
    Timer {
        id: closeTimer
        interval: full.closeDelay
        onTriggered: {
            if (full.closesItself)
                full.collapseRequested()
        }
    }
    Timer {
        // the snapshot with the result normally lands first; give it a moment
        id: settleTimer
        interval: 300
        onTriggered: {
            full.signalSettled = true
            full.updateResultNote()
        }
    }
    Clipboard {
        id: clipboard
    }
    // pages that are not on the stack wait here, hidden
    Item {
        id: shelf
        visible: false
    }

    QQC2.StackView {
        id: stack
        objectName: "stack"
        anchors.fill: parent
        anchors.margins: Kirigami.Units.largeSpacing
        replaceEnter: Transition {
            NumberAnimation {
                property: "opacity"
                from: 0
                to: 1
                duration: full.fadeDuration
            }
        }
        replaceExit: Transition {
            NumberAnimation {
                property: "opacity"
                from: 1
                to: 0
                duration: full.fadeDuration
            }
        }
    }

    // What touches the popup (touched): the pointer over it, wherever it is;
    // any key, which Qt first offers from the focused control up as a
    // shortcut override (looked at, never taken); and a press, seen by a
    // layer on top before the control under it gets it as usual (a finger
    // never hovers).
    HoverHandler {
        id: hoverWatch
        onHoveredChanged: {
            if (hovered)
                full.touch()
        }
    }
    Keys.onShortcutOverride: event => {
        full.touch()
        event.accepted = false
    }
    // an Escape no control took goes on up to the tray, which closes on it:
    // the user's close (see held)
    Keys.onPressed: event => {
        if (event.key === Qt.Key_Escape && full.inTray && full.expanded)
            full.escapeClosing = true
        event.accepted = false
    }
    Item {
        anchors.fill: parent
        z: 1000
        PointHandler {
            acceptedButtons: Qt.AllButtons
            onActiveChanged: {
                if (active)
                    full.touch()
            }
        }
    }

    Component {
        id: questionPage
        QuestionPage {}
    }
    Component {
        id: outcomePage
        OutcomePage {}
    }
    Component {
        id: listPage
        ListPage {}
    }
    Component {
        id: activityPage
        ActivityPage {}
    }
    Component {
        id: statusPage
        StatusPage {}
    }
}
