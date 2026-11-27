#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# rules-test.sh - offline test of packaging/udev/99-usb-sentinel-hide-blocked.rules.
#
# run.sh starts a throwaway container per distribution family and runs this
# script in it as root. It builds a fake sysfs tree (a root hub and three
# fictional devices with their interfaces), adds an hwdb entry for one of them,
# installs the rule next to the family's own rules, then mounts the tree over
# /sys in a private mount namespace (the way systemd's own udev tests do) and
# runs `udevadm test` for the events a real connection goes through. Each case
# writes the udev database the way udevd would, so the next event sees it.
# "Untouched" means: the same properties as the same event with the rule taken
# out. It also checks which devices install.sh's two `udevadm trigger` calls
# select (--dry-run), and runs `udevadm verify` on the rule.
#
# Nothing here reaches the host: the fake tree, the database and the rule live
# in the container, and /sys is replaced only inside this script's namespace.
set -euo pipefail

readonly SRC=/src
readonly RULE_NAME=99-usb-sentinel-hide-blocked.rules
readonly RULE_SRC=$SRC/packaging/udev/$RULE_NAME
readonly RULE=/etc/udev/rules.d/$RULE_NAME
readonly RULE_AWAY=/var/tmp/$RULE_NAME.away
# Stands in for libmtp's mtp-probe: a phone that no hwdb file lists gets its
# MTP keys from a rule that runs on add and bind only.
readonly PROBE_RULE=/etc/udev/rules.d/69-usb-sentinel-test-probe.rules
readonly HWDB=/etc/udev/hwdb.d/60-usb-sentinel-test.hwdb
readonly UNIT_NAME=usb-sentinel-hide-blocked.service
readonly UNIT_SRC=$SRC/packaging/systemd/$UNIT_NAME
readonly FAKE=/var/tmp/fake-sys
readonly DB=/run/udev/data
readonly WORK=/var/tmp/rules-test

readonly HUB=/devices/pci0000:00/0000:00:14.0/usb1
readonly PHONE=$HUB/1-3 # Nimbus Phone, in hwdb (MTP and PTP)
readonly PHONE_MTP=$PHONE/1-3:1.0
readonly PHONE_ADB=$PHONE/1-3:1.1
readonly KEYBOARD=$HUB/1-4 # Nimbus Keyboard, no media keys
readonly KEYBOARD_IF=$KEYBOARD/1-4:1.0
readonly TABLET=$HUB/1-5 # Nimbus Tablet, MTP found only by probing
readonly TABLET_MTP=$TABLET/1-5:1.0

readonly KEYS=(ID_MEDIA_PLAYER ID_MEDIA_PLAYER_ICON_NAME ID_MTP_DEVICE ID_GPHOTO2 GPHOTO2_DRIVER)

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
check() { # DESCRIPTION COMMAND...
    local desc=$1
    shift
    if "$@"; then ok "$desc"; else bad "$desc"; fi
}
section() { printf '\n== %s\n' "$1"; }

# --- the fake sysfs tree ------------------------------------------------------

write() { # FILE VALUE: a sysfs attribute (value plus newline)
    printf '%s\n' "$2" >"$1"
}

link_subsystem() { # DEVPATH SUBSYSTEM: the device's subsystem link and its /sys/bus entry
    local dir=$FAKE$1
    mkdir -p "$FAKE/bus/$2/devices"
    ln -sr "$FAKE/bus/$2" "$dir/subsystem"
    ln -sr "$dir" "$FAKE/bus/$2/devices/${1##*/}"
}

bytes() { # HEX...: one byte each
    local b
    for b in "$@"; do printf '%b' "\\x$b"; done
}

# Raw descriptors as the kernel reads them at enumeration: device, one
# configuration, and per interface "CLASS SUBCLASS PROTOCOL" an interface and
# an endpoint descriptor (udev's usb_id reads ID_USB_INTERFACES from them).
descriptors() { # FILE VID PID CLASS-TRIPLES...
    local file=$1 vid=$2 pid=$3 n=0 triple c s p
    shift 3
    {
        bytes 12 01 00 02 00 00 00 40 "${vid:2:2}" "${vid:0:2}" "${pid:2:2}" "${pid:0:2}" 00 01 01 02 03 01
        bytes 09 02 "$(printf '%02x' $((9 + 16 * $#)))" 00 "$(printf '%02x' $#)" 01 00 80 fa
        for triple in "$@"; do
            read -r c s p <<<"$triple"
            bytes 09 04 "$(printf '%02x' "$n")" 00 01 "$c" "$s" "$p" 00
            bytes 07 05 "$(printf '%02x' $((0x81 + n)))" 02 00 02 00
            n=$((n + 1))
        done
    } >"$file"
}

