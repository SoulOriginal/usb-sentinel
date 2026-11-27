#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# install.sh - install, verify and uninstall usb-sentinel (design §13.1).
#
# Takes a desktop system with none of the pieces installed to a working,
# verified setup: packages, USBGuard policy and daemon settings, the
# usb-sentinel daemon as a user service, the Plasma tray widget, a udev rule
# (and a boot unit) that keeps blocked USB devices out of desktop device
# lists, and (on the first install) KDE's own "USB Device Detected" notice
# turned off in KDE's own setting (--keep-kde-usb-notice leaves it). On a system
# whose USBGuard is already configured it leaves USBGuard's policy and
# configuration untouched.
#
# Run it as your normal user; it uses sudo for the system parts only. Every
# system file it changes is first backed up as <file>.usb-sentinel.bak-<time>,
# every change is printed and appended to the install log
# ${XDG_STATE_HOME:-~/.local/state}/usb-sentinel/install.log, and running it
# again changes nothing.
#
# The test-only options (--test-assets, --test-policy, --test-input-devices)
# exist for tests/installer/ and are printed as such whenever they are used;
# nothing in the environment changes what gets installed.
set -euo pipefail

if [[ -z ${BASH_VERSINFO[0]:-} || ${BASH_VERSINFO[0]} -lt 4 ]]; then
    echo "install.sh: bash 4 or newer is required" >&2
    exit 1
fi

# --- names: one definition each, keep in sync with internal/api/names.go and
# --- widget/contents/code/names.js -----------------------------------------
readonly BIN_NAME="usb-sentinel"
readonly UNIT_NAME="usb-sentinel.service"
readonly PLASMOID_ID="io.github.usbsentinel.tray"
readonly BUS_NAME="io.github.usbsentinel.Sentinel"
readonly OBJECT_PATH="/io/github/usbsentinel/Sentinel"
readonly API_INTERFACE="io.github.usbsentinel.Sentinel1"

