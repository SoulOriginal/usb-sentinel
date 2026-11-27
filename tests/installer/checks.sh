#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# checks.sh - scenarios and assertions for install.sh (design §13.3).
#
# run.sh starts one fresh container per scenario and runs this script in it as
# root. install.sh itself always runs as the unprivileged user "tester", with
# no terminal, through run_installer below.
#
# Usage: checks.sh fresh | kde | dryrun | preconfigured | policy | build | conf
#
#   fresh          install with --yes --no-start on a system with nothing
#                  installed, run it again (no changes), --dev and
#                  --no-hide-blocked (the udev rule removed and put back),
#                  then --uninstall --restore-usbguard
#   kde            KDE's "USB Device Detected" notice: off on the first
#                  install (kded5rc, or a kded stand-in on the session bus),
#                  the value before recorded; re-runs leave it as the user
#                  set it; --keep-kde-usb-notice on a first install; unset,
#                  true and false put back by --uninstall; without
#                  kwriteconfig6; an older run's kded6rc group removed; kded
#                  refusing the change: not counted, tried again next run
#   dryrun         --dry-run (install and uninstall), a run without --yes and
#                  without a terminal, a run as root: nothing changes at all
#   preconfigured  USBGuard already installed, enabled and hand-configured:
#                  install and uninstall leave all of it untouched
#   policy         empty generated policy is refused under --yes and left
#                  alone with --no-usbguard-setup; a hub-only policy is written
#                  with a warning; device names with control characters never
#                  reach the terminal; --uninstall keeps USBGuard enforcing and
#                  a later --uninstall --restore-usbguard restores it
#   build          install.sh builds the daemon from vendored Go sources (a
#                  stub module), installing Go and, where the distro's Go is
#                  too old, letting Go fetch its toolchain; the build is
#                  reproducible and leaves no Go caches behind
#   conf           a hand-edited daemon conf gets exactly the three lines
#                  changed and is restored byte for byte; usbguard-dbus is
#                  enabled (configured and unconfigured USBGuard), recorded and
#                  disabled again; rules added after install are kept on
#                  restore; masked bridge, missing daemon conf, RuleFile
#                  elsewhere and a tampered manifest stop the run; a stale
#                  temp file is removed; Arch: an out-of-date package
#                  database stops with the -Syu hint; Arch, openSUSE: a busy
#                  package manager (its lock held) stops with a hint
#
# Environment: ASSETS=stub (default; tests/installer/stub/ through
# install.sh --test-assets) or ASSETS=real (build and install from the
# checkout). Every install.sh run also gets --test-policy (a fixture with
# fictional devices) and --test-input-devices (a fixture), so the results don't
# depend on the test machine's USB and input devices.
set -euo pipefail

readonly SRC=/src
readonly TESTS=$SRC/tests/installer
readonly TUSER=tester
readonly THOME=/home/tester
readonly WORK=/var/tmp/usb-sentinel-test # snapshots; not part of any snapshot
readonly MOCK_DIR=$WORK/mock             # owned by tester: mock call log, state
readonly MOCK_LOG=$MOCK_DIR/calls.log
readonly MOCK_STATE=$MOCK_DIR/state
readonly ASSETS=${ASSETS:-stub}

readonly PLASMOID_ID=io.github.usbsentinel.tray
readonly BIN=/usr/local/bin/usb-sentinel
readonly UNIT=/usr/local/lib/systemd/user/usb-sentinel.service
readonly USBGUARD_DIR=/etc/usbguard
readonly RULES=$USBGUARD_DIR/rules.conf
readonly DAEMON_CONF=$USBGUARD_DIR/usbguard-daemon.conf
readonly MANIFEST=/var/lib/usb-sentinel/installed
readonly INSTALL_LOG=$THOME/.local/state/usb-sentinel/install.log
readonly WIDGET_DEST=$THOME/.local/share/plasma/plasmoids/$PLASMOID_ID
# kded's own settings file (KF6 keeps the KF5 name) and the one install.sh
# before 2026-11 wrote by mistake, with their install.sh state files
readonly KDED_RC=$THOME/.config/kded5rc
readonly OLD_KDED_RC=$THOME/.config/kded6rc
readonly KDE_NOTICE_STATE=$THOME/.local/state/usb-sentinel/kde-usb-notice
readonly OLD_KDED_STATE=$THOME/.local/state/usb-sentinel/kded-devicenotifications
readonly UDEV_RULE=/etc/udev/rules.d/99-usb-sentinel-hide-blocked.rules
readonly UDEV_RULE_SRC=$SRC/packaging/udev/99-usb-sentinel-hide-blocked.rules
readonly HIDE_UNIT_NAME=usb-sentinel-hide-blocked.service
readonly HIDE_UNIT=/etc/systemd/system/$HIDE_UNIT_NAME
readonly HIDE_UNIT_SRC=$SRC/packaging/systemd/$HIDE_UNIT_NAME
readonly HIDE_UNIT_LINK=/etc/systemd/system/usbguard.service.wants/$HIDE_UNIT_NAME
# The trigger install.sh plans for the devices blocked right now.
readonly UDEV_TRIGGER_BLOCKED="udevadm trigger --action=change --subsystem-match=usb --property-match=DEVTYPE=usb_device --attr-match=authorized=0"

# Paths left out of whole-system snapshots: kernel and runtime file systems,
# logs and package caches, the read-only checkout, this script's own files.
readonly PRUNE=(/proc /sys /dev /run /tmp /var/tmp /var/log /var/cache /src)
# Trees whose regular files are also compared by content.
readonly WATCHED=(/etc/usbguard /etc/systemd /etc/udev/rules.d /usr/local /var/lib/usb-sentinel "$THOME")

# --- family facts (independent of install.sh; confirmed in these images) ----

detect_family() {
    local id="" like=""
    # shellcheck disable=SC1091 # os-release of the container under test
    id=$(. /etc/os-release && printf '%s' "${ID:-}")
    # shellcheck disable=SC1091
    like=$(. /etc/os-release && printf '%s' "${ID_LIKE:-}")
    case " $id $like " in
    *" arch "* | *" manjaro "*) echo arch ;;
    *" debian "* | *" ubuntu "*) echo debian ;;
    *" fedora "*) echo fedora ;;
    *" suse "* | *" opensuse "*) echo suse ;;
    *) echo unknown ;;
    esac
}

FAMILY=$(detect_family)
readonly FAMILY
# PKG_AUTOCONFIG=1: the distro's usbguard package generates rules.conf from
# the connected devices and enables usbguard + usbguard-dbus by itself
# (Debian's postinst), so install.sh finds USBGuard already configured.
case $FAMILY in
arch) USBGUARD_PKGS=(usbguard) POLKIT_PKG=polkit AGENT_PKG=polkit-kde-agent GO_PKG=go PKG_AUTOCONFIG=0 ;;
debian) USBGUARD_PKGS=(usbguard) POLKIT_PKG=polkitd AGENT_PKG=polkit-kde-agent-1 GO_PKG=golang-go PKG_AUTOCONFIG=1 ;;
fedora) USBGUARD_PKGS=(usbguard usbguard-dbus) POLKIT_PKG=polkit AGENT_PKG=polkit-kde GO_PKG=golang PKG_AUTOCONFIG=0 ;;
suse) USBGUARD_PKGS=(usbguard usbguard-tools) POLKIT_PKG=polkit AGENT_PKG=polkit-kde-agent-6 GO_PKG=go PKG_AUTOCONFIG=0 ;;
*)
    echo "checks.sh: unsupported distribution" >&2
    exit 2
    ;;
esac
readonly USBGUARD_PKGS POLKIT_PKG AGENT_PKG GO_PKG PKG_AUTOCONFIG
# The package with plasmashell (each family's own: pacman -F, dpkg -c,
# dnf repoquery and zypper search --provides /usr/bin/plasmashell).
case $FAMILY in
suse) PLASMA_PKG=plasma6-workspace ;;
*) PLASMA_PKG=plasma-workspace ;;
esac
readonly PLASMA_PKG

if [[ $ASSETS == stub ]]; then
    ASSET_ARGS=(--test-assets "$TESTS/stub")
    WIDGET_SRC=$TESTS/stub/widget
    UNIT_SRC=$TESTS/stub/packaging/systemd/usb-sentinel.service
    BIN_SRC=$TESTS/stub/bin/usb-sentinel
else
    ASSET_ARGS=()
    WIDGET_SRC=$SRC/widget
    UNIT_SRC=$SRC/packaging/systemd/usb-sentinel.service
    BIN_SRC=""
fi
readonly ASSET_ARGS WIDGET_SRC UNIT_SRC BIN_SRC

# --- reporting --------------------------------------------------------------

PASSED=0
FAILED=0
ok() {
    PASSED=$((PASSED + 1))
    printf '  ok    %s\n' "$1"
}
bad() {
    FAILED=$((FAILED + 1))
    printf '  FAIL  %s\n' "$1"
}
check() { # DESCRIPTION COMMAND... : the command's status decides
    local desc=$1
    shift
    if "$@"; then ok "$desc"; else bad "$desc"; fi
}
check_not() { # DESCRIPTION COMMAND... : passes when the command fails
    local desc=$1
    shift
    if "$@"; then bad "$desc"; else ok "$desc"; fi
}
section() { printf '\n== %s\n' "$1"; }
finish() {
    printf '\n%s: %d passed, %d failed\n' "$SCENARIO" "$PASSED" "$FAILED"
    ((PASSED > 0 && FAILED == 0)) # a scenario where no check ran has proved nothing
}

# --- helpers ----------------------------------------------------------------

WITH_PLASMA=0    # put the Plasma mocks (mock-bin/) on install.sh's PATH
WITH_MOCK_SUDO=0 # put a sudo that records and refuses (mock-sudo/) first
INSTALLER=$SRC/install.sh
USE_ASSETS=1 # pass ASSET_ARGS (--test-assets) to install.sh
MOCK_POLICY=$TESTS/fixtures/desktop.rules        # --test-policy ("" = the real one)
INPUT_FIXTURE=$TESTS/fixtures/input-none.txt     # --test-input-devices
MOCK_PLASMA_LOCKED=""
HIDE_PKG_VERSION=0 # package tools first that hide usbguard's version (hide_pkg_version)
# The mock desktop's Plasma (WITH_PLASMA): its package at this version
# (fake_plasma_package; "" = no package, as for a Plasma built from source),
# no display unless SESSION_DISPLAY (NAME=VALUE) gives one, and Qt's minimal
# platform plugin unless NO_QPA_MINIMAL=1 (mock-bin/plasmashell).
PLASMA_PKG_VERSION=6.7.5
SESSION_DISPLAY=""
NO_QPA_MINIMAL=0
# The Go toolchain and module cache (every scenario builds the daemon): run.sh's
# podman volume, or a plain directory without one. Two parts, see run_installer:
# GOENV names an env file whose GOPROXY serves downloads from the cache first, and
# tests/installer/go-cache-bin/go makes Go write new downloads into it.
GO_CACHE_DIR=/var/cache/usb-sentinel-go
EXTRA_PATH=""      # a directory first on install.sh's PATH (a fake kded6)
NO_KWRITECONFIG=0  # the Plasma mocks without kwriteconfig6 (no_kwriteconfig_bin)
QUIET=0 # don't copy install.sh's output into the log (real device names)
RC=0
OUT=""

# Runs install.sh as tester without a terminal; output in $OUT, status in $RC.
run_installer() { # LABEL ARGS...
    local label=$1
    shift
    local path=/usr/local/bin:/usr/bin:/bin:/usr/local/sbin:/usr/sbin:/sbin
    if ((WITH_PLASMA && NO_KWRITECONFIG)); then
        path=$(no_kwriteconfig_bin):$path
    elif ((WITH_PLASMA)); then
        path=$TESTS/mock-bin:$path
    fi
    ((WITH_MOCK_SUDO)) && path=$TESTS/mock-sudo:$path
    ((HIDE_PKG_VERSION)) && path=$WORK/no-pkg-version:$path
    if ((WITH_PLASMA)) && [[ -n $PLASMA_PKG_VERSION ]]; then
        fake_plasma_package
        path=$WORK/plasma-pkg:$path
    fi
    # The shim (go-cache-bin/go) joins PATH only once the distro's Go is
    # installed: earlier it would make install.sh believe Go is there and skip the
    # package. That first build still reads the cache through GOENV, it just can't
    # add to it.
    PATH=$path command -v go >/dev/null && path=$TESTS/go-cache-bin:$path
    [[ -z $EXTRA_PATH ]] || path=$EXTRA_PATH:$path
    OUT=$WORK/$label.out
    local -a test_args=(--test-input-devices "$INPUT_FIXTURE") session=()
    [[ -z $SESSION_DISPLAY ]] || session+=("$SESSION_DISPLAY")
    ((NO_QPA_MINIMAL)) && session+=(MOCK_NO_QPA_MINIMAL=1)
    ((USE_ASSETS)) && test_args+=("${ASSET_ARGS[@]}")
    [[ -n $MOCK_POLICY ]] && test_args+=(--test-policy "$MOCK_POLICY")
    printf '\n-- install.sh %s\n' "$*"
    set +e
    # shellcheck disable=SC2024 # the harness (root) owns the output file on purpose
    sudo -u "$TUSER" env -i HOME="$THOME" USER="$TUSER" LOGNAME="$TUSER" \
        PATH="$path" LANG=C.UTF-8 TERM=dumb \
        USB_SENTINEL_GO_CACHE="$GO_CACHE_DIR" GOENV="$GO_CACHE_DIR/env" \
        MOCK_LOG="$MOCK_LOG" MOCK_STATE="$MOCK_STATE" MOCK_PLASMA_LOCKED="$MOCK_PLASMA_LOCKED" \
        "${session[@]}" "$INSTALLER" "$@" "${test_args[@]}" </dev/null >"$OUT" 2>&1
    RC=$?
    set -e
    if ((QUIET)); then echo "   (output not logged: it lists this machine's real USB devices)"; else sed 's/^/   | /' "$OUT"; fi
    printf '   (exit %d)\n' "$RC"
}

