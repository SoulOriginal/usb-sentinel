<div align="center">

<img src="docs/assets/tray-states.png" width="520" alt="The USB Guard tray icon: idle, active, and waiting for a decision">

# usb-sentinel

**A USBGuard prompt for the KDE Plasma 6 system tray.** When USBGuard blocks a new USB device,
usb-sentinel asks you, once and in plain words, what that device may do.

[![License: GPL-2.0-or-later](https://img.shields.io/badge/license-GPL--2.0--or--later-blue)](LICENSE)
[![KDE Plasma 6](https://img.shields.io/badge/KDE_Plasma-6-1d99f3?logo=kde&logoColor=white)](#requirements)
[![Go 1.25+](https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![USBGuard 0.7.4 to 1.1.4](https://img.shields.io/badge/USBGuard-0.7.4_to_1.1.4-4c566a)](#tested-on)
[![Linux](https://img.shields.io/badge/platform-Linux-333?logo=linux&logoColor=white)](#requirements)

<img src="docs/assets/demo.gif" width="840" alt="Demo: a phone is plugged in, the USB Guard popup asks whether to allow it, the phone switches USB mode and the same card is rewritten, the user picks Always allow and enters the admin password, then opens the device list">

</div>

[USBGuard](https://usbguard.github.io/) protects a Linux machine from rogue USB devices, such as
keystroke injectors that pose as keyboards, by blocking every device that no rule allows. On a
desktop that means a phone that doesn't connect, with no word as to why, until you open a terminal
and run `usbguard allow-device`.

usb-sentinel gives USBGuard a desktop front end. A small Go daemon listens to USBGuard over D-Bus,
and a Plasma 6 tray widget shows its questions, much like Plasma's own "Disks & Devices" popup.
You answer with a click, polkit asks for the admin password, and USBGuard applies the decision.
With no widget on screen, the same questions arrive as desktop notifications.

## Contents

- [Features](#features)
- [A tour of the widget](#a-tour-of-the-widget)
- [How it works](#how-it-works)
- [Requirements](#requirements)
- [Installation](#installation)
- [Uninstall](#uninstall)
- [Using it](#using-it)
- [Blocked devices in Disks & Devices and file managers](#blocked-devices-in-disks--devices-and-file-managers)
- [Security model](#security-model)
- [Troubleshooting and FAQ](#troubleshooting-and-faq)
- [Known limitations](#known-limitations)
- [Development](#development)
- [License](#license)

## Features

- The popup opens by itself when a blocked device needs a decision, with the likely answer first
  and the rarer ones under *More choices*.
- Each answer says what it leaves behind: *Allow until unplugged* saves nothing, *Always allow*
  saves a USBGuard rule for this USB mode, *Keep blocked* saves nothing and asks next time. There
  are also *Always block* and, for a device you trust, *Always allow every mode*.
- A phone that switches USB mode keeps one card. File transfer, photo transfer, tethering and ADB
  each look like a new USB device to the kernel; usb-sentinel recognizes the same phone and
  rewrites the question it already shows.
- Rules are per USB mode, so allowing file transfer doesn't allow tethering. The device list shows
  every mode a device has used and what each one does now, and lets you change or forget any of
  them.
- A flash drive that also reports a keyboard (the usual BadUSB trick) gets a red warning and no
  one-click allow. Mice and receivers that can type need a second press. Notifications never offer
  to allow either kind.
- Any finished answer can be undone from the popup for 60 seconds.
- polkit asks for the admin password for every change, as it does with `usbguard-dbus` alone.
  usb-sentinel holds no privileges of its own.
- The daemon is one native process of about 7 MB. It reacts to D-Bus signals and never polls, and
  its only dependency is [godbus](https://github.com/godbus/dbus), vendored.
- A read-only udev rule keeps blocked phones out of Dolphin and Disks & Devices, so the desktop
  doesn't offer to open a device that can't be opened.
- The installer asks before every system change, keeps backups, logs what it did and can put
  everything back. It supports Arch, Manjaro, Debian, Ubuntu, Fedora and openSUSE.

## A tour of the widget

Above is the everyday case: a phone asks, switches mode, gets allowed, and shows up in the device
list. The second recording shows the two risky kinds of device: a flash drive that claims to be a
keyboard as well, then a wireless receiver that can type.

<p align="center">
<img src="docs/assets/risky-devices.gif" width="840" alt="Demo: a USB flash disk that also reports a keyboard gets a red warning, and its allow answers stay disabled until a checkbox is ticked; then a wireless receiver that can type needs a second press before it is allowed">
</p>

Both recordings, and the screenshots below, are the real widget code (`widget/contents/ui`)
running against a stand-in for the daemon, with the mouse driven by a script. The device names
are made up. The panel and the password dialog around the popup are drawn for the recording, with
icons from KDE's Breeze theme (LGPL-3.0).

<table>
<tr>
<td width="33%"><img src="docs/assets/screens/question.png" alt="The question page: Allow Nimbus Phone to connect for file transfer?"><br>The question opens by itself. The default answer has the focus, so Enter works.</td>
<td width="33%"><img src="docs/assets/screens/mode-switch.png" alt="The question rewritten after the phone switched from file transfer to photo transfer"><br>The phone switched to photo transfer, and the same card now asks about that.</td>
<td width="33%"><img src="docs/assets/screens/waiting.png" alt="The pressed answer shows a spinner while the polkit password dialog is open"><br>While polkit waits for the password, the pressed answer shows a spinner and the others are disabled.</td>
</tr>
<tr>
<td><img src="docs/assets/screens/outcome.png" alt="Nimbus Phone is connected for photo transfer, with an Undo button and its modes"><br>Once allowed, the heading becomes a statement, with Undo and the modes this phone has used.</td>
<td><img src="docs/assets/screens/devices.png" alt="The device list with the phone expanded into its mode table and a mode menu open"><br>In the device list each mode has its own rule, and its ⋮ menu changes or forgets it.</td>
<td><img src="docs/assets/screens/danger.png" alt="USB Flash Disk says it's also a keyboard: a red warning, safe answers first, allow answers disabled"><br>A flash drive that says it can type: safe answers come first, and allowing needs the checkbox.</td>
</tr>
<tr>
<td><img src="docs/assets/screens/caution-armed.png" alt="A wireless receiver that can type: the Always allow answer reads Press again to allow typing"><br>A receiver that can type: the first press on an allow answer only arms it.</td>
<td><img src="docs/assets/screens/failure.png" alt="Couldn't save the rule: an error note with Try again and Copy error details"><br>A failed answer says what happened and offers Try again.</td>
<td><img src="docs/assets/screens/no-service.png" alt="USB Guard isn't running: the service is not available"><br>With the daemon stopped, the widget says so instead of showing stale data.</td>
</tr>
</table>

The tray icon is drawn by the widget in the panel's own colours: idle (nothing plugged in), active
(devices connected and all decided), and waiting, with a badge. For a new question it pulses for
3 seconds (configurable), then keeps the badge without moving.

## How it works

<p align="center">
<img src="docs/assets/how-it-works.svg" width="880" alt="Diagram: a USB device is enumerated by the Linux kernel; USBGuard keeps it unauthorized through sysfs; usbguard-dbus tells usb-sentinel over the system bus; usb-sentinel asks in the Plasma widget over the session bus; the answer goes back through polkit, which asks for the password, and USBGuard writes authorized=1 and saves the rule">
</p>

### The kernel side: `authorized`

Linux decides whether a USB device may be used through one sysfs attribute per device,
`/sys/bus/usb/devices/<port>/authorized`. While it is `0`, the kernel enumerates the device and
reads its descriptors, but gives it no configuration and binds no interface drivers, so nothing
on the system can use it. Writing `1` lets the kernel configure the device, and its interfaces get
their drivers.

USBGuard is the policy engine on top of that. `usbguard-daemon` runs as root, hears each new device
through the kernel's uevents, matches it against the rules in `/etc/usbguard/rules.conf`, and
writes `authorized` accordingly. A device that no rule allows stays at `0`. `usbguard-dbus` puts
the daemon on the system bus as `org.usbguard1`, and polkit guards its methods: listing devices is
free for the active session, but applying a policy or changing rules needs `auth_admin`, the admin
password, every time.

usb-sentinel never touches sysfs or the rule file. It runs as you, talks only to `usbguard-dbus`,
and every change it makes is a polkit-checked D-Bus call that USBGuard carries out.

### What happens when you plug in a phone

1. The kernel enumerates the phone. USBGuard sees the uevent, finds no rule for it, and leaves it
   at `authorized=0`.
2. USBGuard reports it on the system bus: `DevicePresenceChanged` (inserted), then
   `DevicePolicyApplied` (blocked, implicit policy).
3. usb-sentinel turns those signals into events for its core, a pure state machine. The core
   classifies the device from its interface classes (file transfer, tethering, keyboard…), assesses
   the risk, and creates a prompt.
4. It publishes the new state as one JSON `Snapshot` property on the session bus
   (`io.github.usbsentinel.Sentinel`) and emits `AttentionRequested`. The widget opens 400 ms later,
   so it lands on top of Plasma's own "Disks & Devices" popup for the same phone.
5. You answer, and the widget calls, say, `AllowMode(27)` on the session bus. usb-sentinel checks
   that device 27 is still the one you saw, then calls USBGuard's
   `applyDevicePolicy(27, allow, permanent)` with D-Bus's *allow interactive authorization* flag.
6. polkit sees `auth_admin` and has your polkit agent show the password dialog.
7. USBGuard writes `authorized=1` and saves an allow rule for this mode (vendor:product id plus
   the device's hash). The kernel binds the drivers and the phone appears in Dolphin.
8. USBGuard confirms with `DevicePolicyChanged`. The widget shows the outcome, with Undo for
   60 seconds.

Unplug the phone and its question goes away by itself. Between events the daemon does nothing at
all; it waits for the next D-Bus message.

<details>
<summary><b>The same, message by message</b></summary>

```mermaid
sequenceDiagram
    autonumber
    participant K as Linux kernel
    participant G as USBGuard (root)
    participant S as usb-sentinel (you)
    participant W as Plasma widget
    participant P as polkit + agent
    K->>G: uevent: new USB device
    G->>K: no rule matches: authorized stays 0
    G-->>S: DevicePresenceChanged, DevicePolicyApplied (system bus)
    S-->>W: Snapshot changed, AttentionRequested (session bus)
    W->>S: AllowMode(id)
    S->>G: applyDevicePolicy(id, allow, permanent) + interactive auth
    G->>P: check org.usbguard.Devices1 (auth_admin)
    P-->>G: password accepted
    G->>K: authorized = 1, rule saved in rules.conf
    G-->>S: DevicePolicyChanged
    S-->>W: Snapshot: outcome, Undo available
```

</details>

### Phones that switch USB mode

When you pick another USB mode on a phone, it disconnects and comes back with another product id,
so USBGuard sees a new device with a new id. Without help, the old question goes stale and a second
one appears.

usb-sentinel keys devices by a *physical key* that survives the switch: vendor id and serial number,
or the parent hub and port when there is no serial. If the same key comes back within the grace
period (4 s by default), the waiting question moves to the new device and is rewritten in place.
The card then says "Mode changed: File transfer → Photo transfer". If the new mode is already
decided, the question closes without asking.

### What each answer leaves behind

| Answer | Lasts | Leaves behind |
|---|---|---|
| Allow until unplugged | until the device is unplugged | nothing in USBGuard's rules; it asks again on the next plug |
| Always allow *mode* | for good | an allow rule for that mode, tied to the hub or controller it was plugged into (see [Known limitations](#known-limitations)) |
| Always allow every mode… | for good | one rule for the whole device (vendor id, serial and name); never for keyboards and mice; asks for the password twice |
| Always block *mode* | for good | a block rule for that mode, on every port |
| Keep blocked | until the next plug | nothing saved, and no password needed |

Every answer except Keep blocked needs the admin password, Allow until unplugged included.
A finished answer can be undone from the popup for 60 seconds.

### How risky devices are recognized

USBGuard knows a device's interface classes but can't see what the device will send through them.
usb-sentinel reads the classes and sorts every blocked device into one of four levels:

| Level | When | What changes |
|---|---|---|
| danger | an interface that can type (keyboard or generic HID) next to storage, file transfer, network or a vendor interface: a device that shouldn't type but can | red page ("USB Flash Disk says it's also a keyboard"), safe answers first, allow answers locked behind *I know this device and trust it to type*, no allow buttons in notifications |
| caution | keyboards, generic HID devices, and mice or receivers that expose a keyboard interface (common for macros) | amber note; any allow takes a second press ("Press again to allow typing"); notifications offer only *Review…* and *Keep blocked* |
| info | network-capable modes (USB tethering, modems) | a neutral note that it can route your traffic |
| none | everything else, such as a plain boot mouse | nothing extra |

FIDO security keys and gamepads are HID devices too, so they count as *caution*. Their allow takes
the second press.

### Inside the daemon

```
            system bus                         session bus
USBGuard ──signals/calls──▶ ┌──────────────────────────┐ ◀──calls/props── tray widget (QML)
(org.usbguard1)             │ usb-sentinel (Go, user)  │                 io.github.usbsentinel.tray
                            │                          │
                            │  adapters ─▶ events ─▶ core (pure state machine)
                            │  adapters ◀─ effects ◀─┘                  │
                            └──────────────────────────┘ ──Notify/Close──▶ notification server
```

The daemon follows the *functional core, imperative shell* pattern. `core.Machine.Handle(event, now)`
returns a list of effects and does no I/O, starts no goroutines and never reads the clock. Adapters
turn D-Bus traffic into events and carry out the effects, and one goroutine owns the machine, so
the core needs no locks. Time is injected as timer events, which makes every behaviour testable as
"this sequence of events gives these effects".

| Package | Role |
|---|---|
| `internal/rule` | the USBGuard rule language: tokenizer, parser, formatter with escaping (fuzzed round trip), rule kinds |
| `internal/classify` | interface classes → USB mode, icon and risk |
| `internal/core` | devices, mode-switch correlation, prompts, command validation, the snapshot (no I/O) |
| `internal/usbguard` | system bus client for `org.usbguard1` |
| `internal/api` | the session bus service `io.github.usbsentinel.Sentinel` |
| `internal/notify` | the `org.freedesktop.Notifications` client, with markup escaping |
| `internal/runner` | the event loop, the effect executor, a single command worker, timers |
| `internal/history`, `internal/systemd` | the device-mode history file; starting `usbguard.service` |
| `cmd/usb-sentinel` | flags, wiring, signals, exit codes |
| `widget/` | the Plasma 6 applet: QML views over a pure JavaScript view-model |

Privileged calls run on one worker, first in first out, with at most 4 waiting, so nothing can flood
you with password dialogs. The widget renders the daemon's state and sends commands; it never calls
USBGuard itself. The full design, including the session API and the snapshot schema, is in
[`docs/design.md`](docs/design.md); measured costs are in [`docs/performance.md`](docs/performance.md).

## Requirements

- Linux with systemd as PID 1 (`--no-start` exists for images and containers).
- USBGuard with its D-Bus bridge `usbguard-dbus`, and polkit with an authentication agent.
  The installer installs and configures them.
- KDE Plasma 6 for the tray widget. Without Plasma, the daemon still works through desktop
  notifications.
- Go 1.25 or newer to build. The installer installs it from your distribution, and on Debian,
  whose Go is older, lets Go fetch its official toolchain. The build uses the vendored sources only,
  so no network access to Go modules and no `git`.

Supported distribution families, detected from `/etc/os-release`: Arch (Arch, Manjaro, EndeavourOS,
…), Debian (Debian, Ubuntu and derivatives), Fedora, openSUSE.

## Installation

```sh
git clone https://github.com/SoulOriginal/usb-sentinel.git
cd usb-sentinel
./install.sh --dry-run    # optional: print the plan, change nothing
./install.sh
```

Run the installer as your normal user, not with `sudo`. It calls `sudo` itself for the system parts
and refuses to run as root. Before each step that changes the system it asks once, it prints every
change, and it is safe to run again: a second run reports "Nothing to do" and changes no file.
`--dry-run` shows the plan without changing anything and never uses `sudo`.

At the end it runs `usb-sentinel --self-check` and prints the report. Then plug in a USB stick: the
widget should ask about it.

> [!IMPORTANT]
> USBGuard blocks USB keyboards that aren't connected while the policy is generated. Install with
> the keyboard and mouse you use plugged in, and keep a laptop keyboard, a PS/2 keyboard or SSH
> access at hand for the first test. See
> [A new USB keyboard is blocked](#troubleshooting-and-faq).

### What the installer does

1. Preflight: Bash 4 or newer, not root, the distribution family, systemd as PID 1, Plasma 6
   (from the `plasma-workspace` package version, else `plasmashell --version`). Without Plasma the
   widget is skipped and notifications still work.
2. Packages, with one confirmation, through the distribution's package manager. Only what is
   missing gets installed:

   | Family | USBGuard + D-Bus bridge | polkit | polkit agent (Plasma only) | Go (only when building) |
   |---|---|---|---|---|
   | Arch | `usbguard` | `polkit` | `polkit-kde-agent` | `go` |
   | Debian/Ubuntu | `usbguard` | `polkitd` | `polkit-kde-agent-1` | `golang-go` |
   | Fedora | `usbguard` `usbguard-dbus` | `polkit` | `polkit-kde` | `golang` |
   | openSUSE | `usbguard` `usbguard-tools` | `polkit` | `polkit-kde-agent-6` | `go` |

   The container tests confirm these names. On Arch the installer runs `pacman -S` only, never `-Sy`
   (partial upgrades aren't supported); if the package database is out of date it stops and asks you
   to run `sudo pacman -Syu` first.
3. USBGuard setup, skipped with `--no-usbguard-setup` or when USBGuard is
   [already configured](#when-usbguard-is-already-configured). It generates the initial policy from
   the devices connected right now (as root, with the packaged `usbguard generate-policy`, so the
   keyboard and mouse in use stay allowed), shows the device list and asks before writing
   `/etc/usbguard/rules.conf`. It sets `ImplicitPolicyTarget=block`,
   `PresentDevicePolicy=apply-policy` and `InsertedDevicePolicy=apply-policy`, rewriting only the
   lines whose value differs, then enables `usbguard.service` and `usbguard-dbus.service` and checks
   that `listDevices` works over D-Bus as you.
4. The daemon: builds `usb-sentinel` from the vendored sources (or takes `--binary PATH`), installs
   `/usr/local/bin/usb-sentinel` and the user unit
   `/usr/local/lib/systemd/user/usb-sentinel.service`, then enables and starts it for you
   (`systemctl --user`).
5. The widget (Plasma only): installs the applet `io.github.usbsentinel.tray` for your user with
   `kpackagetool6` and adds it to every system tray through Plasma scripting. If plasmashell isn't
   reachable, or answers "Widgets are locked", it tells you how to add the widget by hand.
6. Blocked devices, skipped with `--no-hide-blocked`: installs the udev rule
   `/etc/udev/rules.d/99-usb-sentinel-hide-blocked.rules` and its boot unit, so file managers don't
   list a device while USBGuard blocks it ([details](#blocked-devices-in-disks--devices-and-file-managers)).
7. KDE's "USB Device Detected" notice, kept with `--keep-kde-usb-notice`. KDE posts it for every
   removable device, blocked or not, so on the first install the installer turns it off in KDE's own
   setting (System Settings › Background Services › Device notifications) and records the old value
   for `--uninstall`. The widget's settings switch it back any time.
8. Verification: runs `usb-sentinel --self-check`: USBGuard reachable with rules readable, polkit
   actions present, the session API owned by the running service, the widget installed, a
   notification server reachable. A failed check makes the installer exit non-zero.

<details>
<summary><b>Every step in detail</b></summary>

On a text console or over SSH the installer still finds Plasma 6: it reads the
version from the `plasma-workspace` package (`plasma6-workspace` on openSUSE), which needs no
display, else from `plasmashell --version` on Qt's minimal platform. The udev rule is checked with
`udevadm verify` (systemd 254 and newer) before anything changes.

Debian's `usbguard` package, while it installs, generates its own policy from the
devices connected at that moment and enables and starts USBGuard by itself. That bypasses the
review below and the refusals for an empty or keyboard-less policy, even with
`--no-usbguard-setup`. The installer says so before it asks to install the package; check the
result with `sudo usbguard list-rules`. Debian's `golang-go` is older than this project's
`go.mod`, so the installer asks before letting Go download its official toolchain for the build
(checksums verified against `sum.golang.org`).

Before setting up USBGuard, the installer checks that the daemon will load what it writes: it stops if
`usbguard-daemon.conf` is missing (USBGuard would then enforce an empty policy) or its `RuleFile`
isn't `/etc/usbguard/rules.conf`. It writes `rules.conf` with mode 0600, owned by root. In
`usbguard-daemon.conf` only the lines of the three keys whose value differs are rewritten (a
duplicate key too); comments and every other line stay byte for byte. It warns that USB keyboards
not connected now will be blocked until allowed.

The daemon's build is `CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags "-s -w"`, with
temporary Go caches that are deleted afterwards. `usb-sentinel --version` shows what it was built
from: `git describe` of the checkout, else the first line of a `VERSION` file next to `install.sh`,
else `dev`.

The widget draws its own tray icons from the package, so nothing goes into your icon
theme (copies an older version put in `~/.local/share/icons/hicolor/scalable/status/` are removed).
The applet id goes into each tray's `extraItems` and `knownItems`; `hiddenItems` and `shownItems`
are never touched.

The udev rule file gets mode 0644, owned by root. The system unit
`/etc/systemd/system/usb-sentinel-hide-blocked.service` is enabled as wanted by `usbguard.service`.
Afterwards the installer reloads udev's rules and sends a `change` event to the devices that are
blocked right now (only with USBGuard 1.0 or newer; see the
[blocked devices section](#blocked-devices-in-disks--devices-and-file-managers)). Without udev the
step is skipped.

For KDE's notice: while kded is on the session bus the change goes through kded
(`setModuleAutoloading` and `unloadModule`, so the notice stops at once, never starting a kded);
otherwise the installer writes `autoload=false` to `[Module-devicenotifications]` in
`~/.config/kded5rc`, the file KF6's kded reads, and kded takes it at the next login. The value it had
(unset, true or false) is recorded, and `--uninstall` puts exactly that back. Only the first install
changes it; a re-run leaves KDE's notice as you have it then, and says so.

</details>

### Options

| Option | Effect |
|---|---|
| `--yes`, `-y` | No questions; every change is still printed and logged. Refuses a generated policy without USB controllers or without a keyboard. |
| `--dry-run` | Print the plan and change nothing. Never runs `sudo`, so it can't read root-only USBGuard files, and says so where that matters. |
| `--dev` | Symlink the widget to this checkout instead of copying it (for widget development). |
| `--no-start` | Install and enable, but don't start anything (images, containers). The self-check is then informational. |
| `--no-usbguard-setup` | Never touch USBGuard's own configuration (policy, daemon settings, its services). |
| `--keep-kde-usb-notice` | Leave KDE's own "USB Device Detected" notice as it is on the first install. |
| `--disable-kde-usb-notice` | Deprecated: turning KDE's notice off is the default now. |
| `--no-hide-blocked` | Don't install the udev rule and its boot unit; remove them if an earlier run installed them. |
| `--binary PATH` | Install this prebuilt binary instead of building one (packagers, offline machines). |
| `--uninstall` | Remove usb-sentinel (see [Uninstall](#uninstall)). |
| `--restore-usbguard` | With `--uninstall`: also restore the USBGuard files the installer backed up and disable what it enabled. |
| `-h`, `--help` | Show the usage. |

`tests/installer/` uses three more options, `--test-assets DIR`, `--test-policy FILE` and
`--test-input-devices FILE`. The installer prints them as test-only whenever they are given, and
nothing in the environment changes what gets installed.

### When USBGuard is already configured

If `usbguard.service` is enabled and has a non-empty rule file (or rules in `rules.d/`), the
installer leaves USBGuard's policy, `usbguard-daemon.conf` and both services exactly as they are. It
only reads the configuration (with `sudo`, since those files are root-only) and warns about anything
that affects usb-sentinel:

- one of the three daemon settings above has a different value;
- USBGuard's IPC access (`IPCAllowedUsers`/`IPCAllowedGroups`) includes users or groups other than
  root, who can then change device policy without a password. Debian's package does this for the
  `plugdev` group by default.

The one exception is a disabled `usbguard-dbus.service`. usb-sentinel can't work without the bridge,
so the installer asks to enable it; that is recorded and undone by
`--uninstall --restore-usbguard`. A masked bridge stops the installer with the command to unmask it.
On Debian, whose package configures USBGuard on install, this is the usual path.

### When the generated policy could lock you out

`usbguard generate-policy` only sees the devices that are visible at that moment. Two cases stop a
`--yes` run before anything in USBGuard changes; without `--yes` the installer shows a strong warning
and asks:

- the policy has no USB controllers (nothing visible, for example inside a container or a VM):
  written as is, it would block every USB device;
- the policy has no keyboard (no interface `03:*:01`) and no other keyboard exists. The
  installer looks in `/proc/bus/input/devices` for a keyboard on a bus that isn't USB or virtual,
  such as PS/2 (i8042), I2C or Bluetooth. If it finds one, it names it and goes on with a warning.
  Some desktop boards report an i8042 keyboard even with nothing plugged in, so check the name it
  prints.

Device names are printed as plain ASCII; control characters from a device never reach the terminal.

### Install by hand

The installer is the supported path, but the parts are simple if you package usb-sentinel yourself
or want to see what goes where. With USBGuard and `usbguard-dbus` already running:

```sh
make build                                    # build/usb-sentinel, static, from vendor/
sudo install -Dm755 build/usb-sentinel /usr/local/bin/usb-sentinel
sudo install -Dm644 packaging/systemd/usb-sentinel.service /usr/local/lib/systemd/user/usb-sentinel.service
systemctl --user daemon-reload
systemctl --user enable --now usb-sentinel
kpackagetool6 -t Plasma/Applet -i widget      # then add "USB Guard" to the system tray
usb-sentinel --self-check
```

The udev rule and its boot unit live in `packaging/udev/` and `packaging/systemd/`.

### Backups, the install log and what changes where

Every system file is backed up before its first change as
`<file>.usb-sentinel.bak-<YYYYmmdd-HHMMSS>`, in the same directory with the same mode, owner and
SELinux context. Every change is appended to the install log
`${XDG_STATE_HOME:-~/.local/state}/usb-sentinel/install.log`. A second, root-owned record of the
system changes is kept in `/var/lib/usb-sentinel/installed`. `--uninstall` decides what to restore,
remove or disable only from that file, and only for the paths and units below, never from the
user-writable log.

<details>
<summary><b>Every path the installer touches</b></summary>

| Path | Changed by | Undone by |
|---|---|---|
| distribution packages | step 2 | not removed (USBGuard stays installed) |
| `/etc/usbguard/rules.conf` | step 3 (backed up) | `--uninstall --restore-usbguard` |
| `/etc/usbguard/usbguard-daemon.conf` | step 3, only if a key differs (backed up) | `--uninstall --restore-usbguard` |
| `usbguard.service`, `usbguard-dbus.service` | step 3, enabled if they weren't | `--uninstall --restore-usbguard` (disabled and stopped) |
| `/usr/local/bin/usb-sentinel` | step 4 | `--uninstall` |
| `/usr/local/lib/systemd/user/usb-sentinel.service` | step 4 | `--uninstall` |
| `~/.config/systemd/user/…/usb-sentinel.service` (enable link) | step 4 | `--uninstall` |
| `~/.local/share/plasma/plasmoids/io.github.usbsentinel.tray` | step 5 | `--uninstall` |
| system tray `extraItems`/`knownItems` | step 5 | `--uninstall` |
| `/etc/udev/rules.d/99-usb-sentinel-hide-blocked.rules` | step 6 | `--uninstall`, or a run with `--no-hide-blocked` |
| `/etc/systemd/system/usb-sentinel-hide-blocked.service` and its link in `usbguard.service.wants/` | step 6 | `--uninstall`, or a run with `--no-hide-blocked` |
| `[Module-devicenotifications] autoload` in `~/.config/kded5rc`; the value before in `~/.local/state/usb-sentinel/kde-usb-notice` | step 7, first install only, unless `--keep-kde-usb-notice` | `--uninstall` (unset, true or false put back exactly) |
| `[Module-devicenotifications]` in `~/.config/kded6rc` | an older version's `--disable-kde-usb-notice` | any run (the file put back as it was) |
| `~/.local/share/icons/hicolor/scalable/status/usbguard-*-symbolic.svg` | an older version, step 5 | `--uninstall` and a new install remove them |
| `/var/lib/usb-sentinel/installed` | the first system change | `--uninstall --restore-usbguard` removes it; a plain `--uninstall` keeps only its USBGuard records |

</details>

## Uninstall

```sh
./install.sh --uninstall                       # usb-sentinel only; USBGuard keeps blocking new devices
./install.sh --uninstall --restore-usbguard    # also put USBGuard's files back as they were
```

`--uninstall` stops and removes the user service, the unit, the binary, the udev rule and its boot
unit, the widget and its tray entry, and puts KDE's "USB Device Detected" notice back as it was.
USBGuard stays installed and keeps enforcing the policy the installer set up, so new devices stay
blocked and nothing asks about them any more.

`--restore-usbguard` also moves the backed-up USBGuard files back in place (byte for byte, with
their original mode and owner), removes the files the installer created, and disables and stops only
the services the installer enabled. If `rules.conf` changed after the installer wrote it (rules
added from the widget, for example), the current version is first kept as
`rules.conf.usb-sentinel.before-restore-<time>`. Packages are never removed. The install log stays as
a record; delete `~/.local/state/usb-sentinel/` if you don't want it.

## Using it

When USBGuard blocks a new device, the tray popup opens with the question. If no tray widget is
showing, a desktop notification asks instead. Pick an answer with the mouse, or press Enter for the
one in focus.

### Opening the popup from another applet

Another applet, a launcher or a script can open the USB Guard popup through the daemon, as a
click on the tray icon would; the question shows if one waits, otherwise the device list:

```sh
busctl --user call io.github.usbsentinel.Sentinel /io/github/usbsentinel/Sentinel \
    io.github.usbsentinel.Sentinel1 Show
```

It fails with `io.github.usbsentinel.Sentinel1.Error.NoView` when no USB Guard widget is running.
A widget installed before this call existed ignores it until Plasma restarts with the new one.

### Taking an answer back

Within 60 seconds, use Undo in the popup. Later, open the device list with *Show all devices*. On a
device that isn't plugged in, *Forget* removes all of its rules. Expand a device to see its modes:
in a mode's ⋮ menu, *Ask each time* removes just that mode's rule, and *Forget this mode* drops a
mode that isn't in use. Without the widget:

```sh
sudo usbguard list-rules          # find the rule's number
sudo usbguard remove-rule N
```

### Widget settings

Right-click the tray icon and pick *Configure USB Guard…*:

- *Default answer for a new device or mode*: Allow until unplugged (default) or Always allow. Risky
  devices always start on Keep blocked, whatever this says.
- *Device connected notices*: show KDE's notices, only for devices USB Guard doesn't know, or never.
- *When a device waits, pulse the tray icon for*: 0 to 60 seconds (default 3).
- *Show built-in devices*: the laptop button in the popup's header.

### Daemon flags

`usb-sentinel --help` lists them:

| Flag | Default | Meaning |
|---|---|---|
| `--notify auto\|always\|never` | `auto` | desktop notifications for blocked devices; `auto` posts them only while no tray widget is shown |
| `--grace` | `4s` | how long an unplugged device may come back as the same one (a mode switch) |
| `--mode-memory` | `1m` | how long a device that switched modes shows the mode it came from |
| `--history FILE` | `~/.local/state/usb-sentinel/devices.json` | the device-mode history |
| `--log-level` | `info` | `debug`, `info`, `warn` or `error` |
| `--self-check` | | check the installation, print one line per check, exit 0 if all passed |
| `--version` | | print the version |

To change a flag, run `systemctl --user edit usb-sentinel`, add an empty `ExecStart=` and then, for
example, `ExecStart=/usr/local/bin/usb-sentinel --notify never`, and restart with
`systemctl --user restart usb-sentinel`.

## Blocked devices in Disks & Devices and file managers

USBGuard's block is the kernel's: a blocked device has `authorized=0`, no configuration and no
interfaces, so nothing can use it. But udev still gives a phone or camera the media properties that
hwdb and the media rules derive from its ids and descriptors (`ID_MEDIA_PLAYER`, `ID_MTP_DEVICE`,
`ID_GPHOTO2`, `GPHOTO2_DRIVER`), and KDE's Solid (Disks & Devices, Dolphin's Places, KIO MTP) and
GVFS list every device that has them. Without help, Plasma offers "Open in File Manager" for a
blocked phone, and opening it fails.

The installer's udev rule, [`99-usb-sentinel-hide-blocked.rules`](packaging/udev/99-usb-sentinel-hide-blocked.rules),
keeps such a device out of these lists, and only while it is blocked:

- A device that is blocked when plugged in loses those properties. udev keeps a copy as
  `USB_SENTINEL_<property>` and marks the device `USB_SENTINEL_HIDDEN=1` while it stays connected.
- Once you allow it, it shows up through its first interface, which gets the properties back along
  with its bus and device numbers, vendor, model and serial. The Disks & Devices entry, its popup
  and "Open in File Manager" work as usual. A phone with several interfaces (MTP and ADB) gives one
  entry.
- The rule runs no program, triggers nothing and writes nothing. It reads kernel attributes and
  udev properties only, and runs after the rules that set these properties and after the ones that
  give the seat user access to the device node.

A device connected while the system boots is set up by udev before USBGuard starts, usually still
authorized. USBGuard's start-up scan then blocks it by writing `authorized=0` itself, which makes no
event, so the rule never sees it. For these the installer adds the system unit
[`usb-sentinel-hide-blocked.service`](packaging/systemd/usb-sentinel-hide-blocked.service). It runs
after every start of USBGuard, waits (at most 60 s) until `usbguard list-devices` answers, then
sends a `change` event to the blocked devices. Login doesn't wait for it, and it runs with no
capabilities and a read-only file system apart from `/sys`.

<details>
<summary><b>Details and limits</b></summary>

After installing the rule, the installer reloads udev's rules and sends a `change` event to the
devices blocked right now:
`udevadm trigger --action=change --subsystem-match=usb --property-match=DEVTYPE=usb_device --attr-match=authorized=0`.
USBGuard logs one warning per device ("Ignoring unknown UEvent action"); that is expected.
`--uninstall` removes the rule and sends a `change` to the devices it marked
(`--property-match=USB_SENTINEL_HIDDEN=1`).

USBGuard before 1.0 applied its policy again on a `change` event (its changelog, 1.0.0), so a
synthetic `change` could block a device you allowed once, or allow one you blocked with "Block now".
The installer sends no `change`, and installs no boot unit, unless the installed USBGuard is known
to be 1.0 or newer: from `usbguard --version` (1.1.3 and newer), else from its package
(`pacman -Q`, `dpkg-query`, `rpm -q`). An unknown version counts as too old. After a downgrade to
USBGuard 0.7, run `./install.sh` again: it removes the unit.

What stays visible while a device is blocked: the kernel's own view (`lsusb`, `dmesg`, sysfs), the
udev device with its vendor, model and serial (`udevadm info`), and KDE's "USB Device Detected"
notice, which kded posts without looking at `authorized` (see step 7).

Limits:

- A device that was allowed when it was plugged in is listed as itself. After "Block now" it stays
  listed until unplugged (opening it fails, as before).
- GTK file managers (GVFS) don't list a blocked device, but show a device allowed after it was
  plugged in only after a replug: GVFS doesn't look at interfaces.
- Devices already listed when the rule is installed stay listed until they are replugged or until
  the next login, because Solid ignores `change` events. The same goes the other way after
  `--uninstall`.
- A phone that only libmtp's probe recognizes (one not in hwdb) is listed after an allow only if the
  probe, which runs when it is plugged in, recognized it while it was blocked. That hasn't been
  checked on a real phone yet.
- A device whose configuration has no interface numbered 00 gets no stand-in, so it stays unlisted
  after an allow. That fails hidden, not listed; the USB specification numbers interfaces from 0.
- A session that logs in before the boot unit has run lists a blocked device connected at boot
  until it is replugged.
- `usbcore.authorized_default=0` on the kernel command line closes the boot window, because every
  USB device then starts out unauthorized. It is **not recommended** on a desktop with a USB
  keyboard and an encrypted root, or a root file system on a USB disk: until USBGuard starts, after
  the root file system is mounted, a USB keyboard can't type the disk passphrase and a USB root disk
  isn't found. The installer never changes the boot loader.

</details>

### Tested on

Debian 10 to 13, Ubuntu 20.04 to 26.04, Fedora 45 and Arch Linux, in QEMU/KVM guests (Linux 4.19
to 7.3, systemd 241 to 262, USBGuard 0.7.4 to 1.1.4), with QEMU's emulated MTP device, a device with
two interfaces and a USB stick as the control (`make udev-vm-test`). The rule hides, stands in and
blocks the same way on all of them. From Linux 5.9 on, the kernel also sends a `change` for a device
whose configuration declares remote wakeup when it is allowed or blocked, so udev's database is
right again after a cold plug or "Block now"; a running Plasma still keeps the entry until a replug.
On USBGuard 0.7 (Debian 10, Ubuntu 20.04) there is no boot unit.

## Security model

The asset is the USB authorization policy. Everything here runs as you and can change that policy
only through polkit `auth_admin`, which asks for the admin password every time, exactly as with
`usbguard-dbus` alone.

| Threat | Mitigation |
|---|---|
| Device strings carrying markup, quotes or control characters | Plain text in QML, markup escaping in notifications, a rule formatter with escaping (fuzzed round trip), no device string ever reaches a shell; the installer prints device names as plain ASCII only. |
| BadUSB keyboard | Marked as a danger; no one-click allow in the widget and no allow action in notifications. |
| Same-user malware calling the session API | Gains nothing it couldn't do with `usbguard-dbus` directly: each change still needs the password; a queue limit prevents dialog storms; the snapshot holds nothing secret. |
| Spoofed vendor + serial riding a whole-device rule | Whole-device rules exclude keyboards and mice (HID), are opt-in and visually distinct; the residual risk is documented. |
| Removing root-hub rules (USB denial of service) | Hidden and refused. |
| Daemon crash | Fails closed: USBGuard keeps blocking by default. |
| Rogue network adapter | An informational "can route your traffic" note for network functions. |
| Acting on a re-enumerated device | Device ids are per insertion; commands validate the id against the current state. |

The installer adds two rules of its own: `--uninstall` acts only on a fixed list of paths and units,
read from a root-owned record, never from the user-writable install log; and it never runs as root,
so only the steps that need it go through `sudo`.

Two things outside usb-sentinel weaken this model; the installer leaves them as they are and warns:
USBGuard IPC access for non-root users or groups (Debian's `plugdev` default), and a missing polkit
authentication agent (then no password dialog can appear).

<details>
<summary><b>Service hardening</b></summary>

The user unit, [`packaging/systemd/usb-sentinel.service`](packaging/systemd/usb-sentinel.service),
sandboxes the daemon. Each directive was tried on its own in a user unit (systemd 261, kernel 6.18,
cgroup v2) until the daemon served its snapshot and wrote its history.

| Directive | Why |
|---|---|
| `NoNewPrivileges=yes` | The daemon never needs more than your privileges; every policy change goes through polkit over D-Bus. |
| `RestrictAddressFamilies=AF_UNIX` | It only talks to the two D-Bus sockets; no network sockets at all. |
| `MemoryMax=64M` | Well above its use: under 12 MB idle, under 20 MB through a 10 000-signal storm. |
| `LockPersonality=yes` | No reason to change its execution domain. |
| `ProtectSystem=strict` | The file system is read-only for it, `/etc` and `/usr` included. |
| `ProtectHome=read-only` | In a user unit, `ProtectSystem=strict` alone left the home writable. `/run/user` stays readable, so the session bus is reachable. |
| `StateDirectory=usb-sentinel`, `StateDirectoryMode=0700` | The one writable place, for `devices.json`. The daemon prefers `$STATE_DIRECTORY` over `$XDG_STATE_HOME/usb-sentinel`. |
| `PrivateTmp=yes` | It uses no temporary files. |
| `SystemCallFilter=@system-service`, `SystemCallErrorNumber=EPERM` | The Go runtime and godbus need nothing outside this set; a call outside it fails with `EPERM` instead of killing the process. |
| `Environment=GODEBUG=disablethp=1` | Not a sandbox directive: with transparent huge pages set to `always`, it keeps the small Go heap in 4 KB pages and saves 2 to 4 MB of RSS. |

The unit uses `Type=exec`, so a missing binary fails the start, and `Restart=on-failure` with
`RestartPreventExitStatus=3`: another instance owning the bus name (exit 3) doesn't go away by
restarting.

Two directives were dropped. `ReadWritePaths=%S/usb-sentinel` fails the start with `226/NAMESPACE`
while the directory doesn't exist yet, and `StateDirectory=` gives the same access. `ProtectHome=tmpfs`
(and `yes`) also hide `/run/user`, where the session bus socket is.

`MemoryMax=` is enforced only when the user manager has the memory controller. `ProtectSystem=`,
`ProtectHome=` and `PrivateTmp=` need unprivileged user namespaces in a user unit; where a kernel or
policy forbids them (`kernel.unprivileged_userns_clone=0`, Ubuntu 24.04's AppArmor restriction),
check `systemctl --user status usb-sentinel` after installing.

</details>

## Troubleshooting and FAQ

**Where are the logs?** `journalctl --user -u usb-sentinel` (add `-f` to follow). The installer's
log is `~/.local/state/usb-sentinel/install.log`. `usb-sentinel --self-check` prints one line per
check and exits non-zero if one failed.

**No question appears.** Run `systemctl --user status usb-sentinel`, then `usb-sentinel --self-check`.
Without a polkit authentication agent no password dialog can appear (see the package table).

**A new USB keyboard is blocked and can't type the password.** USBGuard blocks it like any device,
and a blocked keyboard can't type into the dialog that would allow it. Use another keyboard (the
laptop's, a PS/2 one or one already allowed), allow it over SSH, or from a text console:
`sudo usbguard list-devices -b`, then `sudo usbguard allow-device N` (add `-p` to keep it).

**After a plain `--uninstall`, USBGuard still blocks everything.** USBGuard stays in force on
purpose, and no prompt appears any more. Allow a device with the two commands above, hand
control back with `./install.sh --uninstall --restore-usbguard`, or stop USBGuard
(`sudo systemctl disable --now usbguard`).

**I allowed my phone, but on the dock it asks again.** USBGuard ties "always" rules to the hub or
controller the device was plugged into. See [Known limitations](#known-limitations).

**Does it work without KDE Plasma?** The daemon does: on any desktop with a freedesktop notification
server it asks through notifications with buttons. The tray widget needs Plasma 6.

**Is my password stored anywhere?** No. polkit asks for it each time and usb-sentinel never sees it;
it only asks USBGuard to do something and waits for polkit's verdict.

**Can I use it on a server or over SSH?** There is nothing to show there. Use `usbguard` directly.

**Flatpak apps can't open files after running the tests** (developers): a test run left a stray
document portal. `systemctl --user restart xdg-document-portal`.

## Known limitations

- "Always" rules that USBGuard writes (`applyDevicePolicy` with `permanent`) are tied to the parent
  hub or controller the device was plugged into: they carry its `parent-hash`. The same device on a
  different hub, dock or USB controller doesn't match them and is asked about again.
- In a running Plasma, a device that was blocked can show two entries in Disks & Devices once it is
  allowed: the real one and the stand-in, until it is replugged or the next login. It happens when
  Solid already listed the blocked device.
- The widget needs Plasma 6. Other desktops get notifications only.
- If plasmashell isn't on your session bus while installing (a text console, SSH), the widget is
  installed but not added to the tray; the installer prints how to add it. A Plasma whose
  `plasmashell --version` answers nothing and that has no `plasma-workspace` package counts as not
  found; run the installer again inside your Plasma session.
- English only for now. Strings are wrapped for translation.

## Development

```text
cmd/usb-sentinel/     the daemon's entry point
internal/             core (pure), rule, classify, usbguard, api, notify, runner, history, systemd
widget/               the Plasma 6 applet (QML views, JavaScript view-model, tests)
packaging/            the systemd units and the udev rule
tests/                installer, udev, kded and VM suites (containers and QEMU only)
tools/                covercheck, probe, qtdtop, the screenshot harness, the bus-safety tools
docs/                 design.md, performance.md, UI mockups, README images
```

### Build and test

| Command | What it does |
|---|---|
| `make build` | the release binary as `build/usb-sentinel` (static, vendored, version stamped) |
| `make test` | `go test -race ./...`, the quick run |
| `make check` | `gofmt`, `go vet`, `staticcheck`, `golangci-lint`, `go-arch-lint`, tests with `-race` and the `integration` tag, the coverage gate, the allocation budgets, `govulncheck`, `go mod verify` and the bus-safety tests |
| `make widget-test` | the widget's view-model, views, preview, settings and button tests (offscreen) |
| `make -j test-all` | everything that needs no hardware: `check`, `widget-test`, `installer-test`, `udev-test`, `kded-it` |
| `make installer-test` | the installer's matrix in rootless podman containers: Arch, Debian, Fedora, openSUSE |
| `make udev-test` | the udev rule with `udevadm test` against a fake sysfs tree, in containers (systemd 245 to 262) |
| `make kded-it` | KDE's notice against the real kded and plasma-workspace, in a container with no network |
| `make udev-vm-test` | the udev rule on real kernels, one QEMU/KVM VM per release (opt-in, about an hour) |
| `make load`, `make perf`, `make profile` | the soak, 1000 concurrent API calls, a 10 000-signal storm; the idle cost; CPU and allocation profiles |
| `make widget-perf`, `make widget-profile`, `make widget-shots` | the widget's frame budgets, a QML profile, screenshots of every state |
| `make fuzz-short` | every fuzz target for 30 s |

`make check` needs `staticcheck`, `golangci-lint`, `go-arch-lint` and `govulncheck` in `~/go/bin`.
Its coverage gate fails on any statement that no test runs (outside `func main` and the test bus). The numbers behind the performance budgets
are in [`docs/performance.md`](docs/performance.md); the test plan is in
[`docs/design.md`](docs/design.md) §12.

### Keep tests off your desktop's D-Bus

Never start a bus with the standard session config (`dbus-run-session`, `dbus-daemon --session`): any
service on it can be auto-started, such as a second `xdg-document-portal` or `kded6` that writes to
your real home. The project guards against that:

- Go tests use `internal/testbus`, a private `dbus-daemon` with its own config and no service
  directories, so nothing can be activated on it.
- The widget targets run with the session bus pointed at a socket that doesn't exist, so they can't
  reach a bus at all. Use them instead of running `qmltestrunner` or `plasmawindowed` by hand.
- System-level suites (installer, udev, kded) run in containers or a VM.
- `tools/isolated-session [--no-display] [--] COMMAND [ARG...]` runs something that needs a session
  bus of its own without touching the real one.
- `tools/bus-safety-lint` (part of `make check`) fails on any bus started outside that allowlist.

### Working on the widget

Click through the popup without the daemon, with a fake service that logs each call and plays the
password dialog (success, cancel or failure):

```sh
DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent/usb-sentinel-widget-test QT_FORCE_STDERR_LOGGING=1 QML_XHR_ALLOW_FILE_READ=1 qml6 tools/preview/preview.qml
```

To run one widget test file by hand, use the same environment as the Makefile:

```sh
DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent/usb-sentinel-widget-test QML_XHR_ALLOW_FILE_READ=1 /usr/lib/qt6/bin/qmltestrunner -platform offscreen -input widget/tests/tst_views.qml
```

The view-model is plain JavaScript (`widget/contents/code/model.js`): snapshot in, pages and texts
out, with every string in one `COPY` table. The views render it and nothing else. Device-supplied
text is always `Text.PlainText`. The fixtures in `widget/tests/fixtures/` pin the snapshot's JSON
shape; `unplug-sequence.json` is recorded from the daemon's own loop. `make widget-shots` renders
every state offscreen into `build/shots/`, with a fixed Breeze Dark theme from
`tools/shots/kdeglobals`, for comparison with the mockup in [`docs/ui/final.html`](docs/ui/final.html).
`./install.sh --dev` links the installed widget to your checkout.

## License

GPL-2.0-or-later. See [LICENSE](LICENSE).