# --- where things go -----------------------------------------------------------
readonly BIN_PATH="/usr/local/bin/$BIN_NAME"
readonly UNIT_DIR="/usr/local/lib/systemd/user"
readonly UNIT_PATH="$UNIT_DIR/$UNIT_NAME"
readonly USBGUARD_DIR="/etc/usbguard"
readonly RULES_FILE="$USBGUARD_DIR/rules.conf"
readonly DAEMON_CONF="$USBGUARD_DIR/usbguard-daemon.conf"
readonly USBGUARD_UNITS=(usbguard.service usbguard-dbus.service)
# The udev rule that keeps USB devices USBGuard blocks out of desktop device
# lists (packaging/udev), and the two udevadm trigger calls around it: after
# installing, the devices blocked right now (interfaces have an authorized
# attribute too, hence DEVTYPE); after removing, the devices it marked.
readonly UDEV_RULES_DIR="/etc/udev/rules.d"
readonly UDEV_RULE_NAME="99-usb-sentinel-hide-blocked.rules"
readonly UDEV_RULE_PATH="$UDEV_RULES_DIR/$UDEV_RULE_NAME"
readonly UDEV_TRIGGER_BLOCKED=(--action=change --subsystem-match=usb --property-match=DEVTYPE=usb_device --attr-match=authorized=0)
readonly UDEV_TRIGGER_HIDDEN=(--action=change --subsystem-match=usb --property-match=USB_SENTINEL_HIDDEN=1)
# The system unit that runs UDEV_TRIGGER_BLOCKED after every start of
# usbguard.service (packaging/systemd), for the devices USBGuard blocks at its
# start-up without an event (all but those that declare remote wakeup on
# Linux 5.9 and newer; docs/design.md section 3).
readonly HIDE_UNIT_NAME="usb-sentinel-hide-blocked.service"
readonly HIDE_UNIT_PATH="/etc/systemd/system/$HIDE_UNIT_NAME"
readonly HIDE_UNIT_WANTS_DIR="/etc/systemd/system/usbguard.service.wants"
# Root-owned record of system changes; --uninstall trusts only this file, never
# the user-writable install log.
readonly MANIFEST_DIR="/var/lib/usb-sentinel"
readonly MANIFEST="$MANIFEST_DIR/installed"
readonly BACKUP_TAG="usb-sentinel.bak"
# The only system paths install.sh ever records, backs up, restores or removes.
readonly MANAGED_FILES=("$BIN_PATH" "$UNIT_PATH" "$RULES_FILE" "$DAEMON_CONF" "$UDEV_RULE_PATH" "$HIDE_UNIT_PATH")
readonly MANAGED_DIRS=("$UNIT_DIR" /usr/local/lib/systemd /usr/local/lib /usr/local/bin)
# The three USBGuard daemon settings usb-sentinel relies on.
readonly CONF_KEYS=(ImplicitPolicyTarget PresentDevicePolicy InsertedDevicePolicy)
readonly CONF_VALUES=(block apply-policy apply-policy)
# KDE's own "USB Device Detected" notice: kded's devicenotifications module,
# on while kded's autoload setting for it is (System Settings > Background
# Services). Changed through kded's D-Bus API while kded runs, else in the
# file kded reads it from.
readonly KDED_SERVICE="org.kde.kded6"
readonly KDED_OBJECT="/kded"
readonly KDED_INTERFACE="org.kde.kded6"
readonly KDED_MODULE="devicenotifications"
readonly KDED_GROUP="Module-$KDED_MODULE"
# KF6's kded keeps its settings under the KF5 name (a UTF-16 string in the
# kded6 binary, checked at run time: kded_rc_check); never kded6rc.
readonly KDED_RC_NAME="kded5rc"

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
readonly SCRIPT_DIR
STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/usb-sentinel"
[[ $STATE_DIR == /* ]] || STATE_DIR="$HOME/.local/state/usb-sentinel"
readonly STATE_DIR
readonly LOG_FILE="$STATE_DIR/install.log"
# The module's autoload setting as it was before install.sh turned it off.
readonly KDE_NOTICE_STATE="$STATE_DIR/kde-usb-notice"
# What install.sh before 2026-11 wrote with --disable-kde-usb-notice: the
# setting in kded6rc, a file kded doesn't read, and what was there before.
readonly OLD_KDED_STATE="$STATE_DIR/kded-devicenotifications"
DIRS_STATE="$STATE_DIR/created-dirs"
readonly DIRS_STATE
readonly CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}"
readonly KDED_RC="$CONFIG_DIR/$KDED_RC_NAME"
readonly OLD_KDED_RC="$CONFIG_DIR/kded6rc"
readonly WIDGET_DEST="${XDG_DATA_HOME:-$HOME/.local/share}/plasma/plasmoids/$PLASMOID_ID"
# The widget draws its tray icons itself from widget/contents/icons/, so
# nothing is installed into the icon theme. Older versions copied them as
# usbguard-<state>-symbolic.svg into the user's hicolor theme; those copies
# are removed on --uninstall and on a new install.
readonly ICON_ROOT="${XDG_DATA_HOME:-$HOME/.local/share}/icons/hicolor"
readonly ICON_DIR="$ICON_ROOT/scalable/status"
readonly ICON_STATES=(idle active attention)
STAMP=$(date +%Y%m%d-%H%M%S)
readonly STAMP

# sbin directories for usbguard tools on distributions that keep them there.
for dir in /usr/local/sbin /usr/sbin /sbin; do
    [[ :$PATH: == *":$dir:"* ]] || PATH="$PATH:$dir"
done
unset dir

# --- options and run state -----------------------------------------------------
ASSUME_YES=0
DEV=0
DRY_RUN=0
NO_START=0
NO_USBGUARD_SETUP=0
KEEP_KDE_NOTICE=0
DISABLE_KDE_NOTICE=0 # the deprecated --disable-kde-usb-notice: the default now
NO_HIDE_BLOCKED=0
UNINSTALL=0
RESTORE_USBGUARD=0
BINARY_ARG=""
TEST_ASSETS=""
TEST_POLICY=""
INPUT_DEVICES=/proc/bus/input/devices
ARGS_TEXT=""

FAMILY=""
DISTRO=""
PLASMA=0
PLASMA_VERSION=""
PLASMA_VERSION_FROM=""
CHANGES=0
LOG_STARTED=0
STEP_CONFIRMED=0
VERIFY_FAILED=0
EXPLAINED=0 # set by every deliberate non-zero exit; anything else gets a note
TMP=""
BIN_SRC=""
UNIT_SRC=""
WIDGET_SRC=""
UDEV_RULE_SRC=""
HIDE_UNIT_SRC=""
BUILD=0
BIN_CHANGED=0
UNIT_CHANGED=0
USBGUARD_PLANNED=0 # --dry-run: a USBGuard package would be installed first
CONF_STATE=""      # usbguard-daemon.conf: present | missing | unreadable (--dry-run)

usage() {
    cat <<EOF
Usage: ./install.sh [options]

Installs usb-sentinel for the current user: packages, USBGuard setup, the
daemon as a user service, the Plasma tray widget, then verifies the result.
Run it as your normal user; it uses sudo for the system parts only.

  --yes                     no questions (every change is still printed)
  --dev                     symlink the widget to this checkout
  --dry-run                 print the plan, change nothing (never uses sudo)
  --no-start                install and enable, don't start (images, containers)
  --no-usbguard-setup       never touch USBGuard's own configuration
  --keep-kde-usb-notice     leave KDE's own "USB Device Detected" notice as KDE
                            has it (by default the first install turns it
                            off, in KDE's own setting; a re-run never changes
                            it)
  --disable-kde-usb-notice  deprecated: turning it off is the default now
  --no-hide-blocked         don't install the udev rule (and its boot unit)
                            that keeps USB devices USBGuard blocks out of
                            desktop device lists; remove them if an earlier
                            run installed them
  --binary PATH             install this prebuilt binary instead of building
  --uninstall               remove the user service, unit, binary, udev rule
                            and widget
  --restore-usbguard        with --uninstall: restore the USBGuard files this
                            installer backed up and disable what it enabled
  -h, --help                show this help

Test-only (tests/installer; printed as such when used):
  --test-assets DIR         units from DIR/packaging/systemd, udev rule from
                            DIR/packaging/udev, widget from DIR/widget, binary
                            DIR/bin/usb-sentinel (unless --binary) instead of
                            this checkout
  --test-policy FILE        use FILE instead of "usbguard generate-policy"
  --test-input-devices FILE read FILE instead of /proc/bus/input/devices

Install log: ${XDG_STATE_HOME:-~/.local/state}/usb-sentinel/install.log
EOF
}

# --- output --------------------------------------------------------------------
step() {
    STEP_CONFIRMED=0
    printf '\n==> %s\n' "$*"
}
info() { printf '    %s\n' "$*"; }
warn() { printf '  ! %s\n' "$*"; }
die() {
    EXPLAINED=1
    printf 'install.sh: error: %s\n' "$*" >&2
    exit 1
}
usage_error() {
    EXPLAINED=1
    printf 'install.sh: %s\n\n' "$*" >&2
    usage >&2
    exit 2
}

timestamp() { date +%Y-%m-%dT%H:%M:%S%z; }

log_line() { # TEXT: appends to the install log, starting this run's section
    if ((!LOG_STARTED)); then
        (umask 077 && mkdir -p -- "$STATE_DIR")
        printf '\n# %s install.sh%s (user %s)\n' "$(timestamp)" "$ARGS_TEXT" "$(id -un)" >>"$LOG_FILE"
        LOG_STARTED=1
    fi
    printf '%s %s\n' "$(timestamp)" "$1" >>"$LOG_FILE"
}

# A change just made: printed, counted and logged.
changed() {
    CHANGES=$((CHANGES + 1))
    printf '  + %s\n' "$1"
    log_line "$1"
}

# A change --dry-run would make.
planned() { printf '  ~ would %s\n' "$1"; }

# Asks once per step before its first system change. --yes answers yes; with
# no terminal and no --yes the run stops here, before any change.
confirm() { # QUESTION
    local answer=""
    if ((DRY_RUN)); then
        info "would ask: $1"
        return 0
    fi
    if ((ASSUME_YES)); then
        info "$1 yes (--yes)"
        return 0
    fi
    if ! (: </dev/tty) 2>/dev/null; then
        die "a question needs an answer but there is no terminal: $1
       Re-run with --yes to accept every step (each change is still printed and logged)."
    fi
    printf '  ? %s [y/N] ' "$1" >/dev/tty
    IFS= read -r answer </dev/tty || answer=""
    [[ $answer == [Yy] || $answer == [Yy][Ee][Ss] ]]
}

confirm_step() { # QUESTION: confirm() at most once per step
    ((STEP_CONFIRMED)) && return 0
    confirm "$1" || return 1
    STEP_CONFIRMED=1
}

# --- small helpers -------------------------------------------------------------
have() { command -v "$1" >/dev/null 2>&1; }

version_ge() { # A B: A >= B for dotted versions
    [[ $(printf '%s\n%s\n' "$2" "$1" | sort -V | head -n 1) == "$2" ]]
}

sha_of() { sha256sum <"$1" | cut -d ' ' -f 1; }

contains() { # NEEDLE ITEMS...
    local needle=$1 item
    shift
    for item in "$@"; do [[ $item == "$needle" ]] && return 0; done
    return 1
}

# Device strings (from USBGuard rules) only ever reach the terminal through
# this: printable ASCII, nothing else. USBGuard already writes other bytes as
# \xHH escapes; anything that slipped through is dropped here.
printable() { printf '%s' "$1" | LC_ALL=C tr -cd '\040-\176'; }

# EXIT trap: removes the temporary directory and makes sure no run ends with a
# non-zero status and no explanation (set -e stops at the first failing
# command, whose own message, if any, is above).
cleanup() {
    local rc=$?
    if ((rc != 0 && !EXPLAINED)); then
        printf 'install.sh: error: stopped because a command failed (exit %d), see its message above.\n' "$rc" >&2
        if ((LOG_STARTED)); then
            printf 'install.sh: the changes made before that are listed in %s\n' "$LOG_FILE" >&2
        fi
    fi
    if [[ -n $TMP && -d $TMP ]]; then
        chmod -R u+w -- "$TMP" 2>/dev/null || true
        rm -rf -- "$TMP"
    fi
}

# --- privileged helpers (never used by --dry-run) -----------------------------
root() {
    ((!DRY_RUN)) || die "internal error: sudo requested during --dry-run: $*"
    sudo -- "$@"
}

fix_label() { # PATH...: SELinux contexts for files created under /etc and /usr/local
    if have selinuxenabled && selinuxenabled 2>/dev/null && have restorecon; then
        root restorecon -- "$@" || true
    fi
}

manifest_trusted() {
    [[ -f $MANIFEST && ! -L $MANIFEST ]] || return 1
    [[ $(stat -c '%U %a' -- "$MANIFEST" 2>/dev/null) == "root 644" ]] || return 1
    [[ $(stat -c '%U' -- "$MANIFEST_DIR" 2>/dev/null) == root ]]
}

manifest_lines() { # prints the manifest, or nothing; dies if it can't be trusted
    [[ -e $MANIFEST ]] || return 0
    manifest_trusted || die "$MANIFEST is not a root-owned 0644 file: refusing to use it"
    cat -- "$MANIFEST"
}

# Any record about USBGuard: an enabled unit, or a file under /etc/usbguard
# (only files with "files").
manifest_has_usbguard() { # [files]
    local kind path rest
    while read -r kind path rest; do
        [[ $kind == enabled && ${1:-} != files ]] && return 0
        [[ $kind != enabled && $path == "$USBGUARD_DIR"/* ]] && return 0
    done < <(manifest_lines)
    return 1
}

manifest_has_path() { # PATH: any record about PATH
    local kind path rest
    while read -r kind path rest; do
        [[ $path == "$1" ]] && return 0
    done < <(manifest_lines)
    return 1
}

# Records a system change before it is made, so an interrupted run still
# leaves an accurate record for --uninstall.
manifest_add() { # KIND PATH [BACKUP]
    local line="$1 $2${3:+ $3}" lines
    lines=$(manifest_lines)
    if [[ -n $lines ]] && grep -qxF -- "$line" <<<"$lines"; then
        return 0
    fi
    if [[ ! -d $MANIFEST_DIR ]]; then
        root install -d -m 0755 -o root -g root -- "$MANIFEST_DIR"
        fix_label "$MANIFEST_DIR"
    fi
    local created=0
    [[ -e $MANIFEST ]] || created=1
    printf '%s\n' "$line" | root tee -a -- "$MANIFEST" >/dev/null
    root chmod 0644 -- "$MANIFEST"
    root chown root:root -- "$MANIFEST"
    if ((created)); then
        changed "create $MANIFEST (root-owned record of the system changes, used by --uninstall)"
    fi
}

valid_sha() { [[ $1 =~ ^[0-9a-f]{64}$ ]]; }

# Every manifest line must be one install.sh writes, about the fixed paths and
# units it manages; anything else means the file was tampered with.
manifest_validate() {
    local kind path extra n=0
    [[ -e $MANIFEST ]] || return 0
    manifest_trusted || die "$MANIFEST is not a root-owned 0644 file: refusing to use it"
    while read -r kind path extra; do
        n=$((n + 1))
        case $kind in
        created) contains "$path" "${MANAGED_FILES[@]}" && [[ -z $extra ]] && continue ;;
        backup) contains "$path" "${MANAGED_FILES[@]}" && valid_backup "$path" "$extra" && continue ;;
        wrote) contains "$path" "$RULES_FILE" "$DAEMON_CONF" && valid_sha "$extra" && continue ;;
        enabled) contains "$path" "${USBGUARD_UNITS[@]}" && [[ -z $extra ]] && continue ;;
        dir) contains "$path" "${MANAGED_DIRS[@]}" && [[ -z $extra ]] && continue ;;
        "") [[ -z $path ]] && continue ;;
        esac
        die "$MANIFEST line $n is not one install.sh writes ($(printable "$kind $path $extra")): refusing to use it"
    done <"$MANIFEST"
}

ensure_root_dir() { # DIR: creates missing managed directories, recorded
    local dir=$1
    [[ -d $dir ]] && return 0
    contains "$dir" "${MANAGED_DIRS[@]}" || die "internal error: unmanaged directory $dir"
    ensure_root_dir "$(dirname -- "$dir")"
    manifest_add dir "$dir"
    root install -d -m 0755 -o root -g root -- "$dir"
    fix_label "$dir"
    changed "create directory $dir"
}

# Copies a file next to itself as <file>.usb-sentinel.bak-<time>, keeping
# mode, owner, times and SELinux context, and records the backup.
backup_root_file() { # PATH
    local backup="$1.$BACKUP_TAG-$STAMP" n=1
    while root test -e "$backup"; do
        backup="$1.$BACKUP_TAG-$STAMP-$n"
        n=$((n + 1))
    done
    manifest_add backup "$1" "$backup"
    root cp -a -- "$1" "$backup"
    changed "back up $1 to $backup"
}

temp_name() { printf '%s/.%s.usb-sentinel-new' "$(dirname -- "$1")" "$(basename -- "$1")"; }

# Removes what an interrupted put_root_file left next to these files.
remove_stale_temps() { # PATH...
    local f t
    for f in "$@"; do
        t=$(temp_name "$f")
        if [[ -e $t ]] || { [[ $f == "$USBGUARD_DIR"/* ]] && root test -e "$t"; }; then
            root rm -f -- "$t"
            changed "remove $t (left over from an interrupted run)"
        fi
    done
}

# Replaces DEST with SRC atomically (temp file in the same directory + rename).
put_root_file() { # SRC DEST MODE
    local tmpdest
    tmpdest=$(temp_name "$2")
    root install -m "$3" -o root -g root -- "$1" "$tmpdest"
    root mv -f -- "$tmpdest" "$2"
    fix_label "$2"
}

# Installs SRC as DEST unless it is already identical. A file at DEST that
# install.sh doesn't know about is backed up first; returns 1 if nothing changed.
install_root_file() { # SRC DEST MODE QUESTION
    local src=$1 dest=$2 mode=$3
    if [[ -f $dest && -r $dest ]] && [[ $(sha_of "$src") == $(sha_of "$dest") ]] &&
        [[ $(stat -c '%a %U:%G' -- "$dest") == "${mode#0} root:root" ]]; then
        info "up to date: $dest"
        return 1
    fi
    if ((DRY_RUN)); then
        planned "install $dest (mode $mode, root)"
        return 0
    fi
    confirm_step "$4" || die "declined: nothing was installed in this step"
    ensure_root_dir "$(dirname -- "$dest")"
    if [[ -e $dest ]]; then
        manifest_has_path "$dest" || backup_root_file "$dest"
    else
        manifest_add created "$dest"
    fi
    put_root_file "$src" "$dest" "$mode"
    changed "install $dest"
}

# Remembers which directories from $HOME down to DIR don't exist yet, so that
# --uninstall can remove them again if they are empty then.
remember_new_dirs() { # DIR
    ((DRY_RUN)) && return 0
    local dir=$1 d
    local -a missing=()
    while [[ $dir == "$HOME"/* && ! -d $dir ]]; do
        missing=("$dir" "${missing[@]}")
        dir=$(dirname -- "$dir")
    done
    ((${#missing[@]})) || return 0
    (umask 077 && mkdir -p -- "$STATE_DIR")
    for d in "${missing[@]}"; do
        grep -qxF -- "$d" "$DIRS_STATE" 2>/dev/null || printf '%s\n' "$d" >>"$DIRS_STATE"
    done
}

remove_created_user_dirs() {
    [[ -f $DIRS_STATE ]] || return 0
    local d
    local -a dirs=()
    mapfile -t dirs < <(LC_ALL=C sort -r -- "$DIRS_STATE")
    for d in "${dirs[@]}"; do
        [[ $d == "$HOME"/* && -d $d && ! -L $d ]] || continue
        if ((DRY_RUN)); then
            planned "remove directory $d if empty"
        elif rmdir -- "$d" 2>/dev/null; then
            changed "remove empty directory $d"
        fi
    done
    ((DRY_RUN)) || rm -f -- "$DIRS_STATE"
}

# --- systemd helpers -------------------------------------------------------------
unit_file_state() { # UNIT: enabled, disabled, masked, static, not-found, ...
    local state=""
    state=$(systemctl is-enabled "$1" 2>/dev/null) || true
    [[ -n $state ]] || state=$(systemctl --root=/ is-enabled "$1" 2>/dev/null) || true
    printf '%s' "${state:-not-found}"
}

user_manager_reachable() { systemctl --user show-environment >/dev/null 2>&1; }

user_unit_state() {
    local state=""
    if user_manager_reachable; then
        state=$(systemctl --user is-enabled "$UNIT_NAME" 2>/dev/null) || true
    fi
    [[ -n $state ]] || state=$(systemctl --user --root=/ is-enabled "$UNIT_NAME" 2>/dev/null) || true
    printf '%s' "${state:-not-found}"
}

# --- distribution families ---------------------------------------------------------
os_release_value() { # KEY
    local file=/etc/os-release line value
    [[ -r $file ]] || file=/usr/lib/os-release
    [[ -r $file ]] || return 0
    while IFS= read -r line || [[ -n $line ]]; do
        if [[ $line == "$1="* ]]; then
            value=${line#*=}
            value=${value#[\"\']}
            value=${value%[\"\']}
            printf '%s' "$value"
            return 0
        fi
    done <"$file"
}

detect_family() {
    local id like
    id=$(os_release_value ID)
    like=$(os_release_value ID_LIKE)
    DISTRO=$(os_release_value PRETTY_NAME)
    DISTRO=$(printable "${DISTRO:-$id}")
    case " $id " in
    " arch " | " manjaro " | " endeavouros " | " garuda " | " cachyos ") FAMILY=arch ;;
    " fedora ") FAMILY=fedora ;;
    " opensuse-tumbleweed " | " opensuse-leap " | " opensuse-slowroll " | " opensuse " | " sles ") FAMILY=suse ;;
    " debian " | " ubuntu ") FAMILY=debian ;;
    *)
        case " $like " in
        *" arch "*) FAMILY=arch ;;
        *" fedora "* | *" rhel "*) FAMILY=fedora ;;
        *" suse "* | *" opensuse "*) FAMILY=suse ;;
        *" debian "* | *" ubuntu "*) FAMILY=debian ;;
        *) die "unsupported distribution '${id:-unknown}': supported are the Arch, Debian/Ubuntu, Fedora and openSUSE families" ;;
        esac
        ;;
    esac
}

# Package names per family, confirmed in the container matrix (tests/installer).
PKG_USBGUARD=()
PKG_POLKIT=""
PKG_AGENT=""
PKG_GO=""
PKG_TOOL=""
# The package with plasmashell, which tells Plasma's version without a
# display (detect_plasma); openSUSE names Plasma 6 and 5 apart.
PKG_PLASMA=()
family_packages() {
    case $FAMILY in
    arch) PKG_USBGUARD=(usbguard) PKG_POLKIT=polkit PKG_AGENT=polkit-kde-agent PKG_GO=go PKG_TOOL=pacman ;;
    debian) PKG_USBGUARD=(usbguard) PKG_POLKIT=polkitd PKG_AGENT=polkit-kde-agent-1 PKG_GO=golang-go PKG_TOOL=apt-get ;;
    fedora) PKG_USBGUARD=(usbguard usbguard-dbus) PKG_POLKIT=polkit PKG_AGENT=polkit-kde PKG_GO=golang PKG_TOOL=dnf ;;
    suse) PKG_USBGUARD=(usbguard usbguard-tools) PKG_POLKIT=polkit PKG_AGENT=polkit-kde-agent-6 PKG_GO=go PKG_TOOL=zypper ;;
    esac
    case $FAMILY in
    suse) PKG_PLASMA=(plasma6-workspace plasma5-workspace) ;;
    *) PKG_PLASMA=(plasma-workspace) ;;
    esac
}

pkg_installed() { # NAME
    case $FAMILY in
    arch) pacman -T "$1" >/dev/null 2>&1 ;;
    debian) [[ $(dpkg-query -W -f='${db:Status-Abbrev}' "$1" 2>/dev/null) == ii* ]] ;;
    fedora | suse) rpm -q --whatprovides "$1" >/dev/null 2>&1 ;;
    esac
}

# The version of the installed package NAME, without epoch and release
# ("4:6.3.6-2" -> 6.3.6); nothing when it isn't installed.
pkg_version() { # NAME
    local v=""
    case $FAMILY in
    arch)
        v=$(pacman -Q "$1" 2>/dev/null) || v=""
        v=${v#* }
        ;;
    debian)
        v=$(dpkg-query -W -f='${db:Status-Abbrev}|${Version}' "$1" 2>/dev/null) || v=""
        if [[ $v == ii*'|'* ]]; then v=${v#*|}; else v=""; fi
        ;;
    fedora | suse)
        v=$(rpm -q --qf '%{VERSION}\n' "$1" 2>/dev/null) || v=""
        v=${v%%$'\n'*}
        ;;
    esac
    v=${v#*:}
    [[ $v =~ ^([0-9]+(\.[0-9]+)+) ]] && printf '%s' "${BASH_REMATCH[1]}"
    return 0
}

# Another program holding the package manager's lock (automatic updates
# right after boot, a software centre): pacman, zypper and apt's lists lock
# fail at once with these messages; apt waits for dpkg's own lock (below).
pkg_busy() { # OUTPUT-FILE
    grep -qiE 'could not get lock|unable to lock database|system management is locked|another transaction is in progress' "$1"
}
pkg_busy_die() {
    die "$PKG_TOOL is busy: another program holds its lock (automatic updates right after boot, or a software centre). Wait until it is done, then run install.sh again; nothing was installed"
}

pkg_install() { # NAMES...
    local out=$TMP/pkg.out rc=0
    case $FAMILY in
    arch)
        # Never -Sy: a partial upgrade isn't supported on Arch.
        root pacman -S --needed --noconfirm "$@" 2>&1 | tee "$out" || rc=$?
        if ((rc)) && grep -qE '404|failed retrieving file|target not found|database file for .* does not exist' "$out"; then
            die "pacman couldn't get $* from its package database, which looks out of date: run \`sudo pacman -Syu\` first, then install.sh again (install.sh never runs pacman -Sy itself: partial upgrades aren't supported on Arch)"
        fi
        ;;
    debian)
        # A failed update (a broken third-party repository) doesn't stop the
        # install, a busy one does. DPkg::Lock::Timeout: apt (1.9.11 and newer)
        # waits up to 5 minutes for dpkg's lock instead of failing at once.
        root env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 update -q 2>&1 | tee "$out" || true
        pkg_busy "$out" && pkg_busy_die
        root env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 install -y -q "$@" 2>&1 | tee "$out" || rc=$?
        ;;
    fedora) root dnf install -y "$@" 2>&1 | tee "$out" || rc=$? ;;
    suse) root zypper --non-interactive install "$@" 2>&1 | tee "$out" || rc=$? ;;
    esac
    if ((rc)) && pkg_busy "$out"; then pkg_busy_die; fi
    return "$rc"
}

usbguard_installed() {
    local p
    for p in "${PKG_USBGUARD[@]}"; do pkg_installed "$p" || return 1; done
}

polkit_agent_present() {
    local f
    for f in /usr/lib/polkit-kde-authentication-agent-1 /usr/libexec/polkit-kde-authentication-agent-1 \
        /usr/libexec/kf6/polkit-kde-authentication-agent-1 /usr/lib/*/libexec/polkit-kde-authentication-agent-1 \
        /usr/lib/polkit-gnome/polkit-gnome-authentication-agent-1 /usr/libexec/polkit-gnome-authentication-agent-1 \
        /usr/lib/mate-polkit/polkit-mate-authentication-agent-1 /usr/libexec/polkit-mate-authentication-agent-1 \
        /usr/lib/xfce-polkit/xfce-polkit /usr/libexec/xfce-polkit /usr/libexec/hyprpolkitagent; do
        [[ -x $f ]] && return 0
    done
    for f in lxpolkit lxqt-policykit-agent hyprpolkitagent gnome-shell cinnamon; do
        have "$f" && return 0
    done
    return 1
}

# --- 1. preflight ------------------------------------------------------------------
# Plasma's version, also on a text console or over SSH: plasmashell
# --version needs a display (Plasma 6.7.5 aborts without DISPLAY and
# WAYLAND_DISPLAY, and crashes on Qt's offscreen platform), so the package
# that has plasmashell comes first. Then plasmashell itself on Qt's minimal
# platform, which needs none, and on the session's display only if there is
# one. PLASMA_VERSION stays "" when none of them answers.
detect_plasma() {
    local out="" p v
    PLASMA=0 PLASMA_VERSION="" PLASMA_VERSION_FROM=""
    have plasmashell || return 0
    for p in "${PKG_PLASMA[@]}"; do
        v=$(pkg_version "$p")
        if [[ -n $v ]]; then
            PLASMA_VERSION=$v PLASMA_VERSION_FROM="package $p"
            break
        fi
    done
    if [[ -z $PLASMA_VERSION ]]; then
        out=$(QT_QPA_PLATFORM=minimal plasmashell --version 2>/dev/null | grep -m 1 -i plasmashell) || out=""
        if [[ -z $out && -n ${DISPLAY:-}${WAYLAND_DISPLAY:-} ]]; then
            out=$(plasmashell --version 2>/dev/null | grep -m 1 -i plasmashell) || out=""
        fi
        if [[ $out =~ ([0-9]+(\.[0-9]+)+) ]]; then
            PLASMA_VERSION=${BASH_REMATCH[1]} PLASMA_VERSION_FROM="plasmashell --version"
        fi
    fi
    if [[ $PLASMA_VERSION =~ ^([0-9]+) ]] && ((BASH_REMATCH[1] >= 6)); then PLASMA=1; fi
    return 0
}

resolve_sources() {
    local assets=$SCRIPT_DIR
    if [[ -n $TEST_ASSETS ]]; then
        assets=$(cd -- "$TEST_ASSETS" 2>/dev/null && pwd) || die "--test-assets $TEST_ASSETS: no such directory"
        warn "test-only option: --test-assets $assets"
    fi
    UNIT_SRC=$assets/packaging/systemd/$UNIT_NAME
    WIDGET_SRC=$assets/widget
    UDEV_RULE_SRC=$assets/packaging/udev/$UDEV_RULE_NAME
    HIDE_UNIT_SRC=$assets/packaging/systemd/$HIDE_UNIT_NAME
    if [[ -n $BINARY_ARG ]]; then
        [[ -f $BINARY_ARG && -x $BINARY_ARG ]] || die "--binary $BINARY_ARG: not an executable file"
        BIN_SRC=$(cd -- "$(dirname -- "$BINARY_ARG")" && pwd)/$(basename -- "$BINARY_ARG")
        BUILD=0
    elif [[ -n $TEST_ASSETS && -x $assets/bin/$BIN_NAME ]]; then
        BIN_SRC=$assets/bin/$BIN_NAME
        BUILD=0
    else
        [[ -f $SCRIPT_DIR/go.mod && -d $SCRIPT_DIR/cmd/$BIN_NAME ]] ||
            die "no Go sources (go.mod, cmd/$BIN_NAME) next to install.sh: run it from a source checkout or pass --binary PATH"
        BUILD=1
    fi
    [[ -f $UNIT_SRC ]] || die "user unit missing: $UNIT_SRC"
    ((NO_HIDE_BLOCKED)) || [[ -f $UDEV_RULE_SRC ]] || die "udev rule missing: $UDEV_RULE_SRC (--no-hide-blocked installs without it)"
    ((NO_HIDE_BLOCKED)) || [[ -f $HIDE_UNIT_SRC ]] || die "system unit missing: $HIDE_UNIT_SRC (--no-hide-blocked installs without it)"
    if ((PLASMA)); then
        [[ -f $WIDGET_SRC/metadata.json ]] || die "widget package missing: $WIDGET_SRC/metadata.json"
        grep -qF "\"$PLASMOID_ID\"" "$WIDGET_SRC/metadata.json" ||
            die "$WIDGET_SRC/metadata.json does not declare the id $PLASMOID_ID"
        local state
        for state in "${ICON_STATES[@]}"; do
            [[ -f $WIDGET_SRC/contents/icons/usbguard-$state.svg ]] ||
                die "tray icon missing: $WIDGET_SRC/contents/icons/usbguard-$state.svg"
        done
    fi
}

preflight() {
    step "Preflight"
    detect_family
    family_packages
    info "distribution: $DISTRO ($FAMILY family, packages via $PKG_TOOL)"
    if [[ -d /run/systemd/system ]]; then
        info "systemd: running as PID 1"
    elif ((DRY_RUN || NO_START)); then
        warn "systemd is not running as PID 1: services are enabled but not started"
        NO_START=1
    else
        die "systemd is not running as PID 1: use --no-start (or --dry-run)"
    fi
    if ((!DRY_RUN)) && ! have sudo; then
        die "sudo is required for the system parts (packages, /etc/usbguard, /usr/local)"
    fi
    detect_plasma
    if ((PLASMA)); then
        info "Plasma: $PLASMA_VERSION ($PLASMA_VERSION_FROM)"
    elif [[ -n $PLASMA_VERSION ]]; then
        info "Plasma $PLASMA_VERSION is older than 6: the widget is skipped, notifications still work"
    elif have plasmashell; then
        local where="without a display"
        [[ -z ${DISPLAY:-}${WAYLAND_DISPLAY:-} ]] || where="on this display"
        warn "plasmashell is here, but its version is unknown: no ${PKG_PLASMA[0]} package, and plasmashell --version answered nothing ($where). The widget is skipped (notifications still work); run install.sh again inside your Plasma session"
    else
        info "Plasma 6 not found: the widget is skipped, notifications still work"
    fi
    ((UNINSTALL)) || resolve_sources
    ((UNINSTALL)) || verify_udev_rule
    [[ -z $TEST_POLICY ]] || warn "test-only option: --test-policy $TEST_POLICY"
    [[ $INPUT_DEVICES == /proc/bus/input/devices ]] || warn "test-only option: --test-input-devices $INPUT_DEVICES"
    if ((DRY_RUN)); then
        info "dry run: nothing will be changed and sudo is never used"
    fi
    return 0
}

# --- 2. packages -------------------------------------------------------------------
step_packages() {
    step "Packages"
    local -a missing=()
    local p
    for p in "${PKG_USBGUARD[@]}" "$PKG_POLKIT"; do
        pkg_installed "$p" || missing+=("$p")
    done
    if ((PLASMA)); then
        pkg_installed "$PKG_AGENT" || missing+=("$PKG_AGENT")
    elif ! polkit_agent_present; then
        warn "no polkit authentication agent found: your desktop's agent is needed to approve USB changes"
    fi
    if ((BUILD)) && ! have go; then
        missing+=("$PKG_GO")
    fi
    if ((${#missing[@]} == 0)); then
        info "all present"
        return 0
    fi
    info "missing: ${missing[*]}"
    local question="Install ${missing[*]} with $PKG_TOOL (sudo)?"
    for p in "${PKG_USBGUARD[@]}"; do
        contains "$p" "${missing[@]}" && USBGUARD_PLANNED=1
    done
    if [[ $FAMILY == debian ]] && contains usbguard "${missing[@]}"; then
        warn "Debian's usbguard package, while it installs, generates its own policy from the USB devices connected right now and enables and starts usbguard and usbguard-dbus, before install.sh can show you that policy, and also with --no-usbguard-setup. Check it afterwards with: sudo usbguard list-rules"
        question="Install ${missing[*]} with $PKG_TOOL (sudo; Debian's usbguard package enables USBGuard by itself, see above)?"
    fi
    if ((DRY_RUN)); then
        planned "install packages with $PKG_TOOL: ${missing[*]}"
        return 0
    fi
    confirm "$question" || die "cannot continue without: ${missing[*]}"
    pkg_install "${missing[@]}" || die "$PKG_TOOL failed to install: ${missing[*]}"
    for p in "${missing[@]}"; do
        if [[ $p == "$PKG_GO" ]]; then
            have go || die "$p installed but no go command found"
        else
            pkg_installed "$p" || die "$p is still missing after $PKG_TOOL ran"
        fi
    done
    changed "install packages with $PKG_TOOL: ${missing[*]}"
}

# --- 3. USBGuard -------------------------------------------------------------------
trim() { # TEXT: without leading/trailing whitespace
    local value=$1
    value=${value#"${value%%[![:space:]]*}"}
    printf '%s' "${value%"${value##*[![:space:]]}"}"
}

conf_get() { # FILE KEY: value of the last active KEY= line
    local line value=""
    while IFS= read -r line || [[ -n $line ]]; do
        if [[ $line =~ ^[[:space:]]*$2[[:space:]]*=(.*)$ ]]; then
            value=$(trim "${BASH_REMATCH[1]}")
        fi
    done <"$1"
    printf '%s' "$value"
}

# Writes OUT: IN with the three keys set. Only lines of those keys whose value
# differs are rewritten (a duplicate key too); comments, order and every other
# line stay byte for byte; a missing key is appended.
conf_set_keys() { # IN OUT
    local -A want=() seen=()
    local i line key value appended=0
    for i in "${!CONF_KEYS[@]}"; do want[${CONF_KEYS[$i]}]=${CONF_VALUES[$i]}; done
    : >"$2"
    while IFS= read -r line || [[ -n $line ]]; do
        key=""
        if [[ $line =~ ^[[:space:]]*([A-Za-z]+)[[:space:]]*=(.*)$ ]]; then
            key=${BASH_REMATCH[1]}
            value=$(trim "${BASH_REMATCH[2]}")
        fi
        if [[ -n $key && -n ${want[$key]+set} ]]; then
            seen[$key]=1
            if [[ $value != "${want[$key]}" ]]; then
                printf '%s=%s\n' "$key" "${want[$key]}" >>"$2"
                continue
            fi
        fi
        printf '%s\n' "$line" >>"$2"
    done <"$1"
    for key in "${CONF_KEYS[@]}"; do
        if [[ -z ${seen[$key]+set} ]]; then
            printf '%s=%s\n' "$key" "${want[$key]}" >>"$2"
            appended=1
        fi
    done
    # keep a missing final newline missing
    if ((!appended)) && [[ -s $1 && $(tail -c 1 -- "$1" | wc -l) -eq 0 ]]; then
        truncate -s -1 -- "$2"
    fi
}

# $TMP/daemon.conf gets a copy of usbguard-daemon.conf; CONF_STATE says
# present, missing, or unreadable (--dry-run can't read a root-only file).
read_daemon_conf() {
    : >"$TMP/daemon.conf"
    if ((DRY_RUN)); then
        if [[ -r $DAEMON_CONF ]]; then
            cp -- "$DAEMON_CONF" "$TMP/daemon.conf"
            CONF_STATE=present
        elif [[ -x $USBGUARD_DIR && ! -e $DAEMON_CONF ]]; then
            CONF_STATE=missing
        else
            CONF_STATE=unreadable
        fi
    elif root test -f "$DAEMON_CONF"; then
        root cat -- "$DAEMON_CONF" >"$TMP/daemon.conf"
        CONF_STATE=present
    else
        CONF_STATE=missing
    fi
}

# yes / no / unknown: does the rule file the daemon conf names (RuleFile), or
# its RuleFolder, hold any rules?
rules_present() {
    local rule_file="" folder="" size
    [[ $CONF_STATE == unreadable ]] && { echo unknown; return 0; }
    if [[ $CONF_STATE == present ]]; then
        rule_file=$(conf_get "$TMP/daemon.conf" RuleFile)
        folder=$(conf_get "$TMP/daemon.conf" RuleFolder)
    fi
    if ((DRY_RUN)); then
        if [[ -n $rule_file ]]; then
            if size=$(stat -c %s -- "$rule_file" 2>/dev/null); then
                ((size > 0)) && { echo yes; return 0; }
            elif [[ ! -x $(dirname -- "$rule_file") ]]; then
                echo unknown
                return 0
            fi
        fi
        if [[ -n $folder ]]; then
            if [[ ! -r $folder || ! -x $folder ]]; then
                [[ -e $folder || ! -x $(dirname -- "$folder") ]] && { echo unknown; return 0; }
            elif [[ -n $(find "$folder" -maxdepth 1 -type f -size +0c -print -quit 2>/dev/null) ]]; then
                echo yes
                return 0
            fi
        fi
        echo no
        return 0
    fi
    if [[ -n $rule_file ]] && root test -s "$rule_file"; then
        echo yes
    elif [[ -n $folder ]] && [[ -n $(root find "$folder" -maxdepth 1 -type f -size +0c -print -quit 2>/dev/null) ]]; then
        echo yes
    else
        echo no
    fi
}

# Absolute path of the usbguard command, owned by one of the family's USBGuard
# packages (so neither PATH nor a stray file decides what runs as root).
usbguard_cli() {
    local f owner
    for f in /usr/bin/usbguard /usr/sbin/usbguard /bin/usbguard /sbin/usbguard; do
        [[ -x $f ]] || continue
        owner=$(pkg_owner "$f") || continue
        if contains "$owner" "${PKG_USBGUARD[@]}"; then
            printf '%s' "$f"
            return 0
        fi
    done
    return 1
}

pkg_owner() { # FILE: name of the package that owns FILE
    case $FAMILY in
    arch) pacman -Qoq -- "$1" 2>/dev/null ;;
    debian) dpkg -S "$1" 2>/dev/null | sed -n '1s/:.*//p' ;;
    fedora | suse) rpm -qf --qf '%{NAME}\n' -- "$1" 2>/dev/null | sed -n 1p ;;
    esac
}

# Writes the generated policy to FILE: as root, like the daemon sees the
# devices (--dry-run: unprivileged, for the plan only). Returns 1 only in
# --dry-run when it can't be generated yet.
generate_policy() { # FILE
    local cli
    if [[ -n $TEST_POLICY ]]; then
        warn "test-only option: --test-policy $TEST_POLICY instead of usbguard generate-policy"
        cp -- "$TEST_POLICY" "$1"
        return 0
    fi
    if ! cli=$(usbguard_cli); then
        if ((DRY_RUN)); then
            info "the usbguard command isn't installed yet: the policy is generated after the package step"
            return 1
        fi
        die "the usbguard command (generate-policy) isn't installed by ${PKG_USBGUARD[*]}"
    fi
    if ((DRY_RUN)); then
        info "the policy from the USB devices connected right now ($cli generate-policy, unprivileged for this plan; the real run uses sudo):"
        if ! "$cli" generate-policy >"$1" 2>"$TMP/generate.err"; then
            info "generate-policy failed without root: $(printable "$(head -c 300 -- "$TMP/generate.err")")"
            return 1
        fi
        return 0
    fi
    info "generating the initial policy as root ($cli generate-policy) from the USB devices connected right now:"
    root "$cli" generate-policy >"$1" 2>"$TMP/generate.err" ||
        die "usbguard generate-policy failed: $(printable "$(head -c 300 -- "$TMP/generate.err")")"
}

POLICY_RULES=0
POLICY_CONTROLLERS=0
POLICY_KEYBOARDS=0
# Counts and lists the devices of a generated policy (sanitized names only).
show_policy() { # FILE
    local line target id name kind
    POLICY_RULES=0 POLICY_CONTROLLERS=0 POLICY_KEYBOARDS=0
    local name_re='[[:space:]]name[[:space:]]+"(([^"\\]|\\.)*)"'
    local id_re='[[:space:]]id[[:space:]]+([0-9a-fA-F*]{4}:[0-9a-fA-F*]{4})'
    local keyboard_re='with-interface[^"]*[[:space:]{]03:[0-9a-fA-F*]{2}:01([[:space:]}]|$)'
    local hid_re='with-interface[^"]*[[:space:]{]03:[0-9a-fA-F*]{2}:'
    while IFS= read -r line || [[ -n $line ]]; do
        [[ $line =~ ^[[:space:]]*(allow|block|reject)([[:space:]]|$) ]] || continue
        target=${BASH_REMATCH[1]}
        POLICY_RULES=$((POLICY_RULES + 1))
        id="?"
        [[ $line =~ $id_re ]] && id=${BASH_REMATCH[1]}
        name=""
        [[ $line =~ $name_re ]] && name=${BASH_REMATCH[1]}
        kind=""
        if [[ $id == 1d6b:000[1-3] ]]; then
            kind="  [USB controller]"
            POLICY_CONTROLLERS=$((POLICY_CONTROLLERS + 1))
        elif [[ $line =~ $keyboard_re ]]; then
            kind="  [keyboard]"
            POLICY_KEYBOARDS=$((POLICY_KEYBOARDS + 1))
        elif [[ $line =~ $hid_re ]]; then
            kind="  [mouse or other input]"
        fi
        info "  $target $id $(printable "$name")$kind"
    done <"$1"
    info "$POLICY_RULES rule(s): $POLICY_CONTROLLERS USB controller(s), $POLICY_KEYBOARDS USB keyboard(s)"
}

# udev's test for a keyboard (ID_INPUT_KEYBOARD): KEY_ESC..KEY_D, bits 1-31 of
# the lowest word of the key bitmap, all set.
is_keyboard() { # BUS HANDLERS KEY_BITMAP
    local low=${3##* }
    [[ $2 == *" kbd "* && -n $1 && $1 != 0003 && $1 != 0006 ]] || return 1
    [[ $low =~ ^[0-9a-fA-F]+$ ]] || return 1
    ((${#low} <= 8)) || low=${low: -8}
    (((16#$low & 0xFFFFFFFE) == 0xFFFFFFFE))
}

# Keyboards that don't go through USBGuard: not USB (0003), not virtual
# (0006), e.g. i8042/PS-2, I2C, Bluetooth. Prints "Name (bus XXXX)" each.
non_usb_keyboards() {
    local line bus="" name="" handlers="" key=""
    [[ -r $INPUT_DEVICES ]] || return 0
    while IFS= read -r line || [[ -n $line ]]; do
        case $line in
        "I: "*)
            bus=${line#*Bus=}
            bus=${bus%% *}
            ;;
        "N: Name="*)
            name=${line#N: Name=}
            name=${name#\"}
            name=${name%\"}
            ;;
        "H: Handlers="*) handlers=" ${line#H: Handlers=} " ;;
        "B: KEY="*) key=${line#B: KEY=} ;;
        "")
            if is_keyboard "$bus" "$handlers" "$key"; then
                printf '%s (bus %s)\n' "$(printable "$name")" "$bus"
            fi
            bus="" name="" handlers="" key=""
            ;;
        esac
    done <"$INPUT_DEVICES"
    if is_keyboard "$bus" "$handlers" "$key"; then
        printf '%s (bus %s)\n' "$(printable "$name")" "$bus"
    fi
}

warn_conf_keys() { # CONF_COPY: notes on an existing configuration, no changes
    local i value
    for i in "${!CONF_KEYS[@]}"; do
        value=$(conf_get "$1" "${CONF_KEYS[$i]}")
        if [[ $value != "${CONF_VALUES[$i]}" ]]; then
            warn "${CONF_KEYS[$i]}=$(printable "${value:-<unset>}") in $DAEMON_CONF (usb-sentinel expects ${CONF_VALUES[$i]}); left as it is"
        fi
    done
    return 0
}

warn_ipc_access() { # CONF_COPY
    local -a names=() others=()
    local name
    read -ra names <<<"$(conf_get "$1" IPCAllowedUsers) $(conf_get "$1" IPCAllowedGroups)"
    for name in "${names[@]}"; do
        [[ $name == root ]] || others+=("$(printable "$name")")
    done
    if ((${#others[@]})); then
        warn "USBGuard's IPC access (IPCAllowedUsers/IPCAllowedGroups in $DAEMON_CONF) includes ${others[*]}: they can change USB device policy without a password, bypassing polkit. usb-sentinel always goes through polkit; restrict those settings and $USBGUARD_DIR/IPCAccessControl.d/ if every change should need the admin password. Left as it is."
    fi
    return 0
}

# Stops before any USBGuard change; --dry-run only reports it and the caller
# ends the step.
stop_setup() { # MESSAGE
    if ((DRY_RUN)); then
        warn "a real run stops here: $1"
        return 0
    fi
    die "$1"
}

dbus_masked() { [[ $(unit_file_state usbguard-dbus.service) == masked ]]; }
readonly MASKED_DBUS_MESSAGE="usbguard-dbus.service is masked, and usb-sentinel needs USBGuard's D-Bus bridge: unmask it (sudo systemctl unmask usbguard-dbus.service) and run install.sh again. Nothing in USBGuard was changed."

enable_system_unit() { # UNIT
    local state
    state=$(unit_file_state "$1")
    case $state in
    enabled | enabled-runtime | static | alias | indirect | generated) return 0 ;;
    masked)
        if ((DRY_RUN)); then
            warn "$1 is masked: a real run stops here"
            return 0
        fi
        die "$1 is masked: unmask it (sudo systemctl unmask $1) and run install.sh again"
        ;;
    not-found)
        if ((DRY_RUN)); then
            planned "enable $1 (once its package is installed)"
            return 0
        fi
        die "$1 not found: is USBGuard installed completely?"
        ;;
    esac
    if ((DRY_RUN)); then
        planned "enable $1"
        return 0
    fi
    manifest_add enabled "$1"
    root systemctl enable "$1"
    changed "enable $1"
}

start_usbguard() { # CONFIG_CHANGED: starts (or restarts) both units
    local unit
    ((NO_START || DRY_RUN)) && return 0
    for unit in "${USBGUARD_UNITS[@]}"; do
        if [[ $unit == usbguard.service && $1 -eq 1 ]] && root systemctl is-active --quiet "$unit"; then
            root systemctl restart "$unit"
            changed "restart $unit (new configuration)"
        elif ! root systemctl is-active --quiet "$unit"; then
            root systemctl start "$unit"
            changed "start $unit"
        fi
    done
}

check_usbguard_dbus() {
    local i
    ((NO_START || DRY_RUN)) && return 0
    for ((i = 0; i < 20; i++)); do
        if busctl --system call org.usbguard1 /org/usbguard1/Devices org.usbguard.Devices1 \
            listDevices s match >/dev/null 2>&1; then
            info "USBGuard answers on D-Bus: listDevices works as $(id -un)"
            return 0
        fi
        sleep 0.5
    done
    warn "listDevices over D-Bus failed for $(id -un): usb-sentinel can't see devices until it works (is usbguard-dbus running, and is this a local session?)"
    VERIFY_FAILED=1
}

# Already configured: only reads, warns, and offers the D-Bus bridge, which
# usb-sentinel can't work without (asked, recorded, logged, undone by
# --uninstall --restore-usbguard).
step_usbguard_configured() {
    info "USBGuard is already configured (usbguard.service enabled, rules present): its policy and configuration stay untouched"
    if [[ $CONF_STATE == present ]]; then
        warn_conf_keys "$TMP/daemon.conf"
        warn_ipc_access "$TMP/daemon.conf"
    fi
    local state
    state=$(unit_file_state usbguard-dbus.service)
    case $state in
    enabled | enabled-runtime | static | alias | indirect | generated) ;;
    masked)
        stop_setup "$MASKED_DBUS_MESSAGE"
        return 0
        ;;
    *)
        warn "usbguard-dbus.service, USBGuard's D-Bus bridge, is not enabled; usb-sentinel can't work without it"
        if ((!DRY_RUN)); then
            confirm "Enable usbguard-dbus.service (recorded; --uninstall --restore-usbguard disables it again)?" ||
                {
                    warn "usbguard-dbus.service stays disabled: usb-sentinel can't reach USBGuard"
                    return 0
                }
        fi
        enable_system_unit usbguard-dbus.service
        if ((!NO_START && !DRY_RUN)) && ! root systemctl is-active --quiet usbguard-dbus.service; then
            root systemctl start usbguard-dbus.service
            changed "start usbguard-dbus.service"
        fi
        ;;
    esac
    check_usbguard_dbus
}

plan_usbguard_after_packages() {
    if [[ $FAMILY == debian ]]; then
        info "Debian's usbguard package, while it installs, generates $RULES_FILE from the USB devices connected at that moment"
        info "and enables and starts usbguard and usbguard-dbus by itself (also with --no-usbguard-setup), without the review"
        info "below; install.sh then finds USBGuard configured and leaves it as the package set it up."
        return 0
    fi
    info "after the package step: generate the policy as root from the devices connected then, show it and ask;"
    info "with --yes it must contain the USB controllers and a keyboard (or another keyboard, e.g. PS/2, must exist)"
    planned "write $RULES_FILE (mode 0600, root) with that policy"
    planned "set ${CONF_KEYS[0]}=${CONF_VALUES[0]}, ${CONF_KEYS[1]}=${CONF_VALUES[1]}, ${CONF_KEYS[2]}=${CONF_VALUES[2]} in $DAEMON_CONF (if they differ)"
    planned "enable ${USBGUARD_UNITS[*]}"
}

step_usbguard() {
    step "USBGuard"
    if ((NO_USBGUARD_SETUP)); then
        info "skipped (--no-usbguard-setup): USBGuard's configuration is not touched"
        case $(unit_file_state usbguard-dbus.service) in
        enabled | enabled-runtime | static | alias | indirect | generated) ;;
        masked) warn "usbguard-dbus.service is masked: usb-sentinel needs it to reach USBGuard" ;;
        *) warn "usbguard-dbus.service is not enabled: usb-sentinel needs it to reach USBGuard" ;;
        esac
        return 0
    fi
    if ((DRY_RUN && USBGUARD_PLANNED)); then
        plan_usbguard_after_packages
        return 0
    fi
    ((DRY_RUN)) || remove_stale_temps "$RULES_FILE" "$DAEMON_CONF"
    local state rules
    state=$(unit_file_state usbguard.service)
    if [[ $state == masked ]]; then
        warn "usbguard.service is masked: leaving USBGuard alone (usb-sentinel only works while it runs)"
        return 0
    fi
    read_daemon_conf
    if [[ $state == enabled ]]; then
        rules=$(rules_present)
        if [[ $rules == yes ]]; then
            step_usbguard_configured
            return 0
        elif [[ $rules == unknown ]]; then
            info "usbguard.service is enabled; whether it has rules can only be read with sudo:"
            info "if it has, USBGuard stays untouched; if not, this is what would happen:"
        fi
    fi
    step_usbguard_setup
}

step_usbguard_setup() {
    local policy=$TMP/policy conf=$TMP/daemon.conf newconf=$TMP/daemon.conf.new
    local rules_change=1 conf_change=0 config_changed=0 rule_file keyboards

    # Stop before any change unless the daemon will load the file written here:
    # without a daemon conf (or with RuleFile elsewhere) USBGuard would enforce
    # an empty policy and block every device, the keyboard in use included.
    case $CONF_STATE in
    missing)
        stop_setup "$DAEMON_CONF is missing: USBGuard would start without a rule file and block every device, keyboards included. Reinstall the ${PKG_USBGUARD[0]} package (or configure USBGuard yourself and use --no-usbguard-setup). Nothing in USBGuard was changed."
        return 0
        ;;
    present)
        rule_file=$(conf_get "$conf" RuleFile)
        if [[ $rule_file != "$RULES_FILE" ]]; then
            stop_setup "RuleFile in $DAEMON_CONF is '$(printable "${rule_file:-<unset>}")', not $RULES_FILE: a policy written there wouldn't be loaded. Configure USBGuard yourself and use --no-usbguard-setup (or set RuleFile=$RULES_FILE). Nothing in USBGuard was changed."
            return 0
        fi
        ;;
    unreadable) info "a real run first checks (with sudo) that $DAEMON_CONF exists and its RuleFile is $RULES_FILE" ;;
    esac
    if dbus_masked; then
        stop_setup "$MASKED_DBUS_MESSAGE"
        return 0
    fi

    if ! generate_policy "$policy"; then
        planned "write $RULES_FILE (mode 0600, root) with the generated policy, after backing up the current file"
        enable_system_unit usbguard.service
        enable_system_unit usbguard-dbus.service
        return 0
    fi
    show_policy "$policy"

    if ((POLICY_RULES == 0 || POLICY_CONTROLLERS == 0)); then
        if ((POLICY_RULES == 0)); then
            warn "the generated policy is EMPTY: no USB devices are visible here. Written as is, USBGuard would block every USB device, including keyboards and mice."
        else
            warn "the generated policy has no USB controllers: this system's USB devices don't seem to be visible here."
        fi
        if ((DRY_RUN)); then
            info "with --yes the installer refuses this policy; without --yes it asks"
        elif ((ASSUME_YES)); then
            die "Refusing to write this USBGuard policy with --yes (it needs at least the USB controllers).
       Run install.sh without --yes on the machine itself, or configure USBGuard yourself and use --no-usbguard-setup."
        else
            confirm "Write this policy anyway (USB devices not listed above will be blocked)?" ||
                die "USBGuard setup declined: nothing in USBGuard was changed. Use --no-usbguard-setup to configure USBGuard yourself."
        fi
    fi
    if ((POLICY_KEYBOARDS == 0)); then
        keyboards=$(non_usb_keyboards)
        if [[ -n $keyboards ]]; then
            warn "No USB keyboard is connected right now. This keyboard doesn't go through USBGuard and keeps working: $(printf '%s' "$keyboards" | tr '\n' ';' | sed 's/;$//; s/;/, /g'). A USB keyboard will be blocked until you allow it."
        else
            warn "NO KEYBOARD WOULD KEEP WORKING: no USB keyboard is connected right now and no other keyboard (PS/2, I2C, Bluetooth) was found. USBGuard would block every USB keyboard you plug in until it is allowed, which needs a working keyboard (or a mouse and an on-screen keyboard)."
            if ((DRY_RUN)); then
                info "with --yes the installer refuses this; without --yes it asks"
            elif ((ASSUME_YES)); then
                die "Refusing to enable USBGuard with --yes: no keyboard would keep working. Plug in your USB keyboard and run install.sh again (or run it without --yes)."
            else
                confirm "Enable USBGuard although no keyboard would keep working?" ||
                    die "USBGuard setup declined: nothing in USBGuard was changed. Plug in your keyboard and run install.sh again."
            fi
        fi
    fi
    warn "USB keyboards and mice that are not connected now will be blocked until you allow them."

    # rules.conf: unchanged only if it already is this policy, 0600 root
    if ((!DRY_RUN)) && root test -f "$RULES_FILE" &&
        [[ $(root sha256sum -- "$RULES_FILE" | cut -d ' ' -f 1) == $(sha_of "$policy") ]] &&
        [[ $(root stat -c '%a %U:%G' -- "$RULES_FILE") == "600 root:root" ]]; then
        rules_change=0
    fi
    # usbguard-daemon.conf
    if [[ $CONF_STATE == present ]]; then
        conf_set_keys "$conf" "$newconf"
        [[ $(sha_of "$conf") == $(sha_of "$newconf") ]] || conf_change=1
        warn_ipc_access "$conf"
    fi

    if ((DRY_RUN)); then
        ((rules_change)) && planned "write $RULES_FILE (mode 0600, root) with this policy, after backing up the current file"
        if ((conf_change)); then
            planned "set ${CONF_KEYS[*]} in $DAEMON_CONF (only those lines), after backing it up"
        elif [[ $CONF_STATE == unreadable ]]; then
            planned "set ${CONF_KEYS[*]} in $DAEMON_CONF if they differ (readable only with sudo)"
        fi
        enable_system_unit usbguard.service
        enable_system_unit usbguard-dbus.service
        if ((!NO_START)); then
            local unit
            for unit in "${USBGUARD_UNITS[@]}"; do
                systemctl is-active --quiet "$unit" 2>/dev/null || planned "start $unit"
            done
        fi
        return 0
    fi

    if ((rules_change)) && root test -s "$RULES_FILE" && ! manifest_has_path "$RULES_FILE"; then
        warn "$RULES_FILE already has rules, but USBGuard isn't enabled with them: they are replaced by this policy (a backup keeps them)"
    fi
    if ((rules_change || conf_change)) || [[ $(unit_file_state usbguard.service) != enabled ||
        $(unit_file_state usbguard-dbus.service) != enabled ]]; then
        confirm_step "Write this policy to $RULES_FILE, set ${CONF_KEYS[*]} in $DAEMON_CONF and enable ${USBGUARD_UNITS[*]}?" ||
            die "USBGuard setup declined: nothing in USBGuard was changed. Use --no-usbguard-setup to configure USBGuard yourself."
    fi

    if ((rules_change)); then
        if root test -e "$RULES_FILE"; then
            manifest_has_path "$RULES_FILE" || backup_root_file "$RULES_FILE"
        else
            manifest_add created "$RULES_FILE"
        fi
        manifest_add wrote "$RULES_FILE" "$(sha_of "$policy")"
        put_root_file "$policy" "$RULES_FILE" 0600
        changed "write $RULES_FILE ($POLICY_RULES rules from usbguard generate-policy, mode 0600 root)"
        config_changed=1
    else
        info "up to date: $RULES_FILE"
    fi

    if ((conf_change)); then
        local mode
        mode=$(root stat -c %a -- "$DAEMON_CONF")
        manifest_has_path "$DAEMON_CONF" || backup_root_file "$DAEMON_CONF"
        manifest_add wrote "$DAEMON_CONF" "$(sha_of "$newconf")"
        put_root_file "$newconf" "$DAEMON_CONF" "$mode"
        changed "set ${CONF_KEYS[0]}=${CONF_VALUES[0]} ${CONF_KEYS[1]}=${CONF_VALUES[1]} ${CONF_KEYS[2]}=${CONF_VALUES[2]} in $DAEMON_CONF (only those lines)"
        config_changed=1
    else
        info "up to date: ${CONF_KEYS[*]} in $DAEMON_CONF"
    fi

    enable_system_unit usbguard.service
    enable_system_unit usbguard-dbus.service
    start_usbguard "$config_changed"
    check_usbguard_dbus
}

# --- 4. daemon -----------------------------------------------------------------------
go_mod_directive() { # KEY
    local line
    while IFS= read -r line || [[ -n $line ]]; do
        if [[ $line =~ ^$1[[:space:]]+([^[:space:]]+) ]]; then
            printf '%s' "${BASH_REMATCH[1]}"
            return 0
        fi
    done <"$SCRIPT_DIR/go.mod"
}

# Runs go with every cache in the temporary directory, so nothing is left in
# the home directory: build and module caches, a downloaded toolchain, and the
# telemetry counters Go keeps under the user config directory. The user's own
# go env file still applies (GOENV), e.g. a GOPROXY; GOTOOLCHAIN is always
# ours (local unless the user agreed to a download), never inherited.
GO_TOOLCHAIN=local
go_cmd() {
    env -u GOOS -u GOARCH -u GOARM -u GOAMD64 \
        GOENV="${GOENV:-$CONFIG_DIR/go/env}" XDG_CONFIG_HOME="$TMP/go-config" \
        CGO_ENABLED=0 GOTOOLCHAIN="$GO_TOOLCHAIN" GOWORK=off GOFLAGS=-mod=vendor \
        GOCACHE="$TMP/go-cache" GOMODCACHE="$TMP/go-mod" GOPATH="$TMP/go-path" \
        go "$@"
}

# The version the binary reports: `git describe` like the Makefile (only when
# this directory is itself a checkout), else the first line of a VERSION file
# (release tarballs), else "dev". A value outside [A-Za-z0-9._+-] becomes "dev",
# because it ends up in a command argument. Never fails and never prints errors
# (git refuses a checkout owned by another user: that falls back quietly).
build_version() {
    local v=""
    if [[ -e $SCRIPT_DIR/.git ]] && have git; then
        v=$(git -C "$SCRIPT_DIR" describe --tags --always --dirty 2>/dev/null) || v=""
    fi
    if [[ -z $v && -f $SCRIPT_DIR/VERSION ]]; then
        IFS= read -r v <"$SCRIPT_DIR/VERSION" 2>/dev/null || true
    fi
    if [[ $v =~ ^[A-Za-z0-9._+-]+$ ]]; then printf '%s\n' "$v"; else printf 'dev\n'; fi
}

build_binary() { # -> sets BIN_SRC to the freshly built binary
    local required toolchain_name local_version toolchain=local version
    version=$(build_version)
    [[ -d $SCRIPT_DIR/vendor ]] || die "vendor/ is missing in $SCRIPT_DIR: the build uses the vendored sources only"
    required=$(go_mod_directive go)
    [[ -n $required ]] || die "no go directive in $SCRIPT_DIR/go.mod"
    toolchain_name=$(go_mod_directive toolchain)
    if [[ -z $toolchain_name ]]; then
        toolchain_name=go$required
        [[ $required == *.*.* ]] || toolchain_name=$toolchain_name.0
    fi
    if ! have go; then
        ((DRY_RUN)) || die "go not found"
        planned "build $BIN_NAME from the vendored sources with Go $required or newer"
        BIN_SRC=""
        return 0
    fi
    GO_TOOLCHAIN=local
    local_version=$(cd / && go_cmd env GOVERSION 2>/dev/null) || local_version=""
    local_version=${local_version#go}
    local_version=${local_version%%[!0-9.]*}
    if ! version_ge "${local_version:-0}" "$required"; then
        warn "Go ${local_version:-unknown} is older than $required, which go.mod requires"
        confirm "Let Go download its official $toolchain_name toolchain (checksums verified against sum.golang.org) for this build?" ||
            die "Go $required or newer is needed to build $BIN_NAME (or pass --binary PATH)"
        toolchain=$toolchain_name
    fi
    if ((DRY_RUN)); then
        planned "build $BIN_NAME $version from the vendored sources (Go ${local_version:-?}, GOTOOLCHAIN=$toolchain)"
        BIN_SRC=""
        return 0
    fi
    info "building $BIN_NAME $version (Go ${local_version}, GOTOOLCHAIN=$toolchain, -mod=vendor -trimpath, CGO_ENABLED=0)"
    (
        cd -- "$SCRIPT_DIR"
        GO_TOOLCHAIN=$toolchain
        go_cmd build -mod=vendor -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$version" \
            -o "$TMP/$BIN_NAME" "./cmd/$BIN_NAME"
    ) || die "go build failed"
    BIN_SRC=$TMP/$BIN_NAME
}

step_user_unit() {
    local reachable=0 state
    user_manager_reachable && reachable=1
    if ((DRY_RUN)); then
        state=$(user_unit_state)
        [[ $state == enabled ]] || planned "enable $UNIT_NAME for $(id -un) (systemctl --user)"
        ((NO_START)) || planned "start (or restart) $UNIT_NAME"
        return 0
    fi
    if ((reachable && UNIT_CHANGED)); then
        systemctl --user daemon-reload
    fi
    state=$(user_unit_state)
    if [[ $state != enabled ]]; then
        remember_new_dirs "$CONFIG_DIR/systemd/user"
        if ((reachable)); then
            systemctl --user enable "$UNIT_NAME"
        else
            systemctl --user --root=/ enable "$UNIT_NAME"
            info "no user service manager reachable (no login session): enabled for your next login"
        fi
        changed "enable user unit $UNIT_NAME for $(id -un)"
    else
        info "user unit $UNIT_NAME enabled"
    fi
    ((NO_START)) && return 0
    if ((!reachable)); then
        warn "no user service manager reachable: $UNIT_NAME starts with your next graphical login"
        return 0
    fi
    if ! systemctl --user is-active --quiet "$UNIT_NAME"; then
        systemctl --user start "$UNIT_NAME"
        changed "start $UNIT_NAME"
    elif ((BIN_CHANGED || UNIT_CHANGED)); then
        systemctl --user restart "$UNIT_NAME"
        changed "restart $UNIT_NAME (new version)"
    fi
}

step_daemon() {
    step "usb-sentinel daemon"
    if ((BUILD)); then
        build_binary
    else
        info "binary: $BIN_SRC (prebuilt, not built here)"
    fi
    local question="Install $BIN_PATH and $UNIT_PATH (sudo)?"
    ((DRY_RUN)) || remove_stale_temps "$BIN_PATH" "$UNIT_PATH"
    if [[ -n $BIN_SRC ]]; then
        if install_root_file "$BIN_SRC" "$BIN_PATH" 0755 "$question"; then BIN_CHANGED=1; fi
    else
        planned "install $BIN_PATH (mode 0755, root)"
    fi
    if install_root_file "$UNIT_SRC" "$UNIT_PATH" 0644 "$question"; then UNIT_CHANGED=1; fi
    step_user_unit
}

# --- 5. widget -------------------------------------------------------------------------
widget_state() { # absent | devlink | link | same | different | other
    if [[ -L $WIDGET_DEST ]]; then
        if [[ $(readlink -- "$WIDGET_DEST") == "$WIDGET_SRC" ]]; then echo devlink; else echo link; fi
    elif [[ -d $WIDGET_DEST ]]; then
        (cd -- "$WIDGET_SRC" && find . -type f -exec sha256sum {} +) >"$TMP/widget.sums"
        if (cd -- "$WIDGET_DEST" && sha256sum --quiet -c "$TMP/widget.sums" >/dev/null 2>&1); then
            echo same
        else
            echo different
        fi
    elif [[ -e $WIDGET_DEST ]]; then
        echo other
    else
        echo absent
    fi
}

plasma_tools_call() { # SERVICE PATH METHOD ARGS... via qdbus6 (or busctl)
    local q
    for q in qdbus6 qdbus-qt6 /usr/lib/qt6/bin/qdbus /usr/lib64/qt6/bin/qdbus /usr/lib/x86_64-linux-gnu/qt6/bin/qdbus; do
        if have "$q"; then
            "$q" "$@"
            return
        fi
    done
    local service=$1 path=$2 method=$3
    shift 3
    if (($#)); then
        busctl --user call "$service" "$path" "${method%.*}" "${method##*.}" s "$1"
    else
        busctl --user call "$service" "$path" "${method%.*}" "${method##*.}"
    fi
}

# Plasma scripting, run by plasmashell (org.kde.PlasmaShell.evaluateScript).
# Idempotent: adds (or removes) the id in the General/extraItems and
# General/knownItems lists of every system tray; hiddenItems and shownItems
# are never touched. Plasma 6 keeps those lists in the system tray applet
# itself; configurations from before that point to a separate containment
# through SystrayContainmentId.
tray_script() { # add|remove
    cat <<EOF
// usb-sentinel install.sh, action "$1": put the widget's id into (add) or take it
// out of (remove) every system tray's extraItems and knownItems. Idempotent.
var pluginId = "$PLASMOID_ID";
var action = "$1";
function toList(value) {
    var text = value === undefined || value === null ? "" : String(value);
    return text === "" ? [] : text.split(",");
}
function systemTrays() {
    var trays = [];
    var containments = desktops().concat(panels());
    for (var i = 0; i < containments.length; i++) {
        var widgets = containments[i].widgets();
        for (var j = 0; j < widgets.length; j++) {
            var widget = widgets[j];
            if (widget.type !== "org.kde.plasma.systemtray") {
                continue;
            }
            widget.currentConfigGroup = [];
            var oldId = Number(widget.readConfig("SystrayContainmentId", 0));
            var old = oldId > 0 ? desktopById(oldId) : null;
            trays.push(old ? old : widget);
        }
    }
    return trays;
}
var trays = systemTrays();
var changed = 0;
for (var k = 0; k < trays.length; k++) {
    var tray = trays[k];
    tray.currentConfigGroup = ["General"];
    var keys = ["extraItems", "knownItems"];
    var touched = false;
    for (var m = 0; m < keys.length; m++) {
        var items = toList(tray.readConfig(keys[m], ""));
        var present = items.indexOf(pluginId) >= 0;
        if (action === "add" && !present) {
            items.push(pluginId);
        } else if (action === "remove" && present) {
            items = items.filter(function (item) { return item !== pluginId; });
        } else {
            continue;
        }
        tray.writeConfig(keys[m], items);
        touched = true;
    }
    if (touched) {
        tray.reloadConfig();
        changed++;
    }
}
print("usb-sentinel-tray: trays=" + trays.length + " changed=" + changed);
EOF
}

tray_update() { # add|remove
    local out trays changed_count
    if ((DRY_RUN)); then
        if [[ $1 == add ]]; then
            planned "add $PLASMOID_ID to every system tray (plasmashell evaluateScript; hiddenItems/shownItems untouched)"
        else
            planned "remove $PLASMOID_ID from every system tray (plasmashell evaluateScript)"
        fi
        return 0
    fi
    if ! out=$(plasma_tools_call org.kde.plasmashell /PlasmaShell org.kde.PlasmaShell.evaluateScript "$(tray_script "$1")" 2>&1); then
        if [[ $out == *"Widgets are locked"* ]]; then
            warn "plasmashell answers \"Widgets are locked\" (the desktop layout is locked system-wide): install.sh can't change the system tray; add or remove \"USB Guard\" there once the lock is lifted"
            return 0
        fi
        if [[ $1 == add ]]; then
            warn "plasmashell is not reachable on the session bus: add \"USB Guard\" to the system tray yourself (System Tray Settings > Entries), or run install.sh again inside your Plasma session"
        else
            warn "plasmashell is not reachable: Plasma drops the tray entry itself once the widget is gone"
        fi
        return 0
    fi
    if [[ ! $out =~ usb-sentinel-tray:\ trays=([0-9]+)\ changed=([0-9]+) ]]; then
        warn "unexpected answer from plasmashell: $(printable "$(printf '%s' "$out" | head -c 300)")"
        return 0
    fi
    trays=${BASH_REMATCH[1]}
    changed_count=${BASH_REMATCH[2]}
    if ((trays == 0)); then
        if [[ $1 == add ]]; then
            warn "no system tray found in any panel: add the \"USB Guard\" widget to a panel yourself"
        fi
    elif ((changed_count > 0)); then
        if [[ $1 == add ]]; then
            changed "add $PLASMOID_ID to $changed_count system tray(s)"
        else
            changed "remove $PLASMOID_ID from $changed_count system tray(s)"
        fi
    elif [[ $1 == add ]]; then
        info "already in the system tray"
    fi
    return 0
}

kpackage() { kpackagetool6 -t Plasma/Applet "$@"; }

step_widget() {
    step "Plasma widget"
    if ((!PLASMA)); then
        info "skipped: Plasma 6 not found (notifications still work)"
        return 0
    fi
    if ! have kpackagetool6; then
        warn "kpackagetool6 not found: widget skipped"
        return 0
    fi
    local state
    state=$(widget_state)
    if ((DEV)); then
        if [[ $state == devlink ]]; then
            info "up to date: $WIDGET_DEST -> $WIDGET_SRC"
        elif ((DRY_RUN)); then
            planned "link $WIDGET_DEST -> $WIDGET_SRC (--dev)"
        else
            case $state in
            same | different) kpackage -r "$PLASMOID_ID" >/dev/null ;;
            link) rm -f -- "$WIDGET_DEST" ;;
            other) die "$WIDGET_DEST exists and is not a widget package: move it away first" ;;
            esac
            remember_new_dirs "$(dirname -- "$WIDGET_DEST")"
            mkdir -p -- "$(dirname -- "$WIDGET_DEST")"
            ln -s -- "$WIDGET_SRC" "$WIDGET_DEST"
            changed "link widget $PLASMOID_ID: $WIDGET_DEST -> $WIDGET_SRC"
        fi
    else
        case $state in
        same) info "up to date: widget $PLASMOID_ID in $WIDGET_DEST" ;;
        absent | devlink | link)
            if ((DRY_RUN)); then
                planned "install widget $PLASMOID_ID (kpackagetool6 -t Plasma/Applet -i $WIDGET_SRC)"
            else
                # Never let kpackagetool6 remove a symlinked (--dev) package:
                # that would delete the checkout's files behind the link.
                [[ $state == absent ]] || rm -f -- "$WIDGET_DEST"
                remember_new_dirs "$(dirname -- "$WIDGET_DEST")"
                kpackage -i "$WIDGET_SRC" >/dev/null
                changed "install widget $PLASMOID_ID to $WIDGET_DEST (kpackagetool6)"
            fi
            ;;
        different)
            if ((DRY_RUN)); then
                planned "upgrade widget $PLASMOID_ID (kpackagetool6 -t Plasma/Applet -u $WIDGET_SRC)"
            else
                kpackage -u "$WIDGET_SRC" >/dev/null
                changed "upgrade widget $PLASMOID_ID in $WIDGET_DEST (kpackagetool6)"
            fi
            ;;
        other) die "$WIDGET_DEST exists and is not a widget package: move it away first" ;;
        esac
    fi
    remove_icons # copies an older version installed into the icon theme
    tray_update add
}

