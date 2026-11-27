#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# kded-it.sh - KDE's "USB Device Detected" notice against the real kded
# (tests/kded/run.sh, make kded-it). Runs as root inside the test container
# only, never on a desktop: kded6 runs as the unprivileged user "tester" with
# the container's throwaway HOME, on a private D-Bus daemon started here that
# has no service directories (nothing can be started on demand).
#
#   bug      the widget's old way: unloadModule only; a change in a watched
#            directory (here a .desktop file) makes kded load every module
#            whose autoload is on again, within seconds
#   fix      kded's own autoload setting (setModuleAutoloading) plus
#            unloadModule: the module stays unloaded through that, and
#            through a kded restart; the setting is in kded5rc, not kded6rc;
#            on again (setModuleAutoloading true + loadModule) it stays loaded
#   widget   tst_kded_live.qml: KdeNotices.qml and the settings page with the
#            real org.kde.plasma.workspace.dbus against this kded
#   install  install.sh (stub assets, the fixtures of tests/installer) with
#            kded on the session bus (the setting unset, true or false
#            before; a re-run after the user turned it on leaves it on),
#            again with kded off it and started after, and --uninstall
#            putting the setting back as it was (or, with kded off the bus
#            and no kwriteconfig6, saying it can't and keeping the record)
set -euo pipefail

readonly SRC=/src
readonly TUSER=tester
readonly THOME=/home/tester
readonly RUN=/run/kded-it       # tester's runtime dir: the bus socket, logs
readonly BUS=unix:path=$RUN/bus
readonly APPS=$THOME/.local/share/applications
readonly KDED_RC=$THOME/.config/kded5rc
readonly OLD_KDED_RC=$THOME/.config/kded6rc
readonly KDE_NOTICE_STATE=$THOME/.local/state/usb-sentinel/kde-usb-notice
readonly MODULE=devicenotifications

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
check() { # DESCRIPTION COMMAND...
    local desc=$1
    shift
    if "$@"; then ok "$desc"; else bad "$desc"; fi
}
check_not() {
    local desc=$1
    shift
    if "$@"; then bad "$desc"; else ok "$desc"; fi
}
section() { printf '\n== %s\n' "$1"; }
finish_run() { # the counts and, after a failure, kded's log; the run's status
    printf '\nkded-it: %d passed, %d failed\n' "$PASSED" "$FAILED"
    if ((FAILED)); then
        printf '\n-- kded log (tail):\n'
        tail -n 40 "$RUN/kded.log" 2>/dev/null | sed 's/^/   | /'
    fi
    ((PASSED > 0 && FAILED == 0)) # a run where no check ran has proved nothing
}

# A command as tester in the test's session: its HOME, the private bus, a
# Qt platform in place of a display; nothing from the environment of this
# script. Qt programs draw offscreen; install.sh gets the minimal platform
# instead, where a desktop session has its display: plasmashell 6.7
# --version (install.sh's Plasma check) aborts without a display and
# crashes offscreen.
as_tester_qt() { # PLATFORM COMMAND...
    local platform=$1
    shift
    sudo -u "$TUSER" env -i HOME="$THOME" USER="$TUSER" LOGNAME="$TUSER" LANG=C.UTF-8 \
        PATH=/usr/local/bin:/usr/bin:/bin XDG_RUNTIME_DIR="$RUN" DBUS_SESSION_BUS_ADDRESS="$BUS" \
        QT_QPA_PLATFORM="$platform" "$@"
}
as_tester() { as_tester_qt offscreen "$@"; }

kded() { as_tester busctl --user --auto-start=no --timeout=10 call org.kde.kded6 /kded org.kde.kded6 "$@"; }
kded_up() { as_tester busctl --user --auto-start=no status org.kde.kded6 >/dev/null 2>&1; }
kded_gone() { ! kded_up; }

# The probes behind the checks. Each needs an answer from kded of the shape it
# expects; none, or another one, ends the whole run as an ERROR, so that a
# negative check ("not loaded", "isModuleAutoloaded: false") can never pass
# because kded stopped answering. They run in this shell (check, check_not
# and wait_for call them directly), so their exit ends the run.
probe_error() { # CALL ANSWER
    FAILED=$((FAILED + 1))
    printf '  ERROR kded gave no usable answer to %s: %s\n' "$1" "${2:-nothing}"
    finish_run
    exit 1
}
MODULES=""
loaded() { # the module is in kded's list of loaded modules (never empty)
    MODULES=$(kded loadedModules 2>&1) || probe_error loadedModules "$MODULES"
    [[ $MODULES =~ ^as\ [1-9][0-9]*\  ]] || probe_error loadedModules "$MODULES"
    [[ $MODULES == *"\"$MODULE\""* ]]
}
autoloaded() { # true|false: kded's isModuleAutoloaded answers exactly that
    local out
    out=$(kded isModuleAutoloaded s "$MODULE" 2>&1) || probe_error isModuleAutoloaded "$out"
    [[ $out == "b true" || $out == "b false" ]] || probe_error isModuleAutoloaded "$out"
    [[ $out == "b $1" ]]
}
rc_autoload() { # FILE: the value in [Module-devicenotifications]
    [[ -f $1 ]] || return 0
    sed -n "/^\\[Module-$MODULE\\]\$/,/^\\[/{s/^autoload=//p}" "$1"
}

