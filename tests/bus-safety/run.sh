#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# run.sh - tests of the bus-safety tools (make bus-safety-test, part of
# make check), on this machine: tools/isolated-session starts only buses that
# can activate nothing, in scratch directories it removes again.
#
#   lint     tools/bus-safety-lint on a copy of the checkout: clean as it is;
#            each kind of planted violation fails it, also split over a
#            shell line continuation; an allowlist entry no line needs fails
#   session  tools/isolated-session: a trivial command sees a bus whose
#            ListActivatableNames is org.freedesktop.DBus alone, and
#            XDG_RUNTIME_DIR, HOME and the XDG_*_HOME dirs in one scratch dir,
#            nothing else of the environment; its exit status comes back; the
#            bus and the scratch dir are gone afterwards, also after a TERM;
#            a copy whose config names a service directory refuses to start
#            a bus and runs nothing
#
# Usage: tests/bus-safety/run.sh
set -euo pipefail

TESTS_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd -- "$TESTS_DIR/../.." && pwd)
readonly TESTS_DIR REPO
readonly LINT=$REPO/tools/bus-safety-lint
session_bin=$REPO/tools/isolated-session

PASSED=0
FAILED=0
check() { # DESCRIPTION COMMAND...
    local desc=$1
    shift
    if "$@"; then
        PASSED=$((PASSED + 1))
        printf '  ok    %s\n' "$desc"
    else
        FAILED=$((FAILED + 1))
        printf '  FAIL  %s\n' "$desc"
    fi
}
check_not() { # DESCRIPTION COMMAND...: passes when the command fails
    local desc=$1
    shift
    if "$@"; then check "$desc" false; else check "$desc" true; fi
}
section() { printf '\n== %s\n' "$1"; }

WORK=$(mktemp -d "${TMPDIR:-/tmp}/bus-safety-test.XXXXXX")
readonly WORK
# shellcheck disable=SC2329 # run by the trap
cleanup() {
    pkill -f -- "--config-file=$WORK/" 2>/dev/null || true
    chmod -R u+w -- "$WORK" 2>/dev/null || true
    rm -rf -- "$WORK"
}
trap cleanup EXIT

OUT=$WORK/out
RC=0
run() { # COMMAND...: output in $OUT, status in $RC
    RC=0
    "$@" >"$OUT" 2>&1 || RC=$?
}
out_has() { grep -qF -- "$1" "$OUT"; }
rc_is() { [[ $RC -eq $1 ]]; }

# --- lint ---------------------------------------------------------------------

# A copy of the checkout (what git has or would add, vendor/ aside), without
# .git, so the guard reads it file by file.
COPY=$WORK/copy
mkdir -p "$COPY"
(
    cd -- "$REPO"
    if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
        git ls-files -co --exclude-standard | grep -v '^vendor/'
    else
        find . -type f ! -path './vendor/*' ! -path './build/*' ! -path './.worktrees/*' | sed 's|^\./||'
    fi | while IFS= read -r f; do
        if [[ -f $f ]]; then printf '%s\n' "$f"; fi
    done | tar -T - -cf -
) | tar -C "$COPY" -xf -

planted() { # FILE CONTENT: run the guard with FILE added to the copy, then take it out
    local file=$1
    mkdir -p "$(dirname -- "$COPY/$file")"
    printf '%s\n' "$2" >"$COPY/$file"
    run "$LINT" "$COPY"
    rm -f -- "$COPY/$file"
}

section "tools/bus-safety-lint"
run "$LINT" "$COPY"
check "the checkout as it is: clean" rc_is 0
check "...and says so" out_has "bus-safety-lint: clean"

planted Makefile.plant $'preview:\n\tdbus-run-session -- qml6 tools/preview/preview.qml'
check "dbus-run-session in a Makefile: fails" rc_is 1
check "...names the file, the line and why" out_has "Makefile.plant:2: dbus-run-session without --config-file"

# shellcheck disable=SC2016 # Markdown backticks, not a command substitution
planted docs/plant.md 'Start a bus first: `dbus-daemon --session --print-address`.'
check "dbus-daemon --session in the docs: fails" rc_is 1
check "...names it" out_has "docs/plant.md:1: dbus-daemon --session"

planted tests/plant/split.sh $'#!/bin/sh\npodman run --rm image \\\n    dbus-daemon --session --nofork'
check "dbus-daemon --session split over a line continuation: fails" rc_is 1
check "...at the line the command starts" out_has "tests/plant/split.sh:2: dbus-daemon --session"