add_usb_device() { # DEVPATH MINOR DEVNUM VID PID CLASS MANUFACTURER PRODUCT SERIAL
    local dir=$FAKE$1
    mkdir -p "$dir"
    printf 'MAJOR=189\nMINOR=%s\nDEVNAME=bus/usb/001/%s\nDEVTYPE=usb_device\nDRIVER=usb\nPRODUCT=%x/%x/100\nTYPE=%d/0/0\nBUSNUM=001\nDEVNUM=%s\n' \
        "$2" "$3" "$((16#$4))" "$((16#$5))" "$((16#$6))" "$3" >"$dir/uevent"
    link_subsystem "$1" usb
    write "$dir/authorized" 1
    write "$dir/idVendor" "$4"
    write "$dir/idProduct" "$5"
    write "$dir/bDeviceClass" "$6"
    write "$dir/bcdDevice" 0100
    write "$dir/busnum" 1
    write "$dir/devnum" "$((10#$3))"
    write "$dir/manufacturer" "$7"
    write "$dir/product" "$8"
    [[ -z $9 ]] || write "$dir/serial" "$9"
}

add_usb_interface() { # DEVPATH NUMBER VID PID CLASS SUBCLASS PROTOCOL
    local dir=$FAKE$1
    mkdir -p "$dir"
    printf 'DEVTYPE=usb_interface\nPRODUCT=%x/%x/100\nTYPE=0/0/0\nINTERFACE=%d/%d/%d\nMODALIAS=usb:v%sp%sd0100dc00dsc00dp00ic%sisc%sip%sin%s\n' \
        "$((16#$3))" "$((16#$4))" "$((16#$5))" "$((16#$6))" "$((16#$7))" \
        "${3^^}" "${4^^}" "${5^^}" "${6^^}" "${7^^}" "$2" >"$dir/uevent"
    link_subsystem "$1" usb
    write "$dir/authorized" 1
    write "$dir/bInterfaceNumber" "$2"
    write "$dir/bInterfaceClass" "$5"
    write "$dir/bInterfaceSubClass" "$6"
    write "$dir/bInterfaceProtocol" "$7"
}

build_tree() {
    rm -rf "$FAKE"
    mkdir -p "$FAKE/devices/pci0000:00/0000:00:14.0" "$FAKE/class" "$FAKE/firmware"
    printf 'DRIVER=xhci_hcd\nPCI_CLASS=C0330\nPCI_ID=8086:A0ED\nMODALIAS=pci:v00008086d0000A0EDsv00000000sd00000000bc0Csc03i30\n' \
        >"$FAKE/devices/pci0000:00/0000:00:14.0/uevent"
    link_subsystem /devices/pci0000:00/0000:00:14.0 pci

    add_usb_device "$HUB" 0 001 1d6b 0002 09 "Linux Foundation" "xHCI Host Controller" "0000:00:14.0"
    descriptors "$FAKE$HUB/descriptors" 1d6b 0002 "09 00 00"

    add_usb_device "$PHONE" 2 003 1a2b 0001 00 Nimbus "Nimbus Phone" NP7EXAMPLE001
    descriptors "$FAKE$PHONE/descriptors" 1a2b 0001 "ff ff 00" "ff 42 01"
    add_usb_interface "$PHONE_MTP" 00 1a2b 0001 ff ff 00
    add_usb_interface "$PHONE_ADB" 01 1a2b 0001 ff 42 01

    add_usb_device "$KEYBOARD" 3 004 1a2b 00ff 00 Nimbus "Nimbus Keyboard" ""
    descriptors "$FAKE$KEYBOARD/descriptors" 1a2b 00ff "03 01 01"
    add_usb_interface "$KEYBOARD_IF" 00 1a2b 00ff 03 01 01

    add_usb_device "$TABLET" 4 005 1a2b 0002 00 Nimbus "Nimbus Tablet" NT2EXAMPLE002
    descriptors "$FAKE$TABLET/descriptors" 1a2b 0002 "ff ff 00"
    add_usb_interface "$TABLET_MTP" 00 1a2b 0002 ff ff 00
}

