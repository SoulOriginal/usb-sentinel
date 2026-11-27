#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# run.sh - container matrix for install.sh (design §13.3).
#
# Builds one test image per distribution family (systemd as PID 1, sudo, a
# non-root user "tester" with passwordless sudo; nothing else), runs every
# scenario of checks.sh in a fresh rootless podman container with (a snapshot
# of) the repository mounted read-only at /src, runs shellcheck in an Arch
# container and prints a pass/fail table. Per-scenario logs go to
# build/installer-test/.
#
# Usage: tests/installer/run.sh [options]
#   --family NAME      arch, debian, fedora or suse (repeatable; default all)
#   --scenario NAME    fresh, kde, dryrun, preconfigured, policy, build or conf
#                      (repeatable; default all)
#   --assets MODE      stub: the stubs in tests/installer/stub/ (a shell-script
#                      daemon answering --version/--self-check, a stub unit,
#                      a minimal widget) through install.sh's test-only
#                      --test-assets option; real: build the daemon
#                      from the checkout and install the real unit and widget;
#                      auto (default): real when the checkout has all three
#   --no-lint          skip shellcheck
#   --no-cache         don't keep downloaded packages and the Go toolchain
#                      (scenario build) in podman volumes
#   --pull             pull newer base images first
#   --keep             keep the containers of failed scenarios for debugging
#
# Needs rootless podman only; never touches the host's own system.
# shellcheck disable=SC2329 # functions run through with_lock are "never invoked" to shellcheck
set -euo pipefail

TESTS_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd -- "$TESTS_DIR/../.." && pwd)
readonly TESTS_DIR REPO
readonly OUT_DIR=$REPO/build/installer-test
readonly ALL_FAMILIES=(arch debian fedora suse)
readonly ALL_SCENARIOS=(fresh kde dryrun preconfigured policy build conf)
readonly IMAGE_PREFIX=localhost/usb-sentinel-installer-test

families=()
scenarios=()
assets=auto
lint=1
cache=1
pull=0
keep=0

usage() {
    sed -n '/^# Usage:/,/^# Needs/p' "$0" | sed 's/^# \{0,1\}//'
}

while (($#)); do
    case $1 in
    --family) families+=("${2:?--family needs a name}"); shift 2 ;;
    --scenario) scenarios+=("${2:?--scenario needs a name}"); shift 2 ;;
    --assets) assets=${2:?--assets needs a mode}; shift 2 ;;
    --no-lint) lint=0; shift ;;
    --no-cache) cache=0; shift ;;
    --pull) pull=1; shift ;;
    --keep) keep=1; shift ;;
    -h | --help) usage; exit 0 ;;
    *)
        echo "run.sh: unknown option: $1" >&2
        usage >&2
        exit 2
        ;;
    esac
