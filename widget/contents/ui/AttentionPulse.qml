// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import "../code/model.js" as Model

// Whether the tray icon pulses. Plasma's tray pulses an applet's icon for as
// long as its status is NeedsAttention; main.qml asks for that only while
// `pulsing`: for `seconds` after a question (or USBGuard stopping) that it
// hasn't seen appears, then the icon stays in the tray, badge and all,
// without moving.
Item {
    id: pulse

    // the parsed snapshot (model.js parse().s), or null
    property var snapshot: null
    // the setting (config/main.xml attentionSeconds); 0 never pulses
    property real seconds: Model.PULSE_SECONDS
    readonly property bool pulsing: timer.running
    // the marks of the last snapshot (model.js attentionMarks)
    property var marks: []

    visible: false
    onSnapshotChanged: {
        const now = Model.attentionMarks(snapshot)
        const fresh = now.some(m => marks.indexOf(m) < 0)
        marks = now
        if (now.length === 0 || seconds <= 0)
            timer.stop()
        else if (fresh)
            timer.restart()
    }
    // "Don't pulse" chosen while the icon pulses: it stops now
    onSecondsChanged: {
        if (seconds <= 0)
            timer.stop()
    }

    Timer {
        id: timer
        interval: Math.round(pulse.seconds * 1000)
    }
}