setup_udev() {
    mkdir -p /etc/udev/rules.d /etc/udev/hwdb.d "$DB" "$WORK"
    cat >"$HWDB" <<'EOF'
# usb-sentinel rules test: a fictional phone listed like the phones in
# 69-libmtp.hwdb, 20-gphoto.hwdb and 20-usb-media-players.hwdb.
usb:v1A2Bp0001*
 ID_MEDIA_PLAYER=1
 ID_MEDIA_PLAYER_ICON_NAME=multimedia-player
 ID_MTP_DEVICE=1
 ID_GPHOTO2=1
 GPHOTO2_DRIVER=PTP
EOF
    systemd-hwdb update
    cat >"$PROBE_RULE" <<'EOF'
# usb-sentinel rules test: what libmtp's mtp-probe finds for the fictional
# tablet (69-libmtp.rules probes on add and bind only).
ACTION!="add|bind", GOTO="usb_sentinel_test_probe_end"
SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ATTR{idVendor}=="1a2b", ATTR{idProduct}=="0002", ENV{ID_MTP_DEVICE}="1", ENV{ID_MEDIA_PLAYER}="1"
LABEL="usb_sentinel_test_probe_end"
EOF
    install -m 0644 "$RULE_SRC" "$RULE"
}

# --- events -------------------------------------------------------------------

set_authorized() { write "$FAKE$1/authorized" "$2"; }

db_file() { # DEVPATH: the udev database file of the device
    local minor
    minor=$(sed -n 's/^MINOR=//p' "$FAKE$1/uevent")
    if [[ -n $minor ]]; then
        printf '%s/c189:%s' "$DB" "$minor"
    else
        printf '%s/+usb:%s' "$DB" "${1##*/}"
    fi
}

clear_db() { # DEVPATH...
    local d
    for d in "$@"; do rm -f "$(db_file "$d")"; done
}

# Tags in TAGS and CURRENT_TAGS sorted (udev keeps them in a hash set).
sort_tags() {
    local line key tags
    while IFS= read -r line; do
        key=${line%%=*}
        if [[ $key == TAGS || $key == CURRENT_TAGS ]]; then
            tags=$(tr ':' '\n' <<<"${line#*=}" | sed '/^$/d' | LC_ALL=C sort | tr '\n' ':')
            line="$key=:$tags"
        fi
        printf '%s\n' "$line"
    done
}

# Runs udevadm test; the event's properties go to FILE, one KEY=value per line,
# sorted. udev 255 and later print them in a "Properties:" section, indented
# by two spaces; older udev prints them unindented, followed by "run: ..."
# lines. No properties at all (no DEVPATH) stops the test: an empty list
# would make every "key cleared" check pass.
udev_test() { # ACTION DEVPATH FILE
    local out=$WORK/udevadm.out
    if ! SYSTEMD_DEVICE_VERIFY_SYSFS=0 udevadm test --action="$1" "$2" >"$out" 2>"$WORK/udevadm.err"; then
        echo "    udevadm test --action=$1 $2 failed:"
        sed 's/^/      /' "$WORK/udevadm.err" | tail -n 20
        : >"$3"
        return 1
    fi
    if grep -q '^Properties:$' "$out"; then
        sed -n '/^Properties:$/,/^[^ ]/{/^  [A-Za-z0-9_.]*=/s/^  //p}' "$out"
    else
        grep -E '^[A-Z][A-Z0-9_.]*=' "$out"
    fi | sort_tags | LC_ALL=C sort >"$3"
    if ! grep -q '^DEVPATH=' "$3"; then
        echo "    udevadm test --action=$1 $2 printed no properties:"
        sed 's/^/      /' "$out" | head -n 20
        return 1
    fi
}

