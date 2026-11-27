#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# guest.sh - the guest half of tests/udev-vm/run.sh. It runs as root inside a
# throwaway test VM only: it installs packages and rewrites /etc/udev,
# /etc/usbguard and systemd units there. Never run it on a real system.
#
# cloud-init writes it, the rule file, paths.conf and (when the repo has it)
# the boot unit to /var/lib/udev-vm/payload and runs "provision" once. The
# host then calls the other commands over SSH. A check prints one line,
# "STATUS<TAB>reason" with STATUS one of PASS, FAIL, GAP (a documented limit,
# not a regression) or NA, and exits 0; a non-zero exit is a harness error.
#
# Usage: guest.sh COMMAND [ARGS]   (the commands are listed at the end)
set -uo pipefail

readonly STATE=/var/lib/udev-vm
readonly PAYLOAD=$STATE/payload
readonly LOGS=$STATE/logs
readonly BASELINE=$STATE/baseline
readonly RULE_NAME=99-usb-sentinel-hide-blocked.rules
readonly UNIT_NAME=usb-sentinel-hide-blocked.service
readonly TEST_HWDB=/etc/udev/hwdb.d/99-usb-sentinel-vm-test.hwdb
readonly KEYS=(ID_MEDIA_PLAYER ID_MEDIA_PLAYER_ICON_NAME ID_MTP_DEVICE ID_GPHOTO2 GPHOTO2_DRIVER)
# Properties that differ between two plugs of the same device; the control
# comparison skips them.
readonly VOLATILE=" USEC_INITIALIZED SEQNUM DEVNUM DEVNAME DEVPATH MINOR ID_PATH ID_PATH_TAG ID_PATH_WITH_USB_REVISION ID_FOR_SEAT DEVLINKS ACTION SYNTH_UUID "

# The install paths install.sh uses (RULES_DIR, UNIT_DIR, UNIT_WANTS_DIR) and the DNS server
# to use (GUEST_DNS, empty: QEMU's), written by run.sh.
RULES_DIR=/etc/udev/rules.d
UNIT_DIR=/etc/systemd/system
UNIT_WANTS_DIR=/etc/systemd/system/usbguard.service.wants
GUEST_DNS=""
# BREAK (harness self-test only): "rule" installs an empty rule file, "hwdb"
# a test hwdb that matches no test device.
BREAK=""
# shellcheck source=/dev/null
[[ -r $PAYLOAD/paths.conf ]] && . "$PAYLOAD/paths.conf"

mkdir -p "$LOGS" "$BASELINE"

die() {
    echo "guest.sh: $*" >&2
    exit 1
}
log() { printf '[%s] %s\n' "$(date +%T)" "$*"; }
result() { printf '%s\t%s\n' "$1" "$2"; }
join() { # SEP ITEMS...
    local sep=$1 out="" item
    shift
    for item in "$@"; do out+=${out:+$sep}$item; done
    printf '%s' "$out"
}

# --- provisioning -----------------------------------------------------------------

pkg_version() { # PACKAGE
    if command -v dpkg-query >/dev/null; then
        dpkg-query -W -f='${Version}' "$1" 2>/dev/null
    elif command -v rpm >/dev/null; then
        rpm -q --qf '%{VERSION}-%{RELEASE}' "$1" 2>/dev/null | grep -v 'not installed'
    elif command -v pacman >/dev/null; then
        pacman -Q "$1" 2>/dev/null | awk '{print $2}'
    fi
}

apt_wait() { # until no other apt or dpkg runs (first-boot jobs)
    local i
    for i in $(seq 1 120); do
        pgrep -x apt >/dev/null || pgrep -x apt-get >/dev/null || pgrep -x dpkg >/dev/null ||
            pgrep -f '/usr/bin/unattended-upgrade( |$)' >/dev/null || return 0
        sleep 5
    done
}

# apt-get update, failing on index download errors (apt-get only warns).
apt_update() {
    local out
    out=$(apt-get "${APT_OPTS[@]}" update 2>&1)
    printf '%s\n' "$out"
    ! grep -q -E '^(W: Failed to fetch|E: )' <<<"$out"
}

apt_install() { # PACKAGE... ; retried once (a first-boot job may hold the lock)
    apt_wait
    apt-get "${APT_OPTS[@]}" install "$@" && return 0
    sleep 10
    apt_wait
    apt-get "${APT_OPTS[@]}" install "$@"
}

# The first of ALTERNATIVES the archive has, installed; returns 1 if none.
apt_install_first() { # ALTERNATIVES...
    local pkg
    for pkg in "$@"; do
        apt-cache show "$pkg" >/dev/null 2>&1 || continue
        apt_install "$pkg" && { log "installed $pkg"; return 0; }
    done
    log "none of $* installed"
    return 1
}

