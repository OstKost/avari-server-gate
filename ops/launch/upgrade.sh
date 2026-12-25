#!/usr/bin/env bash
# Upgrade Avari Server Gate binary on a launch-cluster node with backup and health check.
# Usage: upgrade.sh <node> [binary]
set -euo pipefail
ROOT="$(cd "$(dirname "$0")" && pwd)"
NODE="${1:?node}"; BIN="${2:-$ROOT/assets/avari-server-gate}"
SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=12 -o StrictHostKeyChecking=accept-new)
ip="$(python3 - "$ROOT/catalog.json" "$NODE" <<'PY'
import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]]["ip"])
PY
)"
test -x "$BIN"
scp -q "${SSH_OPTS[@]}" "$BIN" root@"$ip":/root/avari-server-gate.new
ssh "${SSH_OPTS[@]}" root@"$ip" 'set -euo pipefail
  ts="$(date +%Y%m%d%H%M%S)"
  install -d -m 0755 /usr/local/lib/avari-gate/backups
  cp -p /usr/local/bin/avari-server-gate "/usr/local/lib/avari-gate/backups/avari-server-gate.$ts"
  install -m 0755 /root/avari-server-gate.new /usr/local/bin/avari-server-gate
  rm -f /root/avari-server-gate.new
  systemctl restart avari-server-gate
  sleep 1
  systemctl is-active --quiet avari-server-gate
  echo "upgraded: $(/usr/local/bin/avari-server-gate version 2>/dev/null | head -1)"'