PROPS=$WORK/props
BASE=$WORK/base
# An event with the rule (PROPS) and the same event without it (BASE). Both
# runs see the database as it was before the event: udevadm test before 255
# writes (and on remove deletes) it itself; here only save_db writes it.
event() { # ACTION DEVPATH
    local db keep=$WORK/db.keep
    db=$(db_file "$2")
    rm -f "$keep"
    if [[ -e $db ]]; then cp -p "$db" "$keep"; fi
    udev_test "$1" "$2" "$PROPS" || return 1
    restore_db "$db" "$keep"
    mv "$RULE" "$RULE_AWAY"
    udev_test "$1" "$2" "$BASE" || { mv "$RULE_AWAY" "$RULE"; return 1; }
    mv "$RULE_AWAY" "$RULE"
    restore_db "$db" "$keep"
}

restore_db() { # DB COPY: the database file as the copy (none if no copy)
    rm -f "$1"
    if [[ -e $2 ]]; then cp -p "$2" "$1"; fi
}

# Two events of one device gave the same properties (but ACTION, SEQNUM, the
# time stamp and udev's in-progress flag): nothing grew or went away.
same_event_props() { # A B
    local skip='^(ACTION|SEQNUM|USEC_INITIALIZED|ID_PROCESSING)='
    same_lines <(grep -vE "$skip" "$1") <(grep -vE "$skip" "$2")
}

# Writes the database the way udevd does after the event: the properties the
# rules added (not those of the kernel's uevent) and the tags.
save_db() { # DEVPATH
    local file key line tags
    file=$(db_file "$1")
    {
        echo "I:1"
        while IFS= read -r line; do
            key=${line%%=*}
            case $key in
            ACTION | DEVPATH | SUBSYSTEM | SEQNUM | DEVNAME | USEC_INITIALIZED | UDEV_DATABASE_VERSION | ID_PROCESSING | TAGS | CURRENT_TAGS) continue ;;
            esac
            grep -q "^$key=" "$FAKE$1/uevent" && continue
            printf 'E:%s\n' "$line"
        done <"$PROPS"
        tags=$(sed -n 's/^TAGS=//p' "$PROPS")
        tr ':' '\n' <<<"$tags" | sed -n 's/^\(..*\)$/G:\1/p'
        echo "V:1"
    } >"$file"
}

value() { sed -n "s/^$1=//p" "${2:-$PROPS}"; } # KEY [FILE]
has() { grep -qxF -- "$1" "${2:-$PROPS}"; }    # KEY=VALUE [FILE]
lacks() { ! grep -q "^$1=" "${2:-$PROPS}"; }   # KEY [FILE]

keys_cleared() { # [FILE]
    local k
    for k in "${KEYS[@]}"; do lacks "$k" "${1:-$PROPS}" || return 1; done
}

# Lines in only one of two sorted files, printed; true when there are none
# (the images have no diff).
same_lines() { # A B
    LC_ALL=C comm -3 "$1" "$2" >"$WORK/diff"
    [[ -s $WORK/diff ]] || return 0
    sed 's/^/      differs: /' "$WORK/diff"
    return 1
}

untouched() { # the same properties as without the rule (but the event's own time stamp)
    same_lines <(grep -v '^USEC_INITIALIZED=' "$PROPS") <(grep -v '^USEC_INITIALIZED=' "$BASE")
}

# Without the rule's own USB_SENTINEL_* keys, the five keys, USEC_INITIALIZED
# and EXTRA (a regex), the properties are the same: nothing else changed.
only_keys_changed() { # [EXTRA]
    local keys re
    keys=$(IFS='|' && printf '%s' "${KEYS[*]}")
    re="^(USB_SENTINEL_[A-Z0-9_]*|USEC_INITIALIZED|$keys${1:+|$1})="
    same_lines <(grep -vE "$re" "$PROPS") <(grep -vE "$re" "$BASE")
}

tagged_uaccess() { [[ :$(value TAGS): == *:uaccess:* ]]; }

hidden_with_saved() { # MEDIA_PLAYER ICON MTP GPHOTO2 DRIVER: marker and saved keys
    local -a want=("$@")
    local k i
    has USB_SENTINEL_HIDDEN=1 || return 1
    for i in "${!KEYS[@]}"; do
        k=USB_SENTINEL_${KEYS[$i]}
        if [[ -n ${want[$i]} ]]; then
            has "$k=${want[$i]}" || return 1
        else
            lacks "$k" || return 1
        fi
    done
}

# --- cases ----------------------------------------------------------------------

