#!/usr/bin/env bash
# Roll back Avari Server Gate binary on a launch-cluster node to the latest backup.
# Usage: rollback.sh <node>
set -euo pipefail
ROOT="$(cd "$(dirname "$0")" && pwd)"
NODE="${1:?node}"
SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=12 -o StrictHostKeyChecking=accept-new)
ip="$(python3 - "$ROOT/catalog.json" "$NODE" <<'PY'
import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]]["ip"])
PY
)"
ssh "${SSH_OPTS[@]}" root@"$ip" 'set -euo pipefail
  last="$(ls -1 /usr/local/lib/avari-gate/backups/avari-server-gate.* 2>/dev/null | sort | tail -1 || true)"
  [ -n "$last" ] || { echo "no backup found" >&2; exit 1; }
  install -m 0755 "$last" /usr/local/bin/avari-server-gate
  systemctl restart avari-server-gate
  sleep 1
  systemctl is-active --quiet avari-server-gate
  echo "rolled back to $last: $(/usr/local/bin/avari-server-gate version 2>/dev/null | head -1)"'