planted widget/contents/ui/Plant.qml $'import QtQuick\n// exec("dbus-launch qml6")\nItem {}'
check "dbus-launch in QML: fails" rc_is 1
check "...names it" out_has "Plant.qml:2: dbus-launch without --config-file"

planted tests/plant/plant.go $'package plant\n\nvar args = []string{"--config-file=/usr/share/dbus-1/session.conf"}'
check "the standard session.conf named in Go: fails" rc_is 1
check "...names it" out_has "plant.go:3: the standard session bus config"

planted tests/plant/session.conf $'<busconfig>\n  <standard_session_servicedirs/>\n</busconfig>'
check "<standard_session_servicedirs/> in a bus config: fails" rc_is 1
check "...names it" out_has "session.conf:2: a bus config with service directories"

planted tests/plant/dirs.conf $'<busconfig>\n  <servicedir>/usr/share/dbus-1/services</servicedir>\n</busconfig>'
check "<servicedir> in a bus config: fails" rc_is 1
check "...names it" out_has "dirs.conf:2: a bus config with service directories"
check "...and the bus config itself, outside the allowlist" out_has "dirs.conf:1: a bus config outside the allowlist"

planted tests/plant/start.sh $'#!/bin/sh\ndbus-daemon --config-file="$1" --fork --print-address'
check "a dbus-daemon started outside the allowlist: fails" rc_is 1
check "...names it" out_has "start.sh:2: starts a dbus-daemon outside the allowlist"

planted tests/plant/start.go $'package plant\n\nimport "os/exec"\n\nvar cmd = exec.Command("dbus-daemon", args...)'
check "a dbus-daemon started from Go outside the allowlist: fails" rc_is 1
check "...names it" out_has "start.go:5: starts a dbus-daemon outside the allowlist"

# shellcheck disable=SC2016 # Markdown backticks, not a command substitution
planted docs/plant-ok.md 'Never run `dbus-daemon` by hand; `dbus-run-session --config-file=build/bus.conf` reads that file.'
check "a plain mention, and dbus-run-session with a config of its own: clean" rc_is 0

cp "$COPY/README.md" "$WORK/README.md"
# shellcheck disable=SC2016 # Markdown backticks, not a command substitution
grep -vF 'standard session config (`dbus-run-session`, `dbus-daemon --session`): any' "$WORK/README.md" >"$COPY/README.md"
run "$LINT" "$COPY"
cp "$WORK/README.md" "$COPY/README.md"
check "an allowlist entry no line needs any more: fails" rc_is 1
check "...names it" out_has "README.md: allowlist entry no line needs"

# --- session ------------------------------------------------------------------

# Every helper run makes its scratch dir here, so leftovers show.
SCRATCH_BASE=$WORK/tmp
mkdir -p "$SCRATCH_BASE"
leftovers() { find "$SCRATCH_BASE" -mindepth 1 -maxdepth 1 | grep -q .; }
bus_running() { pgrep -f -- "--config-file=$SCRATCH_BASE/" >/dev/null; }
# tools/isolated-session (or $session_bin) ARGS..., in an environment with a
# session manager and an agent socket that must not get through
session() {
    env -u DISPLAY -u WAYLAND_DISPLAY -u XAUTHORITY TMPDIR="$SCRATCH_BASE" \
        SESSION_MANAGER=local/test:@/tmp/.ICE-unix/1 SSH_AUTH_SOCK=/nonexistent/agent "$session_bin" "$@"
}

# shellcheck disable=SC2016 # expanded by the command's own shell
probe='printf "runtime=%s\n" "$XDG_RUNTIME_DIR"
for v in HOME XDG_CONFIG_HOME XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME TMPDIR; do
    printf "%s=%s\n" "$v" "${!v}"
done
printf "bus=%s\n" "$DBUS_SESSION_BUS_ADDRESS"
printf "system=%s\n" "$DBUS_SYSTEM_BUS_ADDRESS"
printf "session_manager=%s\n" "${SESSION_MANAGER:-}"
printf "ssh_auth_sock=%s\n" "${SSH_AUTH_SOCK:-}"
dbus-send --bus="$DBUS_SESSION_BUS_ADDRESS" --print-reply --dest=org.freedesktop.DBus \
    /org/freedesktop/DBus org.freedesktop.DBus.ListActivatableNames | sed -n "s/^ *string \"\(.*\)\"$/activatable=\1/p"
exit 7'