phone_blocked_then_allowed() {
    section "Nimbus Phone (in hwdb) blocked when plugged in, then allowed, then blocked"
    set_authorized "$PHONE" 0
    clear_db "$PHONE" "$PHONE_MTP" "$PHONE_ADB"

    event add "$PHONE"
    check "add, authorized=0: without the rule it has the five keys (hwdb)" \
        has ID_MEDIA_PLAYER=1 "$BASE"
    check "add, authorized=0: marker set, every key saved" hidden_with_saved 1 multimedia-player 1 1 PTP
    check "add, authorized=0: the five keys cleared" keys_cleared
    check "add, authorized=0: nothing else changed" only_keys_changed
    check "add, authorized=0: still tagged uaccess (70-uaccess ran before)" tagged_uaccess
    save_db "$PHONE"

    # USBGuard allows the phone before udev handles the kernel's bind.
    set_authorized "$PHONE" 1
    printf 'E:USB_SENTINEL_TEST_DB_ONLY=1\n' >>"$(db_file "$PHONE")"
    event bind "$PHONE"
    check "bind, authorized=1 after a blocked add: still hidden (sticky)" hidden_with_saved 1 multimedia-player 1 1 PTP
    check "bind, authorized=1 after a blocked add: the five keys cleared" keys_cleared
    check "a property only in the database doesn't reach the event (only IMPORT{db} does)" \
        lacks USB_SENTINEL_TEST_DB_ONLY
    save_db "$PHONE"

    event add "$PHONE_MTP"
    check "interface 00 add: without the rule it has the keys itself (hwdb by MODALIAS)" \
        has ID_MTP_DEVICE=1 "$BASE"
    check "interface 00 add: stands in for the device" has USB_SENTINEL_STAND_IN=1
    check "interface 00 add: the saved keys" bash -c "grep -qxF ID_MEDIA_PLAYER=1 '$PROPS' &&
        grep -qxF ID_MEDIA_PLAYER_ICON_NAME=multimedia-player '$PROPS' && grep -qxF ID_MTP_DEVICE=1 '$PROPS' &&
        grep -qxF ID_GPHOTO2=1 '$PROPS' && grep -qxF GPHOTO2_DRIVER=PTP '$PROPS'"
    check "interface 00 add: the device's BUSNUM and DEVNUM (KIO MTP finds it by them)" \
        bash -c "grep -qxF BUSNUM=001 '$PROPS' && grep -qxF DEVNUM=003 '$PROPS'"
    check "interface 00 add: the device's vendor, model and serial" \
        bash -c "grep -qxF ID_VENDOR_ID=1a2b '$PROPS' && grep -qxF ID_MODEL_ID=0001 '$PROPS' &&
        grep -qxF ID_VENDOR=Nimbus '$PROPS' && grep -qxF ID_MODEL=Nimbus_Phone '$PROPS' &&
        grep -qxF ID_SERIAL_SHORT=NP7EXAMPLE001 '$PROPS'"
    check "interface 00 add: without the rule no BUSNUM (interfaces have none)" lacks BUSNUM "$BASE"
    save_db "$PHONE_MTP"
    cp "$PROPS" "$WORK/if00.add"

    event add "$PHONE_ADB"
    check "interface 01 add: without the rule it has the keys too" has ID_MEDIA_PLAYER=1 "$BASE"
    check "interface 01 add: the five keys cleared (one entry per phone)" keys_cleared
    check "interface 01 add: no stand-in, no BUSNUM" bash -c "! grep -q '^USB_SENTINEL_STAND_IN=' '$PROPS' &&
        ! grep -q '^BUSNUM=' '$PROPS'"
    check "interface 01 add: nothing else changed" only_keys_changed
    save_db "$PHONE_ADB"
    cp "$PROPS" "$WORK/if01.add"

    # Since kernel 6.4 the kernel sends "change" on an interface too
    # (wireless_status); the result must be the one of the interface's add.
    event change "$PHONE_MTP"
    check "interface 00 change (kernel 6.4+): the same stand-in as after its add" same_event_props "$WORK/if00.add" "$PROPS"
    save_db "$PHONE_MTP"
    event change "$PHONE_MTP"
    check "interface 00 second change: still the same (nothing grows)" same_event_props "$WORK/if00.add" "$PROPS"
    event change "$PHONE_ADB"
    check "interface 01 change: still without the keys, as after its add" same_event_props "$WORK/if01.add" "$PROPS"

    event change "$PHONE"
    check "change (synthetic), authorized=1: still hidden, keys still saved" hidden_with_saved 1 multimedia-player 1 1 PTP
    check "change (synthetic), authorized=1: the five keys cleared" keys_cleared

    set_authorized "$PHONE" 0
    event remove "$PHONE_ADB"
    check "interface 01 remove (block): untouched" untouched
    event remove "$PHONE_MTP"
    check "interface 00 remove (block): untouched" untouched
    event remove "$PHONE"
    check "device remove (unplug): untouched" untouched
}

