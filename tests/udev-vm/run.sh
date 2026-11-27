#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# run.sh - the udev rule that hides USBGuard-blocked devices
# (packaging/udev/99-usb-sentinel-hide-blocked.rules) on real kernels, udev
# and USBGuard versions: one throwaway QEMU/KVM VM per distribution release.
#
# Each VM boots an official cloud image (checksum-verified, cached in
# build/udev-vm/cache), gets a cloud-init seed (NoCloud, built with xorriso)
# that installs USBGuard and the distribution's media rule packages, a policy
# that blocks every device but hubs, the rule file (and, when the repo has it,
# packaging/systemd/usb-sentinel-hide-blocked.service, enabled) at the paths
# install.sh uses. Then QEMU's emulated MTP device (usb-mtp), a two-interface
# usb-audio and a usb-storage control are plugged and unplugged through the
# QEMU monitor while guest.sh reads udevadm info / udevadm monitor inside the
# VM and reports each check; the facts they test are in docs/design.md §3.
#
# Usage: tests/udev-vm/run.sh [options]
#   --vm NAME     a matrix entry (repeatable; default: all; see --list)
#   --jobs N      VMs running at once, 1 to 3 (default 3)
#   --keep        keep the VM disks of this run in build/udev-vm/run
#   --scope S     full (every check, the default) or boot (the baselines, the
#                 USBGuard restarts and the boot checks: 4 at boot, 5, 6, U)
#   --full NAME   run every check on this VM whatever --scope says (repeatable)
#   --steps LIST  run only these scenarios, comma-separated, e.g.
#                 variant-mtp,multi-interface,block-now,boot-checks (replaces
#                 --scope; the names are run.sh's scenario functions)
#   --break VM:WHAT  harness self-test: on VM, install an empty rule file
#                 (WHAT=rule) or a test hwdb that matches no device (hwdb);
#                 the checks must then report FAIL or ERROR
#   --allow-unavailable  an image that cannot be fetched is not an error
#   --dns ADDR    the guests' DNS server instead of QEMU's forwarder 10.0.2.3
#                 (10.0.2.2 is the host's 127.0.0.1, for a local resolver)
#   --offline     use cached images only, no checksum refresh
#   --fetch-only  download and verify the images, run no VM
#   --lint        shellcheck these scripts (podman, the tests/installer image)
#   --list        print the matrix
#
# Exit status: 0 if no check reported FAIL or ERROR and every requested VM
# has results; 1 otherwise. A GAP (a documented limit) or NA doesn't fail.
# An unavailable image fails the run unless --allow-unavailable is given.
#
# Needs /dev/kvm (kvm group), qemu-system-x86_64 with qemu-xhci and usb-mtp,
# qemu-img, xorriso, socat, ssh, curl and network. Runs as the normal user and
# never touches the host's udev, systemd, USBGuard or /etc: everything it
# changes is inside the VMs. Results: build/udev-vm/results.md, raw logs in
# build/udev-vm/logs/<vm>/.
# shellcheck disable=SC2329 # the scenarios run through step "$@" and traps
set -euo pipefail

# The whole script is one compound command: bash reads it completely before
# running it, so editing the file during an hour-long run cannot derail it.
{

TESTS_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd -- "$TESTS_DIR/../.." && pwd)
readonly TESTS_DIR REPO
readonly OUT=$REPO/build/udev-vm
readonly CACHE=$OUT/cache
readonly RUN_DIR=$OUT/run
readonly LOG_DIR=$OUT/logs
readonly RULE_SRC=$REPO/packaging/udev/99-usb-sentinel-hide-blocked.rules
readonly UNIT_NAME=usb-sentinel-hide-blocked.service
readonly UNIT_SRC=$REPO/packaging/systemd/$UNIT_NAME
readonly GUEST_SRC=$TESTS_DIR/guest.sh
readonly GUEST=/var/lib/udev-vm/payload/guest.sh
readonly VM_MEM=2048 VM_CPUS=2 VM_DISK=16G

# The matrix: name, checksum file URL, image file name (a glob for Fedora,
# whose file names carry the compose number), checksum kind and firmware.
# Every image is an official cloud image of its distribution, fetched over
# HTTPS and checked against the checksum file published next to it. Debian
# 13's image resets in a loop right after GRUB under SeaBIOS (QEMU 11.1), so
# it boots with UEFI (OVMF).
readonly MATRIX=(
    "debian-10 https://cloud.debian.org/images/cloud/buster/latest/SHA512SUMS debian-10-generic-amd64.qcow2 sha512 bios"
    "debian-11 https://cloud.debian.org/images/cloud/bullseye/latest/SHA512SUMS debian-11-generic-amd64.qcow2 sha512 bios"
    "debian-12 https://cloud.debian.org/images/cloud/bookworm/latest/SHA512SUMS debian-12-generic-amd64.qcow2 sha512 bios"
    "debian-13 https://cloud.debian.org/images/cloud/trixie/latest/SHA512SUMS debian-13-generic-amd64.qcow2 sha512 uefi"
    "ubuntu-20.04 https://cloud-images.ubuntu.com/focal/current/SHA256SUMS focal-server-cloudimg-amd64.img sha256 bios"
    "ubuntu-22.04 https://cloud-images.ubuntu.com/jammy/current/SHA256SUMS jammy-server-cloudimg-amd64.img sha256 bios"
    "ubuntu-24.04 https://cloud-images.ubuntu.com/noble/current/SHA256SUMS noble-server-cloudimg-amd64.img sha256 bios"
    "ubuntu-26.04 https://cloud-images.ubuntu.com/resolute/current/SHA256SUMS resolute-server-cloudimg-amd64.img sha256 bios"
    "fedora-45 https://dl.fedoraproject.org/pub/fedora/linux/releases/45/Cloud/x86_64/images/@Fedora-Cloud-45-*-x86_64-CHECKSUM Fedora-Cloud-Base-Generic-45-*.x86_64.qcow2 fedora bios"
    "arch https://geo.mirror.pkgbuild.com/images/latest/Arch-Linux-x86_64-cloudimg.qcow2.SHA256 Arch-Linux-x86_64-cloudimg.qcow2 sha256 bios"
)

# QEMU's emulated test devices (vendor 46f4 is QEMU's). The MTP device has one
# still-image (PTP class) interface, the audio device two interfaces.
readonly MTP=46f4:0004 AUDIO=46f4:0002 STICK=46f4:0001

