#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# run.sh - KDE's "USB Device Detected" notice against the real kded and
# plasma-workspace's devicenotifications module (make kded-it), in a
# rootless podman container only; see kded-it.sh for what it proves.
#
# Never on the host's desktop: kded runs inside the container, on a private
# D-Bus daemon of the test's own (no service directories), with the
# container's throwaway HOME. The container mounts nothing from the host
# (the checkout goes in as a copy: podman cp), has no network, and gets no
# environment from the host. Its log goes to build/kded-it/.
#
# Usage: tests/kded/run.sh [options]
#   --snapshot DATE    the Arch Linux Archive date (YYYY/MM/DD) the image's
#                      packages come from; default 2026/10/01 (kded 6.30.0,
#                      plasma-workspace 6.7.5); "current": today's mirrors
#   --pull             pull a newer base image first
#   --keep             keep the container (for debugging)
#
# Needs rootless podman only; the first run downloads the packages (about
# 1 GB) into the image.
set -euo pipefail

TESTS_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd -- "$TESTS_DIR/../.." && pwd)
readonly TESTS_DIR REPO
readonly OUT_DIR=$REPO/build/kded-it

snapshot=2026/10/01
pull=0
keep=0

usage() {
    sed -n '/^# Usage:/,/^# Needs/p' "$0" | sed 's/^# \{0,1\}//'
}

while (($#)); do
    case $1 in
    --snapshot) snapshot=${2:?--snapshot needs a date}; shift 2 ;;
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
if [[ $snapshot != current && ! $snapshot =~ ^[0-9]{4}/[0-9]{2}/[0-9]{2}$ ]]; then
    echo "run.sh: --snapshot takes YYYY/MM/DD or current" >&2
    exit 2
fi
command -v podman >/dev/null || {
    echo "run.sh: podman is required" >&2
    exit 1
}

say() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*"; }

readonly IMAGE=localhost/usb-sentinel-kded-it:${snapshot//\//-}
readonly NAME=usb-sentinel-kded-it-$$
mkdir -p "$OUT_DIR"
# One run per checkout at a time: a second would overwrite this run's logs and tarball.
exec {run_fd}>>"$OUT_DIR/.run.lock"
flock -n "$run_fd" || {
    echo "run.sh: another run of this script uses $OUT_DIR; wait for it (or use another checkout)" >&2
    exit 1
}
readonly LOG=$OUT_DIR/kded-it.log
: >"$LOG"

# The image tag is shared with other runs on this host (make -j test-all, other
# checkouts): builds of one tag hold an flock on a host lock file. The container
# itself is unnamed-by-others (pid in the name), --network=none, mounts nothing.
LOCK_DIR=${XDG_RUNTIME_DIR:-/tmp}/usb-sentinel-test-locks-$(id -u)
readonly LOCK_DIR
mkdir -p "$LOCK_DIR"

say "image $IMAGE (packages: ${snapshot})"
args=(build -q -t "$IMAGE" --build-arg "SNAPSHOT=$snapshot" -f "$TESTS_DIR/Containerfile")
((pull)) && args+=(--pull=always)
exec {lock_fd}>>"$LOCK_DIR/kded-image-${snapshot//\//-}.lock"
flock "$lock_fd"
build_ok=0
podman "${args[@]}" "$TESTS_DIR" >"$OUT_DIR/build.log" 2>&1 {lock_fd}>&- {run_fd}>&- || build_ok=1
exec {lock_fd}>&-
if ((build_ok)); then
    tail -n 20 "$OUT_DIR/build.log" >&2
    echo "run.sh: the image did not build (log: $OUT_DIR/build.log)" >&2
    exit 1
fi

# A copy of the checkout, so that editing files meanwhile changes nothing.
tarball=$OUT_DIR/src.tar
tar -C "$REPO" --exclude=./build --exclude=./.git --exclude=./.worktrees --exclude=./vendor -cf "$tarball" .

# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
    if ((keep)); then
        say "container kept: $NAME"
    else
        podman rm -f "$NAME" >/dev/null 2>&1 || true
    fi
}
trap cleanup EXIT

podman rm -f "$NAME" >/dev/null 2>&1 || true
podman run -d --name "$NAME" --systemd=always --network=none --hostname test-kded "$IMAGE" {run_fd}>&- >/dev/null
state=""
for ((i = 0; i < 120; i++)); do
    state=$(podman exec "$NAME" systemctl is-system-running 2>/dev/null || true)
    [[ $state == running || $state == degraded ]] && break
    sleep 0.5
done
if [[ $state != running && $state != degraded ]]; then
    echo "run.sh: systemd did not come up in the container (state: ${state:-none})" >&2
    exit 1
fi
podman cp "$tarball" "$NAME:/tmp/src.tar"
podman exec "$NAME" bash -c 'mkdir -p /src && tar -C /src -xf /tmp/src.tar && rm -f /tmp/src.tar && chmod -R a+rX /src'

say "kded-it.sh in $NAME (log: $LOG)"
# kded-it.sh's status, or tee's if that alone failed
set +e
podman exec "$NAME" /src/tests/kded/kded-it.sh 2>&1 | tee "$LOG"
status=("${PIPESTATUS[@]}")
set -e
rc=${status[0]}
((rc != 0)) || rc=${status[1]}
say "kded-it: $([[ $rc -eq 0 ]] && echo PASS || echo FAIL)"
exit "$rc"