phone_allowed_at_plug() {
    section "Nimbus Phone allowed when plugged in (udev's add already sees authorized=1)"
    set_authorized "$PHONE" 1
    clear_db "$PHONE" "$PHONE_MTP" "$PHONE_ADB"
    event add "$PHONE"
    check "add, authorized=1: untouched" untouched
    check "add, authorized=1: keeps its keys" has ID_MTP_DEVICE=1
    save_db "$PHONE"
    event bind "$PHONE"
    check "bind, authorized=1: untouched" untouched
    save_db "$PHONE"
    event add "$PHONE_MTP"
    check "interface 00 add: untouched (Solid lists the device, not the interface)" untouched
    event add "$PHONE_ADB"
    check "interface 01 add: untouched" untouched
    event change "$PHONE"
    check "change: untouched" untouched
}

tablet_probe_only() {
    section "Nimbus Tablet (not in hwdb; MTP found by probing on add and bind only)"
    set_authorized "$TABLET" 0
    clear_db "$TABLET" "$TABLET_MTP"
    event add "$TABLET"
    check "add, authorized=0: probe keys saved" hidden_with_saved 1 "" 1 "" ""
    check "add, authorized=0: the five keys cleared" keys_cleared
    save_db "$TABLET"

    set_authorized "$TABLET" 1
    event change "$TABLET"
    check "change: without the rule the probe keys are gone (no probe on change)" lacks ID_MTP_DEVICE "$BASE"
    check "change: the saved probe keys stay (IMPORT{db})" hidden_with_saved 1 "" 1 "" ""
    save_db "$TABLET"

    event add "$TABLET_MTP"
    check "interface 00 add: without the rule no keys (no hwdb entry)" lacks ID_MEDIA_PLAYER "$BASE"
    check "interface 00 add: stands in with the probed keys" bash -c "grep -qxF USB_SENTINEL_STAND_IN=1 '$PROPS' &&
        grep -qxF ID_MEDIA_PLAYER=1 '$PROPS' && grep -qxF ID_MTP_DEVICE=1 '$PROPS' &&
        grep -qxF BUSNUM=001 '$PROPS' && grep -qxF DEVNUM=005 '$PROPS'"
    check "interface 00 add: no camera keys it never had" bash -c "! grep -q '^ID_GPHOTO2=' '$PROPS'"
    save_db "$TABLET_MTP"
}

keyboard_blocked() {
    section "Nimbus Keyboard (no media keys) blocked"
    set_authorized "$KEYBOARD" 0
    clear_db "$KEYBOARD" "$KEYBOARD_IF"
    event add "$KEYBOARD"
    check "add, authorized=0: only the marker" hidden_with_saved "" "" "" "" ""
    check "add, authorized=0: nothing else changed" only_keys_changed
    save_db "$KEYBOARD"
    set_authorized "$KEYBOARD" 1
    event add "$KEYBOARD_IF"
    check "interface 00 add: no stand-in without media keys" bash -c "! grep -q '^USB_SENTINEL_STAND_IN=' '$PROPS' &&
        ! grep -q '^BUSNUM=' '$PROPS'"
    check "interface 00 add: only the imported marker" only_keys_changed
    save_db "$KEYBOARD_IF"
}

# The devices `udevadm trigger --dry-run --verbose ARGS...` would send a change to.
triggered() { # ARGS...
    SYSTEMD_DEVICE_VERIFY_SYSFS=0 udevadm trigger --dry-run --verbose "$@" 2>"$WORK/trigger.err" |
        sed 's#^/sys##' | LC_ALL=C sort
}