wait_for() { # SECONDS COMMAND...: polls every 0.2 s; prints how long it took
    local limit=$1 i
    shift
    for ((i = 0; i < limit * 5; i++)); do
        if "$@"; then
            printf '        (after %d.%d s)\n' $((i / 5)) $((i % 5 * 2))
            return 0
        fi
        sleep 0.2
    done
    return 1
}

start_bus() {
    install -d -m 0700 -o "$TUSER" "$RUN"
    cat >"$RUN/bus.conf" <<EOF
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<!-- kded-it.sh: a session bus with no service directories -->
<busconfig>
  <type>session</type>
  <listen>$BUS</listen>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
EOF
    as_tester dbus-daemon --config-file="$RUN/bus.conf" --fork --print-pid >"$RUN/bus.pid"
}

KDED_PID=""
module_count() { kded loadedModules 2>/dev/null | cut -d ' ' -f 2; }
modules_settled() { # the list of loaded modules no longer grows
    local a b
    a=$(module_count) || return 1
    sleep 0.6
    b=$(module_count) || return 1
    [[ -n $a && $a == "$b" && $a != 0 ]]
}
start_kded() {
    as_tester kded6 >>"$RUN/kded.log" 2>&1 &
    KDED_PID=$!
    wait_for 20 kded_up >/dev/null || return 1
    wait_for 20 modules_settled >/dev/null
}
stop_kded() {
    [[ -n $KDED_PID ]] || return 0
    pkill -u "$TUSER" -x kded6 || true
    wait "$KDED_PID" 2>/dev/null || true
    KDED_PID=""
    wait_for 10 kded_gone >/dev/null || true
}

# shellcheck disable=SC2016 # $HOME of tester's shell
sycoca_stamp() { as_tester bash -c 'stat -c %y "$HOME"/.cache/ksycoca6_* 2>/dev/null | sort | tail -n 1'; }
SYCOCA=""
sycoca_rebuilt() { [[ $(sycoca_stamp) != "$SYCOCA" ]]; }
# A change kded watches: a .desktop file appears in the user's applications
# directory, as a package install or a menu edit would make it. Waits until
# kded has rebuilt its database (its recreate() ran), then 3 s more for
# initModules() to be done.
touch_watched() { # NAME
    SYCOCA=$(sycoca_stamp)
    # shellcheck disable=SC2016 # $1 of tester's shell
    as_tester bash -c 'printf "[Desktop Entry]\nType=Application\nName=kded-it\nExec=true\n" >"$1"' _ "$APPS/$1.desktop"
    wait_for 20 sycoca_rebuilt >/dev/null || return 1
    sleep 3
}

unload_module() { kded unloadModule s "$MODULE" >/dev/null; }

# ============================================================================

printf 'kded-it: %s\n' "$(pacman -Q kded plasma-workspace dbus qt6-declarative | tr '\n' ' ')"
start_bus
as_tester mkdir -p "$APPS" "$THOME/.config"

section "kded starts"
check "kded6 on the private bus" start_kded
check "$MODULE loaded at start (autoload unset: the module's own default, on)" loaded
check "isModuleAutoloaded: true" autoloaded true
check "no kded5rc yet" test ! -e "$KDED_RC"

section "the bug: the module only unloaded comes back"
unload_module
check_not "unloadModule: not loaded" loaded
as_tester touch "$APPS/usb-sentinel-kded-it-1.desktop"
check "a .desktop file touched: $MODULE loaded again within 15 s (the bug)" wait_for 15 loaded
check "kded's setting still on: nothing remembered the unload" autoloaded true

section "the fix: kded's own autoload setting"
kded setModuleAutoloading sb "$MODULE" false >/dev/null
unload_module
check_not "setModuleAutoloading false + unloadModule: not loaded" loaded
check "isModuleAutoloaded: false" autoloaded false
check "kded wrote kded5rc: [Module-$MODULE] autoload=false" test "$(rc_autoload "$KDED_RC")" = false
check "kded wrote no kded6rc" test ! -e "$OLD_KDED_RC"
check "a .desktop file written: kded rebuilt its database" touch_watched usb-sentinel-kded-it-2
check_not "...and $MODULE stays unloaded" loaded
stop_kded
check "kded restarted" start_kded
check_not "after the restart $MODULE stays unloaded" loaded
check "isModuleAutoloaded still false" autoloaded false
kded setModuleAutoloading sb "$MODULE" true >/dev/null
kded loadModule s "$MODULE" >/dev/null
check "setModuleAutoloading true + loadModule: loaded" loaded
check "kded5rc: autoload=true" test "$(rc_autoload "$KDED_RC")" = true
check "a .desktop file written: kded rebuilt its database" touch_watched usb-sentinel-kded-it-3
check "...and $MODULE stays loaded" loaded

