#!/usr/bin/env bash
# Apply already-extracted rendered configs on a node (runs on the node as root).
set -euo pipefail
ROLE="${1:?entry|exit}"
CASCADE="${2:?0|1}"
NODE="${3:?node}"
DOMAIN="${4:?domain}"
PHASE="${5:?initial|update}"
STAGE="${6:?staging directory}"
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

sysctl -p /etc/sysctl.d/99-avari.conf >/dev/null

if [ "$PHASE" = initial ]; then
  install -d -m 0755 /etc/avari-cascade/tls
  bash "$STAGE/setup_https_stub.sh" "$NODE" "$DOMAIN"
  mita replace config /etc/mita/server_config.json >/dev/null
fi
systemctl daemon-reload

systemctl enable avari-awg-guard.service >/dev/null
systemctl reload-or-restart avari-awg-guard.service
systemctl enable avari-nftables.service >/dev/null
systemctl restart avari-nftables.service

if [ "$ROLE" = "entry" ]; then
  systemctl enable avari-cascade-nftables.service >/dev/null
  systemctl restart avari-cascade-nftables.service
  systemctl enable avari-routing.service >/dev/null
  systemctl restart avari-routing.service
  systemctl enable avari-ru-list.service >/dev/null
  systemctl restart avari-ru-list.service
  systemctl enable avari-ru-list.timer >/dev/null
  systemctl restart avari-ru-list.timer
  if [ "$PHASE" = initial ]; then
    systemctl enable awg-quick@awg0 >/dev/null
    systemctl restart awg-quick@awg0
    for conf in "$STAGE"/rootfs/etc/amnezia/amneziawg/awg-*.conf; do
      [ -e "$conf" ] || continue
      iface="$(basename "$conf" .conf)"
      systemctl enable "awg-quick@${iface}" >/dev/null
      systemctl restart "awg-quick@${iface}"
    done
  fi
  for unitfile in "$STAGE"/rootfs/etc/systemd/system/avari-egress-*.service; do
    [ -e "$unitfile" ] || continue
    unit="$(basename "$unitfile" .service)"
    systemctl enable "$unit" >/dev/null
    systemctl restart "$unit"
  done
  if [ "$PHASE" = initial ]; then
    systemctl enable avari-mieru-cascade.service >/dev/null
    systemctl restart avari-mieru-cascade.service
  fi
  systemctl enable avari-hysteria-cascade.service >/dev/null
  systemctl restart avari-hysteria-cascade.service
else
  if [ "$PHASE" = initial ]; then
    systemctl enable awg-quick@awg0 >/dev/null
    systemctl restart awg-quick@awg0
  fi
  if [ "$CASCADE" = "1" ]; then
    if [ "$PHASE" = initial ]; then
      systemctl enable awg-quick@awg1 >/dev/null
      systemctl restart awg-quick@awg1
    fi
    systemctl enable avari-hysteria-service.service >/dev/null
    systemctl restart avari-hysteria-service.service
  fi
fi
systemctl enable avari-hysteria-direct.service >/dev/null
systemctl restart avari-hysteria-direct.service
if [ "$PHASE" = initial ]; then
  systemctl enable mita >/dev/null
  systemctl restart mita
fi
echo "applied $NODE ($ROLE cascade=$CASCADE)"