# GTK keeps an icon-theme.cache only where one was built; refresh it if the
# user's hicolor theme has one (KDE looks the icons up by itself).
refresh_icon_cache() {
    if [[ -f $ICON_ROOT/icon-theme.cache ]] && have gtk-update-icon-cache; then
        gtk-update-icon-cache --force --ignore-theme-index --quiet "$ICON_ROOT" ||
            warn "gtk-update-icon-cache failed for $ICON_ROOT (the icons still work without it)"
    fi
    return 0
}

# Removes the tray icon copies an older version installed (nothing installs them now).
remove_icons() {
    local state dest removed=0
    for state in "${ICON_STATES[@]}"; do
        dest=$ICON_DIR/usbguard-$state-symbolic.svg
        [[ -e $dest || -L $dest ]] || continue
        if ((DRY_RUN)); then
            planned "remove icon $dest"
        else
            rm -f -- "$dest"
            changed "remove icon $dest"
            removed=1
        fi
    done
    ((removed)) && refresh_icon_cache
    return 0
}

# --- 6. KDE's "USB Device Detected" notice ---------------------------------------------
# kded's devicenotifications module posts it for every removable USB device
# plugged in, blocked or not (it reads only sysfs "removable"), so install.sh
# turns it off unless --keep-kde-usb-notice: in kded's own autoload setting
# for the module, the switch System Settings shows under Background
# Services, which kded honours whenever it loads its modules (at its start,
# and again after every change to the files it watches). The widget's
# "Device connected notices" shows and changes the same setting. While kded
# is on the session bus the change goes through its D-Bus API
# (setModuleAutoloading, then unloadModule or loadModule, so the running
# module follows at once; kded writes its file itself, and it would not see
# the file change under it). Otherwise install.sh writes the file kded reads
# when it starts. The value before (unset, true or false; "kept" for
# --keep-kde-usb-notice) is kept in $KDE_NOTICE_STATE, and --uninstall puts
# exactly that back. Only a run without that record applies the default (the
# first install, or the first after an --uninstall): a re-run leaves KDE's
# notice as it is, since the user may have changed it in the widget or in
# System Settings since. Dry runs never call kded.