section "the widget: KdeNotices.qml and the settings page on this kded"
set +e
as_tester env QML_XHR_ALLOW_FILE_READ=1 /usr/lib/qt6/bin/qmltestrunner -platform offscreen \
    -input "$SRC/tests/kded/tst_kded_live.qml" >"$RUN/qml.log" 2>&1
qml_rc=$?
set -e
grep -E '^(PASS|FAIL|XFAIL|SKIP|Totals|QWARN|   )' "$RUN/qml.log" | sed 's/^/   | /'
check "tst_kded_live.qml passes" test "$qml_rc" -eq 0
check "it left KDE's notice on" autoloaded true
check "...and the module loaded" loaded

# install.sh as tester, with the stubs and fixtures of tests/installer
INSTALL_OUT=""
INSTALL_QT=minimal # install.sh's QT_QPA_PLATFORM ("": none, as on a text console)
run_install() { # LABEL ARGS...
    local label=$1 rc=0
    shift
    INSTALL_OUT=$RUN/install-$label.out
    printf '\n-- install.sh %s\n' "$*"
    as_tester_qt "$INSTALL_QT" "$SRC/install.sh" "$@" --test-assets "$SRC/tests/installer/stub" \
        --test-policy "$SRC/tests/installer/fixtures/desktop.rules" \
        --test-input-devices "$SRC/tests/installer/fixtures/input-none.txt" </dev/null >"$INSTALL_OUT" 2>&1 || rc=$?
    grep -E "KDE|kded|^  !|change\(s\)|Nothing to do|Plasma" "$INSTALL_OUT" | sed 's/^/   | /' || true
    printf '   (exit %d)\n' "$rc"
    return "$rc"
}
out_has() { grep -qF -- "$1" "$INSTALL_OUT"; }
out_lacks() { ! grep -qF -- "$1" "$INSTALL_OUT"; }
state_has() { [[ -f $KDE_NOTICE_STATE ]] && grep -qxF -- "$1" "$KDE_NOTICE_STATE"; }

section "install.sh with kded on the session bus"
stop_kded
rm -f "$KDED_RC"
check "kded started afresh, setting unset" start_kded
check "$MODULE loaded" loaded
check "install.sh --yes --no-start: exit 0" run_install on --yes --no-start
check "install.sh found Plasma" out_has "Plasma: 6."
check "through kded's own D-Bus API" out_has "turn KDE's \"USB Device Detected\" notice off: kded's setModuleAutoloading($MODULE, false) and unloadModule"
check "kded5rc found named in /usr/bin/kded6" out_has "the file /usr/bin/kded6 reads"
check "no warning about kded" out_lacks "  ! kded"
check "no warning about kded6" out_lacks "doesn't name"
check "isModuleAutoloaded: false" autoloaded false
check_not "$MODULE unloaded at once" loaded
check "kded wrote kded5rc: autoload=false" test "$(rc_autoload "$KDED_RC")" = false
check "no kded6rc" test ! -e "$OLD_KDED_RC"
check "the value before recorded: unset" state_has "autoload=unset"
check "a .desktop file written: kded rebuilt its database" touch_watched usb-sentinel-kded-it-4
check_not "...and $MODULE stays unloaded" loaded
check "a second run: exit 0" run_install again --yes --no-start
check "left as it is, off" out_has "KDE's notice: left as it is (off); change it in the widget's settings"
check "nothing to do" out_has "Nothing to do"
stop_kded
check "kded restarted" start_kded
check_not "after the restart $MODULE stays unloaded" loaded
# the user picks "Show KDE's notices" in the widget, which does just this
kded setModuleAutoloading sb "$MODULE" true >/dev/null
kded loadModule s "$MODULE" >/dev/null
check "the user turned it on: loaded" loaded
check "a re-run after that: exit 0" run_install rerun-on --yes --no-start
check "left as it is, on" out_has "KDE's notice: left as it is (on); change it in the widget's settings"
check "nothing to do" out_has "Nothing to do"
check "isModuleAutoloaded: still true" autoloaded true
check "$MODULE still loaded" loaded
check "kded5rc: still autoload=true" test "$(rc_autoload "$KDED_RC")" = true
check "the record as it was" state_has "autoload=unset"
check "install.sh --uninstall: exit 0" run_install uninstall --yes --uninstall
check "put back through kded" out_has "and the module loaded in kded"
check "isModuleAutoloaded: true" autoloaded true
check "$MODULE loaded at once" loaded
check "kded5rc: the key unset again" test -z "$(rc_autoload "$KDED_RC")"
check "kded5rc removed (it wasn't there)" test ! -e "$KDED_RC"
check "the state file removed" test ! -e "$KDE_NOTICE_STATE"
stop_kded
check "kded restarted" start_kded
check "after the restart $MODULE loaded: the module's own default" loaded

