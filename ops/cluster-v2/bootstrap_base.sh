#!/usr/bin/env bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq curl ca-certificates jq unzip tar xz-utils iproute2 nftables ufw socat dnsutils tcpdump qrencode openssl >/dev/null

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

if [ "${HAS_VLESS:-0}" = "1" ] && [ ! -x /usr/local/bin/xray ]; then
  tmp="$(mktemp -d)"
  curl -fsSL -o "$tmp/xray.zip" https://github.com/XTLS/Xray-core/releases/download/v25.10.15/Xray-linux-64.zip
  unzip -q "$tmp/xray.zip" xray geoip.dat geosite.dat -d "$tmp"
  install -m 0755 "$tmp/xray" /usr/local/bin/xray
  install -d -m 0755 /usr/local/share/xray
  install -m 0644 "$tmp/geoip.dat" "$tmp/geosite.dat" /usr/local/share/xray/
  rm -rf "$tmp"
fi

if [ ! -x /usr/local/bin/avari-server-gate ]; then
  install -m 0755 /tmp/avari-server-gate /usr/local/bin/avari-server-gate
fi