expect_devices() { # EXPECTED-FILE ARGS...
    local want=$1
    shift
    triggered "$@" >"$WORK/triggered"
    same_lines "$want" "$WORK/triggered" && return 0
    sed 's/^/      /' "$WORK/trigger.err"
    return 1
}

triggers() {
    section "the devices install.sh's udevadm trigger calls select"
    local -a hide=() show=() UDEV_TRIGGER_BLOCKED=() UDEV_TRIGGER_HIDDEN=()
    # The two arrays as install.sh defines them (one line each there).
    eval "$(grep -E '^readonly UDEV_TRIGGER_(BLOCKED|HIDDEN)=\(' "$SRC/install.sh" | sed 's/^readonly //')"
    hide=("${UDEV_TRIGGER_BLOCKED[@]}")
    show=("${UDEV_TRIGGER_HIDDEN[@]}")
    check "install.sh defines both trigger argument lists" test "${#hide[@]}" -gt 0 -a "${#show[@]}" -gt 0
    echo "    install: udevadm trigger ${hide[*]}"
    echo "    uninstall: udevadm trigger ${show[*]}"

    set_authorized "$HUB" 1
    set_authorized "$PHONE" 0
    set_authorized "$KEYBOARD" 0
    set_authorized "$TABLET" 1
    set_authorized "$PHONE_ADB" 0 # interfaces have an authorized attribute too
    printf '%s\n' "$PHONE" "$KEYBOARD" | LC_ALL=C sort >"$WORK/want"
    check "install: the blocked usb_devices, no allowed device, no interface" expect_devices "$WORK/want" "${hide[@]}"
    printf '%s\n' "$PHONE" "$PHONE_ADB" "$KEYBOARD" | LC_ALL=C sort >"$WORK/want"
    check "(without the DEVTYPE match the interface would be triggered too)" \
        expect_devices "$WORK/want" --action=change --subsystem-match=usb --attr-match=authorized=0
    set_authorized "$PHONE_ADB" 1

    # The databases the cases above left: the keyboard, the tablet and their
    # interfaces with the marker; the phone's from its allowed plug-in, without.
    check "the phone's database has no marker" bash -c "test -f '$(db_file "$PHONE")' &&
        ! grep -q '^E:USB_SENTINEL_HIDDEN=' '$(db_file "$PHONE")'"
    printf '%s\n' "$KEYBOARD" "$KEYBOARD_IF" "$TABLET" "$TABLET_MTP" | LC_ALL=C sort >"$WORK/want"
    check "uninstall: every device and interface with the marker, nothing else" expect_devices "$WORK/want" "${show[@]}"
}

verify() {
    section "udevadm verify"
    local help
    echo "    udev $(udevadm --version)"
    if ! help=$(udevadm verify --help 2>&1); then
        echo "    no udevadm verify here (it came with systemd 254): skipped"
        return 0
    fi
    check "udevadm verify (style checks included)" quietly udevadm verify --resolve-names=never "$RULE_SRC"
    if [[ $help == *--no-style* ]]; then
        check "udevadm verify --no-style (what install.sh runs)" quietly udevadm verify --no-style --resolve-names=never "$RULE_SRC"
    fi
}

unit_verified() {
    ((UNIT_VERIFY_RC == 0)) && [[ ! -s $WORK/unit-verify ]] && return 0
    sed 's/^/      /' "$WORK/unit-verify"
    return 1
}

