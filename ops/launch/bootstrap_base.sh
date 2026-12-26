#!/usr/bin/env bash
set -euo pipefail
ROLE="${1:?entry|exit}"
CASCADE="${2:-0}"
HAS_SINGBOX="${3:-0}"
export DEBIAN_FRONTEND=noninteractive
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
apt-get update -qq
apt-get install -y -qq curl ca-certificates jq unzip tar xz-utils iproute2 nftables iptables socat dnsutils qrencode openssl nginx python3 cron >/dev/null

if ! command -v mita >/dev/null || ! mita version 2>/dev/null | grep -q '^3\.38\.0$'; then
  tmp="$(mktemp -d)"
  curl -fsSL -o "$tmp/mita.deb" https://github.com/enfein/mieru/releases/download/v3.38.0/mita_3.38.0_amd64.deb
  echo "5170555aace38f76862541587b632d61848bba12f2e845b057977c9f9257e59a  $tmp/mita.deb" | sha256sum -c -
  dpkg -i "$tmp/mita.deb" >/dev/null
  rm -rf "$tmp"
fi

if [ ! -x /usr/local/bin/hysteria ]; then
  tmp="$(mktemp)"
  curl -fsSL -o "$tmp" https://github.com/HyNetworks/hysteria/releases/download/app/v2.14.1/hysteria-linux-amd64
  install -m 0755 "$tmp" /usr/local/bin/hysteria
  rm -f "$tmp"
fi

if [ "$HAS_SINGBOX" = "1" ] && [ ! -x /usr/local/bin/sing-box ]; then
  install -m 0755 /root/avari-deploy/sing-box-linux-amd64 /usr/local/bin/sing-box
fi

install -m 0755 /root/avari-deploy/avari-server-gate /usr/local/bin/avari-server-gate

ensure_group() { getent group "$1" >/dev/null || groupadd -r "$1"; }
ensure_user() {
  local u="$1" home="${2:-/var/lib/$1}"
  getent group "$u" >/dev/null || groupadd -r "$u"
  if ! id "$u" >/dev/null 2>&1; then useradd -r -g "$u" -M -d "$home" -s /usr/sbin/nologin "$u"; fi
  install -d -m 0750 -o "$u" -g "$u" "$home"
}
ensure_uid_user() {
  local u="$1" uid="$2" gid="$3" home="$4"
  getent group "$u" >/dev/null || groupadd -r -g "$gid" "$u"
  if ! id "$u" >/dev/null 2>&1; then useradd -r -u "$uid" -g "$gid" -M -d "$home" -s /usr/sbin/nologin "$u"; fi
  install -d -m 0750 -o "$u" -g "$u" "$home"
}
ensure_group avari-cert
ensure_user hysteria
ensure_user avari-egress
ensure_user avari-hsvc
if [ "$ROLE" = "entry" ]; then
  ensure_uid_user avari-mc 9100 9100 /var/lib/avari-gate/mieru-cascade
  ensure_uid_user avari-hc 9200 9200 /var/lib/avari-gate/hysteria-cascade
  usermod -aG avari-cert avari-hc
fi
if [ "$CASCADE" = "1" ]; then
  usermod -aG avari-cert avari-hsvc
fi
usermod -aG avari-cert hysteria

# Gate installation (idempotent).
/usr/local/bin/avari-server-gate setup --no-tui >/dev/null
systemctl is-active --quiet avari-server-gate
