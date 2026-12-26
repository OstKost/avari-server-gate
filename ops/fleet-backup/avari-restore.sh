#!/usr/bin/env bash
# Restore a full Avari server backup on a replacement server.
# Usage:
#   avari-restore.sh <archive.tar.gz.age> --identity <age-identity> --check
#   avari-restore.sh <archive.tar.gz.age> --identity <age-identity> --apply
# Run as root on the target server. Backups are host-independent archives of
# the original paths; restores files under the same names and paths.
set -euo pipefail
umask 077

ARCHIVE="${1:-}"
IDENTITY=""
MODE=""
shift || true
while [ $# -gt 0 ]; do
  case "$1" in
    --identity) IDENTITY="${2:-}"; shift 2 ;;
    --check) MODE="check"; shift ;;
    --apply) MODE="apply"; shift ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done
[ -n "$ARCHIVE" ] && [ -r "$ARCHIVE" ] || { echo "archive not readable" >&2; exit 2; }
[ -n "$IDENTITY" ] && [ -r "$IDENTITY" ] || { echo "identity not readable" >&2; exit 2; }
[ -n "$MODE" ] || { echo "choose --check or --apply" >&2; exit 2; }

log() { printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }
die() { printf 'avari-restore error: %s\n' "$*" >&2; exit 1; }

if [ -r "${ARCHIVE}.sha256" ]; then
  want="$(tr -d '\r\n' < "${ARCHIVE}.sha256")"
  got="$(sha256sum "$ARCHIVE" | awk '{print $1}')"
  [ "$want" = "$got" ] || die "sha256 mismatch"
  log "sha256 ok"
fi

if command -v age >/dev/null 2>&1; then AGE=age; elif [ -x /usr/local/bin/age ]; then AGE=/usr/local/bin/age; else die "age not found"; fi
tmp="$(mktemp -d "${TMPDIR:-/tmp}/avari-restore.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT
"$AGE" -d -i "$IDENTITY" -o "$tmp/backup.tar.gz" "$ARCHIVE" || die "decrypt failed"
tar -tzf "$tmp/backup.tar.gz" >/dev/null || die "invalid tar.gz"
tar -xzf "$tmp/backup.tar.gz" -C "$tmp" MANIFEST.json RESTORE.txt 2>/dev/null || true
[ -f "$tmp/MANIFEST.json" ] || die "MANIFEST.json missing"
log "manifest: $(tr -d '\n' < "$tmp/MANIFEST.json" | cut -c1-400)"
# Refuse archives with absolute/parent paths.
if tar -tzf "$tmp/backup.tar.gz" | grep -Eq '(^/|(^|/)\.\.(/|$))'; then die "unsafe path in archive"; fi
tar -tzf "$tmp/backup.tar.gz" | grep -q '^rootfs/etc/' || die "rootfs/etc missing"

if [ "$MODE" = "check" ]; then
  log "check ok; archive can be restored (use --apply on the target server)"
  exit 0
fi
[ "$(id -u)" -eq 0 ] || die "--apply requires root"
command -v systemctl >/dev/null || die "systemctl not found"

# Stop known services if present, preserving DB current copy.
for svc in avari-control-plane avari-server-gate-mcp avari-server-gate avari-bot mita hysteria-direct avari-hysteria-direct avari-hysteria-service nginx; do
  if systemctl list-unit-files "${svc}.service" >/dev/null 2>&1 && systemctl is-active --quiet "${svc}.service" 2>/dev/null; then
    systemctl stop "${svc}.service" || true
    log "stopped ${svc}.service"
  fi
done
if [ -f /var/lib/avari-control-plane/cp.db ]; then
  cp -p /var/lib/avari-control-plane/cp.db "/var/lib/avari-control-plane/cp.db.pre-restore.$(date -u +%Y%m%dT%H%M%SZ)" || true
fi
rm -f /var/lib/avari-control-plane/cp.db-wal /var/lib/avari-control-plane/cp.db-shm

tar --numeric-owner --strip-components=1 -C / -xzf "$tmp/backup.tar.gz" rootfs
log "rootfs restored; run systemctl daemon-reload and start required services"
systemctl daemon-reload || true
for unit in avari-control-plane avari-server-gate-mcp avari-server-gate avari-bot nginx; do
  if [ -f "/etc/systemd/system/${unit}.service" ] || [ -f "/lib/systemd/system/${unit}.service" ]; then
    systemctl enable "${unit}.service" >/dev/null 2>&1 || true
    systemctl start "${unit}.service" || log "WARN start failed: ${unit}.service"
  fi
done
for unit in mita hysteria-direct avari-hysteria-direct avari-hysteria-service; do
  if systemctl list-unit-files "${unit}.service" >/dev/null 2>&1 && [ -f "/etc/systemd/system/${unit}.service" ]; then
    systemctl enable "${unit}.service" >/dev/null 2>&1 || true
    systemctl start "${unit}.service" || log "WARN start failed: ${unit}.service"
  fi
done
log "restore complete; verify services and logs"