# The boot unit: systemd-analyze verify where it exists, and its trigger is
# exactly install.sh's UDEV_TRIGGER_BLOCKED.
boot_unit() {
    section "the boot unit (packaging/systemd/$UNIT_NAME)"
    local -a UDEV_TRIGGER_BLOCKED=()
    eval "$(grep -E '^readonly UDEV_TRIGGER_BLOCKED=\(' "$SRC/install.sh" | sed 's/^readonly //')"
    check "ExecStart= is install.sh's trigger, nothing else" \
        test "$(sed -n 's/^ExecStart=//p' "$UNIT_SRC")" = "udevadm trigger ${UDEV_TRIGGER_BLOCKED[*]}"
    check "Exec lines: the wait and the trigger, nothing else" \
        test "$(grep -c '^Exec' "$UNIT_SRC")" -eq 2 -a "$(grep -c '^ExecStartPre=/bin/sh -c ' "$UNIT_SRC")" -eq 1
    check "the Exec lines expand nothing (no \$, no %, no backslash)" \
        bash -c "! grep -E '^Exec' '$UNIT_SRC' | grep -q '[\$%\\\\]'"
    if [[ -n ${UNIT_VERIFY_RC:-} ]]; then
        echo "    $(systemctl --version | sed -n 1p)"
        check "systemd-analyze verify (run before the fake /sys)" unit_verified
    else
        echo "    no systemd-analyze here: skipped"
    fi

    # The wait, run as systemd would (sh -c), against a fake usbguard on PATH.
    local pre dir=$WORK/fake-usbguard
    pre=$(unit_shell ExecStartPre)
    check "the wait is an sh -c snippet" test -n "$pre"
    fake_usbguard "$dir" "" 2
    check "wait: returns once list-devices answers (third try)" wait_returns "$dir" "$pre" 3
    fake_usbguard "$dir" "" 0
    check "wait: returns at once when USBGuard answers" wait_returns "$dir" "$pre" 1
}

wait_returns() { # DIR SCRIPT TRIES: the script ends after TRIES calls of list-devices
    timeout 20 env PATH="$1:$PATH" sh -c "$2" || return 1
    [[ $(cat "$1/count") -eq $3 ]]
}

unit_shell() { # KEY: the script of the unit's KEY=/bin/sh -c '...' line
    sed -n "s|^$1=/bin/sh -c '\(.*\)'\$|\1|p" "$UNIT_SRC"
}

# A fake usbguard: --version prints VERSION-LINE (fails if empty, like
# USBGuard before 1.1.3), list-devices fails FAILURES times, then answers.
fake_usbguard() { # DIR VERSION-LINE FAILURES
    rm -rf "$1"
    mkdir -p "$1"
    cat >"$1/usbguard" <<EOF
#!/bin/sh
case "\$1" in
--version)
    [ -n "$2" ] || { echo "usbguard: unrecognized option '--version'" >&2; exit 1; }
    echo "$2"
    echo "  Linux audit support:    enabled" ;;
list-devices)
    n=\$(cat "$1/count" 2>/dev/null || echo 0)
    echo \$((n + 1)) >"$1/count"
    [ "\$n" -ge "$3" ] || exit 1
    echo '1: block id 1a2b:0001 name "Nimbus Phone"' ;;
*) exit 2 ;;
esac
EOF
    chmod 0755 "$1/usbguard"
}


quietly() { # COMMAND...: its output only if it fails
    "$@" >"$WORK/quiet.out" 2>&1 && return 0
    sed 's/^/      /' "$WORK/quiet.out"
    return 1
}

# --- main -----------------------------------------------------------------------

if [[ ${1:-} != --in-namespace ]]; then
    ((EUID == 0)) || { echo "rules-test.sh: run as root inside the test container" >&2; exit 2; }
    [[ -f /run/.containerenv || -f /.dockerenv ]] || { echo "rules-test.sh: refusing to run outside a container" >&2; exit 2; }
    build_tree
    setup_udev
    # systemd-analyze reads the real /sys: run it here, report it inside (its
    # output must be empty: any warning about the unit counts).
    UNIT_VERIFY_RC=""
    if command -v systemd-analyze >/dev/null; then
        install -m 0644 "$UNIT_SRC" "/etc/systemd/system/$UNIT_NAME"
        UNIT_VERIFY_RC=0
        systemd-analyze verify "/etc/systemd/system/$UNIT_NAME" >"$WORK/unit-verify" 2>&1 || UNIT_VERIFY_RC=$?
    fi
    export UNIT_VERIFY_RC
    exec unshare --mount --propagation private -- "$0" --in-namespace
fi

mount --bind "$FAKE" /sys
# shellcheck disable=SC1091 # os-release of the container under test
printf 'rules test: %s, udev %s\n' "$(. /etc/os-release && printf '%s' "${PRETTY_NAME:-$ID}")" "$(udevadm --version)"
verify
boot_unit
phone_blocked_then_allowed
phone_allowed_at_plug
tablet_probe_only
keyboard_blocked
triggers
printf '\nrules test: %d passed, %d failed\n' "$PASSED" "$FAILED"
((PASSED > 0 && FAILED == 0)) # a run where no check ran has proved nothing
