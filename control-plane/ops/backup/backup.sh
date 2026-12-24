#!/usr/bin/env bash
# Ежедневный бэкап БД и конфигурации Control Plane, шифрование age.
# Мастер-ключ токенов Gate (master.key), JWT-ключ, SSH-ключи и токены Gate
# в бэкап НЕ включаются и восстанавливаются отдельной процедурой.
#
# Требования: sqlite3, age, tar, sha256sum (или shasum), gzip.
# Запуск из cron/systemd timer на Moria от пользователя avari-control-plane.
set -euo pipefail
umask 077

DB_PATH="${AVARI_CP_DB_PATH:-/var/lib/avari-control-plane/cp.db}"
CONFIG_PATH="${AVARI_CP_CONFIG_PATH:-/etc/avari-control-plane/config.yaml}"
BACKUP_DIR="${AVARI_CP_BACKUP_DIR:-/var/lib/avari-control-plane/backups}"
AGE_RECIPIENT_FILE="${AVARI_CP_AGE_RECIPIENT_FILE:-/etc/avari-control-plane/backup.age.pub}"
RETAIN_DAYS="${AVARI_CP_BACKUP_RETAIN_DAYS:-14}"

log() { printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }
die() { printf 'backup error: %s\n' "$*" >&2; exit 1; }

command -v sqlite3 >/dev/null || die "sqlite3 not found"
command -v age >/dev/null || die "age not found"
command -v tar >/dev/null || die "tar not found"
[ -r "$DB_PATH" ] || die "database not readable: $DB_PATH"
[ -r "$AGE_RECIPIENT_FILE" ] || die "age recipient file not readable: $AGE_RECIPIENT_FILE"
recipient="$(tr -d '\r\n' < "$AGE_RECIPIENT_FILE")"
[ -n "$recipient" ] || die "age recipient is empty"

mkdir -p "$BACKUP_DIR"
chmod 700 "$BACKUP_DIR"

tmp="$(mktemp -d "${TMPDIR:-/tmp}/avari-cp-backup.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT

log "creating consistent sqlite backup"
sqlite3 "$DB_PATH" ".timeout 5000" ".backup '$tmp/cp.db'"
check="$(sqlite3 "$tmp/cp.db" "PRAGMA integrity_check;")"
[ "$check" = "ok" ] || die "integrity_check failed: $check"

# Только БД и несекретный конфиг; никаких ключей/токенов.
if [ -r "$CONFIG_PATH" ]; then
  cp "$CONFIG_PATH" "$tmp/config.yaml"
  chmod 600 "$tmp/config.yaml"
fi
tar -czf "$tmp/backup.tar.gz" -C "$tmp" cp.db config.yaml 2>/dev/null || \
  tar -czf "$tmp/backup.tar.gz" -C "$tmp" cp.db

stamp="$(date -u +%Y%m%dT%H%M%SZ)"
out="$BACKUP_DIR/avari-cp-${stamp}.tar.gz.age"
tmpout="$tmp/out.age"
log "encrypting backup with age"
age -r "$recipient" -o "$tmpout" "$tmp/backup.tar.gz"
mv "$tmpout" "$out"
chmod 600 "$out"

if command -v sha256sum >/dev/null 2>&1; then
  sha256sum "$out" | awk '{print $1}' > "$out.sha256"
elif command -v shasum >/dev/null 2>&1; then
  shasum -a 256 "$out" | awk '{print $1}' > "$out.sha256"
else
  die "no sha256 tool found"
fi
chmod 600 "$out.sha256"

# Ротация: удаляем только старые архивы CP.
find "$BACKUP_DIR" -maxdepth 1 -type f -name 'avari-cp-*.tar.gz.age*' -mtime +"$RETAIN_DAYS" -delete
log "backup written: $out sha256=$(cat "$out.sha256")"
