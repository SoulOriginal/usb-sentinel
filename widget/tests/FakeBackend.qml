// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick

// Stands in for Backend.qml in the view tests: records calls, answers with
// request ids like the service would (from 3, as the fixtures expect).
QtObject {
    property var calls: []
    property int nextRequest: 3
    // Backend.attached: Attach() went out to the service that is up now
    property bool attached: true
    // {name, message}: every call fails with this D-Bus error instead
    property var failWith: null

    function call(method, signature, args, onReply, onError) {
        calls.push({method: method, signature: signature, args: args})
        const r = nextRequest
        nextRequest++
        const fail = failWith
        if (fail !== null) {
            if (onError)
                Qt.callLater(function () { onError(fail.name, fail.message) })
        } else if (onReply) {
            Qt.callLater(function () { onReply(r) })
        }
    }
    function reset() {
        calls = []
        nextRequest = 3
        failWith = null
    }
}
