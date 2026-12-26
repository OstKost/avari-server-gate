#!/usr/bin/env bash
# Проверка и восстановление бэкапа Control Plane.
# Использование:
#   restore.sh /var/lib/avari-control-plane/backups/avari-cp-YYYY....tar.gz.age          # только проверка
#   restore.sh /var/lib/avari-control-plane/backups/avari-cp-YYYY....tar.gz.age --apply  # применить (остановит сервис)
#
# Идентичность age (приватный ключ) хранится ОТДЕЛЬНО от архива и не в репозитории:
#   AVARI_CP_AGE_IDENTITY_FILE=/root/avari-cp-backup.key (0600) или ~/.config/age/identity.
# Мастер-ключ токенов Gate (master.key) в архиве отсутствует — он должен быть
# восстановлен отдельной процедурой из его собственного бэкапа.
set -euo pipefail
umask 077

ARCHIVE="${1:-}"
APPLY="${2:-}"
DB_PATH="${AVARI_CP_DB_PATH:-/var/lib/avari-control-plane/cp.db}"
SERVICE_NAME="${AVARI_CP_SERVICE:-avari-control-plane}"
AGE_IDENTITY="${AVARI_CP_AGE_IDENTITY_FILE:-${HOME:-/root}/.config/age/identity}"
HEALTH_URL="${AVARI_CP_HEALTH_URL:-http://127.0.0.1:8099/healthz}"

log() { printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }
die() { printf 'restore error: %s\n' "$*" >&2; exit 1; }

[ -n "$ARCHIVE" ] || die "usage: restore.sh <backup.tar.gz.age> [--apply]"
[ -r "$ARCHIVE" ] || die "archive not readable: $ARCHIVE"
[ -r "$AGE_IDENTITY" ] || die "age identity not readable: $AGE_IDENTITY (set AVARI_CP_AGE_IDENTITY_FILE)"
if [ -n "$APPLY" ] && [ "$APPLY" != "--apply" ]; then
  die "unknown option: $APPLY"
fi

command -v age >/dev/null || die "age not found"
command -v tar >/dev/null || die "tar not found"
command -v sqlite3 >/dev/null || die "sqlite3 not found"

if [ -r "${ARCHIVE}.sha256" ]; then
  want="$(tr -d '\r\n' < "${ARCHIVE}.sha256")"
  if command -v sha256sum >/dev/null 2>&1; then
    got="$(sha256sum "$ARCHIVE" | awk '{print $1}')"
  else
    got="$(shasum -a 256 "$ARCHIVE" | awk '{print $1}')"
  fi
  [ "$want" = "$got" ] || die "sha256 mismatch (archive corrupted)"
  log "sha256 verified"
fi

tmp="$(mktemp -d "${TMPDIR:-/tmp}/avari-cp-restore.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT

log "decrypting archive"
age -d -i "$AGE_IDENTITY" -o "$tmp/backup.tar.gz" "$ARCHIVE"

listing="$(tar -tzf "$tmp/backup.tar.gz")"
case "$listing" in
  *master.key*|*jwt.key*|*ssh/*|*token*) die "archive unexpectedly contains secret files; refusing" ;;
esac
printf '%s\n' "$listing" | grep -Eq '^cp\.db$' || die "cp.db not found in archive"
mkdir -p "$tmp/extract"
tar -xzf "$tmp/backup.tar.gz" -C "$tmp/extract" cp.db
if printf '%s\n' "$listing" | grep -qx 'config.yaml'; then
  tar -xzf "$tmp/backup.tar.gz" -C "$tmp/extract" config.yaml
fi
check="$(sqlite3 "$tmp/extract/cp.db" "PRAGMA integrity_check;")"
[ "$check" = "ok" ] || die "restored database integrity_check failed: $check"
log "restored database integrity ok; config present: $( [ -f "$tmp/extract/config.yaml" ] && echo yes || echo no )"

if [ "$APPLY" != "--apply" ]; then
  log "dry-run verification complete (use --apply to replace $DB_PATH)"
  exit 0
fi

[ "$(id -u)" -eq 0 ] || die "apply requires root"
command -v systemctl >/dev/null || die "systemctl not found"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
if [ -f "$DB_PATH" ]; then
  cp -p "$DB_PATH" "${DB_PATH}.pre-restore.${stamp}"
  log "previous database saved as ${DB_PATH}.pre-restore.${stamp}"
fi
if systemctl is-active --quiet "$SERVICE_NAME"; then
  systemctl stop "$SERVICE_NAME"
  log "service stopped"
fi
mkdir -p "$(dirname "$DB_PATH")"
install -m 600 -o avari-control-plane -g avari-control-plane "$tmp/extract/cp.db" "$DB_PATH" 2>/dev/null || \
  install -m 600 "$tmp/extract/cp.db" "$DB_PATH"
rm -f "${DB_PATH}-wal" "${DB_PATH}-shm"
systemctl start "$SERVICE_NAME"
log "service started; migrations are applied automatically at startup"
if command -v curl >/dev/null 2>&1; then
  for _ in 1 2 3 4 5; do
    if curl -fsS --max-time 2 "$HEALTH_URL" >/dev/null 2>&1; then
      log "health check ok"
      exit 0
    fi
    sleep 1
  done
  die "health check failed after restore"
fi
