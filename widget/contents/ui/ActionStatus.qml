// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import "../code/model.js" as Model

// How an action sent from the outcome, list or status page is doing: a
// spinner and "Waiting for your password…" while the password dialog is up
// (after 100 ms), then a calm note if it was cancelled, or an error note with
// Try again and Copy error details. Nothing after a success: the page itself
// shows the change. A partial success (the rule saved, a later step
// cancelled or failed) gets a calm note with the service's words.
Note {
    id: status

    required property var full
    readonly property bool waiting: full.actionWaiting
    readonly property var result: full.noteKind === "action" && full.resultNote !== null && full.resultNote.kind !== "ok"
                                   ? full.resultNote : null

    function focusRetry() {
        const b = actionButton("retry")
        if (b)
            b.forceActiveFocus(Qt.TabFocusReason)
    }

    objectName: "actionNote"
    visible: waiting || result !== null
    busy: waiting
    kind: !waiting && result !== null && result.kind === "error" ? "error" : "info"
    iconName: kind === "error" ? "warning" : "info"
    title: waiting ? full.actionWaitingText.text : ""
    text: waiting ? full.actionWaitingText.detail : (result !== null ? result.text : "")
    actions: !waiting && result !== null && result.kind === "error" ? Model.ERROR_ACTIONS : []
    copiedAction: full.copiedId === "actionError" ? "copy" : ""
    onActionTriggered: id => {
        if (id === "retry")
            status.full.tryAgain()
        else
            status.full.copy(status.result.details, "actionError")
    }
}
