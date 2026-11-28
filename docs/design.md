# usb-sentinel — design

Status: approved for implementation, 2026-11-25.
Background: replaces a single-file Python notifier (notify-send with buttons)
and an early QML prototype. Names, devices, serials and ids in examples are
fictional.

## 1. Intent

USBGuard blocks every new USB device by default. The user needs a fast and
clear way to decide what a blocked device may do, without stale or duplicate
prompts, and an overview of what is connected and what is remembered.

Today a phone that switches USB mode (file transfer → tethering) re-enumerates
as a new device. The notifier posts a second notification and leaves the first
one hanging; its buttons then fail because that device id no longer exists.
Permanent decisions are per mode, which is right, but there is no way to see or
undo them except the CLI.

What success looks like:
- Plug in a blocked device → the tray popup opens by itself (like Plasma's
  "Disks & Devices") with one obvious choice and a few secondary ones.
- Switch the phone's USB mode → the same card updates in place ("mode changed
  from File transfer"); nothing stacks, nothing goes stale.
- Unplug → the prompt disappears.
- Remembered allow/block rules are listed and can be removed from the widget.
- Nothing polls. Idle cost is one small native process.

## 2. Goals, non-goals, anti-goals

Goals
- G1. Event-driven daemon that owns all logic: devices, modes, prompts,
  commands, notifications.
- G2. Thin tray widget that only renders daemon state and sends commands;
  auto-opens on a new decision.
- G3. Per-mode permanent allow as the default decision; whole-device allow as a
  separate, deliberate choice (every mode except keyboard/mouse).
- G4. Notifications kept as a channel, fixed: one per physical device, replaced
  on mode switch, closed when resolved or unplugged.
- G5. Manage remembered rules: remove allow rules, remove (unblock) block rules.
- G6. Lightweight: no polling, one native binary, minimal dependencies.
- G7. Tests for every behaviour listed in §12; 100 % statement coverage for the
  pure packages.
- G8. Code, comments, docs, tests and UI text in English.

Non-goals
- Editing arbitrary USBGuard rules or writing custom rule text from the UI.
- Changing USBGuard daemon settings (`ImplicitPolicyTarget` etc.).
- Supporting desktops other than Plasma 6 for the widget (notifications work
  anywhere with a freedesktop notification server).
- Translations (strings are wrapped for i18n, but only English ships).

Anti-goals (would be a failure even if it "works")
- Any path that changes USB policy without polkit's admin password.
- Device-supplied strings reaching a shell, rule text, markup or QML rich text
  unescaped.
- One-click allow for a device that claims to be a keyboard.
- Polling USBGuard or the daemon on a timer.
- A dependency tree that can't be read in an afternoon.

## 3. Constraints and facts (verified on Manjaro, Plasma 6.7.5, 2026-11-25)

- Manjaro, Plasma 6.7.5, Qt 6.11, Go 1.27.1, USBGuard with `usbguard-dbus`.
- USBGuard D-Bus (system bus, `org.usbguard1`):
  - `Devices1.listDevices(s query) → a(us)`, `applyDevicePolicy(u id, u target,
    b permanent) → u rule_id`; signals `DevicePresenceChanged(u id, u event,
    u target, s device_rule, a{ss} attrs)`, `DevicePolicyChanged(u id,
    u target_old, u target_new, s device_rule, u rule_id, a{ss} attrs)`,
    `DevicePolicyApplied(u id, u target_new, s device_rule, u rule_id,
    a{ss} attrs)`.
  - `Policy1.listRules(s label) → a(us)`, `appendRule(s rule, u parent_id,
    b temporary) → u id`, `removeRule(u id)`. **No signals for rule changes.**
  - Event: Present 0, Insert 1, Update 2, Remove 3. Target: Allow 0, Block 1,
    Reject 2. Rule ids: `LastID` 4294967293 (append at end), `ImplicitID`
    4294967294 (no rule matched), `OnceID` 4294967295 (applied without a rule:
    USBGuard's `Rule::DefaultID`, the id of the fresh rule
    `applyDevicePolicy(permanent=false)` returns; 0.7.8 to 1.1.4), `RootID` 0.
  - polkit: `listDevices`, `listRules` → `yes` for the active session;
    `applyDevicePolicy`, `appendRule`, `removeRule` → `auth_admin` (password
    every time, no caching). The caller must set the D-Bus
    ALLOW_INTERACTIVE_AUTHORIZATION flag or polkit won't show a dialog.
  - Rule text grammar validated with `/usr/bin/usbguard-rule-parser`; e.g.
    `allow id 1a2b:* serial "…" name "Nimbus Phone" with-interface none-of { 03:*:* }`
    is valid.
- Plasma QML module `org.kde.plasma.workspace.dbus`: `SessionBus.asyncCall`,
  `Properties` (follows `PropertiesChanged`), `SignalWatcher` (handler
  functions are named `dbus<Signal>`; **requires a non-empty `service`**),
  `DBusServiceWatcher`. It cannot set the interactive-authorization flag, so
  the widget must never call privileged USBGuard methods itself.
- godbus/dbus/v5 v5.1.0 is in the local module cache, has zero dependencies and
  supports `FlagAllowInteractiveAuthorization` and exported properties.
- Measured: Python notifier 18.8 MB RSS; a Go spike holding system + session
  bus connections and a signal subscription: 7.4 MB RSS, 3 MB static binary,
  0 CPU idle.
- `dbus-daemon`, `qmltestrunner`, headless Firefox are available for tests
  and mockup rendering (buses only as in §12: never the standard session
  config).
- Plasma's own "Disks & Devices" popup also opens for MTP phones even while
  USBGuard blocks them (it matches by VID:PID via udev), and the KDED module
  `devicenotifications` posts "USB Device Detected". The installer's udev
  rule (§13.1 step 6) handles the first; kded's own autoload setting for the
  module, which the installer turns off and the notice setting switches
  (§10, §13.1 step 7), handles the second.