provision_apt() {
    local f
    export DEBIAN_FRONTEND=noninteractive
    APT_OPTS=(-y -q --no-install-recommends -o Dpkg::Options::=--force-confold)
    systemctl disable --now apt-daily.timer apt-daily-upgrade.timer >/dev/null 2>&1 || true
    systemctl stop unattended-upgrades.service >/dev/null 2>&1 || true
    if [[ $ID == debian && $VERSION_ID == 10 ]]; then # buster and bullseye live in the archive now
        printf '%s\n' 'deb http://archive.debian.org/debian buster main' \
            'deb http://archive.debian.org/debian-security buster/updates main' >/etc/apt/sources.list
        rm -f /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources
        APT_OPTS+=(-o Acquire::Check-Valid-Until=false)
    elif [[ $ID == debian && $VERSION_ID == 11 ]]; then
        printf '%s\n' 'deb http://archive.debian.org/debian bullseye main' \
            'deb http://archive.debian.org/debian bullseye-updates main' \
            'deb http://archive.debian.org/debian-security bullseye-security main' >/etc/apt/sources.list
        rm -f /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources
        APT_OPTS+=(-o Acquire::Check-Valid-Until=false)
    elif [[ $ID == debian ]]; then # retired backports suites fail apt-get update
        sed -i '/-backports/d' /etc/apt/sources.list 2>/dev/null || true
        for f in /etc/apt/sources.list.d/*.sources; do
            [[ -f $f ]] && sed -i 's/ [a-z]*-backports//' "$f"
        done
    fi
    # No source indexes: they only slow apt-get update down.
    sed -i '/^deb-src /d' /etc/apt/sources.list 2>/dev/null || true
    for f in /etc/apt/sources.list.d/*.sources; do
        [[ -f $f ]] && sed -i 's/^Types: deb deb-src$/Types: deb/' "$f"
    done
    apt_wait
    retry apt_update || die "apt-get update failed"
    retry apt_install usbguard || die "usbguard did not install"
    apt_install_first libmtp-common || true
    apt_install_first libmtp-runtime || true
    apt_install_first media-player-info || true
    apt_install_first libgphoto2-6t64 libgphoto2-6 || true
    apt_install_first libkf6solid-bin libkf5solid-bin solid-hardware || true
}

provision_dnf() {
    retry dnf -y install usbguard || die "usbguard did not install"
    local pkg
    for pkg in libmtp libgphoto2 media-player-info kf6-solid; do
        dnf -y install "$pkg" || log "$pkg not installed"
    done
}

provision_pacman() {
    systemctl start pacman-init.service >/dev/null 2>&1 || true
    # A full upgrade (never a partial one); the new kernel runs after the
    # reboot that follows provisioning.
    retry pacman -Syu --noconfirm --needed usbguard libmtp libgphoto2 media-player-info ||
        die "pacman -Syu failed"
    pacman -S --noconfirm --needed solid || log "solid not installed"
}

# The daemon settings usb-sentinel relies on, a policy that allows hubs only,
# and the service enabled at boot.
configure_usbguard() {
    local conf=/etc/usbguard/usbguard-daemon.conf key value
    [[ -f $conf ]] || die "no $conf"
    while read -r key value; do
        if grep -q "^$key=" "$conf"; then
            sed -i "s|^$key=.*|$key=$value|" "$conf"
        else
            printf '%s=%s\n' "$key" "$value" >>"$conf"
        fi
    done <<'EOF'
RuleFile /etc/usbguard/rules.conf
ImplicitPolicyTarget block
PresentDevicePolicy apply-policy
PresentControllerPolicy keep
InsertedDevicePolicy apply-policy
IPCAllowedUsers root
EOF
    printf '%s\n' 'allow with-interface equals { 09:00:* }' >/etc/usbguard/rules.conf
    chmod 0600 /etc/usbguard/rules.conf "$conf"
    systemctl enable usbguard.service || die "cannot enable usbguard.service"
    systemctl restart usbguard.service || die "usbguard.service does not start"
}

restore_labels() { command -v restorecon >/dev/null && restorecon -R "$@" >/dev/null 2>&1 || true; }

rule() { # on|off
    case $1 in
    on)
        if [[ $BREAK == rule ]]; then # harness self-test: a rule file that does nothing
            install -d "$RULES_DIR"
            printf '# usb-sentinel VM test: emptied rule (--break rule)\n' >"$RULES_DIR/$RULE_NAME"
        else
            install -D -m 0644 "$PAYLOAD/$RULE_NAME" "$RULES_DIR/$RULE_NAME"
        fi
        restore_labels "$RULES_DIR"
        ;;
    off) rm -f "$RULES_DIR/$RULE_NAME" ;;
    *) die "rule: on or off" ;;
    esac
    udevadm control --reload
}

# USBGuard's version as install.sh reads it (usbguard_detect_version): the
# first line of `usbguard --version` (1.1.3 and newer), else the package's
# version without its epoch. Prints "VERSION SOURCE", nothing if unknown.
ug_version() {
    local out v=""
    out=$(usbguard --version 2>/dev/null | sed -n 1p) || out=""
    if [[ $out =~ ^usbguard\ ([0-9]+(\.[0-9]+)+)([^0-9.]|$) ]]; then
        echo "${BASH_REMATCH[1]} usbguard --version"
        return 0
    fi
    if command -v dpkg-query >/dev/null; then
        v=$(dpkg-query -W -f='${Version}' usbguard 2>/dev/null) || v=""
    elif command -v rpm >/dev/null; then
        v=$(rpm -q --qf '%{VERSION}' usbguard 2>/dev/null) || v=""
    elif command -v pacman >/dev/null; then
        v=$(pacman -Q usbguard 2>/dev/null) || v=""
        v=${v#* }
    fi
    v=${v#*:}
    [[ $v =~ ^([0-9]+(\.[0-9]+)+) ]] && echo "${BASH_REMATCH[1]} package usbguard"
    return 0
}

version_ge() { # A B: A >= B for dotted versions (install.sh's)
    [[ $(printf '%s\n%s\n' "$2" "$1" | sort -V | head -n 1) == "$2" ]]
}

# install.sh's condition for the boot unit (hide_unit_allowed): a known
# USBGuard of 1.0.0 or newer.
unit_allowed() {
    local v
    v=$(ug_version)
    [[ -n $v ]] && version_ge "${v%% *}" 1.0.0
}

# The boot unit, the way install.sh installs it: the file as
# $UNIT_DIR/$UNIT_NAME (0644), then `systemctl enable`, which links it into
# usbguard.service.wants (WantedBy=usbguard.service).
unit() { # on|off|present|allowed|state
    case $1 in
    present) [[ -f $PAYLOAD/$UNIT_NAME ]] ;;
    allowed) unit_allowed ;;
    on)
        [[ -f $PAYLOAD/$UNIT_NAME ]] || die "no $UNIT_NAME in the payload"
        unit_allowed || die "install.sh installs no $UNIT_NAME for USBGuard '$(ug_version)'"
        install -D -m 0644 "$PAYLOAD/$UNIT_NAME" "$UNIT_DIR/$UNIT_NAME"
        restore_labels "$UNIT_DIR"
        systemctl daemon-reload
        systemctl enable "$UNIT_NAME"
        [[ -L $UNIT_WANTS_DIR/$UNIT_NAME ]] || die "enable made no $UNIT_WANTS_DIR/$UNIT_NAME"
        ;;
    off)
        [[ -f $UNIT_DIR/$UNIT_NAME ]] || return 0
        systemctl disable "$UNIT_NAME"
        ;;
    state)
        if [[ ! -f $UNIT_DIR/$UNIT_NAME ]]; then
            echo absent
        elif [[ -L $UNIT_WANTS_DIR/$UNIT_NAME ]]; then
            echo enabled
        else
            echo disabled
        fi
        ;;
    *) die "unit: on, off, present, allowed or state" ;;
    esac
}

# Waits while the boot unit runs (it starts after every start of
# usbguard.service), so that idle windows and checks come after it.
unit_wait() {
    local i
    [[ -f $UNIT_DIR/$UNIT_NAME ]] || return 0
    for ((i = 0; i < 120; i++)); do
        case $(systemctl is-active "$UNIT_NAME" 2>/dev/null) in
        activating | deactivating | reloading) sleep 0.5 ;;
        *) break ;;
        esac
    done
    udevadm settle --timeout=30 || true
}

# The unit's last run in this boot: it started after usbguard.service became
# active, exited 0, and its trigger ran; plus SELinux denials, where SELinux
# is on.
unit_check() { # TAG
    local tag=$1 props start ug_active res status code problems=() avc=""
    if [[ $(unit state) != enabled ]]; then
        if unit present && unit_allowed; then
            result FAIL "$UNIT_NAME is $(unit state), though install.sh installs it for USBGuard $(ug_version)"
        else
            result NA "$UNIT_NAME is $(unit state) (USBGuard $(ug_version))"
        fi
        return
    fi
    props=$(systemctl show "$UNIT_NAME" -p Result -p ExecMainStatus -p ExecMainCode -p ExecMainStartTimestampMonotonic \
        -p InactiveEnterTimestampMonotonic -p InactiveExitTimestampMonotonic)
    printf '%s\n' "$props" >"$LOGS/unit-$tag.props"
    res=$(sed -n 's/^Result=//p' <<<"$props")
    status=$(sed -n 's/^ExecMainStatus=//p' <<<"$props")
    code=$(sed -n 's/^ExecMainCode=//p' <<<"$props")
    start=$(sed -n 's/^InactiveExitTimestampMonotonic=//p' <<<"$props")
    ug_active=$(systemctl show usbguard.service -p ActiveEnterTimestampMonotonic | sed 's/^[^=]*=//')
    [[ $res == success ]] || problems+=("Result=$res")
    [[ $status == 0 ]] || problems+=("ExecMainStatus=$status")
    [[ $code == 1 ]] || problems+=("ExecMainCode=$code (1 = exited)")
    [[ ${start:-0} =~ ^[0-9]+$ && ${start:-0} -gt 0 ]] || problems+=("never started in this boot")
    [[ ${ug_active:-0} =~ ^[0-9]+$ && ${ug_active:-0} -gt 0 ]] || problems+=("usbguard.service has no activation time")
    ((${start:-0} >= ${ug_active:-0})) || problems+=("started before usbguard.service was active")
    journalctl -b --no-pager -o short-monotonic -u usbguard.service -u "$UNIT_NAME" >"$LOGS/journal-unit-$tag.log" 2>&1 || true
    if command -v getenforce >/dev/null && [[ $(getenforce 2>/dev/null) != Disabled ]]; then
        if command -v ausearch >/dev/null; then
            local aout ast
            aout=$(ausearch -m avc,user_avc -ts boot 2>&1)
            ast=$?
            if ((ast != 0)) && ! grep -q '<no matches>' <<<"$aout"; then
                result ERROR "ausearch failed ($ast): $(head -c 200 <<<"$aout")"
                return
            fi
            avc=$(grep -E '^type=(AVC|USER_AVC)' <<<"$aout")
        else
            avc=$(journalctl -b --no-pager -o cat 2>/dev/null | grep -E 'avc: +denied')
        fi
        printf '%s\n' "$avc" >"$LOGS/avc-$tag.log"
        [[ -z $avc ]] || problems+=("$(grep -c . <<<"$avc") SELinux denial(s): $(head -n 2 <<<"$avc" | cut -c1-200 | tr '\n' ' ')")
        avc="; SELinux $(getenforce): $(if [[ -z $avc ]]; then echo 'no denials'; else grep -c . <<<"$avc"; fi)"
    fi
    if ((${#problems[@]})); then
        result FAIL "$(join '; ' "${problems[@]}")$avc"
    else
        result PASS "ran $(((start - ug_active) / 1000)) ms after usbguard.service was active, exited 0 (Result=success)$avc"
    fi
}

# The test hwdb: "mtp" lists QEMU's MTP device (and the audio device) like a
# phone in libmtp's hwdb, "gphoto" lists the MTP device like a camera in
# libgphoto2's, "none" leaves it to the distribution's rules (mtp-probe, the
# PTP class rule of libgphoto2).
hwdb() { # none|mtp|gphoto
    mkdir -p "${TEST_HWDB%/*}"
    case $1 in
    none) rm -f "$TEST_HWDB" ;;
    mtp) printf '%s\n' '# usb-sentinel VM test' \
        'usb:v46F4p0004*' ' ID_MEDIA_PLAYER=1' ' ID_MEDIA_PLAYER_ICON_NAME=multimedia-player' ' ID_MTP_DEVICE=1' '' \
        'usb:v46F4p0002*' ' ID_MEDIA_PLAYER=1' ' ID_MTP_DEVICE=1' >"$TEST_HWDB" ;;
    gphoto) printf '%s\n' '# usb-sentinel VM test' \
        'usb:v46F4p0004*' ' ID_GPHOTO2=1' ' GPHOTO2_DRIVER=PTP' '' \
        'usb:v46F4p0002*' ' ID_MEDIA_PLAYER=1' ' ID_MTP_DEVICE=1' >"$TEST_HWDB" ;;
    *) die "hwdb: none, mtp or gphoto" ;;
    esac
    if [[ $BREAK == hwdb && -f $TEST_HWDB ]]; then # harness self-test: match no test device
        sed -i 's/^usb:v46F4p/usb:v1D6BpF/' "$TEST_HWDB"
    fi
    systemd-hwdb update 2>/dev/null || udevadm hwdb --update || die "hwdb update failed"
    udevadm control --reload
}

# Points name resolution at ADDR: systemd-resolved (global and per link) or a
# plain /etc/resolv.conf.
set_dns() { # ADDR
    local link
    if systemctl is-active --quiet systemd-resolved.service; then
        mkdir -p /etc/systemd/resolved.conf.d
        printf '[Resolve]\nDNS=%s\nDomains=~.\n' "$1" >/etc/systemd/resolved.conf.d/90-udev-vm-dns.conf
        systemctl restart systemd-resolved.service
        for link in /sys/class/net/*; do
            [[ ${link##*/} == lo ]] || resolvectl dns "${link##*/}" "$1" 2>/dev/null || true
        done
    fi
    if [[ ! -L /etc/resolv.conf ]]; then
        printf 'nameserver %s\n' "$1" >/etc/resolv.conf
    fi
    log "DNS: $1"
}

