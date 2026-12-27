#!/usr/bin/env bash
# Independent deployment controller for the Avari launch cluster.
# Usage: deploy.sh <base|awg|render|finalize|all|status> <node|all>
set -euo pipefail
ROOT="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$ROOT/../.." && pwd)"
LOCAL_ROOT="${HOME}/.config/avari/launch"
SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=12 -o StrictHostKeyChecking=accept-new)

field() { python3 - "$ROOT/catalog.json" "$1" "$2" <<'PY'
import json,sys
cat=json.load(open(sys.argv[1])); m=cat[sys.argv[2]]
print(m.get(sys.argv[3], ""))
PY
}

node_ip() { python3 "$ROOT/../local_nodes.py" "$1"; }

nodes() {
  if [ "$1" = "all" ]; then python3 - "$ROOT/catalog.json" <<'PY'
import json,sys
print(" ".join(json.load(open(sys.argv[1])).keys()))
PY
  else echo "$1"; fi
}

upload_base() {
  local n=$1 ip=$2 role=$3 cascade=$4 sb=$5
  ssh "${SSH_OPTS[@]}" root@"$ip" 'mkdir -p /root/avari-deploy'
  scp -q "${SSH_OPTS[@]}" "$ROOT/bootstrap_base.sh" "$ROOT/assets/avari-server-gate" root@"$ip":/root/avari-deploy/
  if [ "$sb" = "1" ]; then
    scp -q "${SSH_OPTS[@]}" "$ROOT/assets/sing-box-linux-amd64" root@"$ip":/root/avari-deploy/
  fi
  local slug; slug="$(field "$n" slug)"
  scp -q "${SSH_OPTS[@]}" "$ROOT/node-site/preview/$slug/index.html" root@"$ip":/root/avari-deploy/node-site-index.html
  scp -q "${SSH_OPTS[@]}" "$ROOT/setup_https_stub.sh" root@"$ip":/root/avari-deploy/
  scp -q "${SSH_OPTS[@]}" "$ROOT/apply_node.sh" root@"$ip":/root/avari-deploy/
}

cmd_base() {
  local n=$1
  local ip role cascade sb; ip="$(node_ip "$n")"; role="$(field "$n" role)"
  cascade="$(field "$n" cascade_exit)"; [ "$cascade" = "True" ] && cascade=1 || cascade=0
  [ "$role" = "entry" ] && sb=1 || sb=0
  echo "[$n] base bootstrap on $ip"
  upload_base "$n" "$ip" "$role" "$cascade" "$sb"
  ssh "${SSH_OPTS[@]}" root@"$ip" "bash /root/avari-deploy/bootstrap_base.sh $role $cascade $sb"
  echo "[$n] base done"
}

cmd_awg() {
  local n=$1 ip; ip="$(node_ip "$n")"
  echo "[$n] uploading AmneziaWG installer"
  scp -q "${SSH_OPTS[@]}" "$REPO/packaging/scripts/install_amneziawg.sh" root@"$ip":/root/install_amneziawg.sh
  ssh "${SSH_OPTS[@]}" root@"$ip" 'chmod +x /root/install_amneziawg.sh'
  echo "[$n] run on node (may reboot; rerun until complete):"
  echo "  ssh root@$ip 'bash /root/install_amneziawg.sh --yes --no-tweaks --protocol=3.1 --preset=mobile --port=51820 --subnet=10.66.66.0/24 --route-all'"
  ssh "${SSH_OPTS[@]}" root@"$ip" 'bash /root/install_amneziawg.sh --yes --no-tweaks --protocol=3.1 --preset=mobile --port=51820 --subnet=10.66.66.0/24 --route-all' || {
    echo "[$n] installer interrupted (likely reboot); rerun deploy.sh awg $n after SSH returns or resume manually"; return 1; }
  python3 "$ROOT/collect_awg.py" "$n"
}

cmd_render() {
  python3 "$ROOT/render_configs.py" --root "$LOCAL_ROOT" "$@"
  python3 "$ROOT/generate_profiles.py"
}

cmd_finalize() {
  local n=$1 ip role cascade domain name
  ip="$(node_ip "$n")"; role="$(field "$n" role)"; cascade="$(field "$n" cascade_exit)"; [ "$cascade" = "True" ] && cascade=1 || cascade=0
  domain="$(field "$n" domain)"; name="$(field "$n" node_name)"
  echo "[$n] applying rendered rootfs to $ip"
  ssh "${SSH_OPTS[@]}" root@"$ip" 'mkdir -p /root/avari-deploy'
  scp -q "${SSH_OPTS[@]}" "$ROOT/setup_https_stub.sh" "$ROOT/apply_node.sh" root@"$ip":/root/avari-deploy/
  local slug; slug="$(field "$n" slug)"
  scp -q "${SSH_OPTS[@]}" "$ROOT/node-site/preview/$slug/index.html" root@"$ip":/root/avari-deploy/node-site-index.html
  COPYFILE_DISABLE=1 tar -C "$LOCAL_ROOT/render/$n/rootfs" --uid 0 --gid 0 -cf - . | ssh "${SSH_OPTS[@]}" root@"$ip" 'tar -C / -xf -'
  ssh "${SSH_OPTS[@]}" root@"$ip" "bash /root/avari-deploy/apply_node.sh '$role' '$cascade' '$n' '$domain' '$name'"
  echo "[$n] finalized"
}

cmd_status() {
  local n=$1 ip; ip="$(node_ip "$n")"
  echo "== $n ($ip)"
  ssh "${SSH_OPTS[@]}" root@"$ip" 'hostname; uname -r; systemctl is-active avari-server-gate mita avari-hysteria-direct 2>/dev/null | paste -sd" " -; ss -tulpnH | awk "{print \$5}" | grep -E ":(443|28443|8443|51820|28500|8450|28621|8461|51821)$" | sort -u | paste -sd" " -' || echo "unreachable"
}

mode="${1:?usage: deploy.sh <base|awg|render|finalize|all|status> <node|all>}"
target="${2:-}"
case "$mode" in
  render) cmd_render ;;
  base|awg|finalize|all|status)
    [ -n "$target" ] || { echo "node or all required"; exit 1; }
    for n in $(nodes "$target"); do
      case "$mode" in
        base) cmd_base "$n" ;;
        awg) cmd_awg "$n" ;;
        finalize) cmd_finalize "$n" ;;
        all) cmd_base "$n"; cmd_awg "$n"; cmd_render "$n"; cmd_finalize "$n" ;;
        status) cmd_status "$n" ;;
      esac
    done ;;
  *) echo "unknown mode $mode"; exit 1 ;;
esac