done
((${#families[@]})) || families=("${ALL_FAMILIES[@]}")
((${#scenarios[@]})) || scenarios=("${ALL_SCENARIOS[@]}")
for name in "${families[@]}"; do
    [[ " ${ALL_FAMILIES[*]} " == *" $name "* ]] || { echo "run.sh: unknown family: $name" >&2; exit 2; }
done
for name in "${scenarios[@]}"; do
    [[ " ${ALL_SCENARIOS[*]} " == *" $name "* ]] || { echo "run.sh: unknown scenario: $name" >&2; exit 2; }
done

if [[ $assets == auto ]]; then
    if [[ -f $REPO/go.mod && -d $REPO/cmd/usb-sentinel && -f $REPO/packaging/systemd/usb-sentinel.service &&
        -f $REPO/widget/metadata.json ]]; then
        assets=real
    else
        assets=stub
    fi
fi
case $assets in
stub | real) ;;
*)
    echo "run.sh: --assets must be auto, stub or real" >&2
    exit 2
    ;;
esac

command -v podman >/dev/null || {
    echo "run.sh: podman is required" >&2
    exit 1
}

mkdir -p "$OUT_DIR"
# One run per checkout at a time: a second would delete this run's logs and the
# snapshot its containers have mounted. (Runs from other checkouts are fine.)
exec {run_fd}>>"$OUT_DIR/.run.lock"
flock -n "$run_fd" || {
    echo "run.sh: another run of this script uses $OUT_DIR; wait for it (or use another checkout)" >&2
    exit 1
}
rm -f "$OUT_DIR"/*.log "$OUT_DIR"/*.result

# The containers get a snapshot of the checkout (read-only), so editing files
# while the matrix runs can't change a scenario half-way.
readonly SNAPSHOT=$OUT_DIR/src
rm -rf "$SNAPSHOT"
mkdir -p "$SNAPSHOT"
tar -C "$REPO" --exclude=./build --exclude=./.git --exclude=./.worktrees -cf - . | tar -C "$SNAPSHOT" -xf -

# Concurrent use. Several runs may share this host (make -j test-all, another
# checkout, a second terminal). Container and scenario names carry this
# process's pid and the logs live under this checkout's build/, so those never
# clash. What is shared is the per-family cache volumes (apt, dnf and zypp lock
# their cache directory: "Could not get lock") and the image tags. Both are
# guarded by flock on a host lock file; the kernel drops the lock when the
# holder exits, however it dies. The locked command runs without the lock's file
# descriptor, so a container's conmon never keeps a lock after its run; a trap
# stops this run's background jobs (one per family, which ignore Ctrl-C as
# background jobs of a script do) and then removes this run's containers when
# it is interrupted (--keep keeps those of failed scenarios on a normal end only).
#
# Not covered: another checkout building an image tag from a different
# Containerfile between this run's build and its use (the tags are shared).
LOCK_DIR=${XDG_RUNTIME_DIR:-/tmp}/usb-sentinel-test-locks-$(id -u)
readonly LOCK_DIR
mkdir -p "$LOCK_DIR"

with_lock() { # NAME COMMAND...: run COMMAND holding the exclusive lock NAME
    local name=$1 rc=0
    shift
    exec {lock_fd}>>"$LOCK_DIR/$name.lock"
    flock -n "$lock_fd" || {
        printf '[%s] waiting for lock %s (another run holds it)\n' "$(date +%H:%M:%S)" "$name" >&2
        flock "$lock_fd"
    }
    # The command runs in a subshell that closes its copy of the lock fd: a
    # container's conmon, started under the lock, must not inherit it and keep the
    # lock after we are done (or after this run is killed).
    ( exec {lock_fd}>&- {run_fd}>&-; "$@" ) || rc=$?
    exec {lock_fd}>&-
    return "$rc"
}

cleanup() {
    local ids
    ids=$(podman ps -aq --filter "name=^usb-sentinel-test-.*-$$\$" 2>/dev/null) || return 0
    # shellcheck disable=SC2086 # ids are words
    [[ -z $ids ]] || podman rm -f $ids >/dev/null 2>&1 || true
}
# PID and everything it started: stopped first, so it can't start more
# meanwhile (a family's job starts its next scenario's container), then ended.
kill_tree() { # PID
    local child
    kill -STOP "$1" 2>/dev/null || return 0
    for child in $(pgrep -P "$1" 2>/dev/null); do kill_tree "$child"; done
    kill -TERM "$1" 2>/dev/null || true
    kill -CONT "$1" 2>/dev/null || true
}
stop_jobs() {
    local pid
    for pid in $(jobs -p); do kill_tree "$pid"; done
    wait 2>/dev/null || true
}
trap 'stop_jobs; cleanup; exit 130' INT TERM HUP
cleanup_on_exit() { ((keep)) || cleanup; }
trap cleanup_on_exit EXIT

say() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*"; }

cache_mount() { # FAMILY -> podman -v argument for the package cache, if any
    local dir
    case $1 in
    arch) dir=/var/cache/pacman/pkg ;;
    debian) dir=/var/cache/apt/archives ;;
    fedora) dir=/var/cache/libdnf5 ;;
    suse) dir=/var/cache/zypp/packages ;;
    esac
    printf -- '-v=usb-sentinel-installer-cache-%s:%s' "$1" "$dir"
}

# The Go toolchain and module cache of the build scenario (see go-cache-bin/go).
readonly GO_CACHE_DIR=/var/cache/usb-sentinel-go
go_cache_mount() { printf -- '-v=usb-sentinel-installer-cache-go-%s:%s' "$1" "$GO_CACHE_DIR"; }

build_image() { # FAMILY [TARGET]
    local family=$1 target=${2:-base} tag
    tag=$IMAGE_PREFIX-$family:latest
    [[ $target == base ]] || tag=$IMAGE_PREFIX-$family-$target:latest
    local -a args=(build -q --target "$target" -t "$tag" -f "$TESTS_DIR/Containerfile.$family")
    ((pull)) && args+=(--pull=always)
    with_lock "image-$family-$target" podman "${args[@]}" "$TESTS_DIR" >/dev/null
}

wait_for_systemd() { # CONTAINER
    local state="" i
    for ((i = 0; i < 120; i++)); do
        state=$(podman exec "$1" systemctl is-system-running 2>/dev/null || true)
        case $state in
        running | degraded) return 0 ;;
        esac
        sleep 0.5
    done
    echo "systemd did not come up (state: ${state:-none})"
    return 1
}

run_scenario() { # FAMILY SCENARIO -> writes the log, returns the scenario status
    local family=$1 scenario=$2 name rc=0
    local log=$OUT_DIR/$family-$scenario.log
    name=usb-sentinel-test-$family-$scenario-$$
    local -a args=(run -d --name "$name" --systemd=always --hostname "test-$family"
        -v "$SNAPSHOT:/src:ro")
    ((cache)) && args+=("$(cache_mount "$family")" "$(go_cache_mount "$family")")
    podman rm -f "$name" >/dev/null 2>&1 || true
    if ! podman "${args[@]}" "$IMAGE_PREFIX-$family:latest" >/dev/null 2>"$log"; then
        return 1
    fi
    if wait_for_systemd "$name" >>"$log" 2>&1; then
        podman exec -e ASSETS="$assets" "$name" /src/tests/installer/checks.sh "$scenario" >>"$log" 2>&1 || rc=$?
    else
        rc=1
    fi
    if ((rc != 0 && keep)); then
        echo "container kept: $name" >>"$log"
    else
        podman rm -f "$name" >/dev/null 2>&1 || true
    fi
    return "$rc"
}

run_family() { # FAMILY: scenarios one after another, results in FAMILY.result
    local family=$1 scenario status
    if ! build_image "$family" >"$OUT_DIR/$family-build.log" 2>&1; then
        for scenario in "${scenarios[@]}"; do echo "$scenario BUILD-FAIL"; done >"$OUT_DIR/$family.result"
        return
    fi
    for scenario in "${scenarios[@]}"; do
        say "$family: $scenario ..."
        if with_lock "cache-$family" run_scenario "$family" "$scenario"; then status=PASS; else status=FAIL; fi
        say "$family: $scenario $status"
        echo "$scenario $status" >>"$OUT_DIR/$family.result"
    done
}

run_lint() {
    local log=$OUT_DIR/arch-shellcheck.log
    build_image arch lint >"$log" 2>&1 || return 1
    # {run_fd}>&-: the container's conmon must not keep this checkout's run lock
    podman run --rm -v "$SNAPSHOT:/src:ro" -w /src "$IMAGE_PREFIX-arch-lint:latest" \
        bash -c 'shellcheck --version | head -n 2
            shellcheck -S style -x install.sh tests/installer/run.sh tests/installer/checks.sh \
                tests/installer/mock-bin/* tests/installer/mock-sudo/* tests/installer/stub/bin/* \
                tests/installer/go-cache-bin/* tests/kded/run.sh tests/kded/kded-it.sh \
                tools/isolated-session tools/bus-safety-lint tests/bus-safety/run.sh &&
            echo "shellcheck: clean"' \
        >>"$log" 2>&1 {run_fd}>&-
}

say "assets: $assets; families: ${families[*]}; scenarios: ${scenarios[*]}; logs: $OUT_DIR"
pids=()
for family in "${families[@]}"; do
    run_family "$family" &
    pids+=($!)
done
lint_status=-
if ((lint)); then
    if run_lint; then lint_status=PASS; else lint_status=FAIL; fi
    say "shellcheck: $lint_status"
fi
for pid in "${pids[@]}"; do wait "$pid" || true; done

# --- table --------------------------------------------------------------------
failed=0
printf '\n%-8s' family
for scenario in "${scenarios[@]}"; do printf ' %-14s' "$scenario"; done
printf ' %s\n' shellcheck
for family in "${families[@]}"; do
    printf '%-8s' "$family"
    for scenario in "${scenarios[@]}"; do
        status=$(sed -n "s/^$scenario //p" "$OUT_DIR/$family.result" 2>/dev/null | sed -n 1p)
        status=${status:-MISSING}
        [[ $status == PASS ]] || failed=1
        printf ' %-14s' "$status"
    done
    if [[ $family == arch ]]; then
        printf ' %s\n' "$lint_status"
    else
        printf ' %s\n' -
    fi
done
[[ $lint_status != FAIL ]] || failed=1
printf '\nassets: %s; logs: %s\n' "$assets" "$OUT_DIR"
exit "$failed"