- Blocked devices in desktop device lists (from the sources: kernel 6.18,
  systemd, KDE Solid, GVFS, USBGuard; measured in QEMU/KVM guests on ten
  releases, Linux 4.19 to 7.3, with `make udev-vm-test`):
  - When `authorized` flips, the usb_device's interfaces get `add` (and
    `bind`) on allow, and `unbind` and `remove` on block. The usb_device
    itself gets an event only from Linux 5.9 on, and only if its
    configuration declares remote wakeup (`bmAttributes` bit 0x20). Then it
    gets a `change` on allow and on block, because `usb_set_device_state()`
    calls `device_set_wakeup_capable()`, and `wakeup_sysfs_add()` /
    `wakeup_sysfs_remove()` emit `KOBJ_CHANGE` (kernel commit a45aca510b73,
    v5.9). Otherwise it gets no event. The rule gives the same result either
    way, and Solid ignores the `change`. A blocked device still has all its
    descriptors, so hwdb and the media rules give it `ID_MEDIA_PLAYER`,
    `ID_MTP_DEVICE`, `ID_GPHOTO2` and `GPHOTO2_DRIVER` from vid:pid and
    descriptors either way.
  - Solid's UDev backend (Disks & Devices, Dolphin, KIO MTP) reacts only to
    `add` and `remove`, never to `change` or `bind`. It lists the topmost
    device of a chain that has `ID_MEDIA_PLAYER` (or `ID_GPHOTO2==1`) while
    its parent hasn't; interfaces carry the same hwdb keys as their device.
    KIO MTP finds the libmtp device by the Solid device's `BUSNUM`/`DEVNUM`
    and opens the node as the user (seat ACL). GVFS ignores interfaces and
    handles no `change` either.
  - USBGuard sees every synthetic uevent. A synthetic `add` on a known device
    makes it apply `PresentDevicePolicy` (default `apply-policy`), which can
    block an allow-once device again; a synthetic `remove` makes it forget
    the device; a synthetic `change` only logs a warning ("Ignoring unknown
    UEvent action") since USBGuard 1.0.0. Before 1.0 (0.7.x) a `change` was
    handled like `add` (`action == "add" || action == "change"` in
    UEventDeviceManager.cpp; CHANGELOG 1.0.0: "Daemon does not apply the
    policy when "change" action event appears anymore"). `usbguard --version`
    exists since 1.1.3.
  - USBGuard's start-up, every release from 0.7.0 to 1.1.4: `Daemon::run()`
    calls `_dm->start(); _dm->scan(); IPCServer::start();`. The scan applies
    the policy of every present device synchronously (the device-event hook
    calls `dmApplyDevicePolicy`, which writes `authorized`); devices that it
    blocks get no uevent, except the kernel's `change` for a device that
    declares remote wakeup (Linux 5.9+, above). The IPC server's thread starts only after the scan,
    so `usbguard list-devices` answers only once the scan's policy pass is
    done. systemd counts `usbguard.service` as started before that (the
    daemon forks first, or the unit is `Type=simple`).
  - Kernel 6.4 and newer also send `change` on a usb_interface
    (`wireless_status`). udev (from systemd 245 on, checked with
    `make udev-test`) gives the rule's interface section the same result for
    it as for the interface's `add`.
  - udev recomputes the properties on every event: only tags and
    `IMPORT{db}` see the old database. libmtp's and gphoto's rules run only
    on `add` and `bind`, hwdb on every event but `remove`.

## 4. Approaches considered

| | Idle cost | Logic testability | Works without widget | Supply chain |
|---|---|---|---|---|
| **A. Go daemon + thin QML widget (chosen)** | ~7 MB, 0 CPU | pure Go core, full coverage | yes (notifications) | 1 dep, no transitive |
| B. Same in Rust (zbus) | ~2–4 MB | same | yes | dozens of crates |
| C. No daemon: QML widget listens to USBGuard, one-shot Go helper for privileged calls | 0 resident | JS inside plasmashell, weak coverage | no | 1 dep |

A was chosen. B saves ~4 MB for a much larger dependency tree, which
matters more for a security tool. C loses state on plasmashell restart, puts the
logic where it's hardest to test, and gives no prompts without the widget.

## 5. Architecture

```
            system bus                         session bus
USBGuard ──signals/calls──▶ ┌──────────────────────────┐ ◀──calls/props── tray widget (QML)
(org.usbguard1)             │ usb-sentinel (Go, user)  │                 io.github.usbsentinel.tray
                            │                          │
                            │  adapters ─▶ events ─▶ core (pure state machine)
                            │  adapters ◀─ effects ◀─┘                  │
                            └──────────────────────────┘ ──Notify/Close──▶ notification server
```

- One process, user systemd service `usb-sentinel.service`.
- **Functional core, imperative shell.** `core.Machine.Handle(Event, now)
  → []Effect` is pure: no I/O, no goroutines, no clock reads. Adapters turn
  D-Bus traffic into events and execute effects. One goroutine owns the
  machine (actor loop over a channel), so no locks in the core.
- Time is injected: the core emits `ScheduleTimer{at, token}`; the shell fires
  `TimerFired{token}` back.

Package layout (Go module `usbsentinel`):

| Package | Role | I/O |
|---|---|---|
| `internal/rule` | USBGuard rule language subset: tokenizer, parser, formatter (escaping), rule kinds, whole-device rule builder | none |
| `internal/classify` | interface codes → functions, mode label, icon hint, risk | none |
| `internal/core` | domain state, identity/mode-switch correlation, prompts, command validation, snapshot model | none |
| `internal/usbguard` | system-bus client: list, apply, append, remove; signal subscription; owner tracking | D-Bus |
| `internal/notify` | `org.freedesktop.Notifications` client; markup escaping; action/closed signals | D-Bus |
| `internal/api` | session-bus service: `Snapshot` property, methods, signals, view attachment | D-Bus |
| `internal/history` | load/save the device-mode history file (the core owns the data; this only persists it) | file |
| `internal/systemd` | `StartUnit("usbguard.service")` with interactive auth | D-Bus |
| `internal/runner` | event loop, effect execution, command worker queue, timers | goroutines |
| `cmd/usb-sentinel` | flags, wiring, signal handling, exit codes | process |
| `widget/` | plasmoid package (QML view + pure JS view-model) | — |

## 6. Domain model

**Device** (one USBGuard device id = one insertion of one mode):
`id u32`, `target` (allow/block/reject), `vid`, `pid`, `serial`, `name`, `hash`,
`parentHash`, `port`, `interfaces []Iface{class,sub,proto}`, `connectType`,
`governedBy {kind, ruleID}`, `mode` (from classify), `previousMode` (optional,
with time), `risk`, `builtin` (connect type `hardwired` or `not used`),
`controller` (a root hub: via-port `usbN` — ignored entirely; vid `1d6b` alone
is no controller, Linux USB gadgets use it too), `prompt` (bool),
`dismissed` (bool), `busy` (bool), `connectedAt`.

**PhysicalKey** — survives a mode switch:
- serial non-empty → `vid + "\x00" + serial` (product id changes per mode);
- otherwise → `"port\x00" + parentHash + "\x00" + port`.

**Mode** (classify): ordered function list → label + icon + risk.

| Interfaces | Function | Label part |
|---|---|---|
| `06:*:*` | mtp | File transfer (MTP/PTP) |
| `02:06|0c|0d:*`, `e0:01:03`, `ef:04:01` | tethering | USB tethering |
| other `02:*:*` | serial | Modem / serial port |
| `0a:*:*` | (CDC data, folded into tethering/serial) | — |
| `ff:42:01` | adb | Android debugging (ADB) |
| other `ff:*:*` | vendor | Vendor-specific |
| `01:03:*` / other `01` | midi / audio | MIDI / Audio |
| `08:*:*` | storage | Storage |
| `03:*:01` / `03:*:02` / other `03` | keyboard / mouse / hid | Keyboard / Mouse / Input device |
| `0e` `09` `07` `0b` `e0:01:01` `fe:01` | camera hub printer smartcard bluetooth firmware | … |
| anything else | other | Class XX |

Icon hint: mouse > keyboard > hid > phone (mtp or adb) > tethering > camera >
audio > bluetooth > storage-default.

Risk (shown only for blocked devices; allowed ones were already decided):
- What can type: a keyboard interface, and every other HID interface but a
  boot mouse (`03:*:02`). The boot protocol only says what a BIOS may use; the
  report descriptor decides what an interface sends, and USBGuard can't see
  it. A generic `03:00:00` interface can type, and that is the shape DIY
  keystroke injectors declare (often next to a serial port or storage).
- `danger`: an interface that can type together with a non-input function
  (storage, MTP/PTP, network, vendor-specific) — a device that shouldn't type
  but can. Red "says it's also a keyboard" page, checkbox gate, no allow
  actions in notifications (mockup c).
- `caution`: an input device that can type — keyboards, generic HID devices,
  and mice/receivers that expose a keyboard or generic HID interface
  (common wireless receivers and gaming mice do,
  for macros). Normal question page plus an amber note ("It can type. Mice and
  receivers often do, for macros. Allow it only if it's yours."); any allow
  needs a second press (the pressed button turns into "Press again to allow
  typing" for 4 s). Notifications offer only "Review…" and "Keep blocked".
- `info`: network-capable modes (tethering, modem) — a neutral note "It can
  route your traffic"; no gating.
- `none` otherwise (a boot mouse on its own, for one).
- The price of counting generic HID: FIDO security keys, gamepads and other
  HID-only devices are `caution` too, so their allow takes the second press.

**Rule** (from `listRules`): `id`, `target`, parsed attributes, `kind`:
- `controller`: root hubs, `id 1d6b:0001|0002|0003` (the ids Linux gives
  them), or `id 1d6b:*` in any shape but the `device` one → hidden from the
  snapshot, removal refused. They still take part in decisions and in the
  upsert check: `allow id 1d6b:*` also allows a gadget, and its decision is
  `custom`.
- `mode`: exact `vid:pid` + `hash` (what `applyDevicePolicy(permanent)`
  produces).
- `device`: our whole-device shape: `allow id VVVV:* serial "S" [name "N"]
  with-interface none-of { 03:*:* }`.
- `custom`: anything else (shown read-only with raw text, removable with
  confirmation).

**Device ↔ rule link** (`governedBy`):
- At runtime: `rule_id` from `DevicePolicyApplied` / `DevicePolicyChanged`;
  `ImplicitID` → `implicit`; an allow/block applied without `permanent`
  reports rule id 4294967295 (`OnceID`) → `once`.
- At startup/resync (no rule ids available): `mode` rule with equal `hash`;
  else `device` rule with equal vid + serial (+ name if present) and no HID
  interface in the device; else `unknown` (could be a custom rule). A rule
  the core can't evaluate (unreadable, a condition, a set of ids) counts
  only when its target is the device's: one with the other target did not
  decide it, so the rules after it are looked at, and a device blocked at
  startup still gets its prompt.

**Prompt** (at most one per PhysicalKey): exists while a device is blocked by
the implicit policy and not dismissed. Holds the notification id (if any) and
the attention sequence number. Several prompts form a queue, oldest first.

**PhysicalDevice** (what the widget lists; built by the core from the parts
above): key, name, vendor id, serial, icon, builtin flag, the connected
instance (if any), its **modes**, its rules, and its whole-device rule.

**Known modes / history** (persisted): for every PhysicalKey seen, the modes it
has used: product id, hash, interfaces, label, the USBGuard device-rule text
(minus `via-port`), first/last seen. This feeds the per-mode table ("File
transfer — asks each time") and lets the user set a rule for a mode that
isn't plugged in right now (§7.5 `SetModeRule`).
- File: `$XDG_STATE_HOME/usb-sentinel/devices.json` (default
  `~/.local/state/…`), mode 0600, atomic write (temp + rename), debounced.
- Bounded: 64 devices × 16 modes, least recently seen dropped.
- Unreadable or corrupt file → start empty, log once, keep a `.bad` copy.
- Controllers and built-in devices are not stored.

A mode's **decision** (shown per row): `always-allowed` / `always-blocked`
(a `mode` rule exists, or a `device` rule covers it), `allowed-once` (connected
and allowed without a rule), `asks` (no rule). A mode row can carry the
`in-use` marker when it is the connected instance.

**Activity** (in memory, last 50): connected, unplugged, mode switched,
allowed/blocked (with how: rule / once / by you), rule removed, USBGuard
down/up. The snapshot carries the last 20. Not persisted.

## 7. Behaviour

### 7.1 Startup and resync
1. Connect both buses. Request `io.github.usbsentinel.Sentinel` on the session bus
   with DoNotQueue; if taken, exit 3 (single instance).
2. Watch `NameOwnerChanged` for `org.usbguard1`. When it has an owner:
   subscribe to the three device signals **first**, then call
   `listDevices("match")` and `listRules("")`. Signals that arrive during the
   sync are buffered and applied after it, deduplicated by device id.
3. Devices present at startup that need a decision get a prompt without
   auto-open (`origin: startup`); notification policy still applies.
4. When `org.usbguard1` loses its owner: state `usbguard: down`, all prompts
   resolved (notifications closed), commands refused. On return: full resync;
   devices missing from the new list count as removed.
5. Every call to `org.usbguard1` sets `NoAutoStart`: the service is
   D-Bus-activatable, and a deliberately stopped service must show as down,
   not be restarted behind the user's back.

### 7.2 Device events
- `Insert` → add device, classify, correlate (§7.3). The prompt decision
  waits for the policy event that USBGuard always sends right after an insert
  (`DevicePolicyApplied` with the matched rule id) — prompts are created there,
  not on Insert.
- `DevicePolicyApplied` / `DevicePolicyChanged` → update target + governedBy;
  allowed → resolve prompt; blocked by an explicit rule → no prompt.
- `Remove` → device leaves; its prompt lingers for `grace` (default 4 s).
- `Update` → refresh attributes.
- Every device event and every finished command triggers a rule re-list
  (rules have no change signal; the call is cheap and needs no auth).

### 7.3 Mode-switch correlation
- On remove, remember `(PhysicalKey → mode, at, promptRef)` for
  `modeMemory` (default 60 s).
- On insert with a remembered key: set `previousMode`. If the old prompt is
  still lingering, **move it** to the new device (same notification id →
  replaced in place, same widget card); if the new mode needs no decision,
  resolve it.
- Lingering prompt with no re-insert after `grace` → close.
- `previousMode` is cleared when the device is removed for longer than
  `grace` or after `modeMemory`.

### 7.4 Prompt lifecycle
```
            needs decision                       allowed / explicit block / dismissed
  (none) ─────────────────▶ pending ─────────────────────────────────────▶ (resolved)
                              │  ▲
                       remove │  │ re-insert same key within grace
                              ▼  │
                           lingering ──grace expires──▶ (resolved)
```
- Creating a prompt from an `Insert` (not startup) bumps
  `attention.seq` and emits `AttentionRequested(key)`.
- Notification policy (`--notify`): `auto` (default) = post notifications only
  when no widget view is attached; `always`; `never`.

### 7.5 Commands
| Method | USBGuard calls | Preconditions |
|---|---|---|
| `AllowMode(id)` | `applyDevicePolicy(id, Allow, true)` | device present |
| `AllowOnce(id)` | `applyDevicePolicy(id, Allow, false)` | device present, blocked |
| `AllowDevice(id)` | `appendRule(rule, LastID, false)`; then, if blocked, `applyDevicePolicy(id, Allow, false)` | serial non-empty, not controller, no HID interface |
| `Dismiss(id)` | none | prompt exists |
| `BlockNow(id)` | `applyDevicePolicy(id, Block, false)` | device present, allowed |
| `BlockMode(id)` | `applyDevicePolicy(id, Block, true)` | device present |
| `BlockDevice(id)` | `appendRule(block id VVVV:* serial "S" [name "N"], RootID, false)`; then `applyDevicePolicy(id, Block, false)` if allowed | serial non-empty (else the UI offers BlockMode labelled "Always block this exact device") |
| `RemoveRule(ruleId)` | `removeRule(ruleId)` | rule exists, not controller |
| `SetModeRule(modeRef, target)` | `appendRule(modeRule, LastID, false)` built from the remembered device rule with the target replaced, in the shape below (a block without `parent-hash`) | mode known in history, has no rule yet, target allow/block |
| `ForgetMode(key, modeRef)` | `removeRule` for each of the mode's own `mode` rules (none: no password), then the mode leaves the history (the device stays remembered), so it leaves the mode table | mode known (history or its mode rule), not the mode the device is plugged in with |
| `Undo(requestId)` | inverse of a successful command (below) | request finished OK within the last 60 s and nothing changed that device since |
| `StartUsbGuard()` | `org.freedesktop.systemd1.Manager.StartUnit("usbguard.service", "replace")`, then the same for `usbguard-dbus.service`, with interactive auth | USBGuard is down |
| `Refresh()` | `listDevices`, `listRules` | — |

**Mode rules and USBGuard's upsert.** `applyDevicePolicy(permanent=true)`
"upserts": it rewrites in place the one rule that matches the device, checked
without that rule's `parent-hash` and `via-port` (`upsertRule(…,
parent_insensitive=true)`), appends a new one when none does, or fails with
"Cannot upsert; multiple matching rules". So:
- AllowMode / BlockMode use `applyDevicePolicy(id, target, true)` only when the
  upsert would rewrite no rule (`governedBy` implicit or once, and no rule from
  another hub either) or only that mode's own `mode` rule, from this hub or
  another — one password. Undo puts the rewritten rule's old text back.
- Otherwise (a `device` rule or a custom rule covers the device, or would be
  rewritten because it only differs in `parent-hash` or `via-port`) the explicit
  path runs: build the mode rule ourselves in the shape USBGuard writes (device
  rule minus `via-port`, target replaced; a block or reject also minus
  `parent-hash`, as USBGuard's `upsertDeviceRule` writes it, so the same mode
  stays blocked on every port, hub and dock), `appendRule` it at the **top**
  (`RootID`) for blocks so the exception wins over a broader allow, at the
  **end** (`LastID`) for allows; then `applyDevicePolicy(id, target, false)` if
  the device is connected and its current target differs — two passwords,
  labelled "1 of 2", "2 of 2".
- If an upsert still fails with "multiple matching rules", fall back to the
  explicit path automatically.
- A block `mode` rule with `parent-hash` (the shape early development builds
  wrote) is still that mode's own rule, and is evaluated as USBGuard does: it
  holds only on the hub it names, so elsewhere the mode asks, or follows a
  broader rule, and the mode table says so. The daemon never rewrites such a
  rule by itself (that takes the password, asked for only when the user acts).
  The next Always block or Always allow for that mode on another hub rewrites
  it in place, in USBGuard's shape (the upsert above; Undo puts it back). Under
  a broader allow the explicit path adds the port-agnostic exception instead,
  and the old rule stays as a redundant extra until Forget this mode removes
  both. To make one hold everywhere at once: Ask each time, then Always block.
- `AllowDevice` leaves existing mode rules alone (no extra passwords). Mode
  block rules stay exceptions because they sit above the device rule.
- A mode's decision = the first rule in USBGuard's order that matches it among
  the kinds we can evaluate (`mode` by hash, `device` by vid + serial + name
  and no HID). A `custom` rule earlier in the order → decision `custom`
  ("decided by a custom rule").
- Mode table menus follow from that: a mode allowed by the device rule offers
  "Always block this mode" (exception), not "Always allow this mode".
- That `appendRule(rule, 0)` inserts at the top is checked once on a real
  daemon.

Undo (every step asks for the password; the UI labels "1 of 2" etc.):

| Command | Undo |
|---|---|
| AllowOnce | BlockNow |
| AllowMode | RemoveRule(created rule), then BlockNow |
| AllowDevice | RemoveRule(created rule), then BlockNow if it was blocked before |
| BlockMode | RemoveRule(created/updated rule) — device stays blocked, asks again |
| BlockNow | AllowOnce |
| BlockDevice | RemoveRule(created rule), then AllowOnce if it was allowed before |
| RemoveRule / Forget / Unblock | appendRule(the removed rule text) |
| SetModeRule | RemoveRule(created rule) |
| ForgetMode | appendRule(each removed rule text), then the mode back in the history in its place (no rule: no password) |

Only a command that ended OK has an Undo. A Forget or ForgetMode that ended as
a failure (it stopped part way, or the mode came back into use meanwhile) has
none: the rules it removed stay removed, and Try again plans the rest.

"Forget" on a not-connected device removes all of its `mode` and `device`
rules (one password dialog per rule; the UI says how many). If it stops part
way (a later dialog cancelled or failed), the result's `done` says how many
went, and the widget's note says so ("Couldn't finish: 1 of 2 rules
removed…"); Try again plans the rest from the rules still there.

"Forget this mode" (`ForgetMode`) forgets one mode: its own rules go first
(each asks for the password; a cancel changes nothing), and only once they
are gone does the mode leave the history. A mode without a rule is forgotten
at once (a request with no steps; its result arrives like any other). The
mode in use is refused (`ModeInUse`): it is what the device is now. If the
device is plugged in with the mode while its rules are being removed, the
mode stays remembered and the request ends as a failure that says so
("Removed 1 of 1 rules. The device is using this mode now."). Removing
only a mode's own rule, so that the mode is asked about again, is
`RemoveRule` ("Ask each time").

If `applyDevicePolicy(permanent)` updated an existing rule instead of creating
one (USBGuard upserts), undo restores the previous rule text: first append
the old text after the rule it followed (`appendRule(old, parent)`), then
remove the changed rule, so a failed second step leaves both rules and never
loses the user's rule.

- A method validates against the current state and returns a request id
  immediately; failures of validation return a D-Bus error with a short
  human-readable message ("Device was unplugged or switched mode").
- Privileged calls run on **one** worker, FIFO, at most 4 queued; more are
  refused ("Too many pending requests") so nothing can flood the user with
  password dialogs. Interactive call timeout 5 min.
- The affected device/rule shows `busy` until the result. Results land in the
  snapshot (`results`, last 5) and in the `CommandFinished` signal.
- polkit cancel / wrong password → "Password dialog closed. Nothing was
  changed." (the wording of `docs/ui/final.html`); after a step was applied
  the result says what was ("Removed 1 of 2 rules. Password dialog
  closed.").
- `AllowDevice` second step cancelled → partial result: "Rule saved; the
  device stays blocked until you replug it."
- Rule text for `AllowDevice` is built by `internal/rule`'s formatter from
  parsed attributes (escapes `"`, `\`, non-printables as `\xHH`), never by
  string concatenation of raw input; output must re-parse to the same values.
- Removing a rule does not change devices already connected; the snapshot
  marks them `governedBy: once` afterwards.

## 8. Session D-Bus API

Bus name `io.github.usbsentinel.Sentinel`, object `/io/github/usbsentinel/Sentinel`,
interface `io.github.usbsentinel.Sentinel1`.

| Member | Signature | Notes |
|---|---|---|
| property `Snapshot` | `s` (JSON) | emits `PropertiesChanged` with the value; coalesced ≤ 1 per 50 ms |
| `Attach()` | `→` | registers the caller as a view; counted per sender (applets share one connection), dropped when its count returns to 0 or on its `NameOwnerChanged` |
| `Detach()` | `→` | undoes one `Attach()` of the caller; the widget calls it when its backend is destroyed. Without an `Attach()` it does nothing |
| `AllowMode`, `AllowOnce`, `AllowDevice`, `Dismiss`, `BlockNow`, `BlockMode`, `BlockDevice` | `u → u` | USBGuard device id → request id |
| `RemoveRule` | `u → u` | rule id → request id |
| `ForgetDevice` | `s → u` | physical key → request id (removes all its rules) |
| `ForgetMode` | `ss → u` | physical key, mode ref → request id (removes the mode's own rules, then its memory) |
| `SetModeRule` | `ss → u` | mode ref, `"allow"`/`"block"` → request id |
| `Undo` | `u → u` | request id → new request id |
| `StartUsbGuard` | `→ u` | request id |
| `Refresh()` | `→` | |
| `SetPreferences` | `a{sv} →` | the widget's settings, sent on attach and on every change: `defaultAnswer` (`"allow-once"` default, or `"allow-mode"`), `connectedNotices` (`"kde"` default, `"unknown"`, `"never"`); unknown keys are skipped, an omitted key keeps its value, and a value of another type, an empty string or an unknown value is refused (`BadPreference`). Not persisted: until a widget sends them the defaults apply (so without a widget the daemon posts no connected notices) |
| `Show()` | `→` | for other applets (a "USB Guard" button elsewhere): asks the attached views to open their popup as the user's own. With at least one view attached it emits `ShowRequested` and returns; with none it is refused (`NoView`) and nothing is emitted. Handled in the session API from its set of attached views, not by the core: it changes no state, makes no request and needs no ordering against commands. A view older than `ShowRequested` ignores it |
| signal `AttentionRequested` | `s` | physical key; widget auto-opens |
| signal `CommandFinished` | `ubs` | request id, ok, message |
| signal `ShowRequested` | | `Show()` was called; the widget opens as from a tray click |

Snapshot schema v1 — device-centric, so the widget only renders (field names
may be refined during implementation if this doc is updated alongside):

```json
{
  "schema": 1, "seq": 42, "usbguard": "up",
  "prompts": [{
    "key": "1a2b%00NP7EXAMPLE001", "deviceId": 27, "kind": "question",
    "origin": "insert", "previousMode": "USB tethering", "attentionSeq": 5
  }],
  "devices": [{
    "key": "1a2b%00NP7EXAMPLE001", "name": "Nimbus Phone", "vendorId": "1a2b",
    "serial": "NP7EXAMPLE001", "icon": "phone", "builtin": false,
    "connected": {
      "id": 27, "productId": "0001", "port": "1-3", "state": "blocked",
      "governedBy": {"kind": "implicit", "ruleId": 0},
      "modeRef": "1a2b:0001:Ab12Cd34", "connectedAt": 1764061140,
      "previousMode": {"label": "USB tethering", "changedAt": 1764061139},
      "risk": {"level": "none", "reasons": []},
      "busy": false, "canAllowDevice": true,
      "ruleText": "allow id 1a2b:0001 serial \"NP7EXAMPLE001\" ..."
    },
    "modes": [
      {"ref": "1a2b:0002:Ef56Gh78", "label": "USB tethering", "icon": "network",
       "productId": "0002", "decision": "always-allowed", "ruleId": 9, "inUse": false,
       "canSetRule": false},
      {"ref": "1a2b:0001:Ab12Cd34", "label": "File transfer (MTP/PTP)", "icon": "folder",
       "productId": "0001", "decision": "asks", "ruleId": 0, "inUse": true,
       "canSetRule": true}
    ],
    "deviceRule": null,
    "customRules": []
  }],
  "activity": [{"at": 1764061139, "key": "…", "kind": "mode-switched",
                "text": "Nimbus Phone switched to file transfer, blocked"}],
  "results": [{"request": 3, "ok": false, "cancelled": true,
               "message": "Password dialog closed. Nothing was changed.",
               "at": 1764061240, "undoable": false, "steps": 1, "done": 0}],
  "busy": {"request": 4, "step": 1, "steps": 2},
  "outcomes": [{"key": "…", "deviceId": 27, "kind": "answered",
                "how": "always-allowed", "mode": "File transfer (MTP/PTP)",
                "request": 3, "at": 1764061250}]
}
```
- `outcomes` (last 10, dropped after 5 min): why a prompt ended — `answered`
  (by the user, with `how` and the request for Undo), `resolved-elsewhere`
  (allowed/blocked by CLI or a rule), `mode-switched` (to a decided mode),
  `unplugged`. The widget shows the outcome page when a prompt it was showing
  disappears while the popup is open, and keeps it until the popup collapses
  (an auto-open nobody touched collapses by itself, section 10) —
  that is view state, kept in `model.js` and tested there. The page names the
  device and shows its icon as the question last saw them: the snapshot that
  carries the outcome may no longer list the device (one unplugged without a
  rule leaves `devices` when its grace period ends). No acknowledgement
  method is needed.
- `results` (last 5): how each request ended. `steps` is how many calls it
  was planned as, `done` how many of them completed (0 when it failed or
  was cancelled at the first; `done` < `steps` with `ok` false is a request
  that stopped part way, e.g. "Forget" after removing 1 of 2 rules).
- `devices` = connected non-controller devices + not-connected devices that
  have at least one rule. Built-ins carry `builtin: true`; the widget hides
  them unless asked.
- Rules that can't be tied to a physical device (custom rules without a
  serial) go to a synthetic device per rule with `customRules` filled and a
  name from the rule (or `vid:pid`).
- Keys are percent-encoded: the NUL between vendor id and serial is `%00`, a literal `%` is `%25` (`ParseKey` decodes). `connected.ruleText` is the device's rule text, for "Copy rule text".
- `modeRef` = `vid:pid:` + first 8 chars of the hash — stable across plugs.
- Controllers never appear. All strings are data; the widget renders plain
  text only.

## 9. Notifications

- Client for `org.freedesktop.Notifications`; app name "USB Guard".
- Summary: "Blocked: Nimbus Phone" / "Nimbus Phone switched to USB tethering — blocked".
  Body: mode label, `vid:pid`, port, risk text. **All device-supplied text is
  markup-escaped** (`&`, `<`, `>`), because Plasma renders a subset of HTML.
- Actions: `allow-once` "Until unplugged", `allow-mode` "Always allow",
  `dismiss` "Keep blocked", `default` (clicking the body) →
  `AttentionRequested` (opens the widget if attached). The widget's default
  answer (`SetPreferences` `defaultAnswer`) comes first, "Until unplugged"
  until a widget says otherwise; a change re-posts a pending prompt's
  notification in place. `danger` and `caution` devices get no allow
  actions, only "Review…" (default) and "Keep blocked".
- Urgency critical (stays until acted on), `replaces_id` for in-place updates,
  `CloseNotification` when the prompt resolves.
- User closes the notification (reason 2) → the prompt stays in the widget; it
  is not re-posted.
- Connected notice (widget setting "Device connected notices", sent as
  `SetPreferences` `connectedNotices`): with `"unknown"` the core posts a
  short notice "<name> connected", body the mode label (from classify), when
  a device's first policy event after an `Insert` allows it (a rule let it
  in) and its PhysicalKey was not in the history when it was inserted. Not
  for blocked devices (they get the question), not for devices found by a
  listing (startup, resync), not for built-in devices (never remembered),
  never with `--notify never`; posted whether or not a widget is attached
  (it stands in for KDE's notice). Transient hint, normal urgency, default
  timeout, no buttons, `replaces_id` 0; the Token of its `Notify` is noted
  and its `NotificationPosted` taken without closing or re-posting anything,
  whichever server answers. `"kde"` (the default) and `"never"`: no notice.
- Notification server restarts (`NameOwnerChanged`) → forget ids, re-post
  pending prompts per policy.

## 10. Widget

Chosen look: **"Final: ask first, then a native list"** —
`docs/ui/final.html` / `final.png`, icon set in
`docs/ui/src/icons.svg.html`. Those files are the visual spec; this section
fixes structure and data flow.

Data and plumbing
- Package id `io.github.usbsentinel.tray`, name "USB Guard".
- `Properties { busType: Session; service: "io.github.usbsentinel.Sentinel"; … }` →
  `JSON.parse(properties.Snapshot)` → pure JS view-model
  (`contents/code/model.js`) → views. `DBusServiceWatcher` drives the
  "service not running" state. `SignalWatcher` handles `AttentionRequested`,
  `CommandFinished` and `ShowRequested`. Calls via `SessionBus.asyncCall`. No
  data timers, no shell, no processes. `Attach()` on start and whenever the
  service reappears.
- Opened by another applet: on `ShowRequested` (some applet called `Show()`)
  the popup opens as the user's own, as from a tray click (`userOpened`, not
  `autoOpened`, so it asks for the keyboard and never closes itself; a
  pending auto-open is dropped). One already showing gets no
  `expandedChanged`, so it asks for the keyboard there and then
  (`FullRepresentation.showRequested`).
- Auto-open: on `AttentionRequested`, `Plasmoid.status = NeedsAttention` and
  `expanded = true` after ~400 ms (lands on top of "Disks & Devices", which
  opens for the same phone). A popup the widget opened that way and that
  nobody has touched since (no hover, press or key in it) closes itself
  (`expanded = false`) 2 s after showing the outcome of a question that ended
  without the user (`unplugged`, `resolved-elsewhere`, `mode-switched`) when
  no other prompt waits; a popup the user opened, an answer (its Undo stays
  reachable) or another waiting prompt keeps it open, and a new
  `AttentionRequested` meanwhile shows the new question instead. A popup
  pinned with the system tray's Keep Open button stays open, and pinning or
  unpinning it counts as a touch: the pin is the tray's own setting `pin`,
  which the widget reads from its containment (`org.kde.plasma.systemtray`).
- Password dialog in the system tray: the tray shows its applets in a popup
  of its own, which hides whenever another window takes the focus unless the
  tray is pinned, and then collapses the applet; the applet's
  `hideOnWindowDeactivate` is overridden there (plasma-workspace 6.7
  `applets/systemtray/qml/main.qml` AppletPopup, `PlasmoidItem.qml` Binding,
  `SystemTrayState.qml`; libplasma `Dialog::focusOutEvent`). The polkit
  agent's dialog is such a window, so every privileged answer closes the
  popup. A popup closed that way while its request (or one from a
  notification) waits keeps its page as if it were open: the question turns
  into its outcome with Undo, a cancel or failure note stays. When the
  request has ended, the popup opens again as the user's own. What the user
  does meanwhile wins: closing it with the tray icon or Escape, the global
  shortcut, another applet's icon, or opening anything in the tray ends the
  hold, and the popup stays closed (those collapse the applet while the
  tray's popup still shows, which the tray's status, RequiresAttention
  exactly while its popup shows, tells apart from the tray hiding it). In a
  panel of its own, `hideOnWindowDeactivate` stays false while a request
  waits, and the popup simply stays open.
- Keyboard focus: every open (auto-open, a tray click, the tray's keyboard
  navigation) gives the current page's default control the focus: the
  default answer on the question page, the first row, Start USBGuard or the
  first action elsewhere. Keys reach it only while the popup's window is
  active. Plasma's tray activates its popup when it appears; when the user
  opened it the widget also asks for activation itself
  (`Window.requestActivate()`, for a popup that was already showing or that
  focus-stealing prevention kept inactive). An auto-open does not ask, and its
  default answer keeps the item focus. Whether the popup window then gets the
  keyboard is decided by the tray and KWin, not by the widget: Plasma's tray
  requests activation every time its popup appears, and KWin's
  focus-stealing prevention usually keeps the keyboard with the window the
  user is typing in. The first click into the popup or Meta + tray lands on
  the default answer. The "Enter" hint and the focus ring show only on
  the control that has the keyboard (`activeFocus` in the active window): the
  hint moves with Up/Down, and both disappear while another window has the
  keys.
- Tray: custom compact representation, three symbolic SVGs (shield + USB
  trident: idle / active filled / attention with neutral badge). The widget
  draws them itself: the SVG text (`contents/code/trayicon.js`, equal to the
  package files) with the panel's `Kirigami.Theme.textColor` and
  `neutralTextColor` filled in, as an `Image` data URL. It does not rely on an
  icon loader recolouring a theme icon: on the first real Plasma 6.7 run the
  installed theme icon stayed black on a dark panel. Hovered, it lights up
  as Plasma's tray icons do (`Kirigami.Icon`'s active state: the colours
  gamma-lifted). Status Passive (nothing
  connected) / Active / NeedsAttention. Plasma's tray pulses an icon for as
  long as it needs attention, so NeedsAttention lasts only the first seconds
  of a new question or of USBGuard stopping (setting "When a device waits,
  pulse the tray icon for", default 3 s, 0 = never); after that the status is
  Active and the icon keeps its badge without moving. Tooltip: title "USB
  Guard", subtitle the state in one line ("3 devices connected, all
  allowed", "Nimbus Phone is waiting for your decision").
- Built-in devices: checkable "Show built-in devices" in
  `Plasmoid.contextualActions`, stored in the plasmoid config. Plasma's tray
  shows a single contextual action as a checkable icon button in the popup
  header (a ≡ menu needs two or more), so the action carries an icon: the
  widget's laptop glyph, named by path like the mode menu's icons; its text is
  the button's tooltip and accessible name.

Settings (Configure USB Guard…, `contents/config/main.xml`, page
`ConfigGeneral.qml`)
- "Default answer for a new device or mode": Allow until unplugged (the
  default) or Always allow. The chosen answer is the first one on the
  question page and has the focus; the other answers keep their order. Keep
  blocked is never a value: it is the safe answer, and the risk rules stay
  above the setting (a `caution` or `danger` device always starts on Keep
  blocked, in today's order). The page says so in one sentence. The widget
  sends the value to the daemon (`SetPreferences`), so the notification's
  buttons follow it.
- "Device connected notices": Show KDE's notices · Only for devices USB
  Guard doesn't know (the default) · Never. KDE's "USB Device Detected"
  notice is kded's `devicenotifications` module (it looks only at sysfs
  `removable`, never at `authorized`, so it shows for blocked devices too),
  and whether it is on is kded's own autoload setting for that module: the
  switch System Settings shows as "Device notifications" under Background
  Services. kded keeps it in `kded5rc` and honours it whenever it loads its
  modules: at its start, and again after every change to the directories
  it watches (a package install, a `.desktop` file, a ksycoca rebuild),
  when it loads every module whose autoload is on. That is why only
  unloading the module for the session, as this widget did before, never
  lasted. The setting is the only state: the daemon can't change it
  (read-only home), the widget changes it only for a pick on its settings
  page, install.sh sets it off on the first install only (§13.1 step 7), and a
  re-run leaves whatever the user has chosen since.
  `KdeNotices.qml` reads it (`org.kde.kded6 isModuleAutoloaded
  ("devicenotifications")`) when the widget starts, whenever kded comes up,
  when the setting changes and when the settings window closes; nothing
  ever switches at start, so a change made in System Settings is read,
  never undone. The settings page reads it when it opens and shows "Show
  KDE's notices" exactly when kded has it on, whatever the widget's own
  setting says; a pick switches it on Apply or OK (`saveConfig`, which
  Plasma calls before saving): `setModuleAutoloading("devicenotifications",
  on)`, then `loadModule` or `unloadModule` so the running module follows
  at once, and only when the pick changes kded's setting (`unsavedChanges`
  offers Apply for a pick that leaves the widget's own setting as it was).
  The widget's own setting keeps the choice between the last two. The daemon
  gets "kde" whenever kded has KDE's notice on (no notice of its own; the widget
  reads kded's setting only at the moments above, so right after a change in
  System Settings both can show until the next read), else that choice, and posts its own notice for "Only for devices USB
  Guard doesn't know" (§9). Fixed calls over the session bus, none while
  kded isn't on it (a call would start one), no process, nothing from a
  device; `unloadModule`'s false (the module wasn't running) is fine, any
  other failed answer is logged and the setting read again. Removing the
  widget leaves KDE's setting as it is, visible in System Settings;
  install.sh's `--uninstall` puts back what it found.
- "When a device waits, pulse the tray icon for": 0–60 s, default 3 s,
  0 = "Don't pulse" (added after the first real run: the icon pulsed for
  as long as a question waited). Widget only.
- Two instances of the widget (two panels, say) each keep their own
  settings, but share KDE's: both read the same kded setting, and a pick in
  either changes it for both (the other reads it when its settings window
  closes or kded comes up). The last one to send `SetPreferences` wins.

Pages (a `StackView`, 150 ms cross-fade, nothing animates on keyboard input)
- **Question page** while `prompts` is non-empty (oldest first; "1 of 2" when
  several): heading "Allow <name> to connect for <mode>?", consequence line,
  one context line about the device's other modes, three two-line answer
  buttons (the default answer first [Enter]: Allow until unplugged · Always
  allow <mode> · Keep blocked, or with the "Always allow" setting Always
  allow <mode> · Allow until unplugged · Keep blocked),
  "More choices" expanding in place (Always block <mode> · Always allow every
  mode of <name>… · Show details · Copy rule text), "Plugged in at HH:MM, port
  X", footer "Also connected: …" + Show all devices.
  - Mode switch to an undecided mode: same page, rewritten, with the
    "Mode changed: A → B. The previous question was replaced." note.
  - Mode switch to a decided mode / answer given: the heading becomes a
    statement ("Nimbus Phone is connected for USB tethering"), note + actions
    (Block now · Ask each time, which removes the mode's rule, or Undo after
    the user's own answer).
  - Suspicious (risk `danger`): heading is a fact ("USB Flash Disk says it's
    also a keyboard"), red explanation, safe answers first (Keep blocked
    [Enter] · Always block this device), checkbox "I know this device and
    trust it to type" enables Allow until unplugged · Always allow.
  - Waiting for password: pressed answer shows a spinner + "Waiting for your
    password 1 of 2…" (final.html wording) after 100 ms; others disabled. Cancel → calm info note,
    answers re-enabled. Failure → error note with Try again + Copy error
    details. A partial success (`ok` with a message: the rule saved, the
    step that applies it now cancelled or failed, §7.5) → calm info note
    with the service's message, no Try again; Keep blocked after it says the
    mode is always allowed and connects the next time, not "Nothing is saved".
- **List page** otherwise: status line ("Nothing needs your decision"),
  sections Connected / Not connected of `ExpandableListItem` rows with one
  default action each (Block now · Forget · Unblock); expanding a device shows
  its mode table (label, "in use" marker, decision, ⋮ menu: Always allow this
  mode / Always block this mode for an undecided mode, Ask each time for a
  mode with its own rule, the opposite exception for a mode the device rule
  decides, then Forget this mode for every mode not in use) and "Always allow
  every mode…" when allowed. Footer: last activity line + Show activity (an activity
  page listing `activity`).
- Empty and "USBGuard isn't running" (Start USBGuard + Copy error details)
  states per the mockups.
- All device strings `Text.PlainText`; names elide in rows, wrap in headings.
  A button whose label carries a device name doubles its `&` in the
  button's own `text` (shown from the label), so Qt never makes it a
  mnemonic, an Alt shortcut that would press the button.

## 11. Security model

Asset: the USB authorization policy. Boundary: everything here runs as the
user and can change policy only through polkit `auth_admin` (password every
time) — unchanged from today.

| # | Threat | Mitigation |
|---|---|---|
| T1 | Device strings carrying markup, quotes, control chars | plain text in QML; markup escaping in notifications; rule formatter with escaping, fuzzed round-trip; no shell anywhere |
| T2 | BadUSB keyboard | `danger` risk; no one-click allow in widget; no allow action in notifications |
| T3 | Same-user malware calling the session API | gains nothing it couldn't do via `usbguard-dbus` directly; each change still needs the password; queue limit prevents dialog storms; snapshot holds nothing secret |
| T4 | Spoofed vendor+serial riding a whole-device rule | whole-device excludes HID; opt-in, visually distinct; residual risk documented |
| T5 | Removing root-hub rules (USB DoS) | hidden and refused in the core |
| T6 | Daemon crash | fail-closed: USBGuard keeps blocking by default |
| T7 | Rogue network adapter | `info` note for network functions |
| T8 | Acting on a re-enumerated device | ids are per insertion; commands validate the id against current state |

## 12. Testing

- `internal/rule`: tokenizer/parser/formatter tables (quotes, `\"`, `\\`,
  `\xHH`, set operators, braces, malformed input → error, never panic);
  round-trip; rule-kind classification; whole-device builder refusals; fuzz
  targets `FuzzParse` (no panic) and `FuzzFormatRoundTrip`. If
  `usbguard-rule-parser` is present, a test checks every builder output with it.
- `internal/classify`: every row of the table in §6, combinations, risk, icon
  priority.
- `internal/core`: scenario tests (event sequence → effects + snapshot):
  S1 insert allowed by rule → no prompt · S2 insert blocked (implicit) →
  prompt + attention, notification only per policy · S3 blocked by explicit
  rule → no prompt · S4 mode switch blocked→blocked → same prompt moved,
  `previousMode`, notification replaced with the same id · S5 mode switch
  blocked→allowed → resolved, notification closed · S6 unplug → linger →
  closed after grace · S7 re-insert after grace → new prompt, no
  `previousMode` · S8 two serial-less identical devices on different ports
  stay separate · S9 same serial, different vendor stay separate · S10
  controllers ignored · S11 external allow via CLI resolves the prompt · S12
  Dismiss → no prompt until replug · S13 USBGuard down → prompts closed,
  commands refused · S14 resync after USBGuard restart reconciles · S15
  startup with a blocked device → prompt without attention · S16 command on a
  stale id → error · S17 queue limit · S18 command success / failure / cancel
  → busy flags and results · S19 AllowDevice partial success · S20 controller
  rule removal refused · S21 rules re-listed after events and commands · S22
  notify `auto` follows view attach/detach · S23 notification action → command
  · S24 notification closed by user → prompt kept, not re-posted · S25
  notification server restart → re-post · S26 events during initial sync
  buffered and deduplicated · S27 snapshot coalescing · S28 danger device →
  no allow actions in the notification · S29 history records modes, survives
  restart, bounded, corrupt file → empty + `.bad` · S30 mode table decisions
  (rule / device rule / once / asks, in-use) · S31 SetModeRule builds the
  same rule shape USBGuard writes and refuses modes that have a rule · S32
  Undo for every command row incl. upsert-restore, refused after 60 s or
  after the device changed · S33 ForgetDevice removes all rules, partial
  failure reported · S34 activity ring order and limit · S35 several prompts
  queue oldest first · S36 StartUsbGuard only while down · S37 upsert path vs
  explicit path chosen correctly (implicit / own mode rule / device rule /
  custom rule / "multiple matching rules" fallback) · S38 mode decisions
  follow rule order (block exception above a device allow) · S39 risk levels
  danger / caution / info / none incl. a wireless receiver and a Gaming Mouse
  (caution, not danger) · S40 BlockDevice with and without serial · S41
  outcomes for each end reason, TTL and limit.
- Adapters: unit tests against small interfaces; integration tests
  (`-tags integration`) start a private `dbus-daemon` with its own config
  (no `<servicedir>`, no `<standard_session_servicedirs/>`, as in
  `internal/testbus`; never `--session`, never `dbus-run-session`: a bus with
  the standard session config auto-starts real services, such as a second
  kded6 or document portal on the real home) with fake `org.usbguard1` and
  fake notification server exported by the test, and assert the interactive-authorization flag on
  privileged calls.
- `go test -race` on every package, every run.
- **Coverage gate (`make cover`): 100 % statements in every package.** The only
  allowed exclusion is the one-line `func main` (it calls a testable
  `run(args, env, stdio) int`). Hard-to-reach failure paths are reached by
  fault injection through the small interfaces the adapters already need
  (bus connection, clock, file system), not by skipping them. The gate prints
  any uncovered line and fails.
- Test conventions: table-driven tests with
  named subtests; tests assert behaviour, not internals; no `time.Sleep`
  (fake clock in the core, `testing/synctest` where real goroutines and
  timers are involved); errors matched with `errors.Is/As`, never by text;
  integration tests behind `//go:build integration`; `t.Parallel()` where safe;
  no goroutine leaks (checked by comparing the goroutine count before/after in a
  helper — no goleak dependency; in the runner the count is the test's own
  `synctest` bubble, since the process-wide `runtime.NumGoroutine` also moves
  with tests running beside it); test files named after the source file.
- Standard library only in tests (no testify, no goleak), so the dependency
  list stays at one module.

Performance and load (`make bench`, `make load`, `make perf`)
- **Benchmarks** (`b.Loop()`, results saved for `benchstat` comparison):
  rule parse/format (typical rule, 16-interface rule, worst-case escapes),
  classify, `core.Handle` per event kind, snapshot build + JSON encode for 10 /
  100 / 1000 devices, history encode/decode at the 64×16 bound.
- **Allocation budgets as tests** (`testing.AllocsPerRun`) for the hot paths
  (Handle of a signal, snapshot encode), so regressions fail `make check` (its `allocs` step, without `-race`), not
  just a benchmark report. Budgets are set from the first measured run plus
  headroom and recorded in the test.
- **Load / soak on the core** (deterministic, seeded): 100 000 random events
  over 200 physical devices (insert, remove, mode flapping every few ms,
  policy changes, USBGuard down/up, commands, timer fires). After every event
  the invariants hold: ≤ 1 prompt per key, every prompt points at a present or
  lingering device, `busy` only while a command is in flight, history ≤ 64×16,
  activity ≤ 50, results ≤ 5, no timers left once everything is unplugged.
  Time budget: whole run < 2 s on this machine.
- **Load on the real wiring** (integration tag, private bus): fake USBGuard
  fires 10 000 signals as fast as it can → daemon stays consistent with the
  fake's ground truth, `PropertiesChanged` rate stays ≤ 20/s thanks to
  coalescing, RSS stays < 20 MB, no goroutine growth; 1000 concurrent API
  calls from 50 clients → validation errors are clean, the privileged queue
  never exceeds 4, nothing deadlocks (test timeout).
- **Latency and smoothness** (`docs/performance.md`): USBGuard signal → `PropertiesChanged` p50 ≤ 3 ms, p99 ≤ 10 ms for isolated events (snapshot publishing is leading-edge: first change immediately, later changes in the same 50 ms merged); command → USBGuard call p99 ≤ 10 ms; heap stable (< 10 % growth from 50k to 100k events); widget: single-device update < 4 ms median with no delegate recreation, page switch < 16 ms, plasmashell RSS delta < 15 MB, auto-open to first frame < 150 ms, no frame > 33 ms under 20 changing devices. CPU/alloc/block/mutex profiles via `make profile`; QML profile via `qmlprofiler`.
- **Idle cost of the built binary** (`make perf`, private bus + fakes): after
  start-up settles, 60 s of idle → CPU time delta ≤ 10 ms, voluntary context
  switches ≤ 20, RSS < 12 MB. Numbers printed and checked; this is the
  "doesn't burden the system" acceptance test.
- Widget: `qmltestrunner` benchmark of `model.js` on a 100-device snapshot
  (parse + view-model < 5 ms).

Code-quality gates (`make check`, must be clean before anything is "done")
- `gofmt`/`goimports` clean; `go vet`; `staticcheck`; `golangci-lint` v2 with
  the strict config in `.golangci.yml`
  (errcheck, errorlint, gosec, revive, gocritic, gocyclo ≤ 15, nestif, funlen,
  dupl, exhaustive, bidichk, asciicheck, nolintlint, …); every `//nolint` names
  the linter and gives a reason.
- `go-arch-lint` enforces the layering in §5: `rule`, `classify`, `core`
  import nothing from the adapters and nothing outside the standard library;
  only adapters and `runner` import godbus.
- `govulncheck ./...` clean; `go mod verify`; vendored tree matches `go.sum`.
- `qmllint` clean on all QML files (warnings treated as errors where the
  Plasma modules' type info allows).
- A final review pass (code, concurrency, errors, logic, performance,
  security, tests); findings fixed or answered before merge.

Tools come from `~/go/bin` (golangci-lint 2.15, staticcheck 2026.2.2,
govulncheck 1.9, go-arch-lint, goimports) plus Qt's `qmllint` and
`qmltestrunner`; nothing new is installed.

- Widget: `qmltestrunner` tests for `model.js` (snapshot → page choice,
  sections, labels, available actions, risk gating, prompt queue) and a load
  test of every mockup state (a, b, b2, c, d, e, e2, f–k) from JSON fixtures,
  each rendered offscreen to PNG for a visual check against `docs/ui/`.
- Manual end-to-end checklist with the real Nimbus Phone: plug blocked, switch
  modes, unplug, allow + cancel password, whole device, remove rule, restart
  `usbguard`, restart plasmashell; capture `gdbus monitor --system --dest
  org.usbguard1` once to confirm signal order and rule ids. Also: type in a
  terminal, plug in a mouse that needs a decision: the typing stays in the
  terminal.
- Manual check of the udev rule (§13.1 step 6), installed, on the desktop:
  - plug in the phone while it is blocked → not in Disks & Devices or
    Dolphin's Places;
  - allow it → it appears (`solid-hardware6 list` shows a `…:1.0` udi), and
    "Open in File Manager" lists its storage;
  - "Block now" → it disappears;
  - a phone allowed by a permanent rule, replugged several times → exactly
    one entry each time;
  - an MTP + ADB phone → one entry; a camera, or a phone in PTP mode → a
    Camera entry;
  - `udevadm monitor --kernel --udev --property --subsystem-match=usb`
    during allow and block → interface events, plus a usb_device `change`
    on Linux 5.9+ if the phone declares remote wakeup (it then has
    `power/wakeup` after an allow); nothing else on the usb_device;
  - uninstall → the rule is gone and the marker leaves the udev database
    (`udevadm info` on the phone shows no `USB_SENTINEL_*`);
  - reboot with the blocked phone connected → not listed after login;
    `udevadm info` shows `USB_SENTINEL_HIDDEN=1`, and
    `journalctl -b -u usb-sentinel-hide-blocked` shows the unit ran after
    `usbguard.service`;
  - allow the phone once (no rule), `sudo systemctl restart usbguard` → it
    is blocked again, its stand-in entry goes away, and `udevadm info` shows
    `USB_SENTINEL_HIDDEN=1`; `systemctl status usb-sentinel-hide-blocked`
    shows it ran after the restart.

## 13. Repository, packaging and installer

The project lives in its own git repository, ready to publish: English only,
no personal data (fixtures and docs use fictional devices and serials),
GPL-2.0-or-later with SPDX headers.

```
usb-sentinel/
  cmd/usb-sentinel/  internal/…      # see §5
  go.mod  go.sum  vendor/            # godbus v5.1.0 vendored: auditable, offline builds
  widget/                            # plasmoid package + tests/
  packaging/systemd/usb-sentinel.service
  packaging/systemd/usb-sentinel-hide-blocked.service   # boot unit for the udev rule
  packaging/udev/99-usb-sentinel-hide-blocked.rules
  install.sh                         # installer / uninstaller for a fresh system
  tests/installer/                   # container matrix for install.sh
  tests/udev/                        # the udev rule against a fake sysfs (udevadm test)
  Makefile  README.md  LICENSE  docs/
```

Names live in one place each (`internal/api/names.go`, `widget/contents/code/names.js`,
`install.sh` header): bus name `io.github.usbsentinel.Sentinel`, object
`/io/github/usbsentinel/Sentinel`, interface `io.github.usbsentinel.Sentinel1`,
plasmoid `io.github.usbsentinel.tray`, binary/unit `usb-sentinel`. Plasmoid
author: "usb-sentinel contributors".

### 13.1 Installer (`install.sh`)

Goal: on a fresh desktop system where none of the pieces exist, one command
installs, configures and verifies everything; on a system that already has
USBGuard configured it changes nothing it doesn't own.

```
./install.sh                 # install for the current user (asks before each system change)
./install.sh --yes           # no questions (still prints every change)
./install.sh --dev           # widget symlinked to the checkout
./install.sh --dry-run       # print the plan, change nothing (never uses sudo)
./install.sh --no-start      # install and enable, don't start (images, containers)
./install.sh --no-usbguard-setup   # never touch USBGuard's own config
./install.sh --keep-kde-usb-notice  # leave KDE's "USB Device Detected" notice as KDE has it (by default the first install turns it off; a re-run never changes it)
./install.sh --disable-kde-usb-notice  # deprecated: turning it off is the default now
./install.sh --no-hide-blocked     # no udev rule (or boot unit) hiding blocked devices (removes installed ones)
./install.sh --binary PATH   # install this prebuilt binary instead of building
./install.sh --uninstall [--restore-usbguard]
```

Steps, in order; each one idempotent, each system change backed up as
`<file>.usb-sentinel.bak-<timestamp>` and listed in the install log
`${XDG_STATE_HOME:-~/.local/state}/usb-sentinel/install.log`:
1. **Preflight**: bash ≥ 4, not run as root (it uses `sudo` for the system
   parts), `/etc/os-release` family (arch: Arch/Manjaro/EndeavourOS; fedora;
   suse: openSUSE; debian: Debian/Ubuntu/derivatives), systemd as PID 1 (else
   only `--dry-run` or `--no-start`), Plasma ≥ 6 present: the version of the
   package with `plasmashell` (`plasma-workspace`; openSUSE
   `plasma6-workspace`, `plasma5-workspace`), which needs no display, so a
   text console or SSH install finds it too; else `plasmashell --version` on
   Qt's minimal platform, else on the session's display if there is one
   (without a display plain `plasmashell --version` aborts, on the offscreen
   platform it crashes: Plasma 6.7.5). Without Plasma 6 the widget is skipped
   and notifications still work; a `plasmashell` whose version none of these
   tells is reported, with a hint to run again inside the Plasma session.
2. **Packages** (via the family's package manager, one confirmation):
   USBGuard with its D-Bus bridge (arch `usbguard`; debian `usbguard`;
   fedora `usbguard usbguard-dbus`; suse `usbguard usbguard-tools`; names
   confirmed by the container matrix), polkit (`polkit`; debian `polkitd`),
   with Plasma its KDE polkit agent (`polkit-kde-agent`, `polkit-kde-agent-1`,
   `polkit-kde`, `polkit-kde-agent-6`; without Plasma a warning if no agent is
   found), and `go` only when building (≥ 1.25; if the distro's Go is older,
   ask before letting Go fetch its official toolchain, checksums verified
   against sum.golang.org). git is not needed. Already-installed packages are
   skipped. A package manager another program holds the lock of (automatic
   updates right after boot, a software centre) stops the run with a hint to
   retry; apt waits up to 5 minutes for dpkg's lock (`DPkg::Lock::Timeout`).
3. **USBGuard setup** (skipped with `--no-usbguard-setup`, or when USBGuard is
   already enabled with a non-empty rule file):
   - generate the initial policy from the devices connected right now
     (`usbguard generate-policy`), so the keyboard and mouse in use stay
     allowed; show the device list and ask before writing;
   - write `/etc/usbguard/rules.conf` (0600 root) and set in
     `usbguard-daemon.conf`: `ImplicitPolicyTarget=block`,
     `PresentDevicePolicy=apply-policy`, `InsertedDevicePolicy=apply-policy`,
     keeping every other key as the distro ships it;
   - `systemctl enable --now usbguard.service usbguard-dbus.service`; then
     check that `listDevices` works over D-Bus as the current user;
   - warn that USB keyboards not connected now will be blocked until allowed.
4. **Daemon**: build from the vendored sources (`-mod=vendor`, release flags),
   install `/usr/local/bin/usb-sentinel` and the user unit
   `/usr/local/lib/systemd/user/usb-sentinel.service` (sudo), then
   `systemctl --user daemon-reload && systemctl --user enable --now
   usb-sentinel` for the invoking user.
5. **Widget** (Plasma only): `kpackagetool6 -t Plasma/Applet -i|-u widget`
   (user scope); add it to every system tray via plasmashell scripting
   (`org.kde.PlasmaShell.evaluateScript`: append the id to the tray's
   `extraItems`, keep `hiddenItems`/`shownItems` untouched) — skipped with a
   printed hint if plasmashell isn't running.
6. **Blocked devices** (skipped with `--no-hide-blocked`, which also removes
   a rule an earlier run installed; skipped without udev): install
   `packaging/udev/99-usb-sentinel-hide-blocked.rules` as
   `/etc/udev/rules.d/99-usb-sentinel-hide-blocked.rules` (0644 root,
   recorded in the manifest, an unknown file there backed up first),
   checked in the preflight with `udevadm verify` where it exists (systemd ≥
   254). The rule (facts in §3): a usb_device seen with `authorized=0` gets
   the marker `USB_SENTINEL_HIDDEN=1`, kept for the connection through
   `IMPORT{db}` (udev's `add` can see 0 and the `bind` after USBGuard's
   allow 1); while hidden, `ID_MEDIA_PLAYER`, `ID_MEDIA_PLAYER_ICON_NAME`,
   `ID_MTP_DEVICE`, `ID_GPHOTO2`, `GPHOTO2_DRIVER` are saved as
   `USB_SENTINEL_<KEY>` and cleared; interface 00 of a hidden device stands
   in for it (the saved keys plus the device's `BUSNUM`, `DEVNUM`,
   `ID_VENDOR*`, `ID_MODEL*`, `ID_SERIAL*`, `USBMUX_SUPPORTED`,
   `USB_SENTINEL_STAND_IN=1`), every other interface loses the keys. Allow →
   the kernel adds the interfaces → Solid lists the stand-in; block → they go
   → Solid drops it. Number 99: after the last setter (69-libmtp) and after
   70-uaccess/73-seat-late, so the seat ACL still lands on the node. No RUN,
   no PROGRAM, nothing written. After installing: `udevadm control --reload`,
   then `udevadm trigger --action=change --subsystem-match=usb
   --property-match=DEVTYPE=usb_device --attr-match=authorized=0` (only
   where udev runs), with a note that devices a running Plasma lists already
   stay listed until replugged or the next login, and that USBGuard logs one
   warning per triggered device. Up to date → nothing, no trigger.
   With the rule, the system unit `packaging/systemd/usb-sentinel-hide-blocked.service`
   as `/etc/systemd/system/` (0644 root, recorded), enabled with
   `WantedBy=usbguard.service`: after every start of USBGuard (boot, restart)
   it waits, bounded by `TimeoutStartSec=60`, until `usbguard list-devices`
   answers (§3: then the start-up policy pass is done), then runs the same
   trigger, for devices USBGuard blocked at start-up without an event (any
   device on Linux before 5.9, and devices that declare no remote wakeup on
   later kernels; §3). Not
   ordered before the display manager; no capabilities, read-only file
   system except `/sys` (no `ProtectKernelTunables=`, `PrivateDevices=`,
   `PrivateNetwork=`: udevadm writes `uevent` files, USBGuard's IPC uses
   `/dev/shm` and an abstract socket); directives of systemd 245.
   USBGuard before 1.0 handled `change` like `add` (§3), so neither the
   trigger nor the unit unless USBGuard is known to be 1.0 or newer
   (`usbguard --version`, else its package; unknown counts as older). The
   unit has no version check of its own (no `usbguard --version` before
   1.1.3, so it couldn't tell 0.7 from 1.0-1.1.2); a re-run of install.sh
   with an older or unknown USBGuard removes it. `--no-hide-blocked` and
   `--uninstall` disable and remove the unit before the rule.
7. **KDE's "USB Device Detected" notice**, unless `--keep-kde-usb-notice`:
   off in kded's own autoload setting for `devicenotifications` (§10). While
   kded is on the session bus, through its D-Bus API with `busctl --user
   --auto-start=no` (never starts a kded): `setModuleAutoloading
   ("devicenotifications", false)` and `unloadModule`; kded writes its file
   itself (a running kded wouldn't see the file change under it). Otherwise
   `kwriteconfig6 --file kded5rc --group Module-devicenotifications --key
   autoload false`, which kded takes at its next start. `kded5rc` is the
   file KF6's kded reads (KF5's name, kept; a UTF-16 string in the `kded6`
   binary, checked there, with a warning if it isn't named), never
   `kded6rc`. The value it had (unset, true or false; "kept" with
   `--keep-kde-usb-notice`) and whether `kded5rc` existed go to
   `${XDG_STATE_HOME:-~/.local/state}/usb-sentinel/kde-usb-notice`;
   `--uninstall` puts exactly that back, through kded where it runs (and
   loads or unloads the module to match; unset: kded's setting on, then the
   key removed from the file), and where it can't (kded off the bus, no
   `kwriteconfig6`, or kded doesn't take it) says so and keeps the record. A
   first install whose change kded doesn't take (it still reports the
   module's autoload on) records nothing and says so, so the next run tries
   again. Only a run without that
   record applies the default (the first install, or the first after an
   `--uninstall`); a re-run leaves KDE's notice as it is then (the user may
   have changed it in the widget or System Settings) and prints "KDE's
   notice: left as it is (on|off)". Already off: recorded, nothing changes.
   `--dry-run` plans it without calling kded. `--disable-kde-usb-notice` is
   a deprecated alias of the default; the `[Module-devicenotifications]`
   group it once wrote to
   `kded6rc` (recorded in `kded-devicenotifications` in the state directory)
   is taken out again by any run.
8. **Verify**: `usb-sentinel --self-check` prints and returns non-zero on
   failure: USBGuard reachable over D-Bus with rules readable, interactive
   polkit actions present, session API name owned by the running service,
   widget package installed, notification server reachable. The installer
   ends with that report.

`--uninstall` stops and removes the user service, unit, binary, udev rule
(then a reload and `udevadm trigger --action=change --subsystem-match=usb
--property-match=USB_SENTINEL_HIDDEN=1`, so the marker leaves the udev
database) and widget (and the tray entry), and puts KDE's notice setting
back as step 7 found it; USBGuard stays installed and
enforcing unless `--restore-usbguard` is given, which restores the backed-up
config files and disables only what the installer enabled.

### 13.2 Build and dev targets

- Build: `CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags "-s -w"`;
  `make build` stamps the version as install.sh does (git describe for the
  checkout itself, else the `VERSION` file, else `dev`).
- `make check load perf widget-test installer-test udev-test`; `make kded-it`
  runs KDE's notice against the real kded in a container (§13.3); `make -j
  test-all` runs check, widget-test, installer-test, udev-test and kded-it at
  once (host `flock`s guard what their container runs share).
- `make check` is lint (`tools/bus-safety-lint` first: no way anywhere in
  the checkout to start a bus that can activate services, and a bus config
  or a `dbus-daemon` start only where its allowlist names the line), cover,
  `allocs` (the allocation budgets without `-race`, which changes the
  counts), vuln and `bus-safety-test` (tests/bus-safety: the guard on planted
  violations, and `tools/isolated-session`).
- `tools/isolated-session [--no-display] [--] COMMAND` runs a command by hand
  on a private bus from a config without service directories (it refuses
  otherwise and checks that only `org.freedesktop.DBus` is activatable), with
  scratch `XDG_RUNTIME_DIR`, `HOME`, `XDG_*_HOME` and `TMPDIR` and a
  whitelisted environment, and stops the bus and removes them on every exit.
- User unit hardening: `NoNewPrivileges=yes`, `RestrictAddressFamilies=AF_UNIX`,
  `MemoryMax=64M`, `LockPersonality=yes`, plus whichever of `ProtectSystem`,
  `PrivateTmp`, `SystemCallFilter=@system-service` work in a user unit (each
  checked on its own; the result is in README.md, Service hardening).

### 13.3 Installer verification (`make installer-test`)

`tests/installer/` runs `install.sh` in fresh rootless podman containers with
systemd as PID 1 (`podman run --systemd=always`), one per family: Arch Linux,
Debian (stable) or Ubuntu (LTS), Fedora, openSUSE Tumbleweed. Per container:
- a non-root user with sudo; the repo mounted read-only;
- `./install.sh --yes --no-start` from nothing → packages present, binary
  and units in place, `usbguard.service`/`usbguard-dbus.service` and the
  user unit enabled, `rules.conf` generated with mode 0600 and the three
  daemon keys set, backups and install log written;
- run again → reports nothing to do, no file changes (checksums compared);
- `--dry-run` on a fresh container → no file changes at all;
- `--uninstall --restore-usbguard` → everything the installer added is gone,
  backed-up files restored byte for byte;
- `shellcheck -S style install.sh` inside the Arch container;
- the udev rule itself, `make udev-test` (`tests/udev/`, its own target;
  `make -j test-all` runs it beside `installer-test`), in the same four
  images: a fake sysfs tree mounted
  over `/sys` in a private mount namespace, an hwdb entry for a fictional
  phone, the udev database written between events as udevd would, then
  `udevadm test` for the events of a connection (blocked `add`, `bind` and
  `change` after an allow, interfaces 00 and 01, an allowed device, `remove`)
  and `udevadm trigger --dry-run` for the installer's two triggers, also in
  Ubuntu 20.04, Ubuntu 22.04 and Debian 12 images (systemd 245, 249, 252);
  plus the boot unit: `systemd-analyze verify`, its trigger is the
  installer's, and its wait against a fake `usbguard`.
The Plasma parts (widget install, tray script) can't run headless in a
container; they are covered by a mock `plasmashell`/`kpackagetool6` on PATH
that records calls, and verified for real on a Plasma desktop as the last
step (§12 manual checklist). Every run there is like a text console (no
`DISPLAY`, no `WAYLAND_DISPLAY`): the mock `plasmashell --version` aborts
there as the real one does, and the mock desktop's Plasma version comes from
a stand-in of the family's package tool reporting the Plasma package; the
dryrun scenario also covers no package (the minimal platform), no minimal
platform plugin with and without a display, and Plasma 5. An interrupted
`run.sh` stops its family jobs and removes its containers. kded is a mock
`busctl` there (it refuses a kded call that could start a kded); `make
kded-it` (`tests/kded/`) runs the
real kded and plasma-workspace in a rootless container with no network, no
mounts and a private bus without service directories: the bug reproduced
(the module only unloaded comes back after a `.desktop` change), the fix
(kded's autoload setting off holds through kded's rescan and a restart, and
lands in `kded5rc`), `KdeNotices.qml` and the settings page through the real
`org.kde.plasma.workspace.dbus`, step 7 and its undo with kded on and off
the session bus, and install.sh on a text console (no display, no Qt
platform) finding Plasma by its package.

## 14. Defaults chosen during design (open to change)

1. Names: daemon `usb-sentinel`, bus name `io.github.usbsentinel.Sentinel`, plasmoid `io.github.usbsentinel.tray` (neutral project namespace, not tied to a personal account).
2. UI language English.
3. Notifications default `auto` (only when the widget isn't in the tray).
4. Whole-device rule = vendor id + serial + name, any mode except HID.
5. Startup prompts don't auto-open the popup.
6. `grace` 4 s, `modeMemory` 60 s, queue limit 4, password timeout 5 min.
7. Network-capable modes get an info-level "can route traffic" note.
8. godbus pinned at the cached v5.1.0 and vendored.
9. Device-mode history persisted (needed by the chosen design's mode table and
   "set a mode without plugging in"); activity log kept in memory only.
10. Undo window 60 s; every undo step asks for the password.
11. Custom icon set from the design replaces Breeze icons inside the popup.
12. 100 % statement coverage everywhere except `func main`; standard library
    only in tests; perf/idle thresholds as listed in §12.

## 15. Optional, user's choice at install time

- KDE's own "USB Device Detected" notice (kded `devicenotifications`) is
  turned off on the first install, in kded's own setting (§13.1 step 7);
  `install.sh --keep-kde-usb-notice` leaves it as KDE has it, and a re-run
  never changes it. Afterwards the widget's
  "Device connected notices" setting and System Settings > Background
  Services switch the same setting (§10).
- Keeping blocked USB devices out of desktop device lists (the udev rule and
  boot unit of §13.1 step 6) is on by default; `install.sh --no-hide-blocked`
  leaves them out, or removes them.

## 16. Left to the implementation

Go type and function names; log format and levels (journald via stderr);
Makefile details; exact JSON field names if this doc is updated alongside;
which systemd sandbox options survive in a user unit; mapping of USBGuard /
polkit error names to messages (verified against real errors).
