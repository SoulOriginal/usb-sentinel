#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# run.sh - offline test of the udev rule packaging/udev/99-usb-sentinel-hide-blocked.rules.
#
# Runs rules-test.sh in a throwaway rootless podman container per image: the
# base images of tests/installer (Arch, Debian 13, Fedora, openSUSE; systemd
# 257-262) and, from tests/udev/Containerfile.*, older systemd/udev releases
# (Ubuntu 20.04: 245, Ubuntu 22.04: 249, Debian 12: 252).
# The rule runs after each image's own rules and hwdb, with its udevadm; the
# boot unit gets systemd-analyze verify there.
# rules-test.sh mounts a fake sysfs tree over /sys in a private mount namespace
# inside the container (hence CAP_SYS_ADMIN there; no network) and drives
# `udevadm test` and `udevadm trigger --dry-run` against it. These scripts
# also get a shellcheck run in the Arch lint image. Logs go to
# build/udev-test/.
#
# Usage: tests/udev/run.sh [options]
#   --family NAME   arch, debian, fedora, suse, ubuntu2004, ubuntu2204 or
#                   debian12 (repeatable; default all)
#   --no-lint       skip shellcheck
#   --pull          pull newer base images first
#
# Needs rootless podman only; never touches the host's udev, /etc or /sys.
# shellcheck disable=SC2329 # functions run through with_lock are "never invoked" to shellcheck
set -euo pipefail

TESTS_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd -- "$TESTS_DIR/../.." && pwd)
readonly TESTS_DIR REPO
readonly IMAGES_DIR=$REPO/tests/installer
readonly OUT_DIR=$REPO/build/udev-test
readonly INSTALLER_FAMILIES=(arch debian fedora suse)
readonly ALL_FAMILIES=("${INSTALLER_FAMILIES[@]}" ubuntu2004 ubuntu2204 debian12)
readonly IMAGE_PREFIX=localhost/usb-sentinel-installer-test
readonly UDEV_IMAGE_PREFIX=localhost/usb-sentinel-udev-test

families=()
lint=1
pull=0

usage() {
    sed -n '/^# Usage:/,/^# Needs/p' "$0" | sed 's/^# \{0,1\}//'
}

while (($#)); do
    case $1 in
    --family) families+=("${2:?--family needs a name}"); shift 2 ;;
    --no-lint) lint=0; shift ;;
    --pull) pull=1; shift ;;
    -h | --help) usage; exit 0 ;;
    *)
        echo "run.sh: unknown option: $1" >&2
        usage >&2
        exit 2
        ;;
    esac
done
((${#families[@]})) || families=("${ALL_FAMILIES[@]}")
for name in "${families[@]}"; do
    [[ " ${ALL_FAMILIES[*]} " == *" $name "* ]] || { echo "run.sh: unknown family: $name" >&2; exit 2; }
done

command -v podman >/dev/null || {
    echo "run.sh: podman is required" >&2
    exit 1
}

mkdir -p "$OUT_DIR"
# One run per checkout at a time: a second would delete this run's logs.
exec {run_fd}>>"$OUT_DIR/.run.lock"
flock -n "$run_fd" || {
    echo "run.sh: another run of this script uses $OUT_DIR; wait for it (or use another checkout)" >&2
    exit 1
}
rm -f "$OUT_DIR"/*.log

# Image tags are shared with other runs on this host (tests/installer/run.sh
# builds the same four, make -j test-all runs both): builds of one tag hold an
# flock on a host lock file, the same name run.sh uses. The containers here are
# --rm, unnamed and mount nothing writable, so there is nothing else to guard.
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

say() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*"; }

image_of() { # FAMILY: the image name
    if [[ " ${INSTALLER_FAMILIES[*]} " == *" $1 "* ]]; then
        printf '%s-%s:latest' "$IMAGE_PREFIX" "$1"
    else
        printf '%s-%s:latest' "$UDEV_IMAGE_PREFIX" "$1"
    fi
}

build_image() { # FAMILY [TARGET]: the tests/installer images, or one of ours
    local family=$1 target=${2:-base} tag
    local -a args=(build -q)
    ((pull)) && args+=(--pull=always)
    if [[ " ${INSTALLER_FAMILIES[*]} " == *" $family "* ]]; then
        tag=$IMAGE_PREFIX-$family:latest
        [[ $target == base ]] || tag=$IMAGE_PREFIX-$family-$target:latest
        with_lock "image-$family-$target" podman "${args[@]}" --target "$target" -t "$tag" -f "$IMAGES_DIR/Containerfile.$family" "$IMAGES_DIR" >/dev/null
    else
        with_lock "udev-image-$family" podman "${args[@]}" -t "$(image_of "$family")" -f "$TESTS_DIR/Containerfile.$family" "$TESTS_DIR" >/dev/null
    fi
}

# The rule, the boot unit, the tests and install.sh (for its trigger
# arguments), read-only.
readonly MOUNTS=(-v "$REPO/packaging/udev:/src/packaging/udev:ro" -v "$REPO/packaging/systemd:/src/packaging/systemd:ro"
    -v "$TESTS_DIR:/src/tests/udev:ro" -v "$REPO/install.sh:/src/install.sh:ro")

run_family() { # FAMILY -> status
    local family=$1 log=$OUT_DIR/$1.log
    if ! build_image "$family" >"$log" 2>&1; then
        echo "image build failed" >>"$log"
        return 1
    fi
    # {run_fd}>&-: the container's conmon must not keep this checkout's run lock
    podman run --rm --network=none --cap-add=SYS_ADMIN "${MOUNTS[@]}" "$(image_of "$family")" \
        /src/tests/udev/rules-test.sh >>"$log" 2>&1 {run_fd}>&-
}

run_lint() {
    local log=$OUT_DIR/shellcheck.log
    build_image arch lint >"$log" 2>&1 || return 1
    podman run --rm --network=none -v "$TESTS_DIR:/src/tests/udev:ro" -w /src "$IMAGE_PREFIX-arch-lint:latest" \
        bash -c 'shellcheck --version | head -n 2
            shellcheck -S style -x tests/udev/run.sh tests/udev/rules-test.sh && echo "shellcheck: clean"' \
        >>"$log" 2>&1 {run_fd}>&-
}

say "udev rule test; families: ${families[*]}; logs: $OUT_DIR"
failed=0
for family in "${families[@]}"; do
    if run_family "$family"; then status=PASS; else status=FAIL; failed=1; fi
    say "$family: $status ($(sed -n 's/^rules test: \([0-9]* passed, [0-9]* failed\)$/\1/p' "$OUT_DIR/$family.log"))"
done
if ((lint)); then
    if run_lint; then status=PASS; else status=FAIL; failed=1; fi
    say "shellcheck: $status"
fi
exit "$failed"
