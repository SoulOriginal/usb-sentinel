#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-2.0-or-later
#
# report.sh - the result table of tests/udev-vm/run.sh: reads
# build/udev-vm/logs/<vm>/{results.tsv,versions.txt}, prints the table and
# writes it, with every sub-check and the uevent sequences, to
# build/udev-vm/results.md.
#
# Usage: tests/udev-vm/report.sh [--allow-unavailable] [VM...]
#   (default: every VM with logs)
#
# Exit status: 1 if any check reported FAIL or ERROR, if a VM has no check
# results, or if a VM's image was unavailable (unless --allow-unavailable);
# 0 otherwise. GAP and NA don't fail.
set -euo pipefail

REPO=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
readonly REPO
readonly OUT=$REPO/build/udev-vm
readonly LOG_DIR=$OUT/logs
readonly CHECKS=(B 1 2 3 4 5 6 7 8 9 C M U -)

allow_unavailable=0
if [[ ${1:-} == --allow-unavailable ]]; then
    allow_unavailable=1
    shift
fi
vms=("$@")
if ((${#vms[@]} == 0)); then
    for d in "$LOG_DIR"/*/; do
        [[ -f $d/results.tsv ]] && vms+=("$(basename "$d")")
    done
fi
((${#vms[@]})) || { echo "report.sh: no results in $LOG_DIR" >&2; exit 1; }

version() { # VM KEY
    [[ -f $LOG_DIR/$1/versions.txt ]] || return 0
    sed -n "s/^$2=//p" "$LOG_DIR/$1/versions.txt" | head -n 1
}

# The worst status of CHECK in VM's results: FAIL > ERROR > GAP > PASS > NA,
# with the count of sub-checks; check 4 also counts which source won.
cell() { # VM CHECK
    [[ -s $LOG_DIR/$1/results.tsv ]] || { echo "-"; return; }
    awk -F'\t' -v c="$2" '
        function rank(s) { return s == "FAIL" ? 5 : s == "ERROR" ? 4 : s == "GAP" ? 3 : s == "PASS" ? 2 : s == "NA" ? 1 : 0 }
        $1 == c { n++; if (rank($3) > rank(worst)) worst = $3; cnt[$3]++
                  if ($4 ~ /^winner=device/) dev++; if ($4 ~ /^winner=stand-in/) si++ }
        END {
            if (!n) { print "-"; exit }
            out = worst
            if (worst != "PASS" && worst != "NA") out = out " " cnt[worst] "/" n
            else out = out " " n
            if (dev + si) out = out " (dev " dev + 0 ", stand-in " si + 0 ")"
            print out
        }' "$LOG_DIR/$1/results.tsv"
}

{
    echo "# udev VM matrix: hide-blocked rule"
    echo
    echo "Generated $(date -u +%Y-%m-%dT%H:%MZ) from $(git -C "$REPO" rev-parse --short HEAD 2>/dev/null)$(git -C "$REPO" diff --quiet 2>/dev/null || echo '-dirty');"
    echo "rule sha256 $(sha256sum "$REPO/packaging/udev/99-usb-sentinel-hide-blocked.rules" | cut -c1-16);"
    if [[ -f $REPO/packaging/systemd/usb-sentinel-hide-blocked.service ]]; then
        echo "boot unit sha256 $(sha256sum "$REPO/packaging/systemd/usb-sentinel-hide-blocked.service" | cut -c1-16)."
    else
        echo "no boot unit (packaging/systemd/usb-sentinel-hide-blocked.service absent)."
    fi
    echo
    echo "Checks: B baseline (rule off: the test hwdb gave the device its keys), 1 hot-plug blocked, 2 allow (stand-in), 3 block, 4 allowed at plug (one source; race winner),"
    echo "5 cold plug / boot, 6 USBGuard restart, 7 replugs, 8 no events when idle, 9 udevadm verify/test,"
    echo "C usb-storage control, M two-interface device, U the boot unit ran after usbguard.service and exited 0"
    echo "(no SELinux denials), - harness (provisioning, boot, a scenario that stopped)."
    echo "Cell: worst status and the number of sub-checks."
    echo
    printf '| VM | kernel | systemd | USBGuard |'
    printf ' %s |' "${CHECKS[@]}"
    printf '\n|---|---|---|---|'
    printf -- '---|%.0s' "${CHECKS[@]}"
    printf '\n'
    for vm in "${vms[@]}"; do
        printf '| %s | %s | %s | %s |' "$vm" "$(version "$vm" kernel)" "$(version "$vm" systemd)" "$(version "$vm" usbguard)"
        for c in "${CHECKS[@]}"; do printf ' %s |' "$(cell "$vm" "$c")"; done
        printf '\n'
    done
    for vm in "${vms[@]}"; do
        local_file=$LOG_DIR/$vm/results.tsv
        echo
        echo "## $vm"
        echo
        if [[ -f $LOG_DIR/$vm/versions.txt ]]; then
            echo '```'
            grep -v '^cmdline=' "$LOG_DIR/$vm/versions.txt"
            [[ -f $LOG_DIR/$vm/image.txt ]] && echo "image=$(<"$LOG_DIR/$vm/image.txt")"
            [[ -f $LOG_DIR/$vm/image-checksums-url.txt ]] && echo "checksums=$(<"$LOG_DIR/$vm/image-checksums-url.txt")"
            echo '```'
            echo
        fi
        if [[ -f $LOG_DIR/$vm/baselines.txt ]]; then
            echo "Without the rule (blocked):"
            echo
            sed 's/^ */- /' "$LOG_DIR/$vm/baselines.txt"
            echo
        fi
        if [[ ! -s $local_file ]]; then
            echo "(no results)"
            continue
        fi
        echo "| check | case | status | detail |"
        echo "|---|---|---|---|"
        awk -F'\t' '$1 != "SEQ" { gsub(/\|/, "\\|", $4); printf "| %s | %s | %s | %s |\n", $1, $2, $3, $4 }' "$local_file"
        echo
        echo "uevents (K kernel, U udev; ACTION:NODE):"
        echo
        awk -F'\t' '$1 == "SEQ" { printf "- %s: `%s`\n", $2, $4 }' "$local_file"
    done
} >"$OUT/results.md"

# The table on stdout.
sed -n '/^| VM /,/^$/p' "$OUT/results.md"
echo "full report: $OUT/results.md"

# The verdict: FAIL and ERROR rows, VMs without check results, unavailable
# images.
bad=0
for vm in "${vms[@]}"; do
    file=$LOG_DIR/$vm/results.tsv
    if [[ ! -s $file ]]; then
        echo "report: $vm: no results"
        bad=1
        continue
    fi
    if awk -F'\t' '$1 == "-" && $2 == "image" && $4 ~ /unavailable/ { found = 1 } END { exit !found }' "$file"; then
        if ((allow_unavailable)); then
            echo "report: $vm: image unavailable (allowed by --allow-unavailable)"
        else
            echo "report: $vm: image unavailable (pass --allow-unavailable to accept that)"
            bad=1
        fi
        continue
    fi
    counts=$(awk -F'\t' '$1 != "SEQ" && ($3 == "FAIL" || $3 == "ERROR") { n[$3]++ }
        $1 != "SEQ" && $1 != "-" { checks++ }
        END { printf "%d %d %d", n["FAIL"], n["ERROR"], checks }' "$file")
    read -r fails errors checks <<<"$counts"
    if ((checks == 0)); then
        echo "report: $vm: no check results"
        bad=1
    fi
    if ((fails || errors)); then
        echo "report: $vm: $fails FAIL, $errors ERROR"
        bad=1
    fi
done
if ((bad)); then
    echo "result: FAILED"
    exit 1
fi
echo "result: no FAIL or ERROR"
