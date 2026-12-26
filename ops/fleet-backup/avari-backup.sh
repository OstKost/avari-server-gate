#!/usr/bin/env bash
# Encrypted per-server backup of Avari services (configs, profiles, DBs, web).
# Plaintext never leaves the local temporary directory; the archive is encrypted
# with age to the fleet recipient public key and stored in /var/backups/avari-local.
# Moria (cannot reach Bree) also relays its encrypted archive to Mithlond.
set -euo pipefail
umask 077

CONFIG="${AVARI_BACKUP_CONFIG:-/etc/avari-backup/config}"
# shellcheck disable=SC1090
[ -r "$CONFIG" ] && . "$CONFIG"

HOST_SLUG="${HOST_SLUG:-}"
AGE_BIN="${AGE_BIN:-/usr/local/bin/age}"
AGE_RECIPIENT_FILE="${AGE_RECIPIENT_FILE:-/etc/avari-backup/age.pub}"
BACKUP_DIR="${BACKUP_DIR:-/var/backups/avari-local}"
RETAIN_DAYS="${RETAIN_DAYS:-7}"
RELAY_SSH="${RELAY_SSH:-}"
RELAY_KEY="${RELAY_KEY:-/etc/avari-backup/relay_ed25519}"
RESTORE_DOC="${RESTORE_DOC:-/usr/local/lib/avari-backup/RESTORE.txt}"

log() { printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }
die() { printf 'avari-backup error: %s\n' "$*" >&2; exit 1; }

[ -n "$HOST_SLUG" ] || die "HOST_SLUG is not configured"
[ -x "$AGE_BIN" ] || die "age binary not found: $AGE_BIN"
[ -r "$AGE_RECIPIENT_FILE" ] || die "age recipient not readable: $AGE_RECIPIENT_FILE"
recipient="$(tr -d '\r\n' < "$AGE_RECIPIENT_FILE")"
[ -n "$recipient" ] || die "age recipient is empty"

stamp="$(date -u +%Y%m%dT%H%M%SZ)"
name="avari-${HOST_SLUG}-${stamp}.tar.gz.age"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/avari-backup.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT
stage="$tmp/stage"
rootfs="$stage/rootfs"
mkdir -p "$rootfs"
chmod 700 "$tmp" "$stage" "$rootfs"

copy_path() {
  local src="$1"
  if [ -e "$src" ] || [ -L "$src" ]; then
    cp -a --parents "$src" "$rootfs/" || die "copy failed: $src"
  fi
}

# System identity, SSH access, service configs and TLS material.
for p in /etc/hostname /etc/hosts /etc/ssh /root/.ssh \
         /etc/avari-backup /etc/avari-control-plane /etc/avari-server-gate /etc/avari-bot \
         /etc/avari-cascade /etc/avari-vless /etc/amnezia /etc/hysteria /etc/mita \
         /etc/nginx /etc/letsencrypt /etc/cron.d; do
  copy_path "$p"
done

# Only Avari/network service units from /etc/systemd/system (skip macOS AppleDouble files).
if [ -d /etc/systemd/system ]; then
  mkdir -p "$rootfs/etc/systemd/system"
  while IFS= read -r -d '' unit; do
    cp -a --parents "$unit" "$rootfs/" || die "copy unit failed: $unit"
  done < <(find /etc/systemd/system -maxdepth 1 -type f \
      \( -name '._*' -prune \) -o -type f \
      \( -name 'avari-*' -o -name 'cv2-*' -o -name 'hysteria-*' -o -name 'mita*' -o -name 'amnezia*' -o -name 'xray*' \) -print0)
fi

# Profiles, credentials and runtime state (no CP db live files here).
for p in /var/lib/avari-server-gate /var/lib/avari-egress /var/lib/avari-hsvc /var/lib/mita \
         /var/lib/amnezia /var/www/avari-cp-web /var/www/avari-node-site; do
  copy_path "$p"
done