section "install.sh and --uninstall with an explicit true, then false, before"
# shellcheck disable=SC2016 # $HOME of tester's shell
as_tester bash -c 'printf "[Module-kded_accounts]\nautoload=true\n\n[Module-devicenotifications]\nautoload=true\n" >"$HOME/.config/kded5rc"'
stop_kded
check "kded started with autoload=true in kded5rc" start_kded
check "install.sh: exit 0" run_install true-on --yes --no-start
check "the value before recorded: true" state_has "autoload=true"
check "kded5rc recorded as there before" state_has "existed=yes"
check "isModuleAutoloaded: false" autoloaded false
check_not "$MODULE unloaded" loaded
check "install.sh --uninstall: exit 0" run_install true-back --yes --uninstall
check "isModuleAutoloaded: true" autoloaded true
check "$MODULE loaded" loaded
check "kded5rc: autoload=true again" test "$(rc_autoload "$KDED_RC")" = true
check "kded5rc's other group kept" grep -qxF "[Module-kded_accounts]" "$KDED_RC"
kded setModuleAutoloading sb "$MODULE" false >/dev/null
unload_module
check "install.sh with autoload=false already: exit 0" run_install false-on --yes --no-start
check "already off" out_has "already off"
check "the value before recorded: false" state_has "autoload=false"
check "install.sh --uninstall: exit 0" run_install false-back --yes --uninstall
check "still false: install.sh didn't change it" autoloaded false
check_not "$MODULE still unloaded" loaded
check "kded5rc: autoload=false as it was" test "$(rc_autoload "$KDED_RC")" = false
stop_kded
as_tester rm -f "$KDED_RC"

section "install.sh on a text console: no display, no Qt platform; Plasma from its package"
# The real plasmashell --version aborts here (Qt finds no display):
# install.sh must not depend on it.
INSTALL_QT=""
check "install.sh --dry-run: exit 0" run_install tty --dry-run
INSTALL_QT=minimal
check "Plasma 6 found by the plasma-workspace package" out_has "Plasma: 6."
check "...the package, not plasmashell" out_has "(package plasma-workspace)"
check "the widget planned" out_has "install widget io.github.usbsentinel.tray"

section "install.sh with kded off the session bus (a text console), kded started after"
stop_kded
check "install.sh --yes --no-start: exit 0" run_install off-bus --yes --no-start
check "written to kded5rc" out_has "autoload=false in [Module-$MODULE] of $KDED_RC (the file /usr/bin/kded6 reads"
check "says when kded reads it" out_has "it reads the setting when it starts"
check "kded5rc: autoload=false" test "$(rc_autoload "$KDED_RC")" = false
check "kded started (the next login)" start_kded
check_not "$MODULE not loaded" loaded
check "isModuleAutoloaded: false" autoloaded false

section "--uninstall with kded off the session bus and no kwriteconfig6: says so, keeps the record"
stop_kded
mv /usr/bin/kwriteconfig6 /usr/bin/kwriteconfig6.kded-it-hidden
check_not "kwriteconfig6 hidden" as_tester_qt minimal bash -c 'command -v kwriteconfig6'
check "install.sh --uninstall: exit 0" run_install uninstall-nokwc --yes --uninstall
mv /usr/bin/kwriteconfig6.kded-it-hidden /usr/bin/kwriteconfig6
check "says KDE's notice stays off" out_has "kwriteconfig6 is missing: $KDED_RC keeps autoload false, so KDE's notice stays off"
check "says how to turn it on" out_has "turn \"Device notifications\" on in System Settings > Background Services"
check "doesn't claim it put it back" out_lacks "back as it was"
check "the record kept" state_has "autoload=unset"
check "kded5rc: still autoload=false" test "$(rc_autoload "$KDED_RC")" = false
check "kded started" start_kded
check_not "$MODULE still not loaded" loaded
check "install.sh --uninstall again, with kded on the bus: exit 0" run_install uninstall2 --yes --uninstall
check "put back through kded" out_has "and the module loaded in kded"
check "isModuleAutoloaded: true" autoloaded true
check "$MODULE loaded" loaded
check "kded5rc removed again" test ! -e "$KDED_RC"
stop_kded

finish_run