as_tester() { sudo -u "$TUSER" env -i HOME="$THOME" PATH=/usr/bin:/bin "$@"; }

# No kwriteconfig6 for install.sh (on, off): the Plasma mocks without it
# (NO_KWRITECONFIG, no_kwriteconfig_bin), and the real one, which the polkit
# agent's packages bring along, moved aside meanwhile.
hide_kwriteconfig() { # on|off
    local d
    for d in /usr/bin /bin /usr/local/bin; do
        if [[ $1 == on && -e $d/kwriteconfig6 && ! -L $d/kwriteconfig6 ]]; then
            mv "$d/kwriteconfig6" "$d/kwriteconfig6.checks-hidden"
        elif [[ $1 == off && -e $d/kwriteconfig6.checks-hidden ]]; then
            mv "$d/kwriteconfig6.checks-hidden" "$d/kwriteconfig6"
        fi
    done
    if [[ $1 == on ]]; then NO_KWRITECONFIG=1; else NO_KWRITECONFIG=0; fi
}
no_kwriteconfig_found() { ! sudo -u "$TUSER" env -i PATH="$(no_kwriteconfig_bin):/usr/local/bin:/usr/bin:/bin" bash -c 'command -v kwriteconfig6' >/dev/null; }

# The Plasma mocks of mock-bin/ but kwriteconfig6 (linked: mock-bin/busctl's
# kded still writes its own file with it), for a desktop without it.
no_kwriteconfig_bin() {
    local dir=$WORK/mock-bin-no-kwriteconfig f
    if [[ ! -d $dir ]]; then
        mkdir -p "$dir"
        for f in "$TESTS"/mock-bin/*; do
            [[ ${f##*/} == kwriteconfig6 ]] || ln -s "$f" "$dir/${f##*/}"
        done
        chmod 0755 "$dir"
    fi
    printf '%s' "$dir"
}

output_has() { grep -qF -- "$1" "$OUT"; }
output_lacks() { ! grep -qF -- "$1" "$OUT"; }
log_has() { [[ -f $INSTALL_LOG ]] && grep -qF -- "$1" "$INSTALL_LOG"; }
mock_called() { [[ -f $MOCK_LOG ]] && grep -qE -- "$1" "$MOCK_LOG"; }
mock_calls() { if [[ -f $MOCK_LOG ]]; then grep -cE -- "$1" "$MOCK_LOG" || true; else echo 0; fi; }
rc_is() { [[ $RC -eq $1 ]]; }
rc_nonzero() { [[ $RC -ne 0 ]]; }

pkg_installed() {
    case $FAMILY in
    arch) pacman -Q "$1" >/dev/null 2>&1 ;;
    debian) [[ $(dpkg-query -W -f='${Status}' "$1" 2>/dev/null) == "install ok installed" ]] ;;
    fedora | suse) rpm -q "$1" >/dev/null 2>&1 ;;
    esac
}

install_pkgs_as_root() { # the harness itself installs packages (not install.sh)
    case $FAMILY in
    arch) pacman -S --noconfirm --needed "$@" >/dev/null ;;
    debian) DEBIAN_FRONTEND=noninteractive apt-get install -y -q "$@" >/dev/null ;;
    fedora) dnf install -y -q "$@" >/dev/null ;;
    suse) zypper --non-interactive --quiet install "$@" >/dev/null ;;
    esac
}

unit_enabled() { [[ $(systemctl is-enabled "$1" 2>/dev/null) == enabled ]]; }
user_unit_enabled() {
    [[ $(as_tester systemctl --user --root=/ is-enabled usb-sentinel.service 2>/dev/null) == enabled ]]
}

same_file() { [[ -f $1 && -f $2 && $(sha256sum <"$1") == $(sha256sum <"$2") ]]; }
mode_owner() { [[ $(stat -c '%a %U:%G' "$1" 2>/dev/null) == "$2" ]]; }
conf_has() { grep -qxE "[[:space:]]*$1[[:space:]]*=[[:space:]]*$2[[:space:]]*" "$DAEMON_CONF"; }