# Runs a package manager command up to five times, 90 s apart: the network
# of a test VM goes through the host, whose resolver may drop for minutes.
retry() { # COMMAND...
    local try
    for try in 1 2 3 4 5; do
        "$@" && return 0
        ((try < 5)) || return 1
        log "retrying in 90s: $*"
        sleep 90
    done
}

provision() {
    # shellcheck source=/dev/null
    . /etc/os-release
    log "provisioning $PRETTY_NAME"
    [[ -z $GUEST_DNS ]] || set_dns "$GUEST_DNS"
    case $ID in
    debian | ubuntu) provision_apt ;;
    fedora) provision_dnf ;;
    arch) provision_pacman ;;
    *) die "unsupported distribution: $ID" ;;
    esac
    configure_usbguard
    rule on
    if unit present && unit_allowed; then unit on; fi
    hwdb none
    versions | tee "$STATE/versions"
    log "provisioned"
}

solid_tool() { command -v solid-hardware6 || command -v solid-hardware5; }

# Rule files of the media packages (the setters the rule runs after).
media_rules() {
    local f out=()
    for f in /usr/lib/udev/rules.d/* /lib/udev/rules.d/* /etc/udev/rules.d/*; do
        [[ -f $f ]] || continue
        case ${f##*/} in
        *mtp* | *gphoto* | *media-player* | 70-uaccess* | 73-seat-late* | "$RULE_NAME") out+=("${f##*/}") ;;
        esac
    done
    printf '%s\n' "${out[@]}" | sort -u | paste -sd' ' -
}

versions() {
    # shellcheck source=/dev/null
    . /etc/os-release
    echo "os=$PRETTY_NAME"
    echo "kernel=$(uname -r)"
    echo "systemd=$(systemctl --version | awk 'NR == 1 {print $2}')"
    echo "usbguard=$(pkg_version usbguard)"
    local pkg
    for pkg in libmtp-common libmtp libgphoto2-6t64 libgphoto2-6 libgphoto2 media-player-info; do
        local v
        v=$(pkg_version "$pkg") && [[ -n $v ]] && echo "pkg.$pkg=$v"
    done
    echo "solid=$(solid_tool || echo none)"
    echo "verify=$(udevadm verify --help >/dev/null 2>&1 && echo yes || echo no)"
    echo "media_rules=$(media_rules)"
    echo "authorized_default=$(cat /sys/bus/usb/devices/usb*/authorized_default 2>/dev/null | sort -u | paste -sd, -)"
    echo "usbguard_detected=$(ug_version)"
    if ! unit present; then
        echo "unit=not in the repo"
    elif unit_allowed; then
        echo "unit=$(unit state) (install.sh installs it: USBGuard 1.0 or newer)"
    else
        echo "unit=$(unit state) (install.sh installs none: USBGuard older than 1.0 or unknown)"
    fi
    echo "cmdline=$(cat /proc/cmdline)"
}

# --- device state ------------------------------------------------------------------

