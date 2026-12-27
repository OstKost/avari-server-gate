#!/usr/bin/env bash
# Node-local P0 deployment. One private, root-owned staging directory per release.
# Usage: apply_awg_p0.sh check|apply|rollback /root/awg-p0-<release>
set -euo pipefail
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
umask 077
die() { echo "$*" >&2; exit 1; }
[[ $EUID = 0 && $# = 2 ]] || die 'usage (root): check|apply|rollback STAGE'
action=$1
stage=$(realpath -e "$2")
[[ $(stat -c '%u:%a' "$stage") = 0:700 ]] || die 'expected root-owned 0700 staging directory'
exec 9>/run/avari-p0.lock
flock -n 9 || die 'another P0 deployment is running'

backup=$stage/previous
root=$stage/rootfs
gate=/usr/local/bin/avari-server-gate
guard=/etc/avari-cascade/awg-guard.nft
units=/etc/systemd/system
loader=/usr/local/sbin/avari-ru-list-load
entry=0
if [[ $action == rollback ]]; then
    [[ -f $backup/ready ]] || die 'no complete backup'
    entry=$(cat "$backup/ready")
elif [[ -e $root$loader ]]; then
    entry=1
fi
files=("$gate" "$guard" "$units/avari-awg-guard.service" "$units/awg-quick@awg0.service.d/guard.conf")
if (( entry )); then
    files+=("$loader" "$units/avari-ru-list.service" "$units/avari-ru-list.timer")
fi

peers() { awg show awg0 peers | LC_ALL=C sort | sha256sum; }
health() {
    systemctl is-active --quiet awg-quick@awg0.service
    systemctl is-active --quiet avari-server-gate.service
    if (( entry )); then
        systemctl is-active --quiet avari-ru-list.timer
        ip -4 rule show pref 2199 | grep -q 'lookup 2199'
        ip -4 route show table 2199 | grep -q '^unreachable default'
    fi
    peers > /dev/null
}
verify() {
    health
    peers | cmp -s - "$backup/peers" || die 'AWG peer set changed'
}
restore() {
    if (( entry )); then
        systemctl stop avari-ru-list.timer avari-ru-list.service
        files+=(/var/lib/avari/ru.zone)
    fi
    for f in "${files[@]}"; do
        if [[ -f $backup$f ]]; then
            cp -p "$backup$f" "$f.p0-$$"
            mv -fT "$f.p0-$$" "$f"
        else
            rm -f -- "$f"
        fi
    done
    systemctl daemon-reload
    if (( entry )); then
        nft -f "$backup/split.nft"
        systemctl start avari-ru-list.timer
    fi
    systemctl restart avari-server-gate.service
    sleep 2
    verify
    if [[ -f $backup/guard.nft ]]; then
        nft -f "$backup/guard.nft"
    else
        # The dependency drop-in has already been removed and reloaded.
        systemctl stop avari-awg-guard.service 2>/dev/null || true
        if nft list table inet avari_awg_guard >/dev/null 2>&1; then
            nft delete table inet avari_awg_guard
        fi
    fi
    verify
    echo 'P0 rollback verified'
}
case "$action" in
    rollback) restore; exit 0 ;;
    check|apply) ;;
    *) die 'unknown action' ;;
esac
[[ ! -e $backup ]] || die 'use a fresh stage, retaining the previous backup'
[[ -x $gate && -s $stage/avari-server-gate ]] || die 'missing Gate binary'
if [[ -f $units/avari-routing.service && $entry = 0 ]]; then
    die 'entry staging missing RU loader'
fi
for f in "${files[@]:1}"; do
    [[ -s $root$f && ! -L $root$f && ! -L $f ]] || die "bad staging file or symlink: $f"
done
health
nft -c -f "$root$guard"
if (( entry )); then
    python3 -c 'import ast,sys; ast.parse(open(sys.argv[1]).read())' "$root$loader"
fi
echo 'P0 preflight passed'
[[ $action == apply ]] || exit 0

mkdir "$backup"
peers > "$backup/peers"
for f in "${files[@]}"; do
    if [[ -f $f ]]; then cp -p --parents "$f" "$backup/"; fi
done
if nft list table inet avari_awg_guard >/dev/null 2>&1; then
    echo 'delete table inet avari_awg_guard' > "$backup/guard.nft"
    nft list table inet avari_awg_guard >> "$backup/guard.nft"
    nft -c -f "$backup/guard.nft"
fi
if (( entry )); then
    if [[ -f /var/lib/avari/ru.zone ]]; then
        cp -p --parents /var/lib/avari/ru.zone "$backup/"
    fi
    for set_name in ru_nets extra_ru_nets extra_foreign_nets; do
        echo "flush set inet avari_cascade $set_name"
        nft list set inet avari_cascade "$set_name"
    done > "$backup/split.nft"
    nft -c -f "$backup/split.nft"
fi
echo "$entry" > "$backup/ready"
on_exit() {
    rc=$?
    if (( rc != 0 )); then
        echo 'P0 apply failed, restoring previous release' >&2
        restore
    fi
    exit "$rc"
}
trap on_exit EXIT
if (( entry )); then systemctl stop avari-ru-list.timer avari-ru-list.service; fi
for f in "${files[@]}"; do
    source_path=$root$f
    mode=0644
    case "$f" in
        "$gate") source_path=$stage/avari-server-gate; mode=0755 ;;
        "$loader") mode=0755 ;;
        "$guard") mode=0600 ;;
    esac
    install -D -m "$mode" "$source_path" "$f.p0-$$"
    mv -fT "$f.p0-$$" "$f"
done
systemctl daemon-reload
systemctl reload-or-restart avari-awg-guard.service
systemctl is-active --quiet avari-awg-guard.service
nft list table inet avari_awg_guard >/dev/null
if (( entry )); then
    systemctl restart avari-ru-list.service
    [[ $(systemctl show -p RemainAfterExit --value avari-ru-list.service) == no ]]
    systemctl restart avari-ru-list.timer
fi
systemctl restart avari-server-gate.service
sleep 2
verify
echo 'P0 applied and verified'