# Consistent SQLite backup of Control Plane DB (without old backups dir / WAL).
if [ -r /var/lib/avari-control-plane/cp.db ]; then
  mkdir -p "$rootfs/var/lib/avari-control-plane"
  sqlite3 /var/lib/avari-control-plane/cp.db ".timeout 5000" ".backup '$rootfs/var/lib/avari-control-plane/cp.db'" \
    || die "sqlite backup failed"
  check="$(sqlite3 "$rootfs/var/lib/avari-control-plane/cp.db" 'PRAGMA integrity_check;')"
  [ "$check" = "ok" ] || die "sqlite integrity_check failed: $check"
  chmod 600 "$rootfs/var/lib/avari-control-plane/cp.db"
  if id avari-control-plane >/dev/null 2>&1; then
    chown avari-control-plane:avari-control-plane "$rootfs/var/lib/avari-control-plane/cp.db"
  fi
  # Other non-backup regular files in CP data dir, except DB/WAL/SHM and backups.
  while IFS= read -r -d '' f; do
    cp -a --parents "$f" "$rootfs/" || die "copy cp file failed: $f"
  done < <(find /var/lib/avari-control-plane -maxdepth 1 -type f \
      ! -name 'cp.db' ! -name 'cp.db-wal' ! -name 'cp.db-shm' -print0)
fi

# Local backup directories themselves are never nested into a backup.
rm -rf "$rootfs/var/lib/avari-control-plane/backups" "$rootfs/var/backups" 2>/dev/null || true

manifest_host="$(hostname 2>/dev/null || echo "$HOST_SLUG")"
cat > "$stage/MANIFEST.json" <<EOF
{"format":"avari-server-backup-v1","hostname":"${HOST_SLUG}","actual_hostname":"${manifest_host}","created_at":"${stamp}","archive":"${name}","recipient":"age-public-key","contents":["etc/avari-*","etc/mita","etc/amnezia","etc/hysteria","etc/nginx","etc/letsencrypt","etc/ssh","root/.ssh","var/lib/avari-*","var/lib/mita","var/www/avari-*","var/lib/avari-control-plane/cp.db"],"services":["avari-control-plane","avari-server-gate-mcp","avari-server-gate","avari-bot","mita","hysteria-direct","avari-hysteria-direct","avari-hysteria-service","nginx"]}
EOF
if [ -r "$RESTORE_DOC" ]; then
  cp "$RESTORE_DOC" "$stage/RESTORE.txt"
else
  printf 'Decrypt with: age -d -i <identity> archive.tar.gz.age | tar -xz -C /\nStop services and remove cp.db-wal/cp.db-shm before restoring cp.db.\n' > "$stage/RESTORE.txt"
fi

log "packing $HOST_SLUG backup (${stamp})"
tar -C "$stage" -czf "$tmp/plain.tar.gz" rootfs MANIFEST.json RESTORE.txt || die "tar failed"
log "encrypting with age"
mkdir -p "$BACKUP_DIR"
chmod 700 "$BACKUP_DIR"
"$AGE_BIN" -r "$recipient" -o "$tmp/archive.age" "$tmp/plain.tar.gz" || die "age encryption failed"
rm -f "$tmp/plain.tar.gz"

out="$BACKUP_DIR/$name"
mv "$tmp/archive.age" "$out"
chmod 600 "$out"
if command -v sha256sum >/dev/null 2>&1; then
  hash="$(sha256sum "$out" | awk '{print $1}')"
else
  hash="$(shasum -a 256 "$out" | awk '{print $1}')"
fi
printf '%s\n' "$hash" > "$out.sha256"
chmod 600 "$out.sha256"
[[ "$(head -c 21 "$out")" == "age-encryption.org/v1" ]] || die "encrypted archive header invalid"
log "local backup written: $out sha256=$hash"

# Moria relay: push encrypted archive to Mithlond so Bree can collect it.
if [ -n "$RELAY_SSH" ]; then
  [ -r "$RELAY_KEY" ] || die "relay key not readable: $RELAY_KEY"
  log "relaying encrypted archive to $RELAY_SSH"
  ssh -i "$RELAY_KEY" -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=15 \
      -o StrictHostKeyChecking=accept-new "$RELAY_SSH" "store $name" < "$out" \
      || die "relay push failed"
  log "relay push ok: $name"
fi

# Local retention.
find "$BACKUP_DIR" -maxdepth 1 -type f -name "avari-${HOST_SLUG}-*.tar.gz.age*" -mtime +"$RETAIN_DAYS" -delete
