// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick

// Stands in for kded (org.kde.kded6) where the widget would use the session
// bus: send(message) records the call, does to the devicenotifications
// module what kded does and returns a finished reply shaped like
// org.kde.plasma.workspace.dbus's. No test reaches a real bus.
QtObject {
    id: kded

    // kded's autoload setting for the module, as isModuleAutoloaded answers
    // it; null makes isModuleAutoloaded fail
    property var autoload: true
    // whether the module runs
    property bool loaded: true
    // every call, as "member(argument, ...)"
    property var calls: []
    // member -> the reply its next call returns instead of kded's answer (a
    // reply() made by the test: failed, false, or not finished yet); the
    // call itself still does what kded does
    property var replies: ({})

    function reset() {
        autoload = true
        loaded = true
        calls = []
        replies = {}
    }
    // the calls that change something: everything but isModuleAutoloaded
    function writes() {
        return calls.filter(c => !c.startsWith("isModuleAutoloaded("))
    }

    // a pending reply; props as org.kde.plasma.workspace.dbus's
    // (isFinished, isError, error {name, message}, value)
    function reply(props) {
        return replyComp.createObject(kded, props)
    }
    function answer(member, value) {
        const r = replies[member]
        if (r !== undefined) {
            const rest = Object.assign({}, replies)
            delete rest[member]
            replies = rest
            return r
        }
        return reply({isFinished: true, value: value})
    }

    function send(message) {
        const args = message.arguments
        calls = calls.concat([message.member + "(" + args.map(a => String(a)).join(", ") + ")"])
        switch (message.member) {
        case "isModuleAutoloaded":
            if (autoload === null && replies[message.member] === undefined)
                return reply({isFinished: true, isError: true,
                              error: {name: "org.freedesktop.DBus.Error.NoReply", message: "no answer"}})
            return answer(message.member, autoload)
        case "setModuleAutoloading":
            autoload = args[1]
            return answer(message.member, undefined)
        case "loadModule":
            loaded = true
            return answer(message.member, true)
        case "unloadModule": {
            const was = loaded
            loaded = false
            return answer(message.member, was)
        }
        }
        return reply({isFinished: true, isError: true,
                      error: {name: "org.freedesktop.DBus.Error.UnknownMethod", message: message.member}})
    }

    property Component replyComp: Component {
        QtObject {
            signal finished
            property bool isFinished: false
            property bool isError: false
            property var error: ({name: "", message: ""})
            property var value: undefined
        }
    }
}
