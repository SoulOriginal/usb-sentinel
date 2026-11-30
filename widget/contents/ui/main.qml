// SPDX-License-Identifier: GPL-2.0-or-later
pragma ComponentBehavior: Bound
import QtQuick
import org.kde.plasma.core as PlasmaCore
import org.kde.plasma.plasmoid
import org.kde.plasma.workspace.dbus as DBus
import "../code/model.js" as Model
import "../code/names.js" as Names

// USB Guard in the system tray. Backend talks to the usb-sentinel session
// service; model.js turns its Snapshot into the tray state and the pages.
// A device waiting for a decision opens the popup by itself, 400 ms after
// AttentionRequested (so it lands on top of Disks & Devices, which opens for
// the same phone), with keyboard focus on the default answer; only a popup
// the user opened asks for the keyboard (FullRepresentation.claimWindow).
// Such a popup that nobody touched closes itself again once its question
// ended without the user (FullRepresentation.collapseRequested). Another
// applet can open it through the service's Show(): ShowRequested opens it as
// the user's own, like a tray click.
PlasmoidItem {
    id: root

    readonly property var parsed: backend.snapshotText !== "" ? Model.parse(backend.snapshotText) : null
    readonly property var snapshot: parsed !== null && parsed.ok ? parsed.s : null
    readonly property string snapshotError: parsed !== null && !parsed.ok ? parsed.error : ""
    readonly property var tray: Model.trayState(snapshot)
    // a request (this popup's, or one from a notification) may have a
    // password dialog up, which takes the focus
    readonly property bool waitingForPassword: (snapshot !== null && snapshot.busy !== null)
        || ((fullRepresentationItem as FullRepresentation)?.actionsLocked ?? false)

    // NeedsAttention (Plasma's tray pulses the icon) only for the first
    // seconds of a new question; Active after that, the badge stays
    Plasmoid.status: hiddenInPanel ? PlasmaCore.Types.HiddenStatus
                   : tray.status === "attention" && pulse.pulsing ? PlasmaCore.Types.NeedsAttentionStatus
                   : tray.status === "attention" || tray.status === "active" ? PlasmaCore.Types.ActiveStatus
                   : PlasmaCore.Types.PassiveStatus
    // In a panel of its own Plasma shows no applet whose status is Hidden
    // (plasma-desktop's panel containment; its edit mode still shows it). With
    // hideInPanelWhenIdle the icon leaves the panel while the tray would keep
    // it only among its hidden icons: no service, no device, no question.
    // Another applet can still open the popup (Show() expands it, and an
    // expanded applet is not hidden). In the system tray Hidden would drop the
    // icon from the tray's hidden list as well, so there it stays Passive.
    readonly property bool hiddenInPanel: systemTray === null && Plasmoid.configuration.hideInPanelWhenIdle
        && tray.status === "passive" && !expanded
    // the package's own file (no icon is installed into the icon theme)
    Plasmoid.icon: String(Qt.resolvedUrl("../icons/usbguard-" + tray.icon + ".svg")).replace(/^file:\/\//, "")
    toolTipMainText: Model.COPY.trayTitle
    toolTipSubText: tray.tooltip
    toolTipTextFormat: Text.PlainText
    // In a panel of its own the popup stays open while a password dialog may
    // be up. In the system tray this is overridden and the tray's own popup
    // hides on deactivation anyway (plasma-workspace applets/systemtray
    // PlasmoidItem.qml binds it to !pin); there FullRepresentation holds its
    // page and asks to be opened again (FullRepresentation.held).
    hideOnWindowDeactivate: !waitingForPassword
    // the popup was opened by the user (tray click, keyboard), not by a device
    property bool userOpened: false
    // the popup was opened by a device (openTimer) and has stayed open since
    property bool autoOpened: false
    // The system tray this applet sits in (its containment), or null in a
    // panel of its own or on the desktop (plasma-workspace applets/systemtray).
    // Its Keep Open pin is its own setting `pin`, which its pin button writes
    // and its popup follows; its status is RequiresAttention exactly while
    // its popup shows, this applet or another (SystemTrayState.qml).
    readonly property var systemTray: Plasmoid.containment?.pluginName === Names.SYSTEM_TRAY ? Plasmoid.containment : null
    readonly property bool trayPinned: systemTray?.configuration?.pin === true
    readonly property bool trayOpen: systemTray?.status === PlasmaCore.Types.RequiresAttentionStatus
    onExpandedChanged: {
        if (!expanded)
            autoOpened = false
    }

    // In the system tray a single action shows as a button in the popup's
    // header (BuiltinAction.qml), so the panel-only action joins it only in a
    // panel of its own.
    Plasmoid.contextualActions: systemTray === null ? [builtinAction, idleAction] : [builtinAction]
    readonly property BuiltinAction builtinAction: BuiltinAction {
        checked: Plasmoid.configuration.showBuiltin
        onTriggered: Plasmoid.configuration.showBuiltin = checked
    }
    readonly property PanelHideAction idleAction: PanelHideAction {
        checked: Plasmoid.configuration.hideInPanelWhenIdle
        onTriggered: Plasmoid.configuration.hideInPanelWhenIdle = checked
    }

    AttentionPulse {
        id: pulse
        snapshot: root.snapshot
        seconds: Plasmoid.configuration.attentionSeconds
    }

    // the settings the service acts on; KDE's notice whenever kded has it on
    Preferences {
        backend: backend
        defaultAnswer: Plasmoid.configuration.defaultAnswer
        connectedNotices: Model.connectedNotices(Plasmoid.configuration.connectedNotices, kdeNotices.shown)
    }

    // KDE's own "USB Device Detected" notice: kded's setting, only read here
    // (at start and whenever kded comes up). The settings page switches it;
    // it is read again when the widget's setting changes and when the
    // settings window closes, so a pick that left the setting as it was
    // counts too.
    DBus.DBusServiceWatcher {
        id: kded
        busType: DBus.BusType.Session
        watchedService: Names.KDED_SERVICE
    }
    KdeNotices {
        id: kdeNotices
        kdedUp: kded.registered
        send: message => DBus.SessionBus.asyncCall(message)
    }
    readonly property string noticesSetting: Plasmoid.configuration.connectedNotices
    onNoticesSettingChanged: kdeNotices.refresh()

    Backend {
        id: backend
        // start(), not restart(): a stream of signals must not keep postponing it
        onAttentionRequested: {
            openTimer.start()
            // a popup about to close itself shows the new question instead
            const item = root.fullRepresentationItem as FullRepresentation
            if (item)
                item.attentionRequested()
        }
        onCommandFinished: (request, ok, message) => {
            const item = root.fullRepresentationItem as FullRepresentation
            if (item)
                item.commandFinished(request, ok, message)
        }
        // another applet's button for USB Guard (the service's Show()): the
        // user asked for this popup, so it opens as theirs, like a tray
        // click; one already showing takes the keyboard instead
        onShowRequested: {
            openTimer.stop()
            root.userOpened = true
            root.autoOpened = false
            const item = root.fullRepresentationItem as FullRepresentation
            if (item)
                item.showRequested()
            root.expanded = true
        }
    }

    Timer {
        id: openTimer
        interval: 400
        onTriggered: {
            root.userOpened = false
            if (!root.expanded)
                root.autoOpened = true
            root.expanded = true
        }
    }

    // the tray's keyboard navigation and the applet's global shortcut;
    // the settings window closing (see KdeNotices above)
    Connections {
        target: Plasmoid
        function onActivated() {
            root.userOpened = true
            root.autoOpened = false
        }
        function onUserConfiguringChanged() {
            if (!Plasmoid.userConfiguring)
                kdeNotices.refresh()
        }
    }

    compactRepresentation: CompactRepresentation {
        trayIcon: root.tray.icon
        description: root.tray.tooltip
        expanded: root.expanded
        onToggled: expand => {
            // the user closes it: a popup the password dialog closed stays closed
            if (!expand)
                (root.fullRepresentationItem as FullRepresentation)?.userClosed()
            root.userOpened = expand
            root.autoOpened = false
            root.expanded = expand
        }
    }

    fullRepresentation: FullRepresentation {
        backend: backend
        snapshot: root.snapshot
        snapshotError: root.snapshotError
        expanded: root.expanded
        userOpened: root.userOpened
        autoOpened: root.autoOpened
        pinned: root.trayPinned
        inTray: root.systemTray !== null
        trayOpen: root.trayOpen
        showBuiltin: Plasmoid.configuration.showBuiltin
        defaultAnswer: Plasmoid.configuration.defaultAnswer
        onShowBuiltinRequested: show => Plasmoid.configuration.showBuiltin = show
        onCollapseRequested: root.expanded = false
        // the request the password dialog was for has ended: the user was
        // just in that dialog, so this opens as the user's own popup
        onReopenRequested: {
            root.userOpened = true
            root.expanded = true
        }
    }
}