vms=()
jobs_max=3
keep=0
offline=0
guest_dns=""
scope=full
full_vms=()
steps=""
breaks=()
allow_unavailable=0
fetch_only=0

usage() {
    sed -n '/^# Usage:/,/^# Needs/p' "$0" | sed -e '$d' -e 's/^# \{0,1\}//'
}

say() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*"; }
die() {
    echo "run.sh: $*" >&2
    exit 1
}

matrix_names() {
    local entry
    for entry in "${MATRIX[@]}"; do printf '%s\n' "${entry%% *}"; done
}

matrix_entry() { # NAME -> "name url file kind"
    local entry
    for entry in "${MATRIX[@]}"; do
        [[ ${entry%% *} == "$1" ]] && { printf '%s\n' "$entry"; return 0; }
    done
    return 1
}

lint() {
    command -v podman >/dev/null || die "--lint needs podman"
    podman build -q --target lint -t localhost/usb-sentinel-installer-test-arch-lint:latest \
        -f "$REPO/tests/installer/Containerfile.arch" "$REPO/tests/installer" >/dev/null
    podman run --rm --network=none -v "$TESTS_DIR:/src/tests/udev-vm:ro" -w /src \
        localhost/usb-sentinel-installer-test-arch-lint:latest \
        bash -c 'shellcheck --version | sed -n 2p
            shellcheck -S style -x tests/udev-vm/run.sh tests/udev-vm/guest.sh && echo "shellcheck: clean"'
}

while (($#)); do
    case $1 in
    --vm) vms+=("${2:?--vm needs a name}"); shift 2 ;;
    --jobs) jobs_max=${2:?--jobs needs a number}; shift 2 ;;
    --keep) keep=1; shift ;;
    --dns) guest_dns=${2:?--dns needs an address}; shift 2 ;;
    --scope) scope=${2:?--scope needs full or boot}; shift 2 ;;
    --full) full_vms+=("${2:?--full needs a name}"); shift 2 ;;
    --steps) steps=${2:?--steps needs a list}; shift 2 ;;
    --break) breaks+=("${2:?--break needs VM:rule or VM:hwdb}"); shift 2 ;;
    --allow-unavailable) allow_unavailable=1; shift ;;
    --offline) offline=1; shift ;;
    --fetch-only) fetch_only=1; shift ;;
    --lint) lint; exit ;;
    --list) matrix_names; exit 0 ;;
    -h | --help) usage; exit 0 ;;
    *)
        echo "run.sh: unknown option: $1" >&2
        usage >&2
        exit 2
        ;;
    esac
done
[[ $jobs_max =~ ^[1-3]$ ]] || die "--jobs must be 1, 2 or 3 (this runs on a desktop)"
[[ $scope == full || $scope == boot ]] || die "--scope must be full or boot"
for b in "${breaks[@]}"; do
    [[ $b =~ ^[a-z0-9.-]+:(rule|hwdb)$ ]] || die "--break takes VM:rule or VM:hwdb, not $b"
done
((${#vms[@]})) || mapfile -t vms < <(matrix_names)
for name in "${vms[@]}"; do
    matrix_entry "$name" >/dev/null || die "unknown VM: $name (see --list)"
done

# --- images ---------------------------------------------------------------------

# The checksum file's entry for FILE (a glob for Fedora) -> "file sum".
checksum_entry() { # SUMFILE KIND FILE
    local sums=$1 kind=$2 pattern=$3 line name sum
    while IFS= read -r line; do
        case $kind in
        fedora)
            [[ $line =~ ^SHA256\ \(([^\)]+)\)\ =\ ([0-9a-f]{64})$ ]] || continue
            name=${BASH_REMATCH[1]} sum=${BASH_REMATCH[2]}
            ;;
        *)
            [[ $line =~ ^([0-9a-f]{64,128})\ [\ *]?(.+)$ ]] || continue
            sum=${BASH_REMATCH[1]} name=${BASH_REMATCH[2]}
            ;;
        esac
        # shellcheck disable=SC2053 # the pattern is a glob on purpose
        [[ $name == $pattern ]] && { printf '%s %s\n' "$name" "$sum"; return 0; }
    done <"$sums"
    return 1
}

hash_of() { # KIND FILE
    case $1 in
    sha512) sha512sum -- "$2" | cut -d' ' -f1 ;;
    *) sha256sum -- "$2" | cut -d' ' -f1 ;;
    esac
}