section "tools/isolated-session"
run session --no-display -- bash -c "$probe"
check "the command's exit status comes back (7)" rc_is 7
value() { sed -n "s/^$1=//p" "$OUT"; }
runtime=$(value runtime)
scratch=$(dirname -- "$runtime")
fresh_runtime() { [[ $runtime == "$scratch/runtime" && $scratch == "$SCRATCH_BASE"/isolated-session.?????? ]]; }
check "XDG_RUNTIME_DIR is runtime/ of a fresh scratch dir" fresh_runtime
check "...not the real one" test "$runtime" != "${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
check "HOME in the scratch dir" test "$(value HOME)" = "$scratch/home"
for v in XDG_CONFIG_HOME:config XDG_DATA_HOME:data XDG_CACHE_HOME:cache XDG_STATE_HOME:state TMPDIR:tmp; do
    check "${v%%:*} in the scratch dir" test "$(value "${v%%:*}")" = "$scratch/${v#*:}"
done
check "the session bus is in the scratch runtime dir" out_has "bus=unix:path=$runtime/bus,"
check "ListActivatableNames: org.freedesktop.DBus alone" test "$(sed -n 's/^activatable=//p' "$OUT")" = org.freedesktop.DBus
check "the system bus address leads nowhere" out_has "system=unix:path=/nonexistent/"
check "SESSION_MANAGER not passed" test -z "$(value session_manager)"
check "SSH_AUTH_SOCK not passed" test -z "$(value ssh_auth_sock)"
check "afterwards: the scratch dir is gone" test ! -e "$scratch"
check_not "...and so is the bus" bus_running
check_not "...nothing left behind at all" leftovers

section "tools/isolated-session: a TERM ends the command, the bus and the scratch dir"
started=$WORK/started
# shellcheck disable=SC2016 # expanded by the command's own shell
# env execs the helper, so $! is the helper's own pid
env -u DISPLAY -u WAYLAND_DISPLAY -u XAUTHORITY TMPDIR="$SCRATCH_BASE" "$session_bin" --no-display -- \
    bash -c 'echo "$$" >"$0.new" && mv "$0.new" "$0"; exec sleep 60' "$started" >"$OUT" 2>&1 &
pid=$!
for ((i = 0; i < 100; i++)); do
    [[ -s $started ]] && break
    sleep 0.1
done
check "the command started" test -s "$started"
command_pid=$(cat "$started" 2>/dev/null || echo 0)
check "...on the bus" bus_running
kill -TERM "$pid"
RC=0
wait "$pid" || RC=$?
check "exit status 143 (TERM)" rc_is 143
alive() { kill -0 "$1" 2>/dev/null; }
check_not "the command is gone" alive "$command_pid"
check_not "the bus is gone" bus_running
check_not "the scratch dir is gone" leftovers

section "tools/isolated-session: a config with a service directory is refused before any bus starts"
# The copy's dbus-daemon is a stand-in that only records a start, so even a
# broken refusal could never start a bus with a service directory.
printf '#!/bin/sh\ntouch "%s"\nexit 1\n' "$WORK/daemon-started" >"$WORK/no-dbus-daemon"
chmod 0755 "$WORK/no-dbus-daemon"
cp "$session_bin" "$WORK/isolated-session-planted"
sed -i -e 's|^  <auth>EXTERNAL</auth>$|&\n  <servicedir>'"$WORK"'/no-services</servicedir>|' \
    -e 's|^    dbus-daemon --config-file=|    '"$WORK"'/no-dbus-daemon --config-file=|' "$WORK/isolated-session-planted"
check "the plant is in the copy" grep -q "<servicedir>$WORK/no-services</servicedir>" "$WORK/isolated-session-planted"
check "...and its dbus-daemon is the stand-in" grep -q "^    $WORK/no-dbus-daemon --config-file=" "$WORK/isolated-session-planted"
marker=$WORK/ran
session_bin=$WORK/isolated-session-planted
run session --no-display -- touch "$marker"
session_bin=$REPO/tools/isolated-session
check "exit status 1" rc_is 1
check "says it refuses" out_has "isolated-session: refusing to start a bus"
check "the command never ran" test ! -e "$marker"
check "no bus started" test ! -e "$WORK/daemon-started"
check_not "...none running" bus_running
check_not "the scratch dir is gone" leftovers

section "tools/isolated-session: usage"
run session
check "no command: exit 2" rc_is 2
run session --no-such-option true
check "unknown option: exit 2" rc_is 2

printf '\nbus-safety: %d passed, %d failed\n' "$PASSED" "$FAILED"
((PASSED > 0 && FAILED == 0))