# Package files under /etc/usbguard whose content, mode or owner no longer
# match what the package shipped, as the package manager sees it.
pkg_modified_files() {
    local line flags path
    case $FAMILY in
    arch)
        pacman -Qkk "${USBGUARD_PKGS[@]}" 2>/dev/null |
            sed -n -E 's#^(backup file: |warning: )?[^:]+: (/etc/usbguard/[^ ]+) \((Size|SHA256 checksum|Permissions|UID|GID) mismatch\).*#\2#p'
        ;;
    fedora | suse)
        rpm -V "${USBGUARD_PKGS[@]}" 2>/dev/null | while read -r line; do
            flags=${line%% *}
            path=${line##* }
            [[ $path == /etc/usbguard/* ]] || continue
            # rpm -V flags SM5DLUGTP: size, mode, digest, user, group count;
            # the mtime (T) alone does not.
            if [[ $flags == missing || ${flags:0:3} != "..." || ${flags:5:2} != ".." ]]; then
                echo "$path"
            fi
        done
        ;;
    debian)
        dpkg-query -W -f='${Conffiles}\n' "${USBGUARD_PKGS[@]}" 2>/dev/null | while read -r path sum _; do
            [[ $path == /etc/usbguard/* ]] || continue
            if [[ ! -f $path || $(md5sum <"$path") != "$sum  -" ]]; then
                echo "$path"
            fi
        done
        ;;
    esac | LC_ALL=C sort -u
}

pkg_owned() {
    case $FAMILY in
    arch) pacman -Qo "$1" >/dev/null 2>&1 ;;
    debian) dpkg -S "$1" >/dev/null 2>&1 ;;
    fedora | suse) rpm -qf "$1" >/dev/null 2>&1 ;;
    esac
}

backups_of() { find "$(dirname "$1")" -maxdepth 1 -name "$(basename "$1").usb-sentinel.bak-*" 2>/dev/null | LC_ALL=C sort; }
first_line() { sed -n 1p; } # reads all input: no SIGPIPE under pipefail, unlike head -n 1
all_backups() { find / -xdev \( -path /proc -o -path /sys -o -path /src \) -prune -o -name '*.usb-sentinel.bak-*' -print 2>/dev/null; }
no_backups() { [[ -z $(all_backups) ]]; }
owned_by_root() { [[ $(stat -c %U "$1" 2>/dev/null) == root ]]; }
no_user_unit_links() { [[ -z $(find "$THOME/.config/systemd" -lname '*usb-sentinel.service' 2>/dev/null) ]]; }
manifest_mentions_usbguard() { [[ -f $MANIFEST ]] && grep -q usbguard "$MANIFEST"; }
widget_is_dev_link() { [[ -L $WIDGET_DEST && $(readlink "$WIDGET_DEST") == "$WIDGET_SRC" ]]; }
binary_runs() { "$BIN" --version >/dev/null 2>&1; }
mock_never_called() { [[ ! -f $MOCK_LOG ]] || ! grep -qE -- "$1" "$MOCK_LOG"; }

# Snapshot: metadata of every file on the root file system plus content hashes
# of the watched trees. Two equal snapshots mean "no file changed at all".
snapshot() { # FILE
    local -a expr=() watched=()
    local p
    for p in "${PRUNE[@]}"; do expr+=(-path "$p" -o); done
    unset 'expr[${#expr[@]}-1]'
    for p in "${WATCHED[@]}"; do [[ -e $p ]] && watched+=("$p"); done
    {
        find / -xdev \( "${expr[@]}" \) -prune -o -printf 'meta %y %m %u:%g %s %T@ %p -> %l\n'
        if ((${#watched[@]})); then
            find "${watched[@]}" -xdev -type f -exec sha256sum {} + | sed 's/^/hash /'
        fi
    } | LC_ALL=C sort >"$1"
}

same_snapshot() { # BEFORE AFTER : prints up to 40 differing lines
    if [[ $(sha256sum <"$1") == $(sha256sum <"$2") ]]; then return 0; fi
    LC_ALL=C comm -3 "$1" "$2" | sed -n '1,40s/^/        diff: /p'
    return 1
}

# Files, symlinks and directories of the watched trees.
watched_files() { # FILE
    local p
    local -a watched=()
    for p in "${WATCHED[@]}"; do [[ -e $p ]] && watched+=("$p"); done
    {
        if ((${#watched[@]})); then
            find "${watched[@]}" -xdev \( -type f -o -type l -o -type d \) -printf '%p\n'
        fi
    } | LC_ALL=C sort >"$1"
}

# Files, symlinks and directories that appeared between two watched_files
# lists and are neither owned by a package nor expected to stay.
unexpected_new_files() { # BEFORE AFTER
    local f
    LC_ALL=C comm -13 "$1" "$2" | while IFS= read -r f; do
        # the install log is kept on purpose as a record, with its directories
        [[ $f == "$INSTALL_LOG" || $f == "$THOME/.local" || $f == "$THOME/.local/state" ||
            $f == "$THOME/.local/state/usb-sentinel" ]] && continue
        [[ $f == "$THOME/.cache" || $f == "$THOME"/.cache/* ]] && continue
        # Directories under /usr/local other than install.sh's own come from
        # package scripts (Debian's fontconfig, sgml-base, xml-core).
        if [[ -d $f && $f == /usr/local/* && $f != /usr/local/bin && $f != /usr/local/lib &&
            $f != /usr/local/lib/systemd && $f != /usr/local/lib/systemd/user ]]; then
            continue
        fi
        # Under /etc/systemd only our and USBGuard's units count; the rest are
        # presets the package manager applied for other packages.
        if [[ $f == /etc/systemd/* && $f != *usbguard* && $f != *usb-sentinel* ]]; then
            continue
        fi
        if ((PKG_AUTOCONFIG)); then
            # created by the package's own postinst, not by install.sh
            [[ $f == "$RULES" || $f == "$USBGUARD_DIR"/IPCAccessControl.d/* ]] && continue
            [[ $f == /etc/systemd/system/*/usbguard*.service || $f == /etc/systemd/system/*usbguard*.service ]] && continue
        fi
        pkg_owned "$f" && continue
        echo "$f"
    done
}

prepare() {
    mkdir -p "$WORK" "$MOCK_DIR"
    chown "$TUSER" "$MOCK_DIR"
    chmod 0755 "$WORK"
    install -d -o "$TUSER" -m 0755 "$GO_CACHE_DIR" "$GO_CACHE_DIR/mod"
    # Go reads downloads (the toolchain) from the cache first and falls back to the
    # real proxy; checksums are still checked against sum.golang.org.
    printf 'GOPROXY=file://%s/mod/cache/download,https://proxy.golang.org\n' "$GO_CACHE_DIR" >"$GO_CACHE_DIR/env"
    chmod 0644 "$GO_CACHE_DIR/env"
}

icons_absent() { [[ -z $(find "$THOME/.local/share/icons" -name 'usbguard-*-symbolic.svg' 2>/dev/null) ]]; }

tray_has_widget() { [[ -f $MOCK_STATE/tray-items ]] && grep -qxF "$PLASMOID_ID" "$MOCK_STATE/tray-items"; }

last_tray_script() {
    local f
    f=$(find "$MOCK_STATE/scripts" -name '*.js' 2>/dev/null | LC_ALL=C sort | tail -n 1)
    [[ -n $f ]] && cat "$f"
}

tray_script_ok() { # ACTION: the recorded script names our id, the action and the tray keys
    local js
    js=$(last_tray_script) || return 1
    [[ $js == *"var pluginId = \"$PLASMOID_ID\";"* && $js == *"var action = \"$1\";"* &&
        $js == *'"extraItems"'* && $js == *'"knownItems"'* && $js == *writeConfig* &&
        $js != *'"hiddenItems"'* && $js != *'"shownItems"'* ]]
}

widget_matches_source() {
    [[ -d $WIDGET_DEST && ! -L $WIDGET_DEST ]] || return 1
    (cd "$WIDGET_SRC" && find . -type f -exec sha256sum {} +) >"$WORK/widget.sums"
    (cd "$WIDGET_DEST" && sha256sum -c --quiet "$WORK/widget.sums" >/dev/null 2>&1)
}

kded_autoload() { # prints the autoload value in [Module-devicenotifications] of kded5rc
    [[ -f $KDED_RC ]] || return 0
    sed -n '/^\[Module-devicenotifications\]$/,/^\[/{s/^autoload=//p}' "$KDED_RC"
}
kde_state_has() { [[ -f $KDE_NOTICE_STATE ]] && grep -qxF -- "$1" "$KDE_NOTICE_STATE"; }
# The kded stand-in of mock-bin/busctl: on the session bus with its modules
# loaded (start), or gone (stop).
mock_kded() { # start|stop
    mkdir -p "$MOCK_STATE"
    chown "$TUSER" "$MOCK_STATE"
    if [[ $1 == start ]]; then
        touch "$MOCK_STATE/kded-running" "$MOCK_STATE/kded-loaded"
    else
        rm -f "$MOCK_STATE/kded-running" "$MOCK_STATE/kded-loaded"
    fi
}
mock_kded_loaded() { [[ -e $MOCK_STATE/kded-loaded ]]; }
as_tester_write() { # FILE CONTENT: a file of tester's (CONTENT and a newline), as tester would have it
    mkdir -p "$(dirname "$1")"
    printf '%s\n' "$2" >"$1"
    chown -R "$TUSER" "$THOME/.config" "$THOME/.local"
}

# Control characters other than tab, newline and CR (package managers print
# progress with CR; device names never reach the output raw).
no_escape_bytes() { ! LC_ALL=C grep -q "$(printf '[\001-\010\013\014\016-\037\177]')" "$OUT"; }

# --- shared assertions ------------------------------------------------------

assert_packages() {
    local p
    for p in "${USBGUARD_PKGS[@]}" "$POLKIT_PKG"; do
        check "package $p installed" pkg_installed "$p"
    done
    if ((WITH_PLASMA)); then
        check "polkit agent package $AGENT_PKG installed (Plasma present)" pkg_installed "$AGENT_PKG"
    fi
    if [[ $ASSETS == real ]]; then
        check "go package $GO_PKG installed (build from source)" pkg_installed "$GO_PKG"
    fi
}

assert_daemon_installed() {
    check "$BIN executable" test -x "$BIN"
    check "$BIN mode 755 root:root" mode_owner "$BIN" "755 root:root"
    if [[ -n $BIN_SRC ]]; then
        check "$BIN is the given binary" same_file "$BIN" "$BIN_SRC"
    fi
    check "$BIN --version runs" binary_runs
    check "user unit at $UNIT" same_file "$UNIT" "$UNIT_SRC"
    check "$UNIT mode 644 root:root" mode_owner "$UNIT" "644 root:root"
    check "user unit enabled for $TUSER" user_unit_enabled
}

assert_usbguard_configured() { # FIXTURE: expected rules.conf content when install.sh generated it
    check "usbguard.service enabled" unit_enabled usbguard.service
    check "usbguard-dbus.service enabled" unit_enabled usbguard-dbus.service
    check "$RULES non-empty" test -s "$RULES"
    check "$RULES mode 600 root:root" mode_owner "$RULES" "600 root:root"
    check "ImplicitPolicyTarget=block" conf_has ImplicitPolicyTarget block
    check "PresentDevicePolicy=apply-policy" conf_has PresentDevicePolicy apply-policy
    check "InsertedDevicePolicy=apply-policy" conf_has InsertedDevicePolicy apply-policy
    if ((!PKG_AUTOCONFIG)); then
        check "$RULES is the generated policy" same_file "$RULES" "$1"
    fi
}

# Every package file changed under /etc/usbguard has a backup, and the log
# names the file and its backup.
assert_backups() {
    local f b n=0
    while IFS= read -r f; do
        [[ -n $f ]] || continue
        n=$((n + 1))
        b=$(backups_of "$f" | first_line)
        check "backup exists for changed $f" test -n "$b"
        if [[ -n $b ]]; then
            check "backup $b root-owned" owned_by_root "$b"
            check "install log names $f" log_has "$f"
            check "install log names $b" log_has "$b"
        fi
    done < <(pkg_modified_files)
    if ((PKG_AUTOCONFIG)); then
        check "no package file under /etc/usbguard changed" test "$n" -eq 0
    else
        check "rules.conf counted as changed (package ships it empty)" test "$n" -ge 1
    fi
}

assert_log_lists_changes() { # PACKAGES missing before the run
    local p
    check "install log exists" test -s "$INSTALL_LOG"
    check "install log names $BIN" log_has "$BIN"
    check "install log names $UNIT" log_has "$UNIT"
    check "install log names the user unit" log_has "usb-sentinel.service"
    for p in "$@"; do
        check "install log names installed package $p" log_has "$p"
    done
    if ((!PKG_AUTOCONFIG)); then
        check "install log names $RULES" log_has "$RULES"
        check "install log names usbguard.service" log_has "usbguard.service"
        check "install log names usbguard-dbus.service" log_has "usbguard-dbus.service"
    fi
    if ((WITH_PLASMA)); then
        check "install log names the widget" log_has "$PLASMOID_ID"
        check "install log names the tray" log_has "tray"
    fi
}

assert_uninstalled() {
    check "$BIN removed" test ! -e "$BIN"
    check "$UNIT removed" test ! -e "$UNIT"
    check "$UDEV_RULE removed" test ! -e "$UDEV_RULE"
    check "$HIDE_UNIT removed, and its enable link" test ! -e "$HIDE_UNIT" -a ! -L "$HIDE_UNIT_LINK"
    check_not "user unit no longer enabled" user_unit_enabled
    check "no symlink to the user unit left" no_user_unit_links
    check "widget removed" test ! -e "$WIDGET_DEST"
    check "$MANIFEST removed" test ! -e "$MANIFEST"
    check "no *.usb-sentinel.bak-* left" no_backups
}

# The udev rule: installed from packaging/udev, recorded, checked with
# udevadm verify where it exists; no udev runs in these containers, so the
# reload and the trigger are skipped (tests/udev covers what the rule does).
assert_udev_rule_installed() {
    local version
    check "$UDEV_RULE installed from packaging/udev" same_file "$UDEV_RULE" "$UDEV_RULE_SRC"
    check "$UDEV_RULE mode 644 root:root" mode_owner "$UDEV_RULE" "644 root:root"
    check "manifest records the udev rule" manifest_has "created $UDEV_RULE"
    check "install log names the udev rule" log_has "install $UDEV_RULE"
    version=$(udevadm --version 2>/dev/null || true)
    version=${version%%[!0-9]*}
    if ((${version:-0} >= 254)); then
        check "preflight: the rule passes udevadm verify (udev $version)" \
            output_has "udev rule 99-usb-sentinel-hide-blocked.rules passes udevadm verify"
    else
        check "preflight: udev ${version:-?} has no udevadm verify, said so" output_has "is not checked"
    fi
    check "no udev running here: reload and trigger skipped, said so" output_has "udev is not running here"
    check "no note about USBGuard warnings without a trigger" output_lacks "Ignoring unknown UEvent action"
    check "says already listed devices stay listed until replugged" output_has "stay listed until replugged"
    assert_hide_unit_installed
}

# The boot unit: installed from packaging/systemd, recorded, enabled (wanted
# by usbguard.service), clean for systemd-analyze verify.
assert_hide_unit_installed() {
    check "$HIDE_UNIT installed from packaging/systemd" same_file "$HIDE_UNIT" "$HIDE_UNIT_SRC"
    check "$HIDE_UNIT mode 644 root:root" mode_owner "$HIDE_UNIT" "644 root:root"
    check "manifest records the boot unit" manifest_has "created $HIDE_UNIT"
    check "$HIDE_UNIT_NAME enabled" unit_enabled "$HIDE_UNIT_NAME"
    check "usbguard.service wants it" bash -c "systemctl show -p Wants usbguard.service | grep -qw '$HIDE_UNIT_NAME'"
    check "install log names enabling it" log_has "enable $HIDE_UNIT_NAME"
    check "systemd-analyze verify: no warnings" quiet_ok systemd-analyze verify "$HIDE_UNIT"
}

quiet_ok() { # COMMAND...: succeeds and prints nothing; its output if not
    local out rc=0
    out=$("$@" 2>&1) || rc=$?
    ((rc == 0)) && [[ -z $out ]] && return 0
    printf '%s\n' "$out" | sed 's/^/        /'
    return 1
}

usbguard_bin() {
    local f
    for f in /usr/bin/usbguard /usr/sbin/usbguard /bin/usbguard /sbin/usbguard; do
        [[ -x $f ]] && { printf '%s' "$f"; return 0; }
    done
    return 1
}

# A usbguard whose --version reports VERSION, or fails without VERSION (like
# USBGuard before 1.1.3); every other call goes to the real one (moved next
# to it). real_usbguard puts the real one back.
# shellcheck disable=SC2016 # $1 and $@ belong to the fake script
fake_usbguard_version() { # [VERSION]
    local bin
    bin=$(usbguard_bin)
    [[ -e $bin.real ]] || mv "$bin" "$bin.real"
    {
        printf '#!/bin/sh\n# checks.sh test fake of usbguard --version\nif [ "$1" = --version ]; then\n'
        if [[ -n ${1:-} ]]; then
            printf '    echo "usbguard %s compiled with:"\n    exit 0\n' "$1"
        else
            printf '    echo "usbguard: unrecognized option --version" >&2\n    exit 1\n'
        fi
        printf 'fi\nexec %s.real "$@"\n' "$bin"
    } >"$bin"
    chmod 0755 "$bin"
}
real_usbguard() {
    local bin
    bin=$(usbguard_bin)
    if [[ -e $bin.real ]]; then mv -f "$bin.real" "$bin"; fi
}

# Package tools, first on install.sh's PATH with HIDE_PKG_VERSION=1, that
# answer every query but the one for usbguard's version, so that the version
# is unknown; install.sh's root calls (sudo) still get the real ones.
# shellcheck disable=SC2016 # $1, $2, ${!#} and $@ belong to the mock scripts
hide_pkg_version() {
    local dir=$WORK/no-pkg-version tool real
    mkdir -p "$dir"
    for tool in pacman dpkg-query rpm; do
        real=$(command -v "$tool" 2>/dev/null) || continue
        {
            printf '#!/bin/bash\n# checks.sh test mock: hides the usbguard package version\n'
            case $tool in
            pacman) printf 'if [[ $# -eq 2 && $1 == -Q && $2 == usbguard ]]; then exit 1; fi\n' ;;
            dpkg-query) printf 'if [[ ${1:-} == -W && ${!#} == usbguard && $* == *Version* ]]; then exit 1; fi\n' ;;
            rpm) printf 'if [[ ${1:-} == -q && ${2:-} == --qf && ${!#} == usbguard ]]; then exit 1; fi\n' ;;
            esac
            printf 'exec %s "$@"\n' "$real"
        } >"$dir/$tool"
        chmod 0755 "$dir/$tool"
    done
    chmod 0755 "$dir"
}

# The mock desktop's Plasma package (WITH_PLASMA; the real Plasma is only in
# tests/kded's image): the family's package tool, first on install.sh's PATH,
# reports $PLASMA_PKG installed at $PLASMA_PKG_VERSION, the way the real one
# prints it (Debian with an epoch, every family with a release); every other
# query goes on to the next tool of that name on PATH.
# shellcheck disable=SC2016 # the expansions belong to the mock script
fake_plasma_package() {
    local dir=$WORK/plasma-pkg tool
    case $FAMILY in
    arch) tool=pacman ;;
    debian) tool=dpkg-query ;;
    *) tool=rpm ;;
    esac
    rm -rf "$dir"
    mkdir -p "$dir"
    {
        printf '#!/bin/bash\n# checks.sh test mock: %s %s installed\n' "$PLASMA_PKG" "$PLASMA_PKG_VERSION"
        printf 'pkg=%q version=%q\n' "$PLASMA_PKG" "$PLASMA_PKG_VERSION"
        case $tool in
        pacman)
            printf '%s\n' 'if [[ $# -eq 2 && $1 == -Q && $2 == "$pkg" ]]; then echo "$pkg $version-1"; exit 0; fi'
            ;;
        dpkg-query)
            cat <<'EOF'
if [[ ${1:-} == -W && ${!#} == "$pkg" ]]; then
    fmt='${Package}\t${Version}\n'
    for a in "$@"; do case $a in -f=* | --showformat=*) fmt=${a#*=} ;; esac; done
    fmt=${fmt//'${db:Status-Abbrev}'/ii }
    fmt=${fmt//'${Version}'/4:$version-1}
    fmt=${fmt//'${Package}'/$pkg}
    printf '%b' "$fmt"
    exit 0
fi
EOF
            ;;
        rpm)
            cat <<'EOF'
if [[ ${1:-} == -q && ${!#} == "$pkg" ]]; then
    fmt='%{NAME}-%{VERSION}-%{RELEASE}.x86_64\n'
    [[ ${2:-} == --qf ]] && fmt=$3
    fmt=${fmt//'%{NAME}'/$pkg}
    fmt=${fmt//'%{VERSION}'/$version}
    fmt=${fmt//'%{RELEASE}'/1.1}
    printf '%b' "$fmt"
    exit 0
fi
EOF
            ;;
        esac
        printf 'tool=%s\n' "$tool"
        cat <<'EOF'
self=$(cd -- "$(dirname -- "$0")" && pwd)
IFS=: read -ra dirs <<<"$PATH"
for d in "${dirs[@]}"; do
    [[ $d != "$self" && -x $d/$tool ]] && exec "$d/$tool" "$@"
done
echo "mock $tool: no $tool after it on PATH" >&2
exit 127
EOF
    } >"$dir/$tool"
    chmod 0755 "$dir/$tool" "$dir"
}

# ============================================================================

scenario_fresh() {
    WITH_PLASMA=1
    MOCK_POLICY=$TESTS/fixtures/desktop.rules
    snapshot "$WORK/pristine.snap"
    watched_files "$WORK/pristine.files"
    local -a pre_missing=()
    local p
    for p in "${USBGUARD_PKGS[@]}" "$POLKIT_PKG" "$AGENT_PKG"; do
        pkg_installed "$p" || pre_missing+=("$p")
    done

    section "fresh install: --yes --no-start"
    run_installer fresh --yes --no-start
    check "exit status 0" rc_is 0
    assert_packages
    assert_daemon_installed
    assert_usbguard_configured "$MOCK_POLICY"
    assert_backups
    assert_log_lists_changes "${pre_missing[@]}"
    if ((PKG_AUTOCONFIG)); then
        check "reports USBGuard as already configured" output_has "already configured"
    else
        check "showed the generated device list" output_has "Example Keyboard"
    fi
    check "kpackagetool6 installed the widget" mock_called "^kpackagetool6 -t Plasma/Applet -i "
    check "widget installed as a copy of the source" widget_matches_source
    check "evaluateScript sent to plasmashell" mock_called "^qdbus6 org.kde.plasmashell /PlasmaShell org.kde.PlasmaShell.evaluateScript "
    check "tray script adds the id to extraItems/knownItems only" tray_script_ok add
    check "widget in the (mock) system tray" tray_has_widget
    check "no tray icons installed into the icon theme" icons_absent
    check "install log names the manifest it created" log_has "create $MANIFEST"
    if [[ $ASSETS == stub ]]; then
        check "self-check report printed" output_has "stub, not checked"
    fi
    check "control characters from device names not printed" no_escape_bytes
    check "manifest root-owned" mode_owner "$MANIFEST" "644 root:root"
    assert_udev_rule_installed
    check "KDE's notice off: kded5rc [Module-devicenotifications] autoload=false" test "$(kded_autoload)" = false
    check "kded asked first, never started (busctl --auto-start=no)" \
        mock_called "^busctl --user --auto-start=no --timeout=10 call org.kde.kded6 /kded org.kde.kded6 isModuleAutoloaded s devicenotifications"
    check "no kded on the bus: written with kwriteconfig6" \
        mock_called "^kwriteconfig6 --file kded5rc --group Module-devicenotifications --key autoload false"
    check "says kded reads it at its next start" output_has "it reads the setting when it starts"
    check "never kded6rc" test ! -e "$OLD_KDED_RC"
    check "the value before recorded: unset" kde_state_has "autoload=unset"
    check "kded5rc recorded as not there before" kde_state_has "existed=no"
    check "install log names kded5rc" log_has "$KDED_RC"

    section "second run: nothing to do, no file changes"
    snapshot "$WORK/installed.snap"
    local installs_before
    installs_before=$(mock_calls '^kpackagetool6 .* -[iu] ')
    run_installer second --yes --no-start
    check "exit status 0" rc_is 0
    check "reports nothing to do" output_has "Nothing to do"
    snapshot "$WORK/second.snap"
    check "no file changed (checksums and metadata)" same_snapshot "$WORK/installed.snap" "$WORK/second.snap"
    check "widget not reinstalled" test "$(mock_calls '^kpackagetool6 .* -[iu] ')" -eq "$installs_before"
    check "udev rule up to date" output_has "up to date: $UDEV_RULE"
    check "KDE's notice left as it is (off)" output_has "KDE's notice: left as it is (off); change it in the widget's settings"

    section "plasmashell with widgets locked: reported as such, nothing else changes"
    snapshot "$WORK/locked.before"
    MOCK_PLASMA_LOCKED=1
    run_installer locked --yes --no-start
    MOCK_PLASMA_LOCKED=""
    check "exit status 0" rc_is 0
    check "says the widgets are locked" output_has "Widgets are locked"
    check "not reported as unreachable" output_lacks "not reachable"
    snapshot "$WORK/locked.after"
    check "no file changed" same_snapshot "$WORK/locked.before" "$WORK/locked.after"

    section "--dev links the widget to the checkout, a normal run copies it back"
    run_installer dev --yes --no-start --dev
    check "exit status 0" rc_is 0
    check "widget is a symlink to the source" widget_is_dev_link
    check "source widget untouched" test -f "$WIDGET_SRC/metadata.json"
    run_installer undev --yes --no-start
    check "exit status 0" rc_is 0
    check "widget is a copy again" widget_matches_source

    section "--no-hide-blocked removes the udev rule, twice; a normal run puts it back"
    run_installer nohide --yes --no-start --no-hide-blocked
    check "exit status 0" rc_is 0
    check "says the step is skipped" output_has "skipped (--no-hide-blocked)"
    check "$UDEV_RULE removed" test ! -e "$UDEV_RULE"
    check "removal printed" output_has "remove $UDEV_RULE"
    check "manifest no longer names the rule" bash -c "! grep -qF '$UDEV_RULE' '$MANIFEST'"
    check "$HIDE_UNIT removed, disabled first" test ! -e "$HIDE_UNIT" -a ! -L "$HIDE_UNIT_LINK"
    check_not "$HIDE_UNIT_NAME no longer enabled" unit_enabled "$HIDE_UNIT_NAME"
    check "manifest no longer names the unit" bash -c "! grep -qF '$HIDE_UNIT' '$MANIFEST'"
    check "manifest still root-owned" mode_owner "$MANIFEST" "644 root:root"
    snapshot "$WORK/nohide.snap"
    run_installer nohide2 --yes --no-start --no-hide-blocked
    check "second run reports nothing to do" output_has "Nothing to do"
    snapshot "$WORK/nohide2.snap"
    check "no file changed" same_snapshot "$WORK/nohide.snap" "$WORK/nohide2.snap"

    # The runs below install the binary already in place (--binary), so they
    # build nothing.
    local -a fast=(--binary "$WORK/usb-sentinel.installed")
    cp "$BIN" "$WORK/usb-sentinel.installed"
    chmod 0755 "$WORK/usb-sentinel.installed"

    section "usbguard without --version (USBGuard 1.0-1.1.2, a test fake): the version from the package"
    fake_usbguard_version
    run_installer nover-dry --dry-run "${fast[@]}"
    check "exit status 0" rc_is 0
    check "plans the rule" output_has "would install $UDEV_RULE"
    check "plans the trigger" output_has "would run $UDEV_TRIGGER_BLOCKED"
    check "plans the boot unit" output_has "would install $HIDE_UNIT (mode 0644, root)"
    check "plans enabling it" output_has "would enable $HIDE_UNIT_NAME"
    run_installer nover --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "udev rule installed" same_file "$UDEV_RULE" "$UDEV_RULE_SRC"
    assert_hide_unit_installed

    section "usbguard --version reporting 0.7.8 (a test fake): the boot unit goes, no trigger"
    fake_usbguard_version 0.7.8
    run_installer old-dry --dry-run "${fast[@]}"
    check "exit status 0" rc_is 0
    check "plans disabling the boot unit" output_has "would disable $HIDE_UNIT_NAME"
    check "plans removing it" output_has "would remove $HIDE_UNIT"
    check "says why" output_has "USBGuard 0.7.8 (usbguard --version) applies its policy again on a change event"
    run_installer old --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "boot unit removed, disabled first" test ! -e "$HIDE_UNIT" -a ! -L "$HIDE_UNIT_LINK"
    check_not "$HIDE_UNIT_NAME no longer enabled" unit_enabled "$HIDE_UNIT_NAME"
    check "manifest no longer names the unit" bash -c "! grep -qF '$HIDE_UNIT' '$MANIFEST'"
    check "udev rule kept" same_file "$UDEV_RULE" "$UDEV_RULE_SRC"
    run_installer old-nohide --yes --no-start --no-hide-blocked "${fast[@]}"
    check "exit status 0" rc_is 0
    run_installer old-dry2 --dry-run "${fast[@]}"
    check "exit status 0" rc_is 0
    check "plans the rule" output_has "would install $UDEV_RULE"
    check "plans no trigger" output_lacks "would run udevadm trigger"
    check "plans no boot unit" output_lacks "would install $HIDE_UNIT"
    check "says why" output_has "USBGuard 0.7.8 (usbguard --version) applies its policy again on a change event"
    check "says what it means" output_has "blocked devices already connected stay listed until replugged"
    run_installer old2 --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "udev rule installed" same_file "$UDEV_RULE" "$UDEV_RULE_SRC"
    check "no boot unit installed" test ! -e "$HIDE_UNIT" -a ! -L "$HIDE_UNIT_LINK"
    check "says why" output_has "no $HIDE_UNIT_NAME: USBGuard 0.7.8"

    section "USBGuard version unknown (no --version, package version hidden): no trigger, no boot unit"
    fake_usbguard_version
    hide_pkg_version
    HIDE_PKG_VERSION=1
    run_installer unk-nohide --yes --no-start --no-hide-blocked "${fast[@]}"
    check "exit status 0" rc_is 0
    run_installer unk-dry --dry-run "${fast[@]}"
    check "exit status 0" rc_is 0
    check "plans the rule" output_has "would install $UDEV_RULE"
    check "plans no trigger" output_lacks "would run udevadm trigger"
    check "plans no boot unit" output_lacks "would install $HIDE_UNIT"
    check "says why" output_has "the USBGuard version is unknown"
    run_installer unk --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "udev rule installed" same_file "$UDEV_RULE" "$UDEV_RULE_SRC"
    check "no boot unit installed" test ! -e "$HIDE_UNIT" -a ! -L "$HIDE_UNIT_LINK"
    HIDE_PKG_VERSION=0
    real_usbguard

    section "the real usbguard again: the boot unit and the trigger"
    run_installer nohide3 --yes --no-start --no-hide-blocked "${fast[@]}"
    check "exit status 0" rc_is 0
    run_installer new-dry --dry-run "${fast[@]}"
    check "exit status 0" rc_is 0
    check "plans the trigger" output_has "would run $UDEV_TRIGGER_BLOCKED"
    check "plans the boot unit" output_has "would install $HIDE_UNIT (mode 0644, root)"
    check "plans enabling it" output_has "would enable $HIDE_UNIT_NAME"
    run_installer hide --yes --no-start
    check "exit status 0" rc_is 0
    check "udev rule installed again" same_file "$UDEV_RULE" "$UDEV_RULE_SRC"
    check "manifest records it again" manifest_has "created $UDEV_RULE"
    assert_hide_unit_installed
    snapshot "$WORK/hide.snap"
    run_installer hide2 --yes --no-start
    check "a second run reports nothing to do" output_has "Nothing to do"
    snapshot "$WORK/hide2.snap"
    check "no file changed" same_snapshot "$WORK/hide.snap" "$WORK/hide2.snap"

    section "uninstall: --uninstall --restore-usbguard"
    local -a restored_sums=()
    local f b
    while IFS= read -r f; do
        b=$(backups_of "$f" | first_line)
        [[ -n $b ]] && restored_sums+=("$f $(sha256sum <"$b") $(stat -c '%a %U:%G' "$b")")
    done < <(pkg_modified_files)
    # a tray icon copy an older version installed: --uninstall still removes it
    local old_icon=$THOME/.local/share/icons/hicolor/scalable/status/usbguard-idle-symbolic.svg
    mkdir -p "$(dirname "$old_icon")"
    cp "$WIDGET_SRC/contents/icons/usbguard-idle.svg" "$old_icon"
    chown -R "$TUSER" "$THOME/.local/share/icons"
    # the older installer had recorded the directories it created for the icons
    printf '%s\n' "$THOME/.local/share/icons" "$THOME/.local/share/icons/hicolor" \
        "$THOME/.local/share/icons/hicolor/scalable" "$THOME/.local/share/icons/hicolor/scalable/status" \
        >>"$THOME/.local/state/usb-sentinel/created-dirs"
    run_installer uninstall --yes --uninstall --restore-usbguard
    check "exit status 0" rc_is 0
    assert_uninstalled
    check "udev rule removal printed" output_has "remove $UDEV_RULE"
    check "kpackagetool6 removed the widget" mock_called "^kpackagetool6 -t Plasma/Applet -r $PLASMOID_ID"
    check "tray script removes the id" tray_script_ok remove
    check_not "widget no longer in the (mock) system tray" tray_has_widget
    check "KDE's notice as it was: the kded5rc key unset again" test -z "$(kded_autoload)"
    check "kded5rc removed (it wasn't there)" test ! -e "$KDED_RC"
    check "its state file removed" test ! -e "$KDE_NOTICE_STATE"
    check "an older version's tray icon copy removed" icons_absent
    local entry
    for entry in "${restored_sums[@]}"; do
        f=${entry%% *}
        check "$f restored byte for byte, mode and owner" \
            test "$f $(sha256sum <"$f") $(stat -c '%a %U:%G' "$f")" = "$entry"
    done
    check "package verifier: /etc/usbguard as shipped" test -z "$(pkg_modified_files)"
    if ((PKG_AUTOCONFIG)); then
        check "usbguard.service still enabled (the package enabled it)" unit_enabled usbguard.service
    else
        check_not "usbguard.service disabled again" unit_enabled usbguard.service
        check_not "usbguard-dbus.service disabled again" unit_enabled usbguard-dbus.service
    fi
    check "usbguard package stays installed" pkg_installed "${USBGUARD_PKGS[0]}"
    watched_files "$WORK/uninstalled.files"
    local leftovers
    leftovers=$(unexpected_new_files "$WORK/pristine.files" "$WORK/uninstalled.files")
    if [[ -n $leftovers ]]; then printf '%s\n' "$leftovers" | sed 's/^/        left: /'; fi
    check "every file install.sh added is gone" test -z "$leftovers"
    check "install log kept, records the uninstall" log_has "uninstall"
}

# KDE's "USB Device Detected" notice: kded's autoload setting for
# devicenotifications, in kded5rc (kded runs nowhere here but as the
# mock-bin/busctl stand-in). Only a run without install.sh's record of the
# value before applies the default; --uninstall puts that value back.
scenario_kde() {
    WITH_PLASMA=1
    MOCK_POLICY=$TESTS/fixtures/desktop.rules
    local -a fast=(--binary "$WORK/usb-sentinel.installed")
    local was sets writes

    section "first install: KDE's notice off, the value before recorded"
    run_installer first --yes --no-start
    check "exit status 0" rc_is 0
    check "turned off, counted as a change" output_has "+ turn KDE's \"USB Device Detected\" notice off"
    check "kded5rc: autoload=false" test "$(kded_autoload)" = false
    check "the value before recorded: unset" kde_state_has "autoload=unset"
    check "kded5rc recorded as not there before" kde_state_has "existed=no"
    # the runs below install this binary (--binary): nothing is built again
    cp "$BIN" "$WORK/usb-sentinel.installed"
    chmod 0755 "$WORK/usb-sentinel.installed"

    section "a re-run after the user turned KDE's notice on: it stays on, nothing changes"
    # what kded writes for the widget's "Show KDE's notices" (or System Settings)
    as_tester_write "$KDED_RC" "$(printf '[Module-devicenotifications]\nautoload=true')"
    snapshot "$WORK/on.snap"
    run_installer rerun-on --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "says it is left on" output_has "KDE's notice: left as it is (on); change it in the widget's settings"
    check "nothing to do" output_has "Nothing to do"
    check "kded5rc: still autoload=true" test "$(kded_autoload)" = true
    check "the record as it was" kde_state_has "autoload=unset"
    snapshot "$WORK/on2.snap"
    check "no file changed" same_snapshot "$WORK/on.snap" "$WORK/on2.snap"

    section "a re-run after the user turned it off again: it stays off"
    as_tester_write "$KDED_RC" "$(printf '[Module-devicenotifications]\nautoload=false')"
    run_installer rerun-off --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "says it is left off" output_has "KDE's notice: left as it is (off); change it in the widget's settings"
    check "nothing to do" output_has "Nothing to do"
    check "kded5rc: still autoload=false" test "$(kded_autoload)" = false

    section "--keep-kde-usb-notice and --disable-kde-usb-notice on a re-run: left as it is"
    as_tester_write "$KDED_RC" "$(printf '[Module-devicenotifications]\nautoload=true')"
    run_installer rerun-keep --yes --no-start --keep-kde-usb-notice "${fast[@]}"
    check "--keep: exit status 0" rc_is 0
    check "--keep: left on" output_has "KDE's notice: left as it is (on)"
    check "--keep: nothing to do" output_has "Nothing to do"
    run_installer rerun-disable --yes --no-start --disable-kde-usb-notice "${fast[@]}"
    check "--disable: exit status 0" rc_is 0
    check "--disable: says it is deprecated" output_has "--disable-kde-usb-notice is deprecated"
    check "--disable: left on all the same" output_has "KDE's notice: left as it is (on)"
    check "--disable: nothing to do" output_has "Nothing to do"
    check "kded5rc: still autoload=true" test "$(kded_autoload)" = true

    section "--uninstall puts back the value before (unset), whatever the user set since"
    run_installer un-unset --yes --uninstall
    check "exit status 0" rc_is 0
    check "says so" output_has "back as it was: autoload unset"
    check "kded5rc: the key unset again" test -z "$(kded_autoload)"
    check "kded5rc removed (it wasn't there)" test ! -e "$KDED_RC"
    check "the record removed" test ! -e "$KDE_NOTICE_STATE"

    section "a first install with --keep-kde-usb-notice: nothing changed, recorded as kept"
    run_installer keep-first --yes --no-start --keep-kde-usb-notice "${fast[@]}"
    check "exit status 0" rc_is 0
    check "says it is left" output_has "left as KDE has it (--keep-kde-usb-notice)"
    check "kded5rc untouched (not there)" test ! -e "$KDED_RC"
    check "recorded as kept" kde_state_has "autoload=kept"
    run_installer keep-rerun --yes --no-start "${fast[@]}"
    check "a re-run without the option: left as it is (on)" output_has "KDE's notice: left as it is (on)"
    check "nothing to do" output_has "Nothing to do"
    check "kded5rc still untouched" test ! -e "$KDED_RC"
    run_installer keep-un --yes --uninstall
    check "exit status 0" rc_is 0
    check "--uninstall: left as it is" output_has "install.sh never changed it"
    check "the record removed" test ! -e "$KDE_NOTICE_STATE"
    check "kded5rc still untouched" test ! -e "$KDED_RC"

    section "an explicit true or false before: recorded, put back byte for byte by --uninstall"
    for was in true false; do
        as_tester_write "$KDED_RC" "$(printf '[Module-kded_accounts]\nautoload=true\n\n[Module-devicenotifications]\nautoload=%s' "$was")"
        cp "$KDED_RC" "$WORK/kded5rc.$was"
        run_installer "first-$was" --yes --no-start "${fast[@]}"
        check "exit status 0" rc_is 0
        check "kded5rc ($was before): autoload=false" test "$(kded_autoload)" = false
        check "the value before recorded: $was" kde_state_has "autoload=$was"
        check "kded5rc recorded as there before" kde_state_has "existed=yes"
        if [[ $was == false ]]; then
            check "already off: said so" output_has "already off: [Module-devicenotifications] autoload=false"
        fi
        run_installer "un-$was" --yes --uninstall
        check "exit status 0" rc_is 0
        check "kded5rc byte for byte as before ($was)" same_file "$KDED_RC" "$WORK/kded5rc.$was"
        check "the record removed" test ! -e "$KDE_NOTICE_STATE"
    done
    rm -f "$KDED_RC"

    section "without kwriteconfig6, kded not on the session bus"
    hide_kwriteconfig on
    check "install.sh finds no kwriteconfig6" no_kwriteconfig_found
    run_installer nokwc-first --yes --no-start "${fast[@]}"
    hide_kwriteconfig off
    check "a first install: exit status 0" rc_is 0
    check "says to turn it off in System Settings" \
        output_has "kwriteconfig6 is missing: turn \"Device notifications\" off in System Settings > Background Services yourself"
    check "nothing recorded" test ! -e "$KDE_NOTICE_STATE"
    check "kded5rc untouched" test ! -e "$KDED_RC"
    run_installer nokwc-then --yes --no-start "${fast[@]}"
    check "the next run, with kwriteconfig6 and no record yet, turns it off" test "$(kded_autoload)" = false
    check "...and records unset" kde_state_has "autoload=unset"
    hide_kwriteconfig on
    run_installer nokwc-un --yes --uninstall
    hide_kwriteconfig off
    check "--uninstall: exit status 0" rc_is 0
    check "says KDE's notice stays off" output_has "kwriteconfig6 is missing: $KDED_RC keeps autoload false, so KDE's notice stays off"
    check "says how to turn it on" output_has "turn \"Device notifications\" on in System Settings > Background Services"
    check "doesn't claim it put it back" output_lacks "back as it was"
    check "the record kept for a later --uninstall" kde_state_has "autoload=unset"
    check "kded5rc: still autoload=false" test "$(kded_autoload)" = false
    run_installer nokwc-un2 --yes --uninstall
    check "a later --uninstall with kwriteconfig6: exit status 0" rc_is 0
    check "puts it back" output_has "back as it was: autoload unset"
    check "kded5rc removed" test ! -e "$KDED_RC"
    check "the record removed" test ! -e "$KDE_NOTICE_STATE"

    section "an older install.sh's kded6rc group: taken out again"
    as_tester_write "$OLD_KDED_RC" "$(printf '[Module-devicenotifications]\nautoload=false')"
    as_tester_write "$OLD_KDED_STATE" "$(printf 'file=absent\nautoload=<unset>')"
    as_tester_write "$OLD_KDED_RC.usb-sentinel.bak-20260101-120000" ""
    run_installer old-kded6rc --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "kded6rc removed (it wasn't there before)" test ! -e "$OLD_KDED_RC"
    check "its backup removed" test ! -e "$OLD_KDED_RC.usb-sentinel.bak-20260101-120000"
    check "the old state file removed" test ! -e "$OLD_KDED_STATE"
    check "says so" output_has "an older install.sh wrote out of $OLD_KDED_RC"
    check "kded5rc off (a first install)" test "$(kded_autoload)" = false
    as_tester_write "$OLD_KDED_RC" "$(printf '[General]\nCheckUpdates=true\n\n[Module-devicenotifications]\nautoload=false')"
    as_tester_write "$OLD_KDED_STATE" "$(printf 'file=present\nautoload=<unset>')"
    run_installer old-kded6rc2 --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "kded6rc keeps what was there before, without the group" \
        test "$(cat "$OLD_KDED_RC")" = "$(printf '[General]\nCheckUpdates=true')"
    check "the old state file removed" test ! -e "$OLD_KDED_STATE"
    rm -f "$OLD_KDED_RC" # the test's own; not install.sh's to remove

    section "kded on the session bus (a stand-in): through kded's own D-Bus API"
    run_installer bus-reset --yes --uninstall
    check "uninstalled first: no record" test ! -e "$KDE_NOTICE_STATE"
    mock_kded start
    writes=$(mock_calls "^kwriteconfig6 --file kded5rc .* autoload false")
    run_installer bus-off --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "setModuleAutoloading(devicenotifications, false) through kded" \
        mock_called "^busctl --user --auto-start=no --timeout=10 call org.kde.kded6 /kded org.kde.kded6 setModuleAutoloading sb devicenotifications false"
    check "the running module unloaded" mock_called "^busctl --user --auto-start=no --timeout=10 call org.kde.kded6 /kded org.kde.kded6 unloadModule s devicenotifications"
    check_not "module no longer running" mock_kded_loaded
    check "kded5rc written by kded, not by install.sh" \
        test "$(mock_calls "^kwriteconfig6 --file kded5rc .* autoload false")" -eq "$writes"
    check "kded5rc: autoload=false" test "$(kded_autoload)" = false
    check "the value before recorded: unset" kde_state_has "autoload=unset"
    check "no warning about kded's answer" output_lacks "kded reports"
    snapshot "$WORK/bus.snap"
    run_installer bus-rerun --yes --no-start "${fast[@]}"
    check "a re-run: left as it is (off), kded asked" output_has "KDE's notice: left as it is (off)"
    check "nothing to do" output_has "Nothing to do"
    snapshot "$WORK/bus2.snap"
    check "no file changed" same_snapshot "$WORK/bus.snap" "$WORK/bus2.snap"
    # the user picks "Show KDE's notices": kded's setting on, the module loaded
    as_tester_write "$KDED_RC" "$(printf '[Module-devicenotifications]\nautoload=true')"
    touch "$MOCK_STATE/kded-loaded"
    sets=$(mock_calls "setModuleAutoloading")
    run_installer bus-rerun-on --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "left on" output_has "KDE's notice: left as it is (on)"
    check "nothing to do" output_has "Nothing to do"
    check "no setModuleAutoloading sent" test "$(mock_calls "setModuleAutoloading")" -eq "$sets"
    check "the module still running" mock_kded_loaded
    check "kded5rc: still autoload=true" test "$(kded_autoload)" = true
    run_installer bus-un --yes --uninstall
    check "--uninstall: exit status 0" rc_is 0
    check "setModuleAutoloading(devicenotifications, true) through kded" \
        mock_called "^busctl --user --auto-start=no --timeout=10 call org.kde.kded6 /kded org.kde.kded6 setModuleAutoloading sb devicenotifications true"
    check "the module running" mock_kded_loaded
    check "says the module is loaded" output_has "the module loaded in kded"
    check "kded5rc: the key unset again, the file removed" test ! -e "$KDED_RC"
    check "the record removed" test ! -e "$KDE_NOTICE_STATE"

    section "kded on the session bus doesn't take the change: not counted as done, the next run tries again"
    local done_lines
    done_lines=$(grep -c "turn KDE's \"USB Device Detected\" notice off" "$INSTALL_LOG" || true)
    touch "$MOCK_STATE/kded-refuses"
    run_installer bus-refused --yes --no-start "${fast[@]}"
    check "exit status 0" rc_is 0
    check "warns what kded answered" output_has "kded reports devicenotifications's autoload setting as true, not false"
    check "says the notice is still on and what to do" output_has "KDE's \"USB Device Detected\" notice is still on: run install.sh again"
    check "not counted as a change" output_lacks "+ turn KDE's \"USB Device Detected\" notice off"
    check "not in the install log" test "$(grep -c "turn KDE's \"USB Device Detected\" notice off" "$INSTALL_LOG" || true)" -eq "$done_lines"
    check "no record, so the default isn't given up" test ! -e "$KDE_NOTICE_STATE"
    rm -f "$MOCK_STATE/kded-refuses"
    run_installer bus-retry --yes --no-start "${fast[@]}"
    check "the next run: exit status 0" rc_is 0
    check "...turns it off through kded" output_has "+ turn KDE's \"USB Device Detected\" notice off: kded's setModuleAutoloading"
    check "...and records the value before: unset" kde_state_has "autoload=unset"
    touch "$MOCK_STATE/kded-refuses"
    run_installer bus-un-refused --yes --uninstall
    check "--uninstall while kded refuses: exit status 0" rc_is 0
    check "says it isn't back" output_has "KDE's notice is not back as it was (kded didn't take autoload true)"
    check "doesn't claim it put it back" output_lacks "back as it was: autoload"
    check "the record kept for a later --uninstall" kde_state_has "autoload=unset"
    rm -f "$MOCK_STATE/kded-refuses"
    run_installer bus-un2 --yes --uninstall
    check "a later --uninstall: exit status 0" rc_is 0
    check "...puts it back" output_has "back as it was: autoload unset"
    check "...the record removed" test ! -e "$KDE_NOTICE_STATE"
    mock_kded stop

    section "nothing of it left"
    check "no kded6rc" test ! -e "$OLD_KDED_RC"
    check "no records" test ! -e "$KDE_NOTICE_STATE" -a ! -e "$OLD_KDED_STATE"
}

scenario_dryrun() {
    WITH_PLASMA=1
    WITH_MOCK_SUDO=1
    MOCK_POLICY=$TESTS/fixtures/desktop.rules
    snapshot "$WORK/pristine.snap"

    section "refuses to run as root"
    set +e
    "$SRC/install.sh" --dry-run "${ASSET_ARGS[@]}" >"$WORK/root.out" 2>&1
    RC=$?
    set -e
    OUT=$WORK/root.out
    sed 's/^/   | /' "$OUT"
    check "exit status non-zero" rc_nonzero
    check "says not to run as root" output_has "root"

    section "--dry-run on a fresh system"
    run_installer dry --dry-run
    check "exit status 0" rc_is 0
    check "plans the package installation" output_has "${USBGUARD_PKGS[0]}"
    check "plans the polkit agent" output_has "$AGENT_PKG"
    check "plans $BIN" output_has "$BIN"
    check "plans $UNIT" output_has "$UNIT"
    check "plans the USBGuard policy" output_has "$RULES"
    check "plans the widget" output_has "$PLASMOID_ID"
    check "plans the udev rule" output_has "would install $UDEV_RULE (mode 0644, root)"
    check "plans the boot unit" output_has "would install $HIDE_UNIT (mode 0644, root)"
    check "plans enabling it" output_has "would enable $HIDE_UNIT_NAME"
    check "plans the udev reload" output_has "would reload the udev rules (udevadm control --reload)"
    check "plans the trigger for the devices blocked now" output_has "would run $UDEV_TRIGGER_BLOCKED"
    check "notes the USBGuard warning per triggered device" output_has "Ignoring unknown UEvent action"
    check "says it changed nothing" output_has "Dry run"

    if [[ $FAMILY == debian ]]; then
        check "describes what Debian's usbguard package does by itself" output_has "Debian's usbguard package"
    fi

    # Every run here is like a text console or SSH: neither DISPLAY nor
    # WAYLAND_DISPLAY is set, where plasmashell --version aborts.
    local calls
    section "Plasma on a text console (no DISPLAY, no WAYLAND_DISPLAY): its version from the $PLASMA_PKG package"
    calls=$(mock_calls '^plasmashell')
    run_installer plasma-tty --dry-run
    check "exit status 0" rc_is 0
    check "Plasma 6 found by its package" output_has "Plasma: 6.7.5 (package $PLASMA_PKG)"
    check "plasmashell not run" test "$(mock_calls '^plasmashell')" -eq "$calls"
    check "plans the widget" output_has "install widget $PLASMOID_ID"
    check "plans the polkit agent" output_has "$AGENT_PKG"
    check "plans KDE's notice off" output_has "would turn it off in KDE's own setting"

    section "no Plasma package (Plasma built from source), no display: plasmashell --version on Qt's minimal platform"
    PLASMA_PKG_VERSION=""
    run_installer plasma-src --dry-run
    check "exit status 0" rc_is 0
    check "Plasma 6 found by plasmashell --version" output_has "Plasma: 6.7.5 (plasmashell --version)"
    check "asked on the minimal platform" mock_called '^plasmashell \(QT_QPA_PLATFORM=minimal\) --version$'
    check "never on no platform without a display (it aborts)" mock_never_called '^plasmashell --version'
    check "plans the widget" output_has "install widget $PLASMOID_ID"

    section "no Plasma package, no minimal platform plugin, no display: said so, no widget"
    NO_QPA_MINIMAL=1
    run_installer plasma-unknown --dry-run
    check "exit status 0" rc_is 0
    check "says why the version is unknown" output_has "no $PLASMA_PKG package, and plasmashell --version answered nothing"
    check "says what to do" output_has "run install.sh again inside your Plasma session"
    check "widget skipped" output_has "skipped: Plasma 6 not found (notifications still work)"
    check "never on no platform without a display (it aborts)" mock_never_called '^plasmashell --version'

    section "no Plasma package, no minimal platform plugin, a display (WAYLAND_DISPLAY): plasmashell --version there"
    SESSION_DISPLAY=WAYLAND_DISPLAY=wayland-0
    run_installer plasma-display --dry-run
    check "exit status 0" rc_is 0
    check "Plasma 6 found by plasmashell --version" output_has "Plasma: 6.7.5 (plasmashell --version)"
    check "asked on the session's display" mock_called '^plasmashell --version$'
    check "plans the widget" output_has "install widget $PLASMOID_ID"
    SESSION_DISPLAY=""
    NO_QPA_MINIMAL=0

    section "a Plasma 5 package: older than 6, no widget"
    PLASMA_PKG_VERSION=5.27.11
    run_installer plasma5 --dry-run
    check "exit status 0" rc_is 0
    check "says Plasma 5.27.11 is older than 6" output_has "Plasma 5.27.11 is older than 6"
    check "widget skipped" output_has "skipped: Plasma 6 not found (notifications still work)"
    check "no polkit agent package planned for Plasma" output_lacks "$AGENT_PKG"
    PLASMA_PKG_VERSION=6.7.5

    section "--dry-run with every install option"
    run_installer dry-all --dry-run --dev --disable-kde-usb-notice --no-start
    check "exit status 0" rc_is 0
    check "says --disable-kde-usb-notice is deprecated" output_has "--disable-kde-usb-notice is deprecated"
    check "plans KDE's notice off, through kded or kded5rc" \
        output_has "would turn it off in KDE's own setting (now unset): kded's setModuleAutoloading(devicenotifications, false) and unloadModule while kded runs on the session bus, else autoload=false in [Module-devicenotifications] of $KDED_RC"
    check "plans nothing for kded6rc" output_lacks "kded6rc"

    section "--dry-run --keep-kde-usb-notice: KDE's notice left as it is"
    run_installer dry-keep --dry-run --keep-kde-usb-notice
    check "exit status 0" rc_is 0
    check "says it is left" output_has "left as KDE has it (--keep-kde-usb-notice)"
    check "plans nothing for it" output_lacks "would turn it off"

    section "--dry-run --no-hide-blocked: no udev rule"
    run_installer dry-nohide --dry-run --no-hide-blocked
    check "exit status 0" rc_is 0
    check "says the step is skipped" output_has "skipped (--no-hide-blocked)"
    check "plans no udev rule" output_lacks "install $UDEV_RULE"
    check "plans no boot unit" output_lacks "$HIDE_UNIT"
    check "plans no trigger" output_lacks "udevadm trigger"

    section "a udev rule that fails udevadm verify stops the run in the preflight"
    local broken=$WORK/broken-assets
    mkdir -p "$broken/packaging/udev"
    cp -RL "$TESTS/stub/packaging/systemd" "$broken/packaging/" # -L: the stub links to the real boot unit
    cp -R "$TESTS/stub/widget" "$TESTS/stub/bin" "$broken/"
    printf 'ACTION=="add", ENV{X}="1"\nthis is not a udev rule\n' >"$broken/packaging/udev/99-usb-sentinel-hide-blocked.rules"
    chmod -R a+rX "$broken"
    USE_ASSETS=0
    run_installer broken --dry-run --test-assets "$broken"
    USE_ASSETS=1
    if udevadm verify --help >/dev/null 2>&1; then
        check "exit status non-zero" rc_nonzero
        check "names the failed check" output_has "fails udevadm verify"
        check "points to --no-hide-blocked" output_has "Use --no-hide-blocked"
        check "stopped in the preflight" output_lacks "==> Packages"
    else
        check "no udevadm verify here: said so" output_has "is not checked"
    fi

    section "--dry-run --uninstall --restore-usbguard"
    run_installer dry-un --dry-run --uninstall --restore-usbguard
    check "exit status 0" rc_is 0

    section "no --yes and no terminal: stops before the first change"
    run_installer notty --no-start
    check "exit status non-zero" rc_nonzero
    check "points to --yes" output_has "--yes"

    section "bad usage"
    run_installer usage --no-such-flag
    check "exit status 2" rc_is 2
    run_installer usage2 --restore-usbguard
    check "--restore-usbguard without --uninstall: exit 2" rc_is 2
    run_installer usage3 --uninstall --no-hide-blocked
    check "--no-hide-blocked with --uninstall: exit 2" rc_is 2
    run_installer usage4 --uninstall --keep-kde-usb-notice
    check "--keep-kde-usb-notice with --uninstall: exit 2" rc_is 2
    run_installer usage5 --keep-kde-usb-notice --disable-kde-usb-notice
    check "--keep-kde-usb-notice with --disable-kde-usb-notice: exit 2" rc_is 2

    section "--dry-run: kded's settings file checked in the kded6 binary"
    # never run, only read: Qt keeps the file name as a UTF-16 string
    local fake=$WORK/fake-kded
    mkdir -p "$fake/named" "$fake/other"
    {
        printf '#!/bin/sh\n# checks.sh test fake of kded6\nexit 1\n'
        printf 'k\0d\0e\0d\0'
        printf '5\0r\0c\0\n'
    } >"$fake/named/kded6"
    printf '#!/bin/sh\n# checks.sh test fake of kded6, naming no settings file\nexit 1\n' >"$fake/other/kded6"
    chmod 0755 "$fake/named/kded6" "$fake/other/kded6"
    chmod -R a+rX "$fake"
    EXTRA_PATH=$fake/named
    run_installer dry-kded-named --dry-run
    check "exit status 0" rc_is 0
    check "kded5rc: the file the kded6 binary names" output_has "(the file $fake/named/kded6 reads)"
    check "no warning about it" output_lacks "doesn't name kded5rc"
    EXTRA_PATH=$fake/other
    run_installer dry-kded-other --dry-run
    check "exit status 0" rc_is 0
    check "warns when kded6 doesn't name kded5rc" output_has "! $fake/other/kded6 doesn't name kded5rc"
    check "plans kded5rc all the same, never kded6rc" output_has "of $KDED_RC (KF6's kded file; $fake/other/kded6 doesn't name it)"
    EXTRA_PATH=""

    section "nothing changed at all"
    check "never called sudo" mock_never_called '^sudo'
    check "mock tools recorded no install/tray/kded call" mock_never_called '^(kpackagetool6 .* -[iur] |qdbus6 |kwriteconfig6 |busctl --user)'
    snapshot "$WORK/after.snap"
    check "no file changed anywhere (checksums and metadata)" same_snapshot "$WORK/pristine.snap" "$WORK/after.snap"

    section "--dry-run on a partial install (only ${USBGUARD_PKGS[0]} installed, by the test as root)"
    install_pkgs_as_root "${USBGUARD_PKGS[0]}"
    snapshot "$WORK/partial.snap"
    run_installer partial --dry-run
    check "exit status 0" rc_is 0
    check "says it changed nothing" output_has "Dry run"
    snapshot "$WORK/partial.after"
    check "no file changed" same_snapshot "$WORK/partial.snap" "$WORK/partial.after"
}

hand_configure_usbguard() {
    install_pkgs_as_root "${USBGUARD_PKGS[@]}" "$POLKIT_PKG"
    cat >"$RULES" <<'EOF'
allow id 1d6b:0002 serial "0000:00:14.0" name "xHCI Host Controller" with-interface 09:00:00
allow id 1a2b:0001 serial "NP7EXAMPLE001" name "Nimbus Phone" with-interface one-of { 06:01:01 ff:ff:00 }
EOF
    chmod 0600 "$RULES"
    sed -i 's/^PresentControllerPolicy=.*/PresentControllerPolicy=apply-policy/' "$DAEMON_CONF"
    printf '# hand-configured for the installer test\n' >>"$DAEMON_CONF"
    systemctl enable usbguard.service usbguard-dbus.service >/dev/null 2>&1
}

usbguard_unchanged_since_before() {
    usbguard_state "$WORK/usbguard.now"
    same_snapshot "$WORK/usbguard.before" "$WORK/usbguard.now"
}

# install.sh's boot unit is wanted by usbguard.service: its enable link (and
# the usbguard.service.wants directory systemctl makes for it) are
# install.sh's own, not USBGuard's, and are left out here.
usbguard_state() { # FILE: contents, modes and enablement of everything USBGuard
    {
        find "$USBGUARD_DIR" -type d -printf '%y %m %u:%g %p\n'
        find "$USBGUARD_DIR" ! -type d -printf '%y %m %u:%g %T@ %p\n'
        find "$USBGUARD_DIR" -type f -exec sha256sum {} +
        find /etc/systemd/system -path /etc/systemd/system/usbguard.service.wants -prune -o -name '*usbguard*' -printf '%p -> %l\n'
        find /etc/systemd/system/usbguard.service.wants -mindepth 1 ! -name "$HIDE_UNIT_NAME" -printf '%p -> %l\n' 2>/dev/null || true
        systemctl is-enabled usbguard.service usbguard-dbus.service 2>&1 || true
    } | LC_ALL=C sort >"$1"
}

scenario_preconfigured() {
    WITH_PLASMA=0
    MOCK_POLICY=$TESTS/fixtures/desktop.rules

    section "hand-configured USBGuard (set up by the test as root)"
    hand_configure_usbguard
    usbguard_state "$WORK/usbguard.before"
    check "usbguard enabled before install.sh runs" unit_enabled usbguard.service
    check "real 'usbguard generate-policy' works unprivileged" as_tester bash -c 'usbguard generate-policy >/dev/null'

    section "install: --yes --no-start leaves USBGuard untouched"
    run_installer pre --yes --no-start
    check "exit status 0" rc_is 0
    check "reports USBGuard as already configured" output_has "already configured"
    check "never generated a policy" output_lacks "generate-policy"
    usbguard_state "$WORK/usbguard.after"
    check "USBGuard files, modes and units byte for byte unchanged" same_snapshot "$WORK/usbguard.before" "$WORK/usbguard.after"
    check "no backups taken" no_backups
    check_not "manifest records nothing about USBGuard" manifest_mentions_usbguard
    assert_daemon_installed
    check "widget skipped without Plasma" output_has "Plasma 6 not found"
    check_not "polkit agent not installed without Plasma" pkg_installed "$AGENT_PKG"

    section "second run: nothing to do"
    snapshot "$WORK/pre.snap"
    run_installer pre2 --yes --no-start
    check "reports nothing to do" output_has "Nothing to do"
    snapshot "$WORK/pre2.snap"
    check "no file changed" same_snapshot "$WORK/pre.snap" "$WORK/pre2.snap"

    section "--binary PATH replaces the installed binary (its own, so no backup)"
    mkdir -p "$WORK/alt"
    sed 's/0\.0\.0-installer-test-stub/0.0.1-installer-test-alt/' "$TESTS/stub/bin/usb-sentinel" >"$WORK/alt/usb-sentinel"
    chmod 0755 "$WORK/alt" "$WORK/alt/usb-sentinel"
    run_installer alt --yes --no-start --binary "$WORK/alt/usb-sentinel"
    check "exit status 0" rc_is 0
    check "$BIN is the --binary file" same_file "$BIN" "$WORK/alt/usb-sentinel"
    check "$BIN mode 755 root:root" mode_owner "$BIN" "755 root:root"
    check "no backup of its own earlier binary" no_backups
    check "USBGuard still untouched" usbguard_unchanged_since_before

    section "uninstall --restore-usbguard keeps the hand-made configuration"
    run_installer pre-un --yes --uninstall --restore-usbguard
    check "exit status 0" rc_is 0
    assert_uninstalled
    usbguard_state "$WORK/usbguard.final"
    check "USBGuard still byte for byte as configured by hand" same_snapshot "$WORK/usbguard.before" "$WORK/usbguard.final"
}

scenario_policy() {
    WITH_PLASMA=0

    section "USBGuard installed but not configured (set up by the test as root)"
    install_pkgs_as_root "${USBGUARD_PKGS[@]}" "$POLKIT_PKG"
    : >"$RULES" # Debian's postinst already generated one from the host's devices
    usbguard_state "$WORK/usbguard.before"

    section "empty generated policy + --yes: refused, nothing written"
    MOCK_POLICY=$TESTS/fixtures/empty.rules
    run_installer empty --yes --no-start
    check "exit status non-zero" rc_nonzero
    check "explains the refusal" output_has "Refusing"
    check "USBGuard files and units unchanged" usbguard_unchanged_since_before
    check "daemon not installed after the refusal" test ! -e "$BIN"

    section "--no-usbguard-setup: USBGuard left alone, the rest installed"
    run_installer nosetup --yes --no-start --no-usbguard-setup
    check "exit status 0" rc_is 0
    check "says the setup is skipped" output_has "skipped (--no-usbguard-setup)"
    check "didn't generate a policy" output_lacks "generate-policy"
    check "USBGuard files and units unchanged" usbguard_unchanged_since_before
    check "daemon installed" test -x "$BIN"

    section "device names with control characters are not printed raw"
    printf 'allow id 1d6b:0002 serial "0000:00:14.0" name "Hub\033]0;owned\007\033[2J" with-interface 09:00:00\n' >"$WORK/hostile.rules"
    chmod 0644 "$WORK/hostile.rules"
    MOCK_POLICY=$WORK/hostile.rules
    run_installer hostile --dry-run
    check "exit status 0" rc_is 0
    check "no control characters in the output" no_escape_bytes
    check "the printable part of the name is shown" output_has "Hub]0;owned[2J"

    section "hub-only policy, no other keyboard + --yes: refused, nothing written"
    MOCK_POLICY=$TESTS/fixtures/hubs-only.rules
    INPUT_FIXTURE=$TESTS/fixtures/input-none.txt
    run_installer nokbd --yes --no-start
    check "exit status non-zero" rc_nonzero
    check "warns that no keyboard would keep working" output_has "NO KEYBOARD WOULD KEEP WORKING"
    check "explains the refusal" output_has "Refusing to enable USBGuard with --yes"
    check "a power button, a USB and a virtual keyboard don't count" output_lacks "keeps working:"
    check "USBGuard files and units unchanged" usbguard_unchanged_since_before

    section "hub-only policy + a PS/2 (i8042) keyboard + --yes: written, with a warning"
    INPUT_FIXTURE=$TESTS/fixtures/input-i8042.txt
    run_installer hubs --yes --no-start
    check "exit status 0" rc_is 0
    check "names the keyboard that keeps working" output_has "AT Translated Set 2 keyboard (bus 0011)"
    check "$RULES is the hub-only policy" same_file "$RULES" "$MOCK_POLICY"
    check "$RULES mode 600 root:root" mode_owner "$RULES" "600 root:root"
    check "usbguard.service enabled" unit_enabled usbguard.service
    check "usbguard-dbus.service enabled" unit_enabled usbguard-dbus.service

    section "--uninstall (no --restore-usbguard): USBGuard stays enforcing"
    run_installer un --yes --uninstall
    check "exit status 0" rc_is 0
    check "$BIN removed" test ! -e "$BIN"
    check "$UNIT removed" test ! -e "$UNIT"
    check "$RULES still the policy install.sh wrote" same_file "$RULES" "$MOCK_POLICY"
    check "$UDEV_RULE removed (a plain --uninstall too)" test ! -e "$UDEV_RULE"
    check "$HIDE_UNIT removed (a plain --uninstall too)" test ! -e "$HIDE_UNIT" -a ! -L "$HIDE_UNIT_LINK"
    check "usbguard.service still enabled" unit_enabled usbguard.service
    check "says USBGuard stays enforcing" output_has "stays installed and enforcing"
    check "manifest keeps only the USBGuard records" manifest_only_usbguard

    section "a later --uninstall --restore-usbguard puts USBGuard back"
    run_installer restore --yes --uninstall --restore-usbguard
    check "exit status 0" rc_is 0
    check "USBGuard files, modes and units as before install.sh ran" usbguard_unchanged_since_before
    check "$MANIFEST removed" test ! -e "$MANIFEST"
    check "no *.usb-sentinel.bak-* left" no_backups

    section "the real policy, generated as root (outcome depends on this machine's devices)"
    "$(command -v usbguard)" generate-policy >"$WORK/real.rules" 2>/dev/null || : >"$WORK/real.rules"
    local controllers keyboards
    controllers=$(grep -cE 'id 1d6b:000[123] ' "$WORK/real.rules" || true)
    keyboards=$(grep -cE 'with-interface[^"]*[ {]03:[0-9a-f*]{2}:01([ }]|$)' "$WORK/real.rules" || true)
    MOCK_POLICY=""
    INPUT_FIXTURE=$TESTS/fixtures/input-none.txt
    QUIET=1
    run_installer real --yes --no-start
    QUIET=0
    check "ran generate-policy as root with the packaged binary" output_has "generating the initial policy as root (/"
    if ((controllers > 0 && keyboards > 0)); then
        check "exit status 0 ($controllers controllers, $keyboards keyboards here)" rc_is 0
        check "$RULES is what root's generate-policy gives" same_file "$RULES" "$WORK/real.rules"
    else
        check "refused ($controllers controllers, $keyboards keyboards here)" rc_nonzero
        check "USBGuard files and units unchanged" usbguard_unchanged_since_before
    fi
    run_installer real-un --yes --uninstall --restore-usbguard
    check "restored afterwards" usbguard_unchanged_since_before
}

manifest_only_usbguard() {
    [[ -s $MANIFEST ]] || return 1
    ! grep -vE "^(enabled usbguard(-dbus)?\.service|(created|backup|wrote) $USBGUARD_DIR/)" "$MANIFEST"
}

scenario_build() {
    WITH_PLASMA=0
    USE_ASSETS=0
    MOCK_POLICY=$TESTS/fixtures/desktop.rules
    local tree=$WORK/build-src

    section "a source tree: install.sh + vendored stub Go module + unit + udev rule"
    mkdir -p "$tree/packaging/systemd" "$tree/packaging/udev"
    cp "$SRC/install.sh" "$tree/"
    cp -R "$TESTS/stub-src/." "$tree/"
    cp "$TESTS/stub/packaging/systemd/usb-sentinel.service" "$tree/packaging/systemd/"
    cp "$UDEV_RULE_SRC" "$tree/packaging/udev/"
    cp "$HIDE_UNIT_SRC" "$tree/packaging/systemd/"
    chmod -R a+rX "$tree"
    INSTALLER=$tree/install.sh

    section "build from source, --no-usbguard-setup"
    run_installer build --yes --no-start --no-usbguard-setup
    check "exit status 0" rc_is 0
    check "go package $GO_PKG installed" pkg_installed "$GO_PKG"
    check "built the daemon" output_has "building usb-sentinel"
    check "installed binary is the build" bash -c "$BIN --version | grep -q installer-test-go-stub"
    check "no .git, no VERSION file: the build reports dev" bash -c "[[ \$($BIN --version) == 'usb-sentinel dev installer-test-go-stub' ]]"
    check "the build line names the version" output_has "building usb-sentinel dev "
    check "$BIN mode 755 root:root" mode_owner "$BIN" "755 root:root"
    check "no Go caches, toolchain or telemetry left in the home directory" \
        test ! -e "$THOME/go" -a ! -e "$THOME/.cache/go-build" -a ! -e "$THOME/.config/go"
    check "USBGuard setup skipped" output_has "skipped (--no-usbguard-setup)"
    check "never generated a policy" output_lacks "generate-policy"
    check "package verifier: /etc/usbguard as shipped" test -z "$(pkg_modified_files)"
    local go_version
    # the probe's own Go telemetry goes to the mock dir, not the home directory
    go_version=$(as_tester env XDG_CONFIG_HOME="$MOCK_DIR/go-config" GOTOOLCHAIN=local go env GOVERSION 2>/dev/null || true)
    go_version=${go_version#go}
    go_version=${go_version%%[!0-9.]*}
    if [[ $(printf '%s\n%s\n' 1.27 "$go_version" | sort -V | first_line) != 1.27 ]]; then
        check "distro Go $go_version < 1.27: asked to fetch go1.27.0" output_has "GOTOOLCHAIN=go1.27.0"
    else
        check "distro Go $go_version >= 1.27: no toolchain download" output_has "GOTOOLCHAIN=local"
    fi

    section "second run: the same build, nothing to do"
    snapshot "$WORK/build.snap"
    run_installer build2 --yes --no-start --no-usbguard-setup
    check "exit status 0" rc_is 0
    check "reports nothing to do (reproducible build)" output_has "Nothing to do"
    snapshot "$WORK/build2.snap"
    check "no file changed" same_snapshot "$WORK/build.snap" "$WORK/build2.snap"

    section "a VERSION file next to install.sh is stamped into the binary"
    printf '%s\n' 'v1.2.3-4-gabc123+x_y' >"$tree/VERSION"
    chmod a+r "$tree/VERSION"
    run_installer build-dry --dry-run --no-start --no-usbguard-setup
    check "the plan names the version" output_has "build usb-sentinel v1.2.3-4-gabc123+x_y from"
    run_installer build3 --yes --no-start --no-usbguard-setup
    check "exit status 0" rc_is 0
    check "installed binary reports the VERSION file" \
        bash -c "[[ \$($BIN --version) == 'usb-sentinel v1.2.3-4-gabc123+x_y installer-test-go-stub' ]]"

    section "a VERSION value with shell metacharacters falls back to dev"
    printf '%s\n' 'v1";touch /tmp/pwned;"' >"$tree/VERSION"
    run_installer build4 --yes --no-start --no-usbguard-setup
    check "exit status 0" rc_is 0
    check "installed binary reports dev" \
        bash -c "[[ \$($BIN --version) == 'usb-sentinel dev installer-test-go-stub' ]]"
    check "nothing was executed" test ! -e /tmp/pwned

    section "--uninstall"
    run_installer build-un --yes --uninstall
    check "exit status 0" rc_is 0
    check "$BIN removed" test ! -e "$BIN"
    check "$MANIFEST removed (nothing of USBGuard recorded)" test ! -e "$MANIFEST"
}


# Line-by-line comparison: prints "N: old -> new" for every differing line.
changed_lines() { # A B
    local -a a=() b=()
    local i n
    mapfile -t a <"$1"
    mapfile -t b <"$2"
    n=${#a[@]}
    ((${#b[@]} > n)) && n=${#b[@]}
    for ((i = 0; i < n; i++)); do
        [[ ${a[i]-<none>} == "${b[i]-<none>}" ]] || printf '%d: %s -> %s\n' "$((i + 1))" "${a[i]-<none>}" "${b[i]-<none>}"
    done
}

manifest_has() { [[ -f $MANIFEST ]] && grep -qxF -- "$1" "$MANIFEST"; }

scenario_conf() {
    WITH_PLASMA=0
    MOCK_POLICY=$TESTS/fixtures/desktop.rules
    INPUT_FIXTURE=$TESTS/fixtures/input-none.txt

    if [[ $FAMILY == arch ]]; then
        section "Arch: an out-of-date package database stops with the -Syu hint"
        mv /var/lib/pacman/sync /var/lib/pacman/sync.saved
        mkdir /var/lib/pacman/sync
        run_installer staledb --yes --no-start --no-usbguard-setup
        rm -rf /var/lib/pacman/sync
        mv /var/lib/pacman/sync.saved /var/lib/pacman/sync
        check "exit status non-zero" rc_nonzero
        check "says to run sudo pacman -Syu first" output_has "sudo pacman -Syu"
        check "never synced the database itself (no -Sy)" output_lacks "synchronizing package databases"
        check_not "usbguard not installed" pkg_installed usbguard
    fi

    # apt waits for dpkg's lock (DPkg::Lock::Timeout) and dnf for its own;
    # pacman and zypper fail at once while another program holds theirs.
    local holder=""
    case $FAMILY in
    arch) touch /var/lib/pacman/db.lck ;;
    suse)
        sleep 600 &
        holder=$!
        echo "$holder" >/run/zypp.pid
        ;;
    esac
    if [[ $FAMILY == arch || $FAMILY == suse ]]; then
        section "the package manager busy (its lock held by another program): says so, installs nothing"
        run_installer busy --yes --no-start --no-usbguard-setup
        rm -f /var/lib/pacman/db.lck /run/zypp.pid
        [[ -z $holder ]] || kill "$holder"
        check "exit status non-zero" rc_nonzero
        check "says the package manager is busy" output_has "is busy: another program holds its lock"
        check "says what to do" output_has "Wait until it is done, then run install.sh again"
        check_not "usbguard not installed" pkg_installed usbguard
    fi

    section "USBGuard installed, not enabled; daemon conf edited by hand; usbguard-dbus disabled"
    install_pkgs_as_root "${USBGUARD_PKGS[@]}" "$POLKIT_PKG"
    systemctl disable usbguard.service usbguard-dbus.service >/dev/null 2>&1 || true
    : >"$RULES"
    sed -i -e 's/^ImplicitPolicyTarget=.*/#ImplicitPolicyTarget=allow (a comment that must stay)\nImplicitPolicyTarget=allow/' \
        -e 's/^PresentDevicePolicy=.*/PresentDevicePolicy=keep/' "$DAEMON_CONF"
    printf 'InsertedDevicePolicy=block\n' >>"$DAEMON_CONF" # a duplicate key, after the shipped one
    cp -p "$DAEMON_CONF" "$WORK/daemon.conf.orig"
    usbguard_state "$WORK/usbguard.before"
    printf 'stale\n' >"$USBGUARD_DIR/.rules.conf.usb-sentinel-new"

    run_installer edit --yes --no-start
    check "exit status 0" rc_is 0
    changed_lines "$WORK/daemon.conf.orig" "$DAEMON_CONF" >"$WORK/conf.diff"
    sed 's/^/        /' "$WORK/conf.diff"
    check "daemon conf differs in exactly three lines" test "$(wc -l <"$WORK/conf.diff")" -eq 3
    check "ImplicitPolicyTarget line set" grep -q -- '-> ImplicitPolicyTarget=block$' "$WORK/conf.diff"
    check "PresentDevicePolicy line set" grep -q -- '-> PresentDevicePolicy=apply-policy$' "$WORK/conf.diff"
    check "the duplicate InsertedDevicePolicy line set" grep -q -- 'InsertedDevicePolicy=block -> InsertedDevicePolicy=apply-policy$' "$WORK/conf.diff"
    check "the comment stays" grep -qxF '#ImplicitPolicyTarget=allow (a comment that must stay)' "$DAEMON_CONF"
    local b
    b=$(backups_of "$DAEMON_CONF" | first_line)
    check "daemon conf backed up" test -n "$b"
    check "backup is the original byte for byte" same_file "${b:-/nonexistent}" "$WORK/daemon.conf.orig"
    check "install log names the daemon conf and its backup" log_has "back up $DAEMON_CONF to $b"
    check "usbguard-dbus.service enabled" unit_enabled usbguard-dbus.service
    check "manifest records enabling usbguard-dbus" manifest_has "enabled usbguard-dbus.service"
    check "install log names it" log_has "enable usbguard-dbus.service"
    check "stale temp file from an interrupted run removed" test ! -e "$USBGUARD_DIR/.rules.conf.usb-sentinel-new"
    check "install log names the leftover" log_has "left over from an interrupted run"

    section "rules added after install (e.g. from the widget) are kept on --restore-usbguard"
    printf 'allow id 1a2b:0001 serial "NP7EXAMPLE001" name "Nimbus Phone" with-interface 06:01:01\n' >>"$RULES"
    cp "$RULES" "$WORK/rules.later"
    run_installer edit-un --yes --uninstall --restore-usbguard
    check "exit status 0" rc_is 0
    check "daemon conf restored byte for byte" same_file "$DAEMON_CONF" "$WORK/daemon.conf.orig"
    check "daemon conf mode and owner restored" test "$(stat -c '%a %U:%G %Y' "$DAEMON_CONF")" = "$(stat -c '%a %U:%G %Y' "$WORK/daemon.conf.orig")"
    local kept
    kept=$(find "$USBGUARD_DIR" -maxdepth 1 -name 'rules.conf.usb-sentinel.before-restore-*' | first_line)
    check "the changed rules.conf was kept" same_file "${kept:-/nonexistent}" "$WORK/rules.later"
    check "says where" output_has "kept as $kept"
    check_not "usbguard-dbus.service disabled again" unit_enabled usbguard-dbus.service
    check_not "usbguard.service disabled again" unit_enabled usbguard.service
    rm -f "$kept"
    check "everything else in USBGuard as before" usbguard_unchanged_since_before

    section "already configured, usbguard-dbus disabled: asked, recorded, logged, undone"
    printf 'allow id 1d6b:0002 serial "0000:00:14.0" name "xHCI Host Controller" with-interface 09:00:00\n' >"$RULES"
    systemctl enable usbguard.service >/dev/null 2>&1
    usbguard_state "$WORK/usbguard.before"
    run_installer dbus --yes --no-start
    check "exit status 0" rc_is 0
    check "reports USBGuard as already configured" output_has "already configured"
    check "asked before enabling the bridge" output_has "Enable usbguard-dbus.service"
    check "usbguard-dbus.service enabled" unit_enabled usbguard-dbus.service
    check "manifest records it" manifest_has "enabled usbguard-dbus.service"
    check "install log names it" log_has "enable usbguard-dbus.service"
    check "never generated a policy" output_lacks "generate-policy"
    run_installer dbus-un --yes --uninstall --restore-usbguard
    check "exit status 0" rc_is 0
    check_not "usbguard-dbus.service disabled again" unit_enabled usbguard-dbus.service
    check "usbguard.service still enabled (install.sh didn't enable it)" unit_enabled usbguard.service
    check "USBGuard byte for byte as before" usbguard_unchanged_since_before

    section "masked usbguard-dbus: stops with a clear message, nothing changed"
    systemctl mask usbguard-dbus.service >/dev/null 2>&1
    usbguard_state "$WORK/usbguard.before"
    run_installer masked --yes --no-start
    check "exit status non-zero" rc_nonzero
    check "says it is masked and how to unmask" output_has "systemctl unmask usbguard-dbus.service"
    check "USBGuard unchanged" usbguard_unchanged_since_before
    systemctl unmask usbguard-dbus.service >/dev/null 2>&1
    systemctl disable usbguard.service >/dev/null 2>&1
    : >"$RULES"

    section "RuleFile pointing elsewhere: refused before any change"
    sed -i 's#^RuleFile=.*#RuleFile=/etc/usbguard/elsewhere.conf#' "$DAEMON_CONF"
    usbguard_state "$WORK/usbguard.before"
    run_installer rulefile --yes --no-start
    check "exit status non-zero" rc_nonzero
    check "names the RuleFile problem" output_has "RuleFile in $DAEMON_CONF is '/etc/usbguard/elsewhere.conf'"
    check "USBGuard unchanged" usbguard_unchanged_since_before
    sed -i "s#^RuleFile=.*#RuleFile=$RULES#" "$DAEMON_CONF"

    section "daemon conf missing: refused before any change"
    mv "$DAEMON_CONF" "$WORK/daemon.conf.away"
    usbguard_state "$WORK/usbguard.before"
    run_installer noconf --yes --no-start
    check "exit status non-zero" rc_nonzero
    check "says the daemon conf is missing" output_has "$DAEMON_CONF is missing"
    check "USBGuard unchanged (no daemon conf created)" usbguard_unchanged_since_before
    mv "$WORK/daemon.conf.away" "$DAEMON_CONF"

    section "tampered manifest: refused"
    install -d -m 0755 /var/lib/usb-sentinel
    printf 'created /etc/shadow\n' >"$MANIFEST"
    chmod 0644 "$MANIFEST"
    local shadow
    shadow=$(sha256sum </etc/shadow)
    run_installer tamper1 --yes --uninstall --restore-usbguard
    check "entry outside the fixed lists: exit status non-zero" rc_nonzero
    check "says it refuses the manifest" output_has "refusing to use it"
    check "/etc/shadow untouched" test "$(sha256sum </etc/shadow)" = "$shadow"
    printf 'enabled usbguard.service\n' >"$MANIFEST"
    chown "$TUSER" "$MANIFEST"
    run_installer tamper2 --yes --uninstall --restore-usbguard
    check "manifest not owned by root: exit status non-zero" rc_nonzero
    check "says it refuses the manifest" output_has "refusing to use it"
    rm -rf /var/lib/usb-sentinel
}

# ============================================================================

SCENARIO=${1:-}
prepare
case $SCENARIO in
fresh) scenario_fresh ;;
kde) scenario_kde ;;
dryrun) scenario_dryrun ;;
preconfigured) scenario_preconfigured ;;
policy) scenario_policy ;;
build) scenario_build ;;
conf) scenario_conf ;;
*)
    echo "usage: checks.sh fresh|kde|dryrun|preconfigured|policy|build|conf" >&2
    exit 2
    ;;
esac
finish