# Downloads (or reuses) the image of VM NAME into its own cache directory;
# prints its path. The image is untrusted data: it only ever runs inside QEMU.
fetch_image() { # NAME
    local name=$1 url file kind dir sums_url entry image sum have
    read -r _ url file kind _ < <(matrix_entry "$name")
    dir=$CACHE/$name
    mkdir -p "$dir"
    if ((offline)); then
        [[ -f $dir/image.name && -f $dir/image.sum ]] || { echo "no cached image (offline)" >&2; return 1; }
        image=$(<"$dir/image.name") sum=$(<"$dir/image.sum")
        [[ -f $dir/$image && $(hash_of "$kind" "$dir/$image") == "$sum" ]] || { echo "cached image fails its checksum" >&2; return 1; }
        printf '%s\n' "$dir/$image"
        return 0
    fi
    sums_url=$url
    if [[ $url == */@* ]]; then # the checksum file name is a glob: find it in the directory index
        local base=${url%/@*} glob=${url##*/@} index candidate
        index=$(curl -fsSL --retry 3 --retry-all-errors --max-time 60 "$base/") || { echo "cannot list $base/" >&2; return 1; }
        candidate=$(grep -o 'href="[^"/]*"' <<<"$index" | sed 's/^href="//; s/"$//' | while IFS= read -r f; do
            # shellcheck disable=SC2053 # glob on purpose
            [[ $f == $glob ]] && printf '%s\n' "$f"
        done | sort -V | tail -n 1)
        [[ -n $candidate ]] || { echo "no $glob in $base/" >&2; return 1; }
        sums_url=$base/$candidate
    fi
    curl -fsSL --retry 3 --retry-all-errors --max-time 120 -o "$dir/checksums.part" "$sums_url" || { echo "cannot fetch $sums_url" >&2; return 1; }
    mv -f "$dir/checksums.part" "$dir/checksums"
    entry=$(checksum_entry "$dir/checksums" "$kind" "$file") || { echo "$file not listed in $sums_url" >&2; return 1; }
    image=${entry%% *} sum=${entry##* }
    [[ $image != */* && $image != .* ]] || { echo "odd image name in $sums_url: $image" >&2; return 1; }
    printf '%s\n' "$sums_url" >"$dir/checksums.url"
    have=""
    [[ -f $dir/$image && -f $dir/image.sum && $(<"$dir/image.sum") == "$sum" ]] && have=$(hash_of "$kind" "$dir/$image")
    if [[ $have != "$sum" ]]; then
        find "$dir" -maxdepth 1 -type f ! -name 'checksums*' -delete # an older image of this entry
        say "$name: downloading $image" >&2
        curl -fsSL --retry 3 --retry-all-errors --max-time 3600 -o "$dir/$image.part" "${sums_url%/*}/$image" || { echo "download of $image failed" >&2; return 1; }
        have=$(hash_of "$kind" "$dir/$image.part")
        if [[ $have != "$sum" ]]; then
            rm -f "$dir/$image.part"
            echo "$image: checksum mismatch ($kind $have, published $sum)" >&2
            return 1
        fi
        mv -f "$dir/$image.part" "$dir/$image"
    fi
    printf '%s\n' "$image" >"$dir/image.name"
    printf '%s\n' "$sum" >"$dir/image.sum"
    printf '%s\n' "$dir/$image"
}

mkdir -p "$CACHE" "$LOG_DIR"
declare -A IMAGE=()
for name in "${vms[@]}"; do
    if image=$(fetch_image "$name" 2>"$CACHE/$name.err"); then
        IMAGE[$name]=$image
        say "$name: $(basename "$image") ($(matrix_entry "$name" | awk '{print $4}') verified against $(<"$CACHE/$name/checksums.url"))"
    else
        say "$name: image unavailable: $(tr '\n' ' ' <"$CACHE/$name.err")"
    fi
done
((fetch_only)) && exit 0

for tool in qemu-system-x86_64 qemu-img xorriso socat ssh ssh-keygen python3; do
    command -v "$tool" >/dev/null || die "$tool is required"
done
[[ -r /dev/kvm && -w /dev/kvm ]] || die "/dev/kvm is not usable by this user (kvm group?)"
[[ -f $RULE_SRC ]] || die "no rule file: $RULE_SRC"

# The paths install.sh installs to (its readonly settings), so the VMs get the
# files where a real install puts them.
install_path() { # VARIABLE DEFAULT
    local value
    value=$(sed -n "s/^readonly $1=\"\\([^\"\$]*\\)\"\$/\\1/p" "$REPO/install.sh" | head -n 1)
    printf '%s\n' "${value:-$2}"
}
RULES_DIR=$(install_path UDEV_RULES_DIR /etc/udev/rules.d)
# shellcheck disable=SC2016 # a literal $HIDE_UNIT_NAME in install.sh
UNIT_DIR=$(sed -n 's|^readonly HIDE_UNIT_PATH="\(/[^"$]*\)/\$HIDE_UNIT_NAME"$|\1|p' "$REPO/install.sh" | head -n 1)
UNIT_DIR=${UNIT_DIR:-/etc/systemd/system}
UNIT_WANTS_DIR=$(install_path HIDE_UNIT_WANTS_DIR /etc/systemd/system/usbguard.service.wants)
readonly RULES_DIR UNIT_DIR UNIT_WANTS_DIR

# UEFI firmware for the entries that need it (edk2 OVMF, as distributions
# package it).
OVMF_CODE="" OVMF_VARS=""
for dir in /usr/share/edk2/x64 /usr/share/edk2/ovmf /usr/share/OVMF /usr/share/qemu; do
    for code in OVMF_CODE.4m.fd OVMF_CODE.fd edk2-x86_64-code.fd; do
        [[ -f $dir/$code ]] || continue
        OVMF_CODE=$dir/$code
        for vars in OVMF_VARS.4m.fd OVMF_VARS.fd edk2-i386-vars.fd; do
            [[ -f $dir/$vars ]] && { OVMF_VARS=$dir/$vars; break; }
        done
        break 2
    done
done
readonly OVMF_CODE OVMF_VARS

# --- one VM --------------------------------------------------------------------------
# Everything below runs in one background subshell per VM: its globals (PORT,
# RUN, LOG, QEMU_PID) are its own.

free_port() {
    python3 -I -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'
}

# Runs COMMAND in the VM; an SSH connection error (status 255) is retried
# twice, a few seconds apart (QEMU's port forward drops one now and then).
vssh() { # COMMAND (one string, run by the guest's bash)
    local try status
    for try in 1 2 3; do
        timeout "${SSH_TIMEOUT:-900}" ssh -F /dev/null -i "$KEY" -p "$PORT" -o BatchMode=yes \
            -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o GlobalKnownHostsFile=/dev/null \
            -o LogLevel=ERROR -o ConnectTimeout=10 -o ServerAliveInterval=15 -o ServerAliveCountMax=4 \
            -o IdentitiesOnly=yes -o IdentityAgent=none tester@127.0.0.1 "$1"
        status=$?
        ((status == 255 && try < ${SSH_TRIES:-3})) || return "$status"
        sleep 5
    done
}

g() { # guest.sh COMMAND ARGS..., as root in the VM
    vssh "$(printf '%q ' sudo bash "$GUEST" "$@")"
}

# One line of results.tsv: CHECK SUBCASE STATUS REASON. The reason is the
# guest's line after its STATUS.
rec() { # CHECK SUBCASE "STATUS<TAB>REASON"
    local status=${3%%$'\t'*} reason=${3#*$'\t'}
    [[ $status =~ ^(PASS|FAIL|GAP|NA|ERROR)$ ]] || { status=ERROR reason="harness: ${3:-no output}"; }
    printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$status" "$(tr '\t\n' '  ' <<<"$reason")" >>"$LOG/results.tsv"
    printf '  %-3s %-28s %-5s %s\n' "$1" "$2" "$status" "$reason"
}

# Check 8 for one step: the guest's idle window, kept as logs/idle-STEP.log.
idle_rec() { # STEP DEVPATH
    rec 8 "$1" "$(g idle 10 "$2" "$1")"
}

# The keys a variant's test hwdb must give the device without the rule.
variant_keys() { # mtp|gphoto|probe
    case $1 in
    mtp) echo ID_MEDIA_PLAYER ID_MTP_DEVICE ID_MEDIA_PLAYER_ICON_NAME ;;
    gphoto) echo ID_GPHOTO2 GPHOTO2_DRIVER ;;
    esac
}

# Check B: the baseline (rule off) carries the keys its test hwdb should
# give; anything but PASS or NA stops the scenario, so no check compares
# with an empty baseline.
base_rec() { # VIDPID TAG [EXPECTED-KEY...]
    local out status
    out=$(g baseline "$@")
    rec B "$2" "$out"
    printf '  %s\n' "${out#*$'\t'}" >>"$LOG/baselines.txt"
    status=${out%%$'\t'*}
    [[ $status == PASS || $status == NA ]]
}

# A uevent sequence for the report: EVENTS STEP SEQUENCE.
seq_rec() { # STEP NAME DEVPATH
    local events
    events=$(g events "$2" "$3") || events="(no log)"
    printf 'SEQ\t%s\t-\t%s\n' "$1" "$events" >>"$LOG/results.tsv"
    printf '  seq %-24s %s\n' "$1" "$events"
}

seq_rec_text() { # STEP SEQUENCE
    printf 'SEQ\t%s\t-\t%s\n' "$1" "$2" >>"$LOG/results.tsv"
    printf '  seq %-24s %s\n' "$1" "$2"
}

mon() { # HMP command for this VM's QEMU monitor
    local out
    out=$(printf '%s\n' "$*" | socat -t 1 - "UNIX-CONNECT:$RUN/monitor.sock" 2>&1) || return 1
    if grep -q -i -E 'error|could not|duplicate' <<<"$out"; then
        printf '%s\n' "$out" | tr -d '\r' | grep -v '^(qemu)' >&2
        return 1
    fi
}

# The test devices, each on its own port of the xHCI controller.
dev_spec() { # mtp|audio|stick
    case $1 in
    mtp) printf 'usb-mtp,id=mtp0,bus=xhci.0,port=1,rootdir=%s,readonly=on,desc=usb-sentinel-test' "$RUN/mtp-root" ;;
    audio) printf 'usb-audio,id=audio0,bus=xhci.0,port=2,audiodev=snd0' ;;
    stick) printf 'usb-storage,id=stick0,bus=xhci.0,port=3,drive=stick,removable=on' ;;
    esac
}
dev_vidpid() { case $1 in mtp) echo "$MTP" ;; audio) echo "$AUDIO" ;; stick) echo "$STICK" ;; esac; }
dev_qid() { case $1 in mtp) echo mtp0 ;; audio) echo audio0 ;; stick) echo stick0 ;; esac; }

plug() { # DEVICE
    local i
    for i in 1 2 3 4 5; do # the previous unplug may not have finished in QEMU
        mon device_add "$(dev_spec "$1")" && break
        sleep 1
        ((i < 5)) || { echo "device_add $1 failed" >&2; return 1; }
    done
    g settle-dev "$(dev_vidpid "$1")" present 30
}

unplug() { # DEVICE
    mon device_del "$(dev_qid "$1")" || true
    g settle-dev "$(dev_vidpid "$1")" absent 30
}

qemu_start() { # [QEMU ARGS...]: boots the VM (seed, disk, xHCI) and waits for SSH
    local -a args=(
        -name "udevvm-$NAME" -machine "q35,accel=kvm" -cpu host -smp "$VM_CPUS" -m "$VM_MEM"
        -nodefaults -display none -vga none
        -serial "file:$RUN/serial-$BOOTS.log"
        -monitor "unix:$RUN/monitor.sock,server=on,wait=off"
        -pidfile "$RUN/qemu.pid"
        -drive "file=$RUN/disk.qcow2,if=virtio,format=qcow2,discard=unmap"
        -drive "file=$RUN/seed.iso,if=virtio,format=raw,readonly=on"
        -nic "user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:$PORT-:22"
        -device virtio-rng-pci
        -device "qemu-xhci,id=xhci,p2=8,p3=8"
        -audiodev "none,id=snd0"
        -blockdev "driver=file,filename=$RUN/stick.img,node-name=stickfile"
        -blockdev "driver=raw,file=stickfile,node-name=stick"
        "$@"
    )
    if [[ $FIRMWARE == uefi ]]; then
        args+=(-drive "if=pflash,format=raw,readonly=on,file=$OVMF_CODE" -drive "if=pflash,format=raw,file=$RUN/efivars.fd")
    fi
    BOOTS=$((BOOTS + 1))
    qemu-system-x86_64 "${args[@]}" </dev/null >>"$RUN/qemu.log" 2>&1 &
    QEMU_PID=$!
    local deadline=$((SECONDS + ${BOOT_WAIT:-300}))
    while ((SECONDS < deadline)); do
        kill -0 "$QEMU_PID" 2>/dev/null || { echo "QEMU exited: $(tail -n 3 "$RUN/qemu.log")" >&2; return 1; }
        SSH_TIMEOUT=20 SSH_TRIES=1 vssh true 2>/dev/null && return 0
        sleep 5
    done
    echo "no SSH after ${BOOT_WAIT:-300}s" >&2
    return 1
}

qemu_stop() {
    [[ -n ${QEMU_PID:-} ]] || return 0
    SSH_TIMEOUT=20 vssh 'sudo systemctl poweroff' >/dev/null 2>&1 || true
    local i
    for ((i = 0; i < 120; i++)); do
        kill -0 "$QEMU_PID" 2>/dev/null || break
        sleep 1
    done
    if kill -0 "$QEMU_PID" 2>/dev/null; then
        mon quit 2>/dev/null || kill "$QEMU_PID" 2>/dev/null || true
        sleep 2
        kill -9 "$QEMU_PID" 2>/dev/null || true
    fi
    wait "$QEMU_PID" 2>/dev/null || true
    QEMU_PID=""
}

# Reboots with the devices and options given (a fresh QEMU each time, so the
# command line can change), then waits for USBGuard.
reboot_vm() { # [QEMU ARGS...]
    qemu_stop
    qemu_start "$@" || return 1
    g booted
}

vm_cleanup() {
    local status=$?
    trap - EXIT INT TERM
    if [[ -n ${QEMU_PID:-} ]] && kill -0 "$QEMU_PID" 2>/dev/null; then
        kill "$QEMU_PID" 2>/dev/null || true
        sleep 2
        kill -9 "$QEMU_PID" 2>/dev/null || true
    fi
    # The console logs outlive the VM, also when it failed early.
    [[ -n ${LOG:-} && -d ${RUN:-} ]] && cp -f "$RUN"/serial-*.log "$RUN/qemu.log" "$LOG/" 2>/dev/null
    ((keep)) || rm -rf -- "$RUN"
    exit "$status"
}

# The cloud-init seed: a test user with this run's SSH key, the payload
# (guest.sh, the rule, paths.conf, the unit if the repo has it) and the one
# provisioning command.
make_seed() {
    local dir=$RUN/seed f
    mkdir -p "$dir"
    printf 'instance-id: udevvm-%s-%s\nlocal-hostname: udevvm\n' "$NAME" "$(date +%s)" >"$dir/meta-data"
    local brk="" b
    for b in "${breaks[@]}"; do [[ ${b%%:*} == "$NAME" ]] && brk=${b#*:}; done
    printf 'RULES_DIR=%q\nUNIT_DIR=%q\nUNIT_WANTS_DIR=%q\nGUEST_DNS=%q\nBREAK=%q\n' "$RULES_DIR" "$UNIT_DIR" \
        "$UNIT_WANTS_DIR" "$guest_dns" "$brk" >"$RUN/paths.conf"
    [[ -z $brk ]] || rec - "self-test" $'NA\t--break '"$brk"': the checks must report FAIL or ERROR'

    local -a files=("$GUEST_SRC" "$RULE_SRC" "$RUN/paths.conf")
    [[ -f $UNIT_SRC ]] && files+=("$UNIT_SRC")
    {
        echo '#cloud-config'
        echo '# SPDX-License-Identifier: GPL-2.0-or-later'
        echo '# usb-sentinel tests/udev-vm: a throwaway test VM.'
        echo 'users:'
        echo '  - name: tester'
        echo '    shell: /bin/bash'
        echo '    sudo: "ALL=(ALL) NOPASSWD:ALL"'
        echo '    lock_passwd: true'
        echo '    ssh_authorized_keys:'
        echo "      - $(<"$KEY.pub")"
        echo 'ssh_pwauth: false'
        echo 'write_files:'
        for f in "${files[@]}"; do
            echo "  - path: /var/lib/udev-vm/payload/$(basename "$f")"
            echo '    permissions: "0644"'
            echo '    encoding: b64'
            echo "    content: $(base64 -w0 "$f")"
        done
        echo 'runcmd:'
        echo "  - [sh, -c, 'bash $GUEST provision >/var/log/udev-vm-provision.log 2>&1; echo \$? >/var/lib/udev-vm/provision.status']"
    } >"$dir/user-data"
    xorriso -as mkisofs -quiet -output "$RUN/seed.iso" -volid cidata -joliet -rock "$dir/user-data" "$dir/meta-data" 2>>"$RUN/qemu.log"
}

provision_vm() {
    local status
    BOOT_WAIT=900 qemu_start || return 1
    local deadline=$((SECONDS + 2400))
    while ((SECONDS < deadline)); do
        status=$(SSH_TIMEOUT=20 vssh 'cat /var/lib/udev-vm/provision.status 2>/dev/null' 2>/dev/null) && [[ -n $status ]] && break
        kill -0 "$QEMU_PID" 2>/dev/null || { echo "QEMU exited during provisioning" >&2; return 1; }
        sleep 10
    done
    vssh 'sudo cat /var/log/udev-vm-provision.log' >"$LOG/provision.log" 2>&1 || true
    [[ ${status:-} == 0 ]] || { echo "provisioning failed (status '${status:-timeout}'): $(tail -n 5 "$LOG/provision.log")" >&2; return 1; }
}

# Hide, allow (stand-in), block for one way the device gets its keys.
variant() { # mtp|gphoto|probe
    local v=$1 hw=$1 dp
    [[ $v == probe ]] && hw=none
    g hwdb "$hw" >/dev/null
    g rule off >/dev/null
    plug mtp || return 1
    local -a want
    read -r -a want <<<"$(variant_keys "$v")"
    base_rec "$MTP" "mtp-$v" "${want[@]}" || return 1
    unplug mtp || return 1
    g rule on >/dev/null
    g mon-start "plug-$v"
    plug mtp || return 1
    g mon-stop "plug-$v"
    dp=$(g find "$MTP")
    seq_rec "plug blocked ($v)" "plug-$v" "$dp"
    g dump "plug-$v" "$MTP"
    rec 1 "$v" "$(g check-hidden "$MTP" "mtp-$v" strict)"
    idle_rec "after plug ($v)" "$dp"
    if [[ $v == mtp ]]; then
        rec 9 "udevadm test add" "$(g utest "$MTP" add dev "mtp-$v")"
        rec 9 "udevadm test change" "$(g utest "$MTP" change dev "mtp-$v")"
    fi
    g mon-start "allow-$v"
    g ug allow "$MTP"
    g mon-stop "allow-$v"
    seq_rec "allow ($v)" "allow-$v" "$dp"
    g dump "allow-$v" "$MTP"
    rec 2 "$v" "$(g check-standin "$MTP" "mtp-$v" strict)"
    idle_rec "after allow ($v)" "$dp"
    [[ $v == mtp ]] && rec 9 "udevadm test on :1.0" "$(g utest "$MTP" add if0 "mtp-$v")"
    g mon-start "block-$v"
    g ug block "$MTP"
    g mon-stop "block-$v"
    seq_rec "block ($v)" "block-$v" "$dp"
    g dump "block-$v" "$MTP"
    rec 3 "$v" "$(g check-gone "$MTP" strict "mtp-$v")"
    idle_rec "after block ($v)" "$dp"
    if [[ $v == mtp ]]; then # an allow-once, then USBGuard restarts
        g ug allow "$MTP"
        g mon-start "restart-once"
        g ug-restart
        g mon-stop "restart-once"
        seq_rec "usbguard restart (allow-once)" "restart-once" "$dp"
        g dump "restart-once" "$MTP"
        rec 6 "allow-once after blocked plug" "$(g check-gone "$MTP" strict "mtp-$v")"
        rec U "after the restart (allow-once)" "$(g unit-check restart-once)"
        idle_rec "after restart (allow-once)" "$dp"
    fi
    unplug mtp || return 1
}

# Two interfaces: :1.0 stands in, :1.1 has no keys (an MTP + ADB phone).
multi_interface() {
    local dp
    g hwdb mtp >/dev/null
    g rule off >/dev/null
    plug audio || return 1
    base_rec "$AUDIO" audio-mtp ID_MEDIA_PLAYER ID_MTP_DEVICE || return 1
    unplug audio || return 1
    g rule on >/dev/null
    plug audio || return 1
    dp=$(g find "$AUDIO")
    rec M "blocked" "$(g check-hidden "$AUDIO" audio-mtp strict)"
    g mon-start allow-audio
    g ug allow "$AUDIO"
    g mon-stop allow-audio
    seq_rec "allow (two interfaces)" allow-audio "$dp"
    g dump allow-audio "$AUDIO"
    rec M "allowed" "$(g check-standin "$AUDIO" audio-mtp strict)"
    idle_rec "after allow (two interfaces)" "$dp"
    g ug block "$AUDIO"
    rec M "blocked again" "$(g check-gone "$AUDIO" strict audio-mtp)"
    unplug audio || return 1
}

# usb-storage, which has no media keys: unaffected but for the marker.
control() {
    local dp
    g rule off >/dev/null
    plug stick || return 1
    g props-save "$STICK" ctl-blocked >/dev/null || return 1
    g ug allow "$STICK"
    g props-save "$STICK" ctl-allowed >/dev/null || return 1
    unplug stick || return 1
    g rule on >/dev/null
    plug stick || return 1
    dp=$(g find "$STICK")
    rec C "blocked" "$(g check-control "$STICK" ctl-blocked)"
    g mon-start allow-stick
    g ug allow "$STICK"
    g mon-stop allow-stick
    seq_rec "allow (usb-storage)" allow-stick "$dp"
    rec C "allowed" "$(g check-control "$STICK" ctl-allowed)"
    idle_rec "after allow (usb-storage)" "$dp"
    g mon-start block-stick
    g ug block "$STICK"
    g mon-stop block-stick
    seq_rec "block (usb-storage)" block-stick "$dp"
    unplug stick || return 1
}

# Allowed by a permanent rule when plugged in: one listing source each time;
# which one wins is the plug-time race (udev's add vs USBGuard's allow).
allowed_at_plug() {
    local i dp
    g hwdb mtp >/dev/null
    g ug-rule-add "$MTP"
    g mon-start plug-allowed
    plug mtp || return 1
    g mon-stop plug-allowed
    dp=$(g find "$MTP")
    seq_rec "plug allowed by rule" plug-allowed "$dp"
    g dump plug-allowed "$MTP"
    rec 4 "plug 1" "$(g check-source "$MTP" mtp-mtp)"
    idle_rec "after plug allowed" "$dp"
    for i in $(seq 2 11); do
        unplug mtp || return 1
        plug mtp || return 1
        rec 7 "allowed replug $((i - 1))" "$(g check-source "$MTP" mtp-mtp)"
    done
    unplug mtp || return 1
    g ug-rule-remove "$MTP"
}

# "Block now" on a device that a rule allowed when it was plugged in: the
# README's first known limit. Whether the usb_device gets hidden depends on
# the kernel sending a change for it (remote wakeup, Linux 5.9 and newer).
block_now() {
    local d vp
    g hwdb mtp >/dev/null
    for d in mtp audio; do
        vp=$(dev_vidpid "$d")
        g ug-rule-add "$vp"
        plug "$d" || return 1
        rec 4 "$d: plug allowed (before Block now)" "$(g check-source "$vp" "$(dev_tag "$d")")"
        g mon-start "blocknow-$d"
        g ug block "$vp"
        g mon-stop "blocknow-$d"
        seq_rec "$d: Block now after an allowed plug" "blocknow-$d" "$(g find "$vp")"
        g dump "blocknow-$d" "$vp"
        rec 3 "$d: Block now after an allowed plug" "$(g check-gone "$vp" gap "$(dev_tag "$d")")"
        unplug "$d" || return 1
        g ug-rule-remove "$vp"
    done
}

# Blocked replugs, alternating how the device gets its keys: the saved copies
# are this connection's, never the last one's; one stand-in after each allow.
blocked_replugs() {
    local i v
    for i in $(seq 1 10); do
        v=mtp
        ((i % 2)) || v=gphoto
        g hwdb "$v" >/dev/null
        plug mtp || return 1
        rec 7 "blocked replug $i ($v)" "$(g check-hidden "$MTP" "mtp-$v" strict)"
        g ug allow "$MTP"
        rec 7 "allow after replug $i ($v)" "$(g check-standin "$MTP" "mtp-$v" strict)"
        unplug mtp || return 1
    done
    g hwdb mtp >/dev/null
}

# Whether the usb_device events on allow and block come from the kernel:
# authorized written by hand with USBGuard and udevd stopped.
attribution() {
    local d
    for d in mtp audio; do
        plug "$d" || return 1
        seq_rec_text "$d: kernel only, authorized 1 then 0 (USBGuard, udevd stopped)" "$(g attribution "$(dev_vidpid "$d")")"
        unplug "$d" || return 1
    done
}

# The keys the boot devices get without the rule (the boot scope's baselines;
# the full scope takes them in its variants).
baselines() {
    local d vp
    g hwdb mtp >/dev/null
    g rule off >/dev/null
    for d in "${BOOT_DEVICES[@]}"; do
        vp=$(dev_vidpid "$d")
        plug "$d" || return 1
        base_rec "$vp" "$(dev_tag "$d")" ID_MEDIA_PLAYER ID_MTP_DEVICE || return 1
        unplug "$d" || return 1
    done
    g rule on >/dev/null
}

# Check 6 after a blocked plug: allowed once, then USBGuard restarts (with the
# boot unit wherever install.sh would install it).
restart_once() {
    local dp
    g hwdb mtp >/dev/null
    plug mtp || return 1
    dp=$(g find "$MTP")
    rec 1 "mtp (boot scope)" "$(g check-hidden "$MTP" mtp-mtp strict)"
    g ug allow "$MTP"
    rec 2 "mtp (boot scope)" "$(g check-standin "$MTP" mtp-mtp strict)"
    g mon-start "restart-once"
    g ug-restart
    g mon-stop "restart-once"
    seq_rec "usbguard restart (allow-once)" "restart-once" "$dp"
    g dump "restart-once" "$MTP"
    rec 6 "allow-once after blocked plug" "$(g check-gone "$MTP" strict mtp-mtp)"
    rec U "after the restart (allow-once)" "$(g unit-check restart-once)"
    idle_rec "after restart (allow-once)" "$dp"
    unplug mtp || return 1
}

# The media devices of the boot checks: usb-mtp declares remote wakeup (the
# kernel sends a change for the usb_device when it is configured or
# deconfigured, since Linux 5.9), usb-audio (listed as a phone by the test
# hwdb) does not.
readonly BOOT_DEVICES=(mtp audio)
dev_tag() { case $1 in mtp) echo mtp-mtp ;; audio) echo audio-mtp ;; esac; }

boot_args() { # QEMU -device arguments for BOOT_DEVICES
    local d
    for d in "${BOOT_DEVICES[@]}"; do printf '%s\n' -device "$(dev_spec "$d")"; done
}

# Cold plug: the devices attached at boot, blocked; then allowed at boot by a
# rule, made allow-once (rule removed) and USBGuard restarted. With the boot
# unit (if the repo has it) off and on. Then usbcore.authorized_default=0 on
# the kernel command line (direct kernel boot).
boot_checks() {
    local u states=(absent) mode6 mode5 boot d vp
    local -a devargs
    mapfile -t devargs < <(boot_args)
    # The unit where install.sh installs it (USBGuard 1.0 or newer); the full
    # scope also boots once with it disabled, for the gap it closes.
    if g unit present && g unit allowed; then
        states=(on)
        [[ $VM_SCOPE == full ]] && states=(off on)
    elif g unit present; then
        rec U "install.sh's condition" $'NA\tno unit: install.sh installs it only for USBGuard 1.0 or newer'
    fi
    g hwdb mtp >/dev/null
    g rule on >/dev/null
    for u in "${states[@]}"; do
        if [[ $u != absent ]] && ! g unit "$u" >/dev/null; then
            rec U "unit $u" $'ERROR\tcould not switch the boot unit '"$u"
            return 1
        fi
        boot="unit $u"
        mode5=gap mode6=gap
        [[ $u == on ]] && mode5=boot mode6=strict
        reboot_vm "${devargs[@]}" || { rec 5 "cold plug ($boot)" $'ERROR\tVM did not boot'; return 1; }
        g journal "boot-blocked-$u"
        [[ $u == on ]] && rec U "after boot ($boot)" "$(g unit-check "boot-$u")"
        for d in "${BOOT_DEVICES[@]}"; do
            vp=$(dev_vidpid "$d")
            g dump "boot-blocked-$u" "$vp"
            rec 5 "$d: cold plug blocked ($boot)" "$(g check-hidden "$vp" "$(dev_tag "$d")" "$mode5")"
            idle_rec "$d: after boot ($boot)" "$(g find "$vp")"
            if [[ $u == on ]]; then
                g ug allow "$vp"
                rec 5 "$d: allow after boot ($boot)" "$(g check-standin "$vp" "$(dev_tag "$d")" boot)"
            fi
            g ug-rule-add "$vp"
        done
        reboot_vm "${devargs[@]}" || { rec 6 "allowed at boot ($boot)" $'ERROR\tVM did not boot'; return 1; }
        for d in "${BOOT_DEVICES[@]}"; do
            vp=$(dev_vidpid "$d")
            g dump "boot-allowed-$u" "$vp"
            rec 4 "$d: cold plug allowed ($boot)" "$(g check-source "$vp" "$(dev_tag "$d")")"
            g ug-rule-remove "$vp"
        done
        g mon-start "restart-allowed-$u"
        g ug-restart
        g mon-stop "restart-allowed-$u"
        g journal "restart-allowed-$u"
        [[ $u == on ]] && rec U "after the restart ($boot)" "$(g unit-check "restart-allowed-$u")"
        for d in "${BOOT_DEVICES[@]}"; do
            vp=$(dev_vidpid "$d")
            seq_rec "$d: usbguard restart (allowed at boot, $boot)" "restart-allowed-$u" "$(g find "$vp")"
            g dump "restart-allowed-$u" "$vp"
            rec 6 "$d: allowed at plug, restart ($boot)" "$(g check-gone "$vp" "$mode6" "$(dev_tag "$d")")"
            idle_rec "$d: after restart ($boot)" "$(g find "$vp")"
        done
    done
    [[ ${states[0]} == absent ]] || g unit off >/dev/null
    local kernel initrd cmdline
    kernel=$(g bootfiles | sed -n 's/^kernel=//p')
    initrd=$(g bootfiles | sed -n 's/^initrd=//p')
    cmdline=$(g bootfiles | sed -n 's/^cmdline=//p')
    if [[ -z $kernel ]]; then
        rec 5 "authorized_default=0" $'NA\tkernel image not found in the VM'
        return 0
    fi
    vssh "$(printf 'sudo cat %q' "$kernel")" >"$RUN/vmlinuz"
    local -a kargs=(-kernel "$RUN/vmlinuz" -append "$cmdline usbcore.authorized_default=0")
    if [[ -n $initrd ]]; then
        vssh "$(printf 'sudo cat %q' "$initrd")" >"$RUN/initrd"
        kargs+=(-initrd "$RUN/initrd")
    fi
    reboot_vm "${devargs[@]}" "${kargs[@]}" || { rec 5 "authorized_default=0" $'ERROR\tVM did not boot'; return 1; }
    g versions >"$LOG/versions-authorized-default-0.txt"
    g journal "boot-authdef0"
    for d in "${BOOT_DEVICES[@]}"; do
        vp=$(dev_vidpid "$d")
        g dump "boot-authdef0" "$vp"
        rec 5 "$d: cold plug, authorized_default=0" "$(g check-hidden "$vp" "$(dev_tag "$d")" strict)"
        g ug allow "$vp"
        rec 5 "$d: allow, authorized_default=0" "$(g check-standin "$vp" "$(dev_tag "$d")" strict)"
        idle_rec "$d: after boot (authorized_default=0)" "$(g find "$vp")"
    done
}

# Runs one scenario; a harness failure is recorded and the devices are
# unplugged, and the next scenario goes on.
step() { # FUNCTION ARGS...
    local start=$SECONDS
    say "$NAME: $*"
    if ! "$@"; then
        rec - "$*" $'ERROR\tthe scenario stopped early (see the run log)'
        local d
        for d in mtp audio stick; do mon device_del "$(dev_qid "$d")" 2>/dev/null || true; done
        sleep 3
    fi
    say "$NAME: $* took $((SECONDS - start))s"
}

vm_main() { # NAME
    set +e
    NAME=$1 RUN=$RUN_DIR/$1 LOG=$LOG_DIR/$1 BOOTS=0 QEMU_PID=""
    rm -rf -- "$RUN" "$LOG"
    mkdir -p "$RUN" "$LOG" "$RUN/mtp-root"
    chmod 0700 "$RUN"
    trap vm_cleanup EXIT
    trap 'exit 130' INT TERM
    : >"$LOG/results.tsv"
    if [[ -z ${IMAGE[$NAME]:-} ]]; then
        rec - "image" $'NA\timage unavailable (see the run log)'
        return 0
    fi
    cp -f "$CACHE/$NAME/checksums.url" "$LOG/image-checksums-url.txt" 2>/dev/null
    printf '%s %s (firmware: %s)\n' "$(basename "${IMAGE[$NAME]}")" "$(<"$CACHE/$NAME/image.sum")" \
        "$(matrix_entry "$NAME" | awk '{print $5}')" >"$LOG/image.txt"
    FIRMWARE=$(matrix_entry "$NAME" | awk '{print $5}')
    if [[ $FIRMWARE == uefi ]]; then
        [[ -n $OVMF_CODE && -n $OVMF_VARS ]] || { rec - "firmware" $'ERROR\tUEFI firmware (OVMF) not found'; return 1; }
        cp -f "$OVMF_VARS" "$RUN/efivars.fd"
    fi
    KEY=$RUN/id_ed25519
    PORT=$(free_port)
    ssh-keygen -q -t ed25519 -N '' -C udev-vm-test -f "$KEY" || return 1
    echo "usb-sentinel udev VM test file" >"$RUN/mtp-root/readme.txt"
    truncate -s 64M "$RUN/stick.img"
    qemu-img create -q -f qcow2 -F qcow2 -b "${IMAGE[$NAME]}" "$RUN/disk.qcow2" "$VM_DISK" || return 1
    make_seed || return 1
    say "$NAME: provisioning"
    if ! provision_vm; then
        rec - "provision" $'ERROR\tprovisioning failed (provision.log)'
        return 1
    fi
    reboot_vm || { rec - "boot" $'ERROR\tno boot after provisioning'; return 1; }
    g versions >"$LOG/versions.txt"
    say "$NAME: $(sed -n 's/^os=//p' "$LOG/versions.txt"), kernel $(sed -n 's/^kernel=//p' "$LOG/versions.txt")"
    VM_SCOPE=$scope
    [[ " ${full_vms[*]} " == *" $NAME "* ]] && VM_SCOPE=full
    say "$NAME: scope $VM_SCOPE; boot unit: $(sed -n 's/^unit=//p' "$LOG/versions.txt")"
    if [[ -n $steps ]]; then
        local st
        for st in ${steps//,/ }; do
            case $st in
            variant-mtp | variant-gphoto | variant-probe) step variant "${st#variant-}" ;;
            multi-interface | control | allowed-at-plug | block-now | blocked-replugs | attribution | baselines | \
                restart-once | boot-checks) step "${st//-/_}" ;;
            verify) rec 9 "udevadm verify" "$(g verify-rule)" ;;
            *) rec - "steps" $'ERROR\tunknown step '"$st" ;;
            esac
        done
    elif [[ $VM_SCOPE == full ]]; then
        rec 9 "udevadm verify" "$(g verify-rule)"
        step variant mtp
        step variant gphoto
        step variant probe
        step multi_interface
        step control
        step allowed_at_plug
        step block_now
        step blocked_replugs
        step attribution
    else
        step baselines
        step restart_once
    fi
    [[ -n $steps ]] || step boot_checks
    g journal final
    vssh 'sudo tar -C /var/lib/udev-vm -cf - logs baseline' | tar -x --no-same-owner --no-same-permissions -C "$LOG" ||
        echo "log copy failed" >&2
    cp -f "$RUN"/serial-*.log "$RUN/qemu.log" "$LOG/" 2>/dev/null
    qemu_stop
    say "$NAME: done"
}

# --- the matrix ------------------------------------------------------------------------

main_cleanup() {
    local status=$? pid pidfile
    trap - EXIT INT TERM
    for pid in $(jobs -p); do kill "$pid" 2>/dev/null || true; done
    sleep 3
    for pidfile in "$RUN_DIR"/*/qemu.pid; do # a QEMU whose runner did not get to it
        [[ -f $pidfile ]] || continue
        pid=$(<"$pidfile")
        if [[ -r /proc/$pid/cmdline ]] && tr '\0' ' ' <"/proc/$pid/cmdline" | grep -qF "$RUN_DIR/"; then
            kill "$pid" 2>/dev/null || true
        fi
    done
    wait 2>/dev/null || true
    ((keep)) || rm -rf -- "$RUN_DIR"
    exit "$status"
}
trap main_cleanup EXIT
trap 'exit 130' INT TERM

mkdir -p "$RUN_DIR"
say "udev VM matrix: ${vms[*]}; scope $scope${full_vms[*]:+ (full: ${full_vms[*]})}; $jobs_max at once; rule $(sha256sum "$RULE_SRC" | cut -c1-12); unit: $([[ -f $UNIT_SRC ]] && echo "present ($(sha256sum "$UNIT_SRC" | cut -c1-12))" || echo absent); logs: $LOG_DIR"
for name in "${vms[@]}"; do
    while (($(jobs -rp | wc -l) >= jobs_max)); do wait -n || true; done
    mkdir -p "$LOG_DIR/$name"
    (vm_main "$name") >"$OUT/$name.run.log" 2>&1 &
    say "$name: started (log $OUT/$name.run.log)"
done
wait || true
report_args=()
((allow_unavailable)) && report_args+=(--allow-unavailable)
run_status=0
"$TESTS_DIR/report.sh" "${report_args[@]}" "${vms[@]}" || run_status=$?
exit "$run_status"
}
