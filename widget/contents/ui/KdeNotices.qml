// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import "../code/names.js" as Names

// KDE's own "USB Device Detected" notice, as kded has it. The notice comes
// from kded's devicenotifications module, and whether it is on is kded's
// autoload setting for that module: the switch System Settings shows under
// Background Services. kded keeps it in its own config file and honours it
// whenever it loads its modules (when it starts, and again after every
// change to the applications and services it watches), so it holds across
// sessions without the widget.
//
// This object only reads that setting (isModuleAutoloaded) when it starts,
// whenever kded comes up and on refresh(); `shown` holds the answer. It
// changes it in show() alone, which the settings page calls for the user's
// pick: setModuleAutoloading, then loadModule or unloadModule so that the
// running module follows at once. So nothing is switched on its own, and a
// change made in System Settings is read, never undone. Nothing is sent while
// kded isn't on the bus (a call would start it). The calls are fixed
// (names.js kdedMessage, kdedAutoloadMessage), nothing in them comes from a
// device; a failed answer is logged, and kded is asked again what it has.
QtObject {
    // send(message): makes the call and returns its pending reply (or null);
    // main.qml and the settings page pass the session bus's asyncCall, tests
    // a stand-in
    required property var send
    // org.kde.kded6 is on the bus
    property bool kdedUp: false
    // kded's autoload setting for the module as last read: true (KDE's
    // notice on), false, or null (not known yet, or no answer)
    property var shown: null

    property bool started: false
    // the last read sent: only its answer counts, and a pick drops it
    property int asking: 0

    // fn(reply) once the pending reply has finished
    function whenDone(reply, fn) {
        if (reply.isFinished)
            fn(reply)
        else
            reply.finished.connect(() => fn(reply))
    }
    // fn(reply, problem) after the answer; a problem is logged
    function call(message, fn) {
        const reply = send(message)
        if (!reply)
            return
        whenDone(reply, r => {
            const problem = Names.kdedReplyProblem(message, r)
            if (problem !== "")
                console.warn(problem)
            fn(r, problem)
        })
    }

    // asks kded for the setting (nothing while kded isn't on the bus)
    function refresh() {
        if (!kdedUp)
            return
        const ask = ++asking
        call(Names.kdedMessage("isModuleAutoloaded"), r => {
            if (ask === asking)
                shown = Names.kdedReplyBool(r)
        })
    }

    // the user's pick: KDE's notice on (true) or off, in kded's setting and
    // in the running module
    function show(on: bool) {
        if (!kdedUp) {
            console.warn("usb-sentinel: kded6 is not on the session bus: KDE’s “USB Device Detected” notice stays as it is")
            return
        }
        asking++
        shown = on
        const recheck = (r, problem) => {
            if (problem !== "")
                refresh()
        }
        call(Names.kdedAutoloadMessage(on), recheck)
        call(Names.kdedMessage(on ? "loadModule" : "unloadModule"), recheck)
    }

    onKdedUpChanged: {
        if (started)
            refresh()
    }
    Component.onCompleted: {
        started = true
        refresh()
    }
}