dev_path() { # VIDPID -> the usb_device's sysfs path
    local d
    for d in /sys/bus/usb/devices/*; do
        [[ -r $d/idVendor && -r $d/idProduct ]] || continue
        [[ $(<"$d/idVendor"):$(<"$d/idProduct") == "$1" ]] || continue
        readlink -f -- "$d"
        return 0
    done
    return 1
}

declare -A P=() IFPATH=() IFNUM=()
SYS="" DEVPATH="" AUTH="" IFACES=() LISTED=() GVFS=() SOLID=()

# P[NAME.KEY]=VALUE for every udev property of SYSPATH. Returns 1 if udevadm
# fails or gives nothing (the device is unknown to udev, or udev is gone).
load_props() { # NAME SYSPATH
    local line out n=0
    out=$(udevadm info --query=property --path="$2" 2>/dev/null) || return 1
    while IFS= read -r line; do
        [[ $line == *=* ]] || continue
        P["$1.${line%%=*}"]=${line#*=}
        n=$((n + 1))
    done <<<"$out"
    ((n > 0))
}
pv() { printf '%s' "${P[$1]-}"; }

# Reads the device, its interfaces and its hub, and works out what Solid and
# GVFS would list. Returns 1 if the device is not there, 2 (with PROBE_ERR)
# if a reading failed or came back empty: no check may judge on that.
PROBE_ERR=""
scan() { # VIDPID
    P=() IFPATH=() IFNUM=() IFACES=() LISTED=() GVFS=() SOLID=()
    PROBE_ERR=""
    SYS=$(dev_path "$1") || { SYS=""; return 1; }
    DEVPATH=${SYS#/sys}
    AUTH=$(cat "$SYS/authorized" 2>/dev/null) || AUTH=""
    [[ $AUTH == [01] ]] || { PROBE_ERR="cannot read $SYS/authorized ('$AUTH')"; return 2; }
    load_props dev "$SYS" && [[ $(pv dev.DEVTYPE) == usb_device && $(pv dev.DEVPATH) == "$DEVPATH" ]] ||
        { PROBE_ERR="udevadm info gave no usb_device properties for $DEVPATH"; return 2; }
    load_props hub "${SYS%/*}" && [[ $(pv hub.DEVTYPE) == usb_device ]] ||
        { PROBE_ERR="udevadm info gave no properties for the hub ${SYS%/*}"; return 2; }
    local i n=0 name
    for i in "$SYS/${SYS##*/}":*; do
        [[ -d $i ]] || continue
        name=if$n
        n=$((n + 1))
        IFACES+=("$name")
        IFPATH[$name]=$i
        IFNUM[$name]=$(cat "$i/bInterfaceNumber" 2>/dev/null)
        [[ ${IFNUM[$name]} =~ ^[0-9a-f]{2}$ ]] || { PROBE_ERR="cannot read $i/bInterfaceNumber"; return 2; }
        load_props "$name" "$i" && [[ $(pv "$name.DEVTYPE") == usb_interface ]] ||
            { PROBE_ERR="udevadm info gave no usb_interface properties for ${i#/sys}"; return 2; }
    done
    # Solid's UDev backend (udevmanager.cpp, checkOfInterest): a "usb" device
    # is of interest if it has ID_MEDIA_PLAYER and its parent has not, or
    # ID_GPHOTO2 == 1 and its parent's is not 1.
    local node parent
    for node in dev "${IFACES[@]}"; do
        parent=dev
        [[ $node == dev ]] && parent=hub
        if { [[ -n $(pv "$node.ID_MEDIA_PLAYER") && -z $(pv "$parent.ID_MEDIA_PLAYER") ]]; } ||
            { [[ $(pv "$node.ID_GPHOTO2") == 1 && $(pv "$parent.ID_GPHOTO2") != 1 ]]; }; then
            LISTED+=("$(node_label "$node")")
        fi
        # GVFS (gmtpvolumemonitor.c, ggphoto2volumemonitor.c): a device with
        # a node and ID_MTP_DEVICE or ID_GPHOTO2.
        if [[ -n $(pv "$node.DEVNAME") ]] && [[ -n $(pv "$node.ID_MTP_DEVICE") || -n $(pv "$node.ID_GPHOTO2") ]]; then
            GVFS+=("$(node_label "$node")")
        fi
    done
    solid_scan
    [[ $SOLID_STATE != error ]] || { PROBE_ERR="solid-hardware query failed (see solid.log)"; return 2; }
    return 0
}

# scan for a check: prints FAIL (device not there) or ERROR (a reading failed)
# and returns 1, so the check stops instead of judging on nothing.
scan_check() { # VIDPID
    scan "$1"
    case $? in
    0) return 0 ;;
    1) result FAIL "device $1 not present" ;;
    *) result ERROR "probe: $PROBE_ERR" ;;
    esac
    return 1
}

# Whether the active configuration declares remote wakeup (the kernel then
# has a power/wakeup attribute, added and removed with a change uevent).
wakeup() { if [[ -e $SYS/power/wakeup ]]; then echo yes; else echo no; fi; }

node_label() { # dev|ifN -> "usb_device" or ":1.N"
    if [[ $1 == dev ]]; then printf 'usb_device'; else printf ':%s' "${IFPATH[$1]##*:}"; fi
}