ini_value() { # FILE GROUP KEY: the key's value; fails when the key is unset
    local line in_group=0 found=1 value=""
    [[ -f $1 ]] || return 1
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line == \[*\] ]]; then
            in_group=0
            [[ $line == "[$2]" ]] && in_group=1
        elif ((in_group)) && [[ $line =~ ^$3[[:space:]]*=[[:space:]]*(.*)$ ]]; then
            value=${BASH_REMATCH[1]}
            value=${value%"${value##*[![:space:]]}"}
            found=0
        fi
    done <"$1"
    printf '%s' "$value"
    return "$found"
}

# Removes [GROUP] from an INI FILE if it holds no entry any more (and the
# blank lines it leaves at the end). Plain bash: not every system has awk.
ini_drop_empty_group() { # FILE GROUP
    [[ -f $1 ]] || return 0
    local line in_group=0 found=0 entries=0 blank=0
    while IFS= read -r line || [[ -n $line ]]; do
        if [[ $line == \[*\] ]]; then
            in_group=0
            if [[ $line == "[$2]" ]]; then
                in_group=1
                found=1
            fi
        elif ((in_group)) && [[ $line == *=* ]]; then
            entries=1
        fi
    done <"$1"
    ((found && !entries)) || return 0
    in_group=0
    while IFS= read -r line || [[ -n $line ]]; do
        if [[ $line == \[*\] ]]; then
            in_group=0
            [[ $line == "[$2]" ]] && in_group=1
        fi
        ((in_group)) && continue
        if [[ -z ${line//[[:space:]]/} ]]; then
            blank=$((blank + 1))
            continue
        fi
        for (( ; blank > 0; blank--)); do printf '\n'; done
        printf '%s\n' "$line"
    done <"$1" >"$1.usb-sentinel-new"
    cat -- "$1.usb-sentinel-new" >"$1"
    rm -f -- "$1.usb-sentinel-new"
}

# The module's autoload setting in $KDED_RC as kded reads it (KConfig: false,
# no, off and 0 are false, any other value true): unset, true or false.
kde_notice_in_file() {
    local raw
    if ! raw=$(ini_value "$KDED_RC" "$KDED_GROUP" autoload); then
        printf unset
        return 0
    fi
    case ${raw,,} in
    false | no | off | 0) printf false ;;
    *) printf true ;;
    esac
}

kded_binary() { # the installed kded6, empty if none
    local f
    for f in "$(command -v kded6 2>/dev/null || true)" /usr/bin/kded6 /usr/lib/kf6/kded6 /usr/libexec/kf6/kded6 \
        /usr/lib/*/libexec/kf6/kded6 /usr/lib64/libexec/kf6/kded6; do
        if [[ -n $f && -f $f && -x $f ]]; then
            printf '%s' "$f"
            return 0
        fi
    done
}

# Sets KDED_RC_SOURCE: whether the installed kded6 names $KDED_RC_NAME (Qt
# keeps the name as UTF-16, hence the NULs dropped), for the log; warns if
# it doesn't.
KDED_RC_SOURCE=""
kded_rc_check() {
    local bin n
    [[ -z $KDED_RC_SOURCE ]] || return 0
    bin=$(kded_binary)
    if [[ -z $bin ]]; then
        KDED_RC_SOURCE="KF6's kded file; no kded6 found"
        return 0
    fi
    n=$(LC_ALL=C tr -d '\000' <"$bin" | LC_ALL=C grep -acF -- "$KDED_RC_NAME" || true)
    if ((${n:-0} > 0)); then
        KDED_RC_SOURCE="the file $bin reads"
    else
        KDED_RC_SOURCE="KF6's kded file; $bin doesn't name it"
        warn "$bin doesn't name $KDED_RC_NAME: if KDE's notice still shows after the next login, turn \"Device notifications\" off in System Settings > Background Services"
    fi
}

# A call to kded on the session bus (busctl prints the answer, "b true").
# --auto-start=no: never starts a kded that isn't running.
kded_call() { # METHOD SIGNATURE ARGS...
    have busctl || return 1
    busctl --user --auto-start=no --timeout=10 call "$KDED_SERVICE" "$KDED_OBJECT" "$KDED_INTERFACE" "$@" 2>/dev/null
}

# kded's own answer for the module's autoload setting, true or false; fails
# when kded isn't on the session bus.
kded_autoloaded() {
    local out
    out=$(kded_call isModuleAutoloaded s "$KDED_MODULE") || return 1
    case $out in
    "b true") printf true ;;
    "b false") printf false ;;
    *) return 1 ;;
    esac
}

# The module's autoload setting and the running module through kded, which
# writes $KDED_RC itself; warns where kded doesn't then have it as asked.
kde_notice_via_kded() { # true|false
    local out now
    kded_call setModuleAutoloading sb "$KDED_MODULE" "$1" >/dev/null ||
        warn "kded's setModuleAutoloading($KDED_MODULE, $1) failed"
    if [[ $1 == true ]]; then
        out=$(kded_call loadModule s "$KDED_MODULE") || out=""
        [[ $out == "b true" ]] || warn "kded's loadModule($KDED_MODULE) answered ${out:-nothing}"
    else
        # "b false" when the module wasn't running
        kded_call unloadModule s "$KDED_MODULE" >/dev/null || true
    fi
    now=$(kded_autoloaded) || now="no answer"
    if [[ $now != "$1" ]]; then
        warn "kded reports $KDED_MODULE's autoload setting as $now, not $1"
        return 1
    fi
    now=$(kde_notice_in_file)
    [[ $now == "$1" ]] || warn "kded didn't write the setting to $KDED_RC ($KDED_RC_SOURCE): it holds $now"
    return 0
}

# A re-run (the record exists): KDE's notice as it is now, kded's answer
# or else the file (unset is the module's own default, on).
kde_notice_left_as_it_is() {
    local now=""
    ((DRY_RUN)) || now=$(kded_autoloaded) || now=""
    if [[ -z $now ]]; then
        now=$(kde_notice_in_file)
        [[ $now != unset ]] || now=true
    fi
    info "KDE's notice: left as it is ($([[ $now == true ]] && echo on || echo off)); change it in the widget's settings"
}

save_kde_notice_state() { # PREVIOUS: unset, true, false or kept
    local existed=no
    [[ -f $KDED_RC ]] && existed=yes
    (umask 077 && mkdir -p -- "$STATE_DIR" &&
        printf '# install.sh: [%s] autoload in %s before install.sh first ran\nautoload=%s\nexisted=%s\n' \
            "$KDED_GROUP" "$KDED_RC" "$1" "$existed" >"$KDE_NOTICE_STATE")
}

step_kde_notice() {
    step "KDE's \"USB Device Detected\" notice"
    if ((DISABLE_KDE_NOTICE)); then
        info "--disable-kde-usb-notice is deprecated: turning the notice off is the default now"
    fi
    remove_old_kded6rc
    if ((!PLASMA)); then
        info "skipped: Plasma 6 not found"
        return 0
    fi
    if [[ -f $KDE_NOTICE_STATE ]]; then
        kde_notice_left_as_it_is
        return 0
    fi
    if ((KEEP_KDE_NOTICE)); then
        info "left as KDE has it (--keep-kde-usb-notice)"
        ((DRY_RUN)) || save_kde_notice_state kept
        return 0
    fi
    local file live=""
    kded_rc_check
    file=$(kde_notice_in_file)
    if ((DRY_RUN)); then
        if [[ $file == false ]]; then
            info "already off: [$KDED_GROUP] autoload=false in $KDED_RC"
        else
            planned "turn it off in KDE's own setting (now $file): kded's setModuleAutoloading($KDED_MODULE, false) and unloadModule while kded runs on the session bus, else autoload=false in [$KDED_GROUP] of $KDED_RC ($KDED_RC_SOURCE)"
        fi
        return 0
    fi
    live=$(kded_autoloaded) || live=""
    if [[ $file == false && $live != true ]]; then
        save_kde_notice_state false
        info "already off: [$KDED_GROUP] autoload=false in $KDED_RC${live:+ (kded has it so)}"
        return 0
    fi
    if [[ -z $live ]] && ! have kwriteconfig6; then
        warn "kded isn't on the session bus and kwriteconfig6 is missing: turn \"Device notifications\" off in System Settings > Background Services yourself"
        return 0
    fi
    save_kde_notice_state "$file"
    remember_new_dirs "$CONFIG_DIR"
    if [[ -n $live ]]; then
        if ! kde_notice_via_kded false; then
            # nothing changed: no record, so the next run tries the default again
            rm -f -- "$KDE_NOTICE_STATE"
            warn "KDE's \"USB Device Detected\" notice is still on: run install.sh again, or turn \"Device notifications\" off in System Settings > Background Services"
            return 0
        fi
        changed "turn KDE's \"USB Device Detected\" notice off: kded's setModuleAutoloading($KDED_MODULE, false) and unloadModule, saved by kded in $KDED_RC ($KDED_RC_SOURCE; was $file)"
    else
        kwriteconfig6 --file "$KDED_RC_NAME" --group "$KDED_GROUP" --key autoload false
        changed "turn KDE's \"USB Device Detected\" notice off: autoload=false in [$KDED_GROUP] of $KDED_RC ($KDED_RC_SOURCE; was $file)"
        info "kded isn't on this session bus: it reads the setting when it starts (at the next login)"
    fi
}

# --uninstall: puts the module's autoload setting back as $KDE_NOTICE_STATE
# has it, and the running module with it where kded runs. If it can't (no
# kded on the bus and no kwriteconfig6), it says so and keeps the record for
# a later --uninstall.
restore_kde_notice() {
    local line previous="" existed="" live="" effective file
    while IFS= read -r line; do
        case $line in
        autoload=*) previous=${line#autoload=} ;;
        existed=*) existed=${line#existed=} ;;
        esac
    done <"$KDE_NOTICE_STATE"
    case $previous in
    unset | true | false | kept) ;;
    *)
        warn "$KDE_NOTICE_STATE is not what install.sh writes: KDE's notice is left as it is"
        return 0
        ;;
    esac
    if [[ $previous == kept ]]; then
        info "KDE's notice: left as it is (install.sh never changed it: --keep-kde-usb-notice)"
        ((DRY_RUN)) || rm -f -- "$KDE_NOTICE_STATE"
        return 0
    fi
    # unset reads as the module's own default: on
    effective=$previous
    [[ $effective != unset ]] || effective=true
    if ((DRY_RUN)); then
        planned "put KDE's \"USB Device Detected\" notice back as it was: [$KDED_GROUP] autoload $previous in $KDED_RC, through kded's D-Bus API while kded runs on the session bus"
        return 0
    fi
    kded_rc_check
    live=$(kded_autoloaded) || live=""
    file=$(kde_notice_in_file)
    if [[ -z $live && $file != "$previous" ]] && ! have kwriteconfig6; then
        warn "kded isn't on the session bus and kwriteconfig6 is missing: $KDED_RC keeps autoload $file, so KDE's notice stays $([[ $file == false ]] && echo off || echo on); turn \"Device notifications\" $([[ $effective == true ]] && echo on || echo off) in System Settings > Background Services, or run install.sh --uninstall again inside your Plasma session"
        return 0
    fi
    if [[ -n $live ]]; then
        if ! kde_notice_via_kded "$effective"; then
            warn "KDE's notice is not back as it was (kded didn't take autoload $effective): the record stays for another --uninstall"
            return 0
        fi
    elif [[ $previous != unset && $file != "$previous" ]]; then
        kwriteconfig6 --file "$KDED_RC_NAME" --group "$KDED_GROUP" --key autoload "$previous"
    fi
    if [[ $previous == unset && $(kde_notice_in_file) != unset ]]; then
        if have kwriteconfig6; then
            kwriteconfig6 --file "$KDED_RC_NAME" --group "$KDED_GROUP" --key autoload --delete
            ini_drop_empty_group "$KDED_RC" "$KDED_GROUP"
        else
            # only here with kded on the bus, which wrote true: the module's default
            warn "kwriteconfig6 is missing: $KDED_RC keeps autoload=true for [$KDED_GROUP], the same as unset"
        fi
    fi
    if [[ $existed == no && -f $KDED_RC ]] && ! grep -q '=' "$KDED_RC"; then
        rm -f -- "$KDED_RC"
    fi
    rm -f -- "$KDE_NOTICE_STATE"
    if [[ -n $live ]]; then
        changed "put KDE's \"USB Device Detected\" notice back as it was: autoload $previous in [$KDED_GROUP] of $KDED_RC, and the module $([[ $effective == true ]] && echo loaded || echo unloaded) in kded"
    else
        changed "put KDE's \"USB Device Detected\" notice back as it was: autoload $previous in [$KDED_GROUP] of $KDED_RC (kded reads it when it starts)"
    fi
}

# install.sh before 2026-11 wrote --disable-kde-usb-notice's setting to
# kded6rc, a file kded never reads, and kept what was there in
# $OLD_KDED_STATE: that file is put back as it was.
remove_old_kded6rc() {
    [[ -f $OLD_KDED_STATE ]] || return 0
    local line file_was="" previous="" b
    while IFS= read -r line; do
        case $line in
        file=*) file_was=${line#file=} ;;
        autoload=*) previous=${line#autoload=} ;;
        esac
    done <"$OLD_KDED_STATE"
    if ((DRY_RUN)); then
        planned "take the [$KDED_GROUP] group an older install.sh wrote out of $OLD_KDED_RC (kded reads $KDED_RC_NAME, never kded6rc)"
        return 0
    fi
    if [[ -f $OLD_KDED_RC ]]; then
        if ! have kwriteconfig6; then
            warn "kwriteconfig6 is missing: $OLD_KDED_RC keeps the [$KDED_GROUP] group an older install.sh wrote (kded never reads it)"
            return 0
        fi
        if [[ ${previous:-<unset>} == "<unset>" ]]; then
            kwriteconfig6 --file kded6rc --group "$KDED_GROUP" --key autoload --delete
        else
            kwriteconfig6 --file kded6rc --group "$KDED_GROUP" --key autoload "$previous"
        fi
        ini_drop_empty_group "$OLD_KDED_RC" "$KDED_GROUP"
        if [[ $file_was == absent ]] && ! grep -q '=' "$OLD_KDED_RC"; then
            rm -f -- "$OLD_KDED_RC"
        fi
    fi
    for b in "$OLD_KDED_RC.$BACKUP_TAG-"*; do
        if [[ -f $b ]] && valid_backup "$OLD_KDED_RC" "$b"; then rm -f -- "$b"; fi
    done
    rm -f -- "$OLD_KDED_STATE"
    changed "take the [$KDED_GROUP] group an older install.sh wrote out of $OLD_KDED_RC (kded never read it)"
}

revert_kde_notice() {
    remove_old_kded6rc
    [[ -f $KDE_NOTICE_STATE ]] || return 0
    restore_kde_notice
}

# --- blocked USB devices in desktop device lists (after the widget) -----------
# The udev rule from packaging/udev: while USBGuard blocks a USB device, Solid
# (Disks & Devices, Dolphin) and GVFS don't list it; once allowed, it shows up.
udev_present() { have udevadm && [[ -d $UDEV_RULES_DIR ]]; }
udev_running() { [[ -S /run/udev/control ]]; }

# udevadm verify (systemd 254 and newer) on the rule, before anything changes;
# style checks off where udevadm can (they may grow with udev versions).
verify_udev_rule() {
    local version help out
    local -a args=()
    ((NO_HIDE_BLOCKED)) && return 0
    udev_present || return 0
    version=$(udevadm --version 2>/dev/null) || version=""
    version=${version%%[!0-9]*}
    if ! help=$(udevadm verify --help 2>&1); then
        info "udev ${version:-of unknown version} has no udevadm verify (systemd 254 and newer): $UDEV_RULE_NAME is not checked"
        return 0
    fi
    [[ $help != *--resolve-names* ]] || args+=(--resolve-names=never)
    [[ $help != *--no-style* ]] || args+=(--no-style)
    if ! out=$(udevadm verify "${args[@]}" -- "$UDEV_RULE_SRC" 2>&1); then
        die "$UDEV_RULE_SRC fails udevadm verify: $(printable "$(printf '%s' "$out" | tr '\n' ' ' | head -c 400)")
       Use --no-hide-blocked to install without it."
    fi
    info "udev rule $UDEV_RULE_NAME passes udevadm verify (udev $version)"
}

# USBGuard before 1.0.0 applied its policy again on a "change" uevent of a
# device (its CHANGELOG, 1.0.0: "Daemon does not apply the policy when
# "change" action event appears anymore"), so a synthetic change could block
# a device allowed once again, or allow one blocked with "Block now". 1.0.0
# and later only log a warning. The version comes from `usbguard --version`
# (USBGuard 1.1.3 and newer), else from its package; "" means unknown.
USBGUARD_VERSION=""
USBGUARD_VERSION_FROM=""
usbguard_detect_version() {
    local cli out="" v=""
    USBGUARD_VERSION="" USBGUARD_VERSION_FROM=""
    if cli=$(usbguard_cli); then
        out=$("$cli" --version 2>/dev/null | sed -n 1p) || out=""
        if [[ $out =~ ^usbguard\ ([0-9]+(\.[0-9]+)+)([^0-9.]|$) ]]; then
            USBGUARD_VERSION=${BASH_REMATCH[1]}
            USBGUARD_VERSION_FROM="usbguard --version"
            return 0
        fi
    fi
    pkg_installed "${PKG_USBGUARD[0]}" || return 0
    v=$(pkg_version "${PKG_USBGUARD[0]}")
    if [[ -n $v ]]; then
        USBGUARD_VERSION=$v
        USBGUARD_VERSION_FROM="package ${PKG_USBGUARD[0]}"
    fi
    return 0
}

usbguard_ignores_change() { [[ -n $USBGUARD_VERSION ]] && version_ge "$USBGUARD_VERSION" 1.0.0; }

# Why there is no trigger: the version, and what USBGuard before 1.0 does.
usbguard_change_note() {
    if [[ -z $USBGUARD_VERSION ]]; then
        printf 'the USBGuard version is unknown, and USBGuard before 1.0 applies its policy again on a change event'
    else
        printf 'USBGuard %s (%s) applies its policy again on a change event, like every release before 1.0' \
            "$USBGUARD_VERSION" "$USBGUARD_VERSION_FROM"
    fi
}

# The boot unit runs the same trigger at every start of USBGuard, so it is
# installed on the same condition (it can't check the version itself: before
# 1.1.3 there is no `usbguard --version`), and removed when a re-run finds an
# older or unknown USBGuard.
hide_unit_allowed() { usbguard_ignores_change; }

hide_unit_note() {
    usbguard_change_note
    printf '; a blocked device connected while the system boots stays listed (README, "Blocked devices")'
}

# Disables and removes the boot unit (the caller has asked).
remove_hide_unit() {
    if [[ $(unit_file_state "$HIDE_UNIT_NAME") == enabled ]]; then
        if ((DRY_RUN)); then
            planned "disable $HIDE_UNIT_NAME"
        else
            root systemctl disable "$HIDE_UNIT_NAME"
            changed "disable $HIDE_UNIT_NAME"
        fi
    fi
    restore_managed_file "$HIDE_UNIT_PATH"
    if ((!DRY_RUN)); then
        root rmdir -- "$HIDE_UNIT_WANTS_DIR" 2>/dev/null || true
        if [[ -d /run/systemd/system ]]; then root systemctl daemon-reload || true; fi
    fi
}

root_file_current() { # SRC DEST MODE: DEST is SRC with MODE, root:root
    [[ -f $2 && -r $2 ]] && [[ $(sha_of "$1") == $(sha_of "$2") ]] &&
        [[ $(stat -c '%a %U:%G' -- "$2") == "${3#0} root:root" ]]
}

# Makes udev load its rules again and re-run them, with a synthetic "change",
# on the devices the trigger arguments select; returns 1 if nothing was
# triggered. Without a running udev (a container) there is nothing to reload:
# the rule applies from the next device event. No trigger where USBGuard
# might apply its policy again on it (see usbguard_detect_version).
udev_apply() { # PURPOSE WITHOUT-TRIGGER TRIGGER-ARGS...
    local purpose=$1 without=$2 when=""
    shift 2
    if ! usbguard_ignores_change; then
        if ((DRY_RUN)) && ! pkg_installed "${PKG_USBGUARD[0]}"; then
            when=", if the USBGuard installed by then is 1.0 or newer"
        else
            when=skip
        fi
    fi
    if ((DRY_RUN)); then
        planned "reload the udev rules (udevadm control --reload)"
        if [[ $when == skip ]]; then
            info "no udevadm trigger: $(usbguard_change_note); $without"
        else
            planned "run udevadm trigger $* ($purpose$when)"
        fi
        udev_running || info "(udev is not running here: a real run skips the reload and the trigger)"
        if [[ $when == skip ]]; then return 1; fi
        return 0
    fi
    if ! udev_running; then
        info "udev is not running here (no /run/udev/control): no reload and no trigger, the rule applies from the next device event"
        return 1
    fi
    if ! root udevadm control --reload; then
        warn "udevadm control --reload failed: the change applies once udev reloads its rules (at the latest after a reboot)"
        return 1
    fi
    changed "reload the udev rules (udevadm control --reload)"
    if [[ $when == skip ]]; then
        info "no udevadm trigger: $(usbguard_change_note); $without"
        return 1
    fi
    if ! root udevadm trigger "$@"; then
        warn "udevadm trigger $* failed: $without"
        return 1
    fi
    changed "run udevadm trigger $* ($purpose)"
}

# Rewrites the manifest without the records about PATH (it is gone).
manifest_drop_path() { # PATH
    [[ -e $MANIFEST ]] || return 0
    local kind path rest
    : >"$TMP/manifest"
    while read -r kind path rest; do
        [[ $path == "$1" ]] && continue
        printf '%s %s%s\n' "$kind" "$path" "${rest:+ $rest}" >>"$TMP/manifest"
    done < <(manifest_lines)
    if [[ -s $TMP/manifest ]]; then
        root install -m 0644 -o root -g root -- "$TMP/manifest" "$MANIFEST"
    else
        root rm -f -- "$MANIFEST"
        root rmdir -- "$MANIFEST_DIR" 2>/dev/null || true
    fi
}

# Removes the boot unit (disabled first) and the rule as their manifest
# records say (they have this installer's own names, so also without a
# record), then lets udev re-run the rules on the devices the rule marked, so
# that the marker leaves the udev database.
remove_hide_blocked() {
    local rule=0 unit=0 what=""
    [[ -e $UDEV_RULE_PATH || -L $UDEV_RULE_PATH ]] && rule=1
    [[ -e $HIDE_UNIT_PATH || -L $HIDE_UNIT_PATH ]] && unit=1
    if ((!rule && !unit)) && ! manifest_has_path "$UDEV_RULE_PATH" && ! manifest_has_path "$HIDE_UNIT_PATH"; then
        return 0
    fi
    ((rule)) && what=$UDEV_RULE_PATH
    ((unit)) && what=${what:+$what and }$HIDE_UNIT_PATH
    if [[ -n $what ]] && ((!DRY_RUN)) && ! confirm "Remove $what (sudo)?"; then
        ((!UNINSTALL)) || die "declined: $what stays installed"
        warn "declined: $what stays installed"
        return 0
    fi
    if ((unit)); then
        remove_hide_unit
    else
        restore_managed_file "$HIDE_UNIT_PATH"
    fi
    restore_managed_file "$UDEV_RULE_PATH"
    if ((!UNINSTALL && !DRY_RUN)); then
        manifest_drop_path "$UDEV_RULE_PATH"
        manifest_drop_path "$HIDE_UNIT_PATH"
    fi
    if ((rule)); then
        usbguard_detect_version
        udev_apply "show again the devices it hid" "the devices it hid show up again when replugged" \
            "${UDEV_TRIGGER_HIDDEN[@]}" || true
        info "devices it kept out of a running Plasma show up there when replugged or after the next login (Solid ignores change events)"
    fi
}

step_hide_blocked() {
    step "Blocked USB devices in desktop device lists"
    if ((NO_HIDE_BLOCKED)); then
        info "skipped (--no-hide-blocked): Disks & Devices and file managers keep listing blocked devices"
        remove_hide_blocked
        return 0
    fi
    if ! udev_present; then
        info "skipped: udev not found (no udevadm or no $UDEV_RULES_DIR)"
        return 0
    fi
    ((DRY_RUN)) || remove_stale_temps "$UDEV_RULE_PATH" "$HIDE_UNIT_PATH"
    usbguard_detect_version
    local unit=0 unit_when="" rule_ok=0 unit_ok=1 enabled=1 stale=0 rule_changed=0 unit_changed=0 question
    if hide_unit_allowed; then
        unit=1
    elif ((DRY_RUN)) && ! pkg_installed "${PKG_USBGUARD[0]}"; then
        unit=1
        unit_when=" (if the USBGuard installed by then is 1.0 or newer)"
    fi
    if root_file_current "$UDEV_RULE_SRC" "$UDEV_RULE_PATH" 0644; then rule_ok=1; fi
    if ((unit)); then
        if ! root_file_current "$HIDE_UNIT_SRC" "$HIDE_UNIT_PATH" 0644; then unit_ok=0; fi
        [[ $(unit_file_state "$HIDE_UNIT_NAME") == enabled ]] || enabled=0
    elif [[ -e $HIDE_UNIT_PATH || -L $HIDE_UNIT_PATH ]]; then
        stale=1 # installed with a USBGuard of 1.0 or newer; not right for this one
    fi
    if ((rule_ok && unit_ok && enabled && !stale)); then
        info "up to date: $UDEV_RULE_PATH"
        if ((unit)); then
            info "up to date: $HIDE_UNIT_PATH (enabled)"
        else
            info "no $HIDE_UNIT_NAME: $(hide_unit_note)"
        fi
        return 0
    fi
    if ((!rule_ok)); then
        info "a udev rule keeps USB devices that USBGuard blocks out of Disks & Devices, Dolphin and GTK file managers;"
        info "once allowed, a device shows up in Plasma through its first interface (in GTK file managers after a replug)"
    fi
    if ((unit)); then
        info "$HIDE_UNIT_NAME runs the same trigger after every start of usbguard.service, for devices USBGuard blocks at start-up$unit_when"
    fi
    question="Install $UDEV_RULE_PATH (sudo)?"
    ((unit)) && question="Install $UDEV_RULE_PATH and $HIDE_UNIT_PATH (sudo)?"
    ((stale && rule_ok)) && question="Remove $HIDE_UNIT_PATH (sudo)?"
    ((stale && !rule_ok)) && question="Install $UDEV_RULE_PATH and remove $HIDE_UNIT_PATH (sudo)?"
    if ((!DRY_RUN)) && ! confirm_step "$question"; then
        warn "declined: nothing changed in this step (--no-hide-blocked skips it without asking)"
        return 0
    fi
    if ((!rule_ok)) && install_root_file "$UDEV_RULE_SRC" "$UDEV_RULE_PATH" 0644 "$question"; then rule_changed=1; fi
    if ((stale)); then
        info "$HIDE_UNIT_NAME goes: $(hide_unit_note)"
        remove_hide_unit
        ((DRY_RUN)) || manifest_drop_path "$HIDE_UNIT_PATH"
    fi
    if ((unit)); then
        if ((!unit_ok)) && install_root_file "$HIDE_UNIT_SRC" "$HIDE_UNIT_PATH" 0644 "$question"; then unit_changed=1; fi
        if ((!enabled)); then
            if ((DRY_RUN)); then
                planned "enable $HIDE_UNIT_NAME (it runs after every start of usbguard.service)"
            else
                root systemctl enable "$HIDE_UNIT_NAME"
                changed "enable $HIDE_UNIT_NAME (it runs after every start of usbguard.service)"
            fi
        elif ((unit_changed && !DRY_RUN)) && [[ -d /run/systemd/system ]]; then
            root systemctl daemon-reload
        fi
    elif ((!stale)); then
        info "no $HIDE_UNIT_NAME: $(hide_unit_note)"
    fi
    if ((rule_changed)); then
        if udev_apply "hide the devices that are blocked now" "blocked devices already connected stay listed until replugged" \
            "${UDEV_TRIGGER_BLOCKED[@]}"; then
            info "USBGuard logs one warning per device triggered here (\"Ignoring unknown UEvent action\"): that is expected"
        fi
        info "devices a running Plasma lists already stay listed until replugged or until the next login (Solid ignores change events)"
    fi
}

# --- 7. verify -------------------------------------------------------------------------
step_verify() {
    step "Verify"
    info "session API: $BUS_NAME $OBJECT_PATH ($API_INTERFACE)"
    if ((DRY_RUN)); then
        planned "run $BIN_PATH --self-check"
        return 0
    fi
    if [[ ! -x $BIN_PATH ]]; then
        warn "$BIN_PATH is missing"
        VERIFY_FAILED=1
        return 0
    fi
    local informational=0 i report rc=0
    if ((NO_START)) || ! user_manager_reachable; then
        informational=1
    else
        for ((i = 0; i < 20; i++)); do
            systemctl --user is-active --quiet "$UNIT_NAME" && break
            sleep 0.5
        done
    fi
    report=$(timeout 30 "$BIN_PATH" --self-check 2>&1) || rc=$?
    printf '%s\n' "$report" | while IFS= read -r line; do info "$(printable "$line")"; done
    ((LOG_STARTED)) && log_line "self-check (exit $rc): $(printf '%s' "$report" | tr '\n' ';' | LC_ALL=C tr -cd '\040-\176')"
    if ((informational)); then
        info "(informational: the services were not started by this run)"
    elif ((rc != 0)); then
        warn "self-check failed (exit $rc)"
        VERIFY_FAILED=1
    else
        info "self-check passed"
    fi
}

summary() {
    step "Summary"
    if ((DRY_RUN)); then
        info "Dry run: nothing was changed."
    elif ((CHANGES == 0 && UNINSTALL)); then
        info "Nothing to do: nothing of usb-sentinel is installed."
    elif ((CHANGES == 0)); then
        info "Nothing to do: everything is installed and up to date."
    else
        info "$CHANGES change(s), each listed in $LOG_FILE"
    fi
    if ((VERIFY_FAILED)); then
        warn "verification failed: see the messages above"
        EXPLAINED=1
        exit 1
    fi
}

do_install() {
    preflight
    step_packages
    step_usbguard
    step_daemon
    step_widget
    step_hide_blocked
    step_kde_notice
    step_verify
    summary
}

# --- uninstall ---------------------------------------------------------------------------
valid_backup() { # PATH BACKUP
    local suffix=${2#"$1.$BACKUP_TAG-"}
    [[ $2 == "$1.$BACKUP_TAG-"* && $suffix =~ ^[0-9]{8}-[0-9]{6}(-[0-9]+)?$ ]]
}

# Before a USBGuard file is restored or removed: if it isn't what install.sh
# wrote (rules added later, e.g. from the widget), keep a copy and say where.
keep_if_changed() { # PATH
    local path=$1 want="" kind p extra current keep
    [[ $path == "$USBGUARD_DIR"/* ]] || return 0
    keep="$path.usb-sentinel.before-restore-$STAMP"
    if ((DRY_RUN)); then
        planned "keep the current $path as $keep if it changed since install.sh wrote it"
        return 0
    fi
    root test -f "$path" || return 0
    while read -r kind p extra; do
        [[ $kind == wrote && $p == "$path" ]] && want=$extra
    done < <(manifest_lines)
    current=$(root sha256sum -- "$path" | cut -d ' ' -f 1)
    [[ -n $want && $current == "$want" ]] && return 0
    root cp -a -- "$path" "$keep"
    changed "keep the current $path as $keep (it changed since install.sh wrote it)"
    warn "$path changed after install.sh wrote it (rules added later, e.g. from the widget): the current version is kept as $keep"
}

# Restores or removes one managed file as its first manifest record says:
# "created" -> remove, "backup" -> move the backup back in place.
restore_managed_file() { # PATH
    local kind path extra first_kind="" first_backup="" b
    local -a backups=()
    contains "$1" "${MANAGED_FILES[@]}" || die "internal error: unmanaged file $1"
    while read -r kind path extra; do
        [[ $path == "$1" ]] || continue
        case $kind in
        created) [[ -n $first_kind ]] || first_kind=created ;;
        backup)
            if valid_backup "$path" "$extra"; then
                backups+=("$extra")
                if [[ -z $first_kind ]]; then
                    first_kind=backup
                    first_backup=$extra
                fi
            else
                warn "ignoring an invalid manifest record: $kind $path $extra"
            fi
            ;;
        esac
    done < <(manifest_lines)
    if [[ $first_kind == backup ]]; then
        if ((DRY_RUN)); then
            keep_if_changed "$1"
            planned "restore $1 from $first_backup"
        elif root test -f "$first_backup" -a ! -L "$first_backup" && [[ $(root stat -c %U -- "$first_backup") == root ]]; then
            keep_if_changed "$1"
            root mv -f -- "$first_backup" "$1"
            changed "restore $1 from $first_backup"
        else
            warn "backup $first_backup is missing or not root-owned: $1 left as it is"
        fi
    elif [[ $first_kind == created || $1 == "$BIN_PATH" || $1 == "$UNIT_PATH" || $1 == "$UDEV_RULE_PATH" ||
        $1 == "$HIDE_UNIT_PATH" ]]; then
        if ((DRY_RUN)); then
            if [[ -e $1 ]]; then planned "remove $1"; fi
        elif root test -e "$1" -o -L "$1"; then
            keep_if_changed "$1"
            root rm -f -- "$1"
            changed "remove $1"
        fi
    fi
    for b in "${backups[@]}"; do
        [[ $b == "$first_backup" && $first_kind == backup ]] && continue
        if ((DRY_RUN)); then
            planned "remove backup $b"
        elif root test -f "$b" -a ! -L "$b"; then
            root rm -f -- "$b"
            changed "remove backup $b"
        fi
    done
}

# Rewrites the manifest with only its USBGuard records (plain --uninstall:
# the daemon's files and directories are gone, USBGuard's stay recorded for a
# later --uninstall --restore-usbguard).
manifest_keep_usbguard_only() {
    [[ -e $MANIFEST ]] || return 0
    local kind path rest
    : >"$TMP/manifest"
    while read -r kind path rest; do
        if [[ $kind == enabled || $path == "$USBGUARD_DIR"/* ]]; then
            printf '%s %s%s\n' "$kind" "$path" "${rest:+ $rest}" >>"$TMP/manifest"
        fi
    done < <(manifest_lines)
    if [[ -s $TMP/manifest ]]; then
        root install -m 0644 -o root -g root -- "$TMP/manifest" "$MANIFEST"
    else
        root rm -f -- "$MANIFEST"
        root rmdir -- "$MANIFEST_DIR" 2>/dev/null || true
    fi
}

remove_created_dirs() {
    local kind path extra
    local -a dirs=()
    while read -r kind path extra; do
        [[ $kind == dir ]] && contains "$path" "${MANAGED_DIRS[@]}" && dirs=("$path" "${dirs[@]}")
    done < <(manifest_lines)
    for path in "${dirs[@]}"; do
        if ((DRY_RUN)); then
            planned "remove directory $path if empty"
        elif [[ -d $path ]] && root rmdir -- "$path" 2>/dev/null; then
            changed "remove empty directory $path"
        fi
    done
}

uninstall_user_parts() {
    local state reachable=0
    user_manager_reachable && reachable=1
    state=$(user_unit_state)
    if [[ $state == enabled ]] || { ((reachable)) && systemctl --user is-active --quiet "$UNIT_NAME"; }; then
        if ((DRY_RUN)); then
            planned "stop and disable $UNIT_NAME for $(id -un)"
        elif ((reachable)); then
            systemctl --user disable --now "$UNIT_NAME"
            changed "stop and disable user unit $UNIT_NAME"
        else
            systemctl --user --root=/ disable "$UNIT_NAME"
            changed "disable user unit $UNIT_NAME"
        fi
    fi
    if ((PLASMA)) || [[ -e $WIDGET_DEST || -L $WIDGET_DEST ]]; then
        if ((PLASMA)); then tray_update remove; fi
        if [[ -L $WIDGET_DEST ]]; then
            if ((DRY_RUN)); then planned "remove the --dev link $WIDGET_DEST"; else
                rm -f -- "$WIDGET_DEST"
                changed "remove widget link $WIDGET_DEST"
            fi
        elif [[ -e $WIDGET_DEST ]]; then
            if ((DRY_RUN)); then
                planned "remove widget $PLASMOID_ID (kpackagetool6 -t Plasma/Applet -r)"
            elif have kpackagetool6 && kpackage -r "$PLASMOID_ID" >/dev/null; then
                changed "remove widget $PLASMOID_ID (kpackagetool6)"
            else
                rm -rf -- "$WIDGET_DEST"
                changed "remove widget directory $WIDGET_DEST"
            fi
        fi
    fi
    remove_icons
    revert_kde_notice
    remove_created_user_dirs
}

uninstall_system_parts() {
    local need=0
    [[ -e $BIN_PATH || -e $UNIT_PATH ]] && need=1
    if manifest_has_path "$BIN_PATH" || manifest_has_path "$UNIT_PATH"; then need=1; fi
    if ((need)); then
        if ((!DRY_RUN)); then
            confirm "Remove $BIN_PATH and $UNIT_PATH (sudo)?" || die "declined: the daemon stays installed"
        fi
        restore_managed_file "$BIN_PATH"
        restore_managed_file "$UNIT_PATH"
    fi
    remove_hide_blocked
    remove_created_dirs
    if ((!DRY_RUN)) && user_manager_reachable; then
        systemctl --user daemon-reload || true
    fi
    if ((RESTORE_USBGUARD)); then
        restore_usbguard
        if ((!DRY_RUN)) && [[ -e $MANIFEST ]]; then
            root rm -f -- "$MANIFEST"
            root rmdir -- "$MANIFEST_DIR" 2>/dev/null || true
            changed "remove $MANIFEST"
        fi
        return 0
    fi
    if manifest_has_usbguard; then
        info "USBGuard stays installed and enforcing with the configuration install.sh set up;"
        info "--uninstall --restore-usbguard restores its original files and disables what install.sh enabled"
    fi
    if ((!DRY_RUN)); then
        manifest_keep_usbguard_only
    fi
    return 0
}

restore_usbguard() {
    local kind unit extra
    local -a units=()
    while read -r kind unit extra; do
        [[ $kind == enabled ]] && contains "$unit" "${USBGUARD_UNITS[@]}" && units=("$unit" "${units[@]}")
    done < <(manifest_lines)
    if ((${#units[@]} == 0)) && ! manifest_has_usbguard files; then
        info "nothing to restore for USBGuard: install.sh didn't change its configuration"
        return 0
    fi
    ((DRY_RUN)) || confirm "Restore USBGuard's original configuration and disable ${units[*]:-nothing}?" ||
        die "declined: USBGuard stays as it is"
    for unit in "${units[@]}"; do
        if ((DRY_RUN)); then
            planned "stop and disable $unit"
        else
            if root systemctl disable --now "$unit"; then
                changed "stop and disable $unit"
            else
                warn "could not disable $unit: it stays as it is"
            fi
        fi
    done
    restore_managed_file "$RULES_FILE"
    restore_managed_file "$DAEMON_CONF"
    local state
    state=$(unit_file_state usbguard.service)
    if [[ $state == enabled ]] && manifest_has_usbguard files; then
        warn "usbguard.service stays enabled (install.sh didn't enable it): the restored configuration applies when it restarts"
    fi
}

do_uninstall() {
    preflight
    step "Uninstall"
    uninstall_user_parts
    uninstall_system_parts
    summary
}

# --- main ----------------------------------------------------------------------------------
parse_args() {
    while (($#)); do
        case $1 in
        --binary | --test-assets | --test-policy | --test-input-devices)
            (($# >= 2)) || usage_error "$1 needs a path"
            ARGS_TEXT+=" $1 PATH"
            ;;
        *) ARGS_TEXT+=" $1" ;;
        esac
        case $1 in
        --yes | -y) ASSUME_YES=1 ;;
        --dev) DEV=1 ;;
        --dry-run) DRY_RUN=1 ;;
        --no-start) NO_START=1 ;;
        --no-usbguard-setup) NO_USBGUARD_SETUP=1 ;;
        --keep-kde-usb-notice) KEEP_KDE_NOTICE=1 ;;
        --disable-kde-usb-notice) DISABLE_KDE_NOTICE=1 ;;
        --no-hide-blocked) NO_HIDE_BLOCKED=1 ;;
        --uninstall) UNINSTALL=1 ;;
        --restore-usbguard) RESTORE_USBGUARD=1 ;;
        --binary) BINARY_ARG=$2 ;;
        --test-assets) TEST_ASSETS=$2 ;;
        --test-policy) TEST_POLICY=$2 ;;
        --test-input-devices) INPUT_DEVICES=$2 ;;
        -h | --help)
            usage
            exit 0
            ;;
        *) usage_error "unknown option: $1" ;;
        esac
        case $1 in
        --binary | --test-assets | --test-policy | --test-input-devices) shift ;;
        esac
        shift
    done
    if ((RESTORE_USBGUARD && !UNINSTALL)); then
        usage_error "--restore-usbguard only goes with --uninstall"
    fi
    if ((UNINSTALL)) && ((DEV || KEEP_KDE_NOTICE || DISABLE_KDE_NOTICE || NO_USBGUARD_SETUP || NO_HIDE_BLOCKED)) ||
        [[ $UNINSTALL == 1 && -n $BINARY_ARG ]]; then
        usage_error "--uninstall takes only --yes, --dry-run and --restore-usbguard"
    fi
    if ((KEEP_KDE_NOTICE && DISABLE_KDE_NOTICE)); then
        usage_error "--keep-kde-usb-notice and --disable-kde-usb-notice contradict each other"
    fi
    if [[ -n $TEST_POLICY && ! -f $TEST_POLICY ]]; then
        usage_error "--test-policy $TEST_POLICY: no such file"
    fi
    if [[ $INPUT_DEVICES != /proc/bus/input/devices && ! -f $INPUT_DEVICES ]]; then
        usage_error "--test-input-devices $INPUT_DEVICES: no such file"
    fi
    return 0
}

main() {
    parse_args "$@"
    if ((EUID == 0)); then
        die "run install.sh as your normal user, not as root: it uses sudo itself for the system parts"
    fi
    manifest_validate
    TMP=$(mktemp -d "${TMPDIR:-/tmp}/usb-sentinel-install.XXXXXX")
    trap cleanup EXIT
    if ((UNINSTALL)); then
        do_uninstall
    else
        do_install
    fi
}

main "$@"
