// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import org.kde.plasma.workspace.dbus as DBus
import "../code/names.js" as Names

// The usb-sentinel session service as the widget sees it, all through
// org.kde.plasma.workspace.dbus: its Snapshot property (PropertiesChanged
// keeps it current), whether it is on the bus, its signals, and method
// calls. Attach() on start and whenever the service comes back; Detach() when
// this applet goes away (plasmashell keeps its connection, so the service
// would otherwise see a view for good). No timers,
// no processes. Privileged work happens in the service, so no call here needs
// interactive authorization.
Item {
    id: backend

    readonly property bool serviceUp: watcher.registered
    // Attach() once per appearance of the service
    property bool attached: false
    // the Snapshot JSON, "" while the service is away
    readonly property string snapshotText: serviceUp && props.properties.Snapshot !== undefined
                                           ? String(props.properties.Snapshot) : ""

    signal attentionRequested(string key)
    signal commandFinished(int request, bool ok, string message)
    // another applet called Show(): open the popup as the user's own
    signal showRequested()

    // Values from the D-Bus module arrive wrapped (uint32 {value: 7}).
    function plain(v) {
        return v !== null && typeof v === "object" && v.value !== undefined ? v.value : v
    }

    // call(member, signature, args, onReply(value), onError(name, message));
    // signature lists the argument types ("u", "s", "ss", "a{sv}" or "").
    function call(method: string, signature: string, args, onReply, onError) {
        const types = Names.argTypes(signature)
        const values = []
        for (let i = 0; i < types.length; i++) {
            const t = types[i]
            values.push(t === "u" ? new DBus.uint32(Number(args[i]))
                      : t === "a{sv}" ? new DBus.dict(args[i])
                      : String(args[i]))
        }
        const message = {
            service: Names.BUS_NAME,
            path: Names.OBJECT_PATH,
            iface: Names.INTERFACE,
            member: method,
            arguments: values,
            signature: signature === "" ? "" : "(" + signature + ")"
        }
        const reply = DBus.SessionBus.asyncCall(message)
        reply.finished.connect(function () {
            if (reply.isError) {
                if (onError)
                    onError(reply.error.name, reply.error.message)
            } else if (onReply) {
                onReply(backend.plain(reply.value))
            }
        })
    }

    function attach() {
        if (attached)
            return
        attached = true
        // if it fails, the next snapshot or reappearance tries again
        call("Attach", Names.SIGNATURES.Attach, [], null, function () { backend.attached = false })
    }

    // Removing or disabling the applet destroys this item but not the shell's
    // bus connection: tell the service, which counts Attach calls per sender.
    function detach() {
        if (!attached)
            return
        attached = false
        call("Detach", Names.SIGNATURES.Detach, [], null, null)
    }

    visible: false

    Component.onDestruction: detach()
    Component.onCompleted: if (watcher.registered) attach()
    onSnapshotTextChanged: if (serviceUp && !attached) attach()

    DBus.DBusServiceWatcher {
        id: watcher
        busType: DBus.BusType.Session
        watchedService: Names.BUS_NAME
        onRegisteredChanged: {
            if (registered) {
                props.updateAll()
                backend.attach()
            } else {
                backend.attached = false
            }
        }
    }

    DBus.Properties {
        id: props
        busType: DBus.BusType.Session
        service: Names.BUS_NAME
        path: Names.OBJECT_PATH
        iface: Names.INTERFACE
    }

    // handlers are named dbus<Signal>; the watcher needs a service to match
    DBus.SignalWatcher {
        busType: DBus.BusType.Session
        service: Names.BUS_NAME
        path: Names.OBJECT_PATH
        iface: Names.INTERFACE

        function dbusAttentionRequested(key) {
            backend.attentionRequested(String(backend.plain(key)))
        }
        function dbusCommandFinished(request, ok, message) {
            backend.commandFinished(Number(backend.plain(request)), Boolean(backend.plain(ok)), String(backend.plain(message)))
        }
        function dbusShowRequested() {
            backend.showRequested()
        }
    }
}