# Real Solid where the distribution ships its CLI: the devices of interest
# under this device that are a PortableMediaPlayer or a Camera.
SOLID_STATE=na
solid_scan() {
    SOLID_STATE=na
    local tool out udi
    tool=$(solid_tool) || return 0
    # solid-hardware's query exits 1 whether or not it found something, so
    # only a timeout or a crash counts as a failure; and `list` must show at
    # least one device, or Solid didn't work at all.
    local pmp camera all st
    pmp=$(timeout 60 "$tool" query 'IS PortableMediaPlayer' 2>>"$LOGS/solid.log")
    st=$?
    ((st <= 1)) || { SOLID_STATE=error; return 0; }
    camera=$(timeout 60 "$tool" query 'IS Camera' 2>>"$LOGS/solid.log")
    st=$?
    ((st <= 1)) || { SOLID_STATE=error; return 0; }
    all=$(timeout 60 "$tool" list 2>>"$LOGS/solid.log")
    st=$?
    if ((st > 1)) || ! grep -q "udi = '/org/kde/solid/" <<<"$all"; then
        SOLID_STATE=error
        return 0
    fi
    out=$pmp$'\n'$camera
    printf '%s\n' "$out" >>"$LOGS/solid.log"
    SOLID_STATE=ok
    while IFS= read -r udi; do
        [[ -n $udi ]] && SOLID+=("$udi")
    done < <(grep -o "/org/kde/solid/udev[^' ]*" <<<"$out" | sort -u | while IFS= read -r u; do
        [[ $u == */udev/sys$DEVPATH || $u == */udev/sys$DEVPATH/* ]] && printf '%s\n' "${u##*/}"
    done)
}

keys_of() { # NODE -> "KEY=VALUE ..." of the five keys it has
    local k out=()
    for k in "${KEYS[@]}"; do
        [[ -n $(pv "$1.$k") ]] && out+=("$k=$(pv "$1.$k")")
    done
    join ' ' "${out[@]}"
}

saved_of() { # NODE -> "KEY=VALUE ..." of the saved copies
    local k out=()
    for k in "${KEYS[@]}"; do
        [[ -n $(pv "$1.USB_SENTINEL_$k") ]] && out+=("$k=$(pv "$1.USB_SENTINEL_$k")")
    done
    join ' ' "${out[@]}"
}

base() { # TAG KEY -> the value the device had without the rule
    [[ -f $BASELINE/$1 ]] || return 0
    sed -n "s/^$2=//p" "$BASELINE/$1"
}
base_keys() { # TAG -> "KEY=VALUE ..."
    [[ -f $BASELINE/$1 ]] && paste -sd' ' - <"$BASELINE/$1"
}
base_listable() { # TAG: would Solid list it without the rule?
    [[ -n $(base "$1" ID_MEDIA_PLAYER) || $(base "$1" ID_GPHOTO2) == 1 ]]
}

listing_summary() {
    local s="Solid(emulated): ${LISTED[*]:-none}; GVFS(emulated): ${GVFS[*]:-none}"
    [[ $SOLID_STATE == ok ]] && s+="; solid-hardware: ${SOLID[*]:-none}"
    printf '%s' "$s"
}

# The keys this distribution gives the device while it is blocked, without
# the rule (run with the rule off). EXPECTED are the keys the variant's test
# hwdb must have given it: if one is missing, or Solid (emulated) would not
# list the device, the test hwdb had no effect and every check that compares
# with this baseline would judge on nothing: ERROR, and no baseline file.
baseline() { # VIDPID TAG [EXPECTED-KEY...]
    local vidpid=$1 tag=$2 file k missing=()
    shift 2
    file=${BASELINE:?}/${tag:?}
    [[ -f $RULES_DIR/$RULE_NAME ]] && { result ERROR "baseline $tag: the rule is installed"; return; }
    rm -f -- "$file"
    scan_check "$vidpid" || return
    [[ $AUTH == 0 ]] || { result ERROR "baseline $tag: authorized=$AUTH, expected 0 (blocked)"; return; }
    for k in "$@"; do
        [[ -n $(pv "dev.$k") ]] || missing+=("$k")
    done
    if ((${#missing[@]})); then
        result ERROR "baseline $tag: the test hwdb gave no $(join ' ' "${missing[@]}") (keys: $(keys_of dev)); $(listing_summary)"
        return
    fi
    for k in "${KEYS[@]}"; do
        [[ -n $(pv "dev.$k") ]] && printf '%s=%s\n' "$k" "$(pv "dev.$k")"
    done >"$file"
    if ! base_listable "$tag"; then
        if (($#)); then
            rm -f -- "$file"
            result ERROR "baseline $tag: not listable without the rule ($(keys_of dev))"
        else
            result NA "baseline $tag: the distribution gives the device no listing keys; $(listing_summary)"
        fi
    elif [[ " ${LISTED[*]} " != *" usb_device "* ]]; then
        rm -f -- "$file"
        result ERROR "baseline $tag: Solid (emulated) does not list the device without the rule; $(listing_summary)"
    else
        result PASS "baseline $tag (authorized=0, rule off): $(base_keys "$tag"); $(listing_summary)"
    fi
}

# Full property sets of the device and its interfaces (the control device).
prefix_lines() { # PREFIX TEXT: every line of TEXT as "PREFIX line"
    local line
    while IFS= read -r line; do printf '%s %s\n' "$1" "$line"; done <<<"$2"
}

props_save() { # VIDPID TAG
    scan "$1" || die "props-save: $1: ${PROBE_ERR:-not present}"
    local node out
    for node in dev "${IFACES[@]}"; do
        out=$(udevadm info --query=property --path="${IFPATH[$node]:-$SYS}") && [[ $out == *DEVTYPE=* ]] ||
            die "props-save: no properties for $(node_label "$node")"
        prefix_lines "$(node_label "$node")" "$out"
    done | sort >"$BASELINE/$2.props" || die "props-save failed"
    grep -q '^usb_device DEVTYPE=usb_device$' "$BASELINE/$2.props" || die "props-save: no usb_device properties"
    echo "saved $(wc -l <"$BASELINE/$2.props") properties as $2"
}

# --- checks ------------------------------------------------------------------------

# Blocked and hidden: marker, no keys, saved copies equal to the baseline, no
# interfaces, nothing listed. MODE: strict; boot (saved copies may lack the
# keys only rules set on add, since a change event does not run them); gap
# (as boot, but a device that was never seen blocked is the documented gap).
check_hidden() { # VIDPID TAG MODE
    local vidpid=$1 tag=$2 mode=$3 problems=() k b s
    [[ -f $BASELINE/$tag ]] || { result ERROR "no baseline $tag"; return; }
    scan_check "$vidpid" || return
    [[ $AUTH == 0 ]] || { result FAIL "authorized=$AUTH, expected 0 (blocked)"; return; }
    if [[ $(pv dev.USB_SENTINEL_HIDDEN) != 1 ]]; then
        if [[ $mode == gap && -n $(keys_of dev) ]]; then
            result GAP "blocked but not hidden: usb_device keeps $(keys_of dev), no marker (never seen with authorized=0); $(listing_summary)"
            return
        fi
        problems+=("no USB_SENTINEL_HIDDEN marker")
    fi
    [[ -z $(keys_of dev) ]] || problems+=("usb_device keeps $(keys_of dev)")
    for k in "${KEYS[@]}"; do
        b=$(base "$tag" "$k") s=$(pv "dev.USB_SENTINEL_$k")
        [[ $s == "$b" ]] && continue
        [[ $mode != strict && -z $s ]] && continue
        problems+=("saved USB_SENTINEL_$k='$s', baseline '$b'")
    done
    ((${#IFACES[@]} == 0)) || problems+=("${#IFACES[@]} interface(s) while blocked")
    ((${#LISTED[@]} == 0)) || problems+=("Solid(emulated) lists ${LISTED[*]}")
    ((${#GVFS[@]} == 0)) || problems+=("GVFS(emulated) lists ${GVFS[*]}")
    ((${#SOLID[@]} == 0)) || problems+=("solid-hardware lists ${SOLID[*]}")
    if ((${#problems[@]})); then
        result FAIL "$(join '; ' "${problems[@]}")"
    elif ! base_listable "$tag"; then
        result NA "blocked; the baseline lists nothing (no keys to hide); marker set; $(listing_summary)"
    else
        result PASS "hidden; saved $(saved_of dev) (baseline $(base_keys "$tag")); $(listing_summary)"
    fi
}

# Allowed after a blocked plug: interface 00 stands in (saved keys, BUSNUM,
# DEVNUM, ID_*), the other interfaces have no keys, the usb_device none.
check_standin() { # VIDPID TAG MODE(strict|boot)
    local vidpid=$1 tag=$2 mode=$3 problems=() node k b v first="" key
    [[ -f $BASELINE/$tag ]] || { result ERROR "no baseline $tag"; return; }
    scan_check "$vidpid" || return
    [[ $AUTH == 1 ]] || { result FAIL "authorized=$AUTH after the allow"; return; }
    [[ $(pv dev.USB_SENTINEL_HIDDEN) == 1 ]] || problems+=("usb_device lost the marker")
    [[ -z $(keys_of dev) ]] || problems+=("usb_device has $(keys_of dev) again")
    ((${#IFACES[@]})) || { result FAIL "no interfaces after the allow"; return; }
    for node in "${IFACES[@]}"; do
        if [[ ${IFNUM[$node]} != 00 ]]; then
            [[ -z $(keys_of "$node") ]] || problems+=("$(node_label "$node") (not 00) has $(keys_of "$node")")
            [[ -z $(pv "$node.USB_SENTINEL_STAND_IN") ]] || problems+=("$(node_label "$node") (not 00) is a stand-in")
            continue
        fi
        first=$node
    done
    [[ -n $first ]] || problems+=("no interface 00")
    if [[ -n $first ]] && base_listable "$tag"; then
        [[ $(pv "$first.USB_SENTINEL_STAND_IN") == 1 ]] || problems+=(":1.0 is no stand-in")
        for k in "${KEYS[@]}"; do
            b=$(base "$tag" "$k") v=$(pv "$first.$k")
            [[ -z $b || $v == "$b" ]] && continue
            [[ $mode == boot && -z $v ]] && continue
            problems+=(":1.0 $k='$v', baseline '$b'")
        done
        for key in BUSNUM DEVNUM ID_VENDOR_ID ID_MODEL_ID ID_SERIAL ID_VENDOR ID_MODEL; do
            [[ $(pv "$first.$key") == "$(pv "dev.$key")" ]] ||
                problems+=(":1.0 $key='$(pv "$first.$key")', usb_device '$(pv "dev.$key")'")
        done
        [[ ${#LISTED[@]} == 1 && ${LISTED[0]} == ":${IFPATH[$first]##*:}" ]] ||
            problems+=("Solid(emulated) lists '${LISTED[*]}', expected the :1.0 stand-in only")
        if [[ $SOLID_STATE == ok ]]; then
            [[ ${#SOLID[@]} == 1 && ${SOLID[0]} == *:1.0 ]] || problems+=("solid-hardware lists '${SOLID[*]}'")
        fi
    elif [[ -n $first ]]; then
        [[ -z $(pv "$first.USB_SENTINEL_STAND_IN") ]] || problems+=(":1.0 is a stand-in for a device with no keys")
        ((${#LISTED[@]} == 0)) || problems+=("Solid(emulated) lists ${LISTED[*]}")
    fi
    if ((${#problems[@]})); then
        result FAIL "$(join '; ' "${problems[@]}")"
    elif base_listable "$tag"; then
        result PASS "${#IFACES[@]} interface(s); :1.0 stand-in with $(keys_of "$first") BUSNUM=$(pv "$first.BUSNUM") DEVNUM=$(pv "$first.DEVNUM"); remote wakeup: $(wakeup); $(listing_summary)"
    else
        result NA "${#IFACES[@]} interface(s); the baseline lists nothing, so no stand-in is due; $(listing_summary)"
    fi
}

# Blocked again (block-device or a USBGuard restart): no interfaces, nothing
# listed, the usb_device hidden: USB_SENTINEL_HIDDEN=1 is required. MODE gap:
# a device allowed at plug and never seen blocked keeps its keys (the
# documented gap).
check_gone() { # VIDPID MODE(strict|gap) TAG
    local problems=() tag=${3:-}
    [[ -n $tag && -f $BASELINE/$tag ]] || { result ERROR "no baseline ${tag:-<none given>}"; return; }
    base_listable "$tag" || { result NA "the baseline $tag lists nothing: nothing to hide"; return; }
    scan_check "$1" || return
    [[ $AUTH == 0 ]] || { result FAIL "authorized=$AUTH, expected 0 (blocked again); $(listing_summary)"; return; }
    ((${#IFACES[@]} == 0)) || problems+=("${#IFACES[@]} interface(s) left")
    if [[ $(pv dev.USB_SENTINEL_HIDDEN) != 1 ]]; then
        if [[ $2 == gap && -n $(keys_of dev) ]]; then
            result GAP "blocked, but the usb_device keeps $(keys_of dev) (it was allowed at plug, no marker); $(listing_summary)"
            return
        fi
        problems+=("no USB_SENTINEL_HIDDEN=1 on the usb_device")
    fi
    [[ -z $(keys_of dev) ]] || problems+=("usb_device has $(keys_of dev)")
    ((${#LISTED[@]} == 0)) || problems+=("Solid(emulated) lists ${LISTED[*]}")
    ((${#GVFS[@]} == 0)) || problems+=("GVFS(emulated) lists ${GVFS[*]}")
    ((${#SOLID[@]} == 0)) || problems+=("solid-hardware lists ${SOLID[*]}")
    if ((${#problems[@]})); then
        result FAIL "$(join '; ' "${problems[@]}")"
    else
        result PASS "blocked; no interfaces; usb_device hidden (marker $(pv dev.USB_SENTINEL_HIDDEN), saved $(saved_of dev)); $(listing_summary)"
    fi
}

# Allowed when plugged in (a permanent rule): exactly one listing source,
# either the usb_device with its keys or the :1.0 stand-in.
check_source() { # VIDPID TAG
    local problems=() winner="" k b
    [[ -f $BASELINE/$2 ]] || { result ERROR "no baseline $2"; return; }
    scan_check "$1" || return
    [[ $AUTH == 1 ]] || { result FAIL "authorized=$AUTH, expected 1 (allowed by rule)"; return; }
    ((${#IFACES[@]})) || problems+=("no interfaces")
    if ! base_listable "$2"; then
        result NA "the baseline $2 lists nothing: no listing source to count; $(listing_summary)"
        return
    elif ((${#LISTED[@]} != 1)); then
        problems+=("${#LISTED[@]} listing sources: '${LISTED[*]}'")
    elif [[ ${LISTED[0]} == usb_device ]]; then
        winner=device
        [[ $(pv dev.USB_SENTINEL_HIDDEN) != 1 ]] || problems+=("usb_device listed but marked hidden")
        for k in "${KEYS[@]}"; do
            b=$(base "$2" "$k")
            [[ $(pv "dev.$k") == "$b" ]] || problems+=("usb_device $k='$(pv "dev.$k")', baseline '$b'")
        done
    else
        winner=stand-in
        [[ $(pv dev.USB_SENTINEL_HIDDEN) == 1 ]] || problems+=("stand-in listed but the usb_device is not hidden")
    fi
    if [[ $SOLID_STATE == ok ]] && base_listable "$2"; then
        ((${#SOLID[@]} == 1)) || problems+=("solid-hardware lists ${#SOLID[@]}: '${SOLID[*]}'")
    fi
    local standins=0 node
    for node in "${IFACES[@]}"; do
        [[ $(pv "$node.USB_SENTINEL_STAND_IN") == 1 ]] && standins=$((standins + 1))
    done
    ((standins <= 1)) || problems+=("$standins stand-ins")
    if ((${#problems[@]})); then
        result FAIL "winner=${winner:-?}; $(join '; ' "${problems[@]}")"
    else
        result PASS "winner=$winner; one source; marker '$(pv dev.USB_SENTINEL_HIDDEN)'; $(listing_summary)"
    fi
}

# The control device (no media keys): the same properties as without the
# rule, apart from the marker the rule documents (USB_SENTINEL_HIDDEN on a
# blocked usb_device, imported by its interfaces).
check_control() { # VIDPID TAG
    [[ -s $BASELINE/$2.props ]] || { result ERROR "no saved properties $2"; return; }
    scan_check "$1" || return
    local now="" problems=() line key extra=() missing=() changed=() node out
    for node in dev "${IFACES[@]}"; do
        out=$(udevadm info --query=property --path="${IFPATH[$node]:-$SYS}") && [[ $out == *DEVTYPE=* ]] ||
            { result ERROR "probe: no properties for $(node_label "$node")"; return; }
        now+=$(prefix_lines "$(node_label "$node")" "$out")$'\n'
    done
    now=$(printf '%s' "$now" | sort)
    while IFS= read -r line; do
        key=${line#* }
        key=${key%%=*}
        [[ $VOLATILE == *" $key "* ]] && continue
        [[ $key == USB_SENTINEL_HIDDEN && ${line#* } == USB_SENTINEL_HIDDEN=1 ]] && continue
        extra+=("${line%%=*}")
    done < <(comm -13 "$BASELINE/$2.props" <(printf '%s\n' "$now"))
    while IFS= read -r line; do
        key=${line#* }
        key=${key%%=*}
        [[ $VOLATILE == *" $key "* ]] && continue
        missing+=("${line%%=*}")
    done < <(comm -23 "$BASELINE/$2.props" <(printf '%s\n' "$now"))
    # A key both lost and gained changed its value.
    for line in "${extra[@]}"; do
        [[ " ${missing[*]} " == *" $line "* ]] && changed+=("$line")
    done
    ((${#changed[@]})) && problems+=("changed: ${changed[*]}")
    ((${#extra[@]} > ${#changed[@]})) && problems+=("added: $(join ' ' "${extra[@]}")")
    ((${#missing[@]} > ${#changed[@]})) && problems+=("lost: $(join ' ' "${missing[@]}")")
    local block
    block=$(find "$SYS"/ -maxdepth 9 -path '*/block/*' -name 'sd*' -printf '%f ' 2>/dev/null)
    if ((${#problems[@]})); then
        result FAIL "$(join '; ' "${problems[@]}")"
    else
        result PASS "authorized=$AUTH, ${#IFACES[@]} interface(s), block device: ${block:-none}; properties as without the rule (+ marker '$(pv dev.USB_SENTINEL_HIDDEN)'); $(listing_summary)"
    fi
}

# udevadm verify (systemd 254 and newer), as install.sh runs it, plus the
# style checks for the record, and the rule's lines in udevd's journal.
verify_rule() {
    local help out args=() status=PASS reason
    if help=$(udevadm verify --help 2>&1); then
        [[ $help != *--resolve-names* ]] || args+=(--resolve-names=never)
        if out=$(udevadm verify "${args[@]}" --no-style "$RULES_DIR/$RULE_NAME" 2>&1); then
            reason="udevadm verify: ok"
        else
            status=FAIL reason="udevadm verify: $(tr '\n' ' ' <<<"$out")"
        fi
        out=$(udevadm verify "${args[@]}" "$RULES_DIR/$RULE_NAME" 2>&1) || true
        printf '%s\n' "$out" >"$LOGS/verify-style.log"
        reason+="; with style checks: $(grep -c -i -E 'style|warn' <<<"$out") remark(s)"
    else
        status=NA reason="no udevadm verify (systemd $(systemctl --version | awk 'NR == 1 {print $2}'))"
    fi
    local journal
    if ! journal=$(journalctl -b --no-pager -o cat -u systemd-udevd.service 2>&1); then
        result ERROR "$reason; journalctl failed: $(head -c 200 <<<"$journal")"
        return
    fi
    out=$(grep -F "$RULE_NAME" <<<"$journal")
    if [[ -n $out ]]; then
        status=FAIL
        reason+="; udevd logs: $(head -n 5 <<<"$out" | tr '\n' ' ')"
    else
        reason+="; udevd logs nothing about the rule"
    fi
    result "$status" "$reason"
}

# udevadm test on the device (or interface 00): no complaint about the rule,
# and the computed properties are the ones the rule promises.
utest() { # VIDPID ACTION dev|if0 TAG
    local vidpid=$1 action=$2 target=$3 tag=$4 path out props problems=() k
    [[ -f $BASELINE/$tag ]] || { result ERROR "no baseline $tag"; return; }
    scan_check "$vidpid" || return
    if [[ $target == if0 ]] && ! base_listable "$tag"; then
        result NA "the baseline $tag lists nothing: no stand-in to test"
        return
    fi
    path=$SYS
    [[ $target == if0 ]] && { path=${IFPATH[if0]-}; [[ -n $path ]] || { result FAIL "no interface"; return; }; }
    if ! out=$(udevadm test --action="$action" "$path" 2>&1); then
        printf '%s\n' "$out" >"$LOGS/test-$action-$target.log"
        result FAIL "udevadm test --action=$action exited non-zero"
        return
    fi
    printf '%s\n' "$out" >"$LOGS/test-$action-$target.log"
    grep -i -E "$RULE_NAME.*(invalid|error|unknown|fail|ignor)" <<<"$out" >/dev/null &&
        problems+=("complaint: $(grep -i -E "$RULE_NAME.*(invalid|error|unknown|fail|ignor)" <<<"$out" | head -n 3 | tr '\n' ' ')")
    # The computed properties: "KEY=value" lines, indented under
    # "Properties:" since systemd 25x.
    props=$(grep -E '^ *[A-Z][A-Z0-9_]*=' <<<"$out" | sed 's/^ *//')
    grep -qx "DEVPATH=${path#/sys}" <<<"$props" || { result ERROR "udevadm test printed no property list"; return; }
    if [[ $target == dev ]]; then
        grep -qx 'USB_SENTINEL_HIDDEN=1' <<<"$props" || problems+=("no USB_SENTINEL_HIDDEN=1")
        for k in "${KEYS[@]}"; do
            grep -q "^$k=." <<<"$props" && problems+=("$k set")
        done
    elif base_listable "$tag"; then
        grep -qx 'USB_SENTINEL_STAND_IN=1' <<<"$props" || problems+=("no USB_SENTINEL_STAND_IN=1")
        grep -q '^BUSNUM=.' <<<"$props" || problems+=("no BUSNUM")
    fi
    if ((${#problems[@]})); then
        result FAIL "udevadm test --action=$action on $(basename "$path"): $(join '; ' "${problems[@]}")"
    else
        result PASS "udevadm test --action=$action on $(basename "$path"): clean, $(grep -c . <<<"$props") properties as expected"
    fi
}

# --- monitors, waits, USBGuard ------------------------------------------------------

# A detached udevadm monitor (kernel + udev events, with properties) writing
# logs/NAME.mon; its pid in logs/NAME.pid.
mon_start() { # NAME
    mon_stop "$1" quiet
    setsid stdbuf -oL udevadm monitor --kernel --udev --property </dev/null >"$LOGS/$1.mon" 2>&1 &
    echo $! >"$LOGS/$1.pid"
    sleep 1
}

mon_stop() { # NAME [quiet]
    local pid
    [[ -f $LOGS/$1.pid ]] || return 0
    [[ ${2:-} == quiet ]] || sleep 1
    pid=$(<"$LOGS/$1.pid")
    kill "$pid" 2>/dev/null || true
    rm -f "$LOGS/$1.pid"
}

# The events of logs/NAME.mon for DEVPATH and below, one token each:
# K|U:ACTION:NODE[(subsystem)], NODE "dev", ":1.0", or a child's name; a
# trailing "*" marks a synthetic event (SYNTH_UUID, a write to "uevent").
events() { # NAME DEVPATH
    local file=$LOGS/$1.mon
    [[ -f $file ]] || { echo "(no monitor log)"; return; }
    grep -q 'monitor will print the received events' "$file" || { echo "(the monitor did not run)"; return; }
    sed -E 's/^(KERNEL|UDEV) +\[/\1[/' "$file" | awk -v d="$2" '
        function flush() { if (tok != "") out = out (out == "" ? "" : " ") tok (synth ? "*" : ""); tok = ""; synth = 0 }
        /^(KERNEL|UDEV)\[/ {
            flush()
            p = $3; sub(/^\(/, "", $4); sub(/\)$/, "", $4)
            if (p != d && index(p, d "/") != 1) next
            src = substr($1, 1, 1)
            rel = substr(p, length(d) + 2)
            n = split(d, parts, "/"); base = parts[n]
            if (rel == "") node = "dev"
            else if (index(rel, base ":") == 1 && index(rel, "/") == 0) node = substr(rel, length(base) + 1)
            else { m = split(rel, c, "/"); node = c[m] }
            ss = ($4 == "usb") ? "" : "(" $4 ")"
            tok = src ":" $2 ":" node ss
            next
        }
        /^SYNTH_UUID=/ { if (tok != "") synth = 1 }
        END { flush(); print (out == "" ? "(none)" : out) }'
}

# Events for DEVPATH and below during SECONDS of idling: there must be none.
# The monitor must run the whole window (timeout's 124) and print its header;
# otherwise nothing was measured: ERROR. The capture stays as
# logs/idle-STEP.log.
idle() { # SECONDS DEVPATH STEP
    local secs=$1 devpath=$2 step file status lines
    step=$(tr -c 'A-Za-z0-9._-' '_' <<<"${3:-unnamed}")
    file=$LOGS/idle-$step.log
    [[ $devpath == /devices/* ]] || { result ERROR "no device path to watch ('$devpath')"; return; }
    udevadm settle --timeout=30 || true
    timeout "$secs" stdbuf -oL udevadm monitor --kernel --udev >"$file" 2>&1
    status=$?
    if ((status != 124)); then
        result ERROR "udevadm monitor ended with status $status before the ${secs}s window was over: $(head -c 200 "$file" | tr '\n' ' ')"
        return
    fi
    grep -q 'monitor will print the received events' "$file" ||
        { result ERROR "udevadm monitor printed no header: $(head -c 200 "$file" | tr '\n' ' ')"; return; }
    lines=$(sed -E 's/^(KERNEL|UDEV) +\[/\1[/' "$file" | awk -v d="$devpath" '/^(KERNEL|UDEV)\[/ && ($3 == d || index($3, d "/") == 1)')
    if [[ -z $lines ]]; then
        result PASS "0 events in ${secs}s idle (monitor ran the full window; idle-$step.log)"
    else
        result FAIL "$(grep -c . <<<"$lines") events in ${secs}s idle: $(head -n 6 <<<"$lines" | tr '\n' ' ')"
    fi
}

# Waits until the device is there (or gone), USBGuard had a moment to decide
# and udev is idle.
settle_dev() { # VIDPID present|absent SECONDS
    local i
    for ((i = 0; i < $3 * 2; i++)); do
        if dev_path "$1" >/dev/null; then
            [[ $2 == present ]] && break
        else
            [[ $2 == absent ]] && break
        fi
        sleep 0.5
    done
    sleep 2
    udevadm settle --timeout=30 || true
    if dev_path "$1" >/dev/null; then [[ $2 == present ]]; else [[ $2 == absent ]]; fi
}

settle() {
    sleep 2
    udevadm settle --timeout=30 || true
}

ug_id() { # VIDPID -> USBGuard's device number
    usbguard list-devices | awk -v id="$1" '$3 == "id" && $4 == id { sub(/:$/, "", $1); print $1; exit }'
}

ug() { # allow|block VIDPID
    local id
    id=$(ug_id "$2")
    [[ -n $id ]] || die "USBGuard does not list $2"
    case $1 in
    allow) usbguard allow-device "$id" ;;
    block) usbguard block-device "$id" ;;
    *) die "ug: allow or block" ;;
    esac
    settle
}

ug_rule_add() { usbguard append-rule "allow id $1" >/dev/null; }

ug_rule_remove() { # VIDPID: every rule that names it
    local n
    for n in $(usbguard list-rules | awk -v id="$1" '$3 == "id" && $4 == id { sub(/:$/, "", $1); print $1 }'); do
        usbguard remove-rule "$n"
    done
}

ug_ready() { # waits for USBGuard's IPC (and its present-device pass)
    local i
    for ((i = 0; i < 120; i++)); do
        usbguard list-devices >/dev/null 2>&1 && break
        sleep 0.5
    done
    sleep 3
    udevadm settle --timeout=30 || true
    usbguard list-devices >/dev/null 2>&1
}

ug_restart() {
    systemctl restart usbguard.service
    ug_ready
    unit_wait
}

booted() { # waits for the boot to finish and USBGuard to be ready
    systemctl is-system-running --wait >/dev/null 2>&1 || true
    ug_ready || die "USBGuard IPC not ready"
    unit_wait
}

# Who sends the events seen on allow and block: with USBGuard and udevd
# stopped, writes 1 and then 0 to the blocked device's authorized attribute
# and records the kernel's uevents only. udevd misses those events (the
# device should be unplugged afterwards).
attribution() { # VIDPID
    local sys
    sys=$(dev_path "$1") || die "attribution: $1 not present"
    systemctl stop usbguard.service
    systemctl stop systemd-udevd.service systemd-udevd-control.socket systemd-udevd-kernel.socket 2>/dev/null
    timeout 6 stdbuf -oL udevadm monitor --kernel --property >"$LOGS/attribution-$1.mon" 2>&1 &
    sleep 1
    echo 1 >"$sys/authorized"
    sleep 1.5
    echo 0 >"$sys/authorized"
    wait
    systemctl start systemd-udevd-control.socket systemd-udevd-kernel.socket systemd-udevd.service
    systemctl start usbguard.service
    ug_ready >/dev/null
    events "attribution-$1" "${sys#/sys}"
}

bootfiles() { # the running kernel, its initrd and command line, for -kernel
    local r k="" i="" f
    r=$(uname -r)
    for f in "/boot/vmlinuz-$r" "/lib/modules/$r/vmlinuz" "/usr/lib/modules/$r/vmlinuz" /boot/vmlinuz-linux; do
        [[ -f $f ]] && { k=$f; break; }
    done
    for f in "/boot/initrd.img-$r" "/boot/initramfs-$r.img" /boot/initramfs-linux.img; do
        [[ -f $f ]] && { i=$f; break; }
    done
    echo "kernel=$k"
    echo "initrd=$i"
    echo "cmdline=$(tr ' ' '\n' </proc/cmdline | grep -v -E '^(BOOT_IMAGE|initrd)=' | paste -sd' ' -)"
}

dump() { # STEP VIDPID: udevadm info of the device and its interfaces
    {
        echo "# $1 $(date +%T)"
        if scan "$2"; then
            echo "authorized=$AUTH"
            udevadm info --query=all --path="$SYS"
            local node
            for node in "${IFACES[@]}"; do udevadm info --query=all --path="${IFPATH[$node]}"; done
            echo "listing: $(listing_summary)"
        else
            echo "(not present)"
        fi
    } >>"$LOGS/state.log" 2>&1
}

journal() { # TAG
    journalctl -b --no-pager -o short-monotonic -u usbguard.service -u systemd-udevd.service -u "$UNIT_NAME" \
        >"$LOGS/journal-$1.log" 2>&1 || true
}

cmd=${1:-}
shift || true
case $cmd in
provision) provision ;;
versions) versions ;;
rule) rule "$@" ;;
unit) unit "$@" ;;
hwdb) hwdb "$@" ;;
find) dev_path "$@" | sed 's|^/sys||' ;;
baseline) baseline "$@" ;;
props-save) props_save "$@" ;;
check-hidden) check_hidden "$@" ;;
check-standin) check_standin "$@" ;;
check-gone) check_gone "$@" ;;
check-source) check_source "$@" ;;
check-control) check_control "$@" ;;
verify-rule) verify_rule ;;
utest) utest "$@" ;;
mon-start) mon_start "$@" ;;
mon-stop) mon_stop "$@" ;;
events) events "$@" ;;
idle) idle "$@" ;;
settle-dev) settle_dev "$@" ;;
settle) settle ;;
ug) ug "$@" ;;
ug-rule-add) ug_rule_add "$@" ;;
ug-rule-remove) ug_rule_remove "$@" ;;
ug-restart) ug_restart ;;
booted) booted ;;
bootfiles) bootfiles ;;
attribution) attribution "$@" ;;
unit-check) unit_check "$@" ;;
dump) dump "$@" ;;
journal) journal "$@" ;;
*) die "unknown command: ${cmd:-<none>}" ;;
esac
