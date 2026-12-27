#!/usr/bin/env bash
# Apply already-extracted rendered configs on a node (runs on the node as root).
set -euo pipefail
ROLE="${1:?entry|exit}"
CASCADE="${2:?0|1}"
NODE="${3:?node}"
DOMAIN="${4:?domain}"
NAME="${5:?node name}"
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

sysctl --system >/dev/null

# Permissions.
install -d -m 0755 -o root -g root /etc/avari-cascade
chmod 0755 /etc/avari-cascade
install -d -m 0755 -o root -g root /etc/avari-cascade/tls
chmod 0755 /etc/avari-cascade/tls
install -d -m 0750 -o root -g avari-cert /etc/avari-cascade/tls/"$NODE"
chmod 0750 /etc/avari-cascade/tls/"$NODE"; chown root:avari-cert /etc/avari-cascade/tls/"$NODE"
install -d -m 0750 -o root -g avari-cert /etc/avari-cascade/hysteria
chmod 0750 /etc/avari-cascade/hysteria; chown root:avari-cert /etc/avari-cascade/hysteria
install -d -m 0755 -o root -g root /etc/avari-cascade/egress
chown root:root /etc/avari-cascade/nftables.conf; chmod 0600 /etc/avari-cascade/nftables.conf
[ -f /etc/avari-cascade/cascade-nftables.conf ] && { chown root:root /etc/avari-cascade/cascade-nftables.conf; chmod 0600 /etc/avari-cascade/cascade-nftables.conf; }
chown root:root /etc/avari-cascade/split.env 2>/dev/null && chmod 0600 /etc/avari-cascade/split.env 2>/dev/null || true
chown mita:mita /etc/mita/server_config.json; chmod 0600 /etc/mita/server_config.json
chown root:avari-cert /etc/avari-cascade/hysteria/*.yaml; chmod 0640 /etc/avari-cascade/hysteria/*.yaml
if [ -d /etc/avari-cascade/egress ]; then
  chown -R avari-egress:avari-egress /etc/avari-cascade/egress; chmod 0750 /etc/avari-cascade/egress; chmod 0600 /etc/avari-cascade/egress/* 2>/dev/null || true
fi
if [ -d /etc/avari-cascade/mieru-cascade ]; then
  chown -R avari-mc:avari-mc /etc/avari-cascade/mieru-cascade; chmod 0750 /etc/avari-cascade/mieru-cascade; chmod 0600 /etc/avari-cascade/mieru-cascade/server_config.json
fi
chown root:root /etc/avari-cascade/resolv.conf; chmod 0644 /etc/avari-cascade/resolv.conf
find /etc/amnezia/amneziawg -name '*.conf' -exec chown root:root {} + -exec chmod 0600 {} + 2>/dev/null || true

# Public node domain for client profile export by Gate.
install -d -m 0755 /etc/systemd/system/avari-server-gate.service.d
cat > /etc/systemd/system/avari-server-gate.service.d/node-domain.conf <<EOF
[Service]
Environment="AVARI_NODE_DOMAIN=${DOMAIN}"
EOF
chmod 0644 /etc/systemd/system/avari-server-gate.service.d/node-domain.conf

# HTTPS stub + certificate.
bash /root/avari-deploy/setup_https_stub.sh "$NODE" "$DOMAIN"

# Apply Mieru direct/service config.
mita replace config /etc/mita/server_config.json >/dev/null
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
  systemctl enable awg-quick@awg0 >/dev/null
  systemctl restart awg-quick@awg0
  for conf in /etc/amnezia/amneziawg/awg-*.conf; do
    [ -e "$conf" ] || continue
    iface="$(basename "$conf" .conf)"
    systemctl enable "awg-quick@${iface}" >/dev/null
    systemctl restart "awg-quick@${iface}"
  done
  for unitfile in /etc/systemd/system/avari-egress-*.service; do
    [ -e "$unitfile" ] || continue
    unit="$(basename "$unitfile" .service)"
    systemctl enable "$unit" >/dev/null
    systemctl restart "$unit"
  done
  systemctl enable avari-mieru-cascade.service avari-hysteria-cascade.service >/dev/null
  systemctl restart avari-mieru-cascade.service
  systemctl restart avari-hysteria-cascade.service
else
  systemctl enable awg-quick@awg0 >/dev/null
  systemctl restart awg-quick@awg0
  if [ "$CASCADE" = "1" ]; then
    systemctl enable awg-quick@awg1 >/dev/null
    systemctl restart awg-quick@awg1
    systemctl enable avari-hysteria-service.service >/dev/null
    systemctl restart avari-hysteria-service.service
  fi
fi
systemctl enable avari-hysteria-direct.service >/dev/null
systemctl restart avari-hysteria-direct.service
systemctl enable mita >/dev/null
systemctl restart mita
systemctl restart avari-server-gate
echo "applied $NODE ($ROLE cascade=$CASCADE)"
