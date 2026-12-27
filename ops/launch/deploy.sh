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

remote_stage() {
  local stage
  stage="$(ssh "${SSH_OPTS[@]}" root@"$1" 'umask 077; mktemp -d /root/.avari-deploy.XXXXXXXX')"
  [[ "$stage" =~ ^/root/\.avari-deploy\.[A-Za-z0-9]+$ ]] || return 1
  echo "$stage"
}

cleanup_stage() {
  ssh "${SSH_OPTS[@]}" root@"$1" "rm -rf -- $2" || true
}

cmd_base() (
  local n=$1 ip role cascade sb stage
  ip="$(node_ip "$n")"
  role="$(field "$n" role)"
  cascade="$(field "$n" cascade_exit)"
  [ "$cascade" = True ] && cascade=1 || cascade=0
  [ "$role" = entry ] && sb=1 || sb=0
  stage="$(remote_stage "$ip")"
  trap 'cleanup_stage "$ip" "$stage"' EXIT
  local assets=("$ROOT/assets/avari-server-gate")
  if [ "$sb" = 1 ]; then assets+=("$ROOT/assets/sing-box-linux-amd64"); fi
  scp -q "${SSH_OPTS[@]}" "$ROOT/bootstrap_base.sh" "${assets[@]}" root@"$ip":"$stage/"
  run_locked "$ip" "$INSTALL_GUARD"$'\n'"install -d -m 0700 /root/avari-deploy
    install -m 0700 $stage/avari-server-gate /root/avari-deploy/
    if [ $sb = 1 ]; then install -m 0700 $stage/sing-box-linux-amd64 /root/avari-deploy/; fi
    bash $stage/bootstrap_base.sh $role $cascade $sb"
  echo "[$n] base done"
)

cmd_awg() (
  local n=$1 ip stage
  [ "$LOCAL_ROOT" = "$HOME/.config/avari/launch" ] || {
    echo "AWG collection requires the default launch root" >&2; return 1; }
  ip="$(node_ip "$n")"
  stage="$(remote_stage "$ip")"
  trap 'cleanup_stage "$ip" "$stage"' EXIT
  scp -q "${SSH_OPTS[@]}" "$REPO/packaging/scripts/install_amneziawg.sh" root@"$ip":"$stage/"
  run_locked "$ip" "$INSTALL_GUARD"$'\n'"bash $stage/install_amneziawg.sh $INSTALLER_FLAGS" || {
    echo "[$n] AWG install did not complete; check the node before retrying" >&2; return 1; }
  python3 "$ROOT/collect_awg.py" "$n"
)

bundle_args() {
  local n=$1 cascade
  cascade="$(field "$n" cascade_exit)"
  [ "$cascade" = True ] && cascade=1 || cascade=0
  BUNDLE_ARGS=("$CREDENTIAL_MODE" "$(field "$n" role)" "$cascade" "$n" "$(field "$n" domain)")
}

profiles_mode() {
  python3 - "$LOCAL_ROOT/profiles-manifest.json" "$CREDENTIAL_MODE" <<'PY'
import json, sys
from pathlib import Path
path = Path(sys.argv[1])
if not path.exists():
    sys.exit(0)
try:
    mode = json.loads(path.read_text()).get("credential_mode")
except (OSError, ValueError, AttributeError):
    print("profiles manifest is unreadable; rerun deploy.sh render", file=sys.stderr)
    sys.exit(1)
if mode != sys.argv[2]:
    print("profiles manifest credential_mode does not match the requested mode; rerun deploy.sh render", file=sys.stderr)
    sys.exit(1)
PY
}

cmd_render() {
  local n
  python3 "$ROOT/render_configs.py" --root "$LOCAL_ROOT" --mode "$CREDENTIAL_MODE" "$@"
  python3 "$ROOT/generate_profiles.py" --root "$LOCAL_ROOT" --mode "$CREDENTIAL_MODE"
  profiles_mode
  for n in "$@"; do
    bundle_args "$n"
    python3 "$ROOT/deploy_bundle.py" record "$LOCAL_ROOT/render/$n" "${BUNDLE_ARGS[@]}"
  done
}

cmd_finalize() (
  local n=$1 ip slug stage archive
  bundle_args "$n"
  profiles_mode
  archive="$(mktemp)"
  trap 'rm -f -- "$archive"' EXIT
  python3 "$ROOT/deploy_bundle.py" pack "$LOCAL_ROOT/render/$n" "${BUNDLE_ARGS[@]}" > "$archive"
  ip="$(node_ip "$n")"
  slug="$(field "$n" slug)"
  stage="$(remote_stage "$ip")"
  trap 'rm -f -- "$archive"; cleanup_stage "$ip" "$stage"' EXIT
  scp -q "${SSH_OPTS[@]}" "$ROOT/setup_https_stub.sh" "$ROOT/apply_node.sh" \
    "$ROOT/deploy_bundle.py" "$ROOT/deploy_node.py" root@"$ip":"$stage/"
  scp -q "${SSH_OPTS[@]}" "$ROOT/node-site/preview/$slug/index.html" root@"$ip":"$stage/node-site-index.html"
  scp -q "${SSH_OPTS[@]}" "$archive" root@"$ip":"$stage/rootfs.tar"
  ssh "${SSH_OPTS[@]}" root@"$ip" "flock -n -E 75 /run/avari-launch-deploy.lock python3 -B $stage/deploy_node.py $stage ${BUNDLE_ARGS[*]}" || {
    local rc=$?
    [ "$rc" != 75 ] || echo "[$n] another deployment holds the node lock" >&2
    return "$rc"
  }
)

# This guard also works before the base step installs Python.
INSTALL_GUARD='
  set -e
  shopt -s nullglob
  traces=(/var/lib/avari-launch/node.json /var/lib/avari-launch/transaction
          /etc/systemd/system/avari-server-gate.service.d/node-domain.conf
          /etc/avari-server-gate/breakglass.json /etc/avari-cascade/hysteria/direct.yaml
          /etc/amnezia/amneziawg/.gate-awg-* /etc/amnezia/amneziawg/clients/*.conf
          /root/awg/*.conf /root/awg/clients/*.conf)
  for trace in "${traces[@]}"; do
    if [[ -e "$trace" || -L "$trace" ]]; then
      echo "configured node or issued profiles detected; use finalize for updates" >&2
      exit 74
    fi
  done
  if [[ -e /var/lib/avari-server-gate/credentials.json || -L /var/lib/avari-server-gate/credentials.json ]]; then
    python3 -c "import json,sys; s=json.load(open(sys.argv[1]))[\"state\"]; sys.exit(bool(s[\"credentials\"] or s[\"operations\"]))" \
      /var/lib/avari-server-gate/credentials.json || { echo "existing or unreadable Gate credentials" >&2; exit 74; }
  fi
  if [[ -f /etc/amnezia/amneziawg/awg0.conf ]]; then
    if grep -qiE "^[[:space:]]*\[Peer\]" /etc/amnezia/amneziawg/awg0.conf; then
      echo "AWG profiles detected; use finalize for updates" >&2
      exit 74
    fi
  elif [[ -e /sys/class/net/awg0 || -L /etc/amnezia/amneziawg/awg0.conf ]]; then
    echo "awg0.conf missing or unsafe; recover AWG state before applying" >&2
    exit 74
  fi'
INSTALLER_FLAGS='--yes --no-tweaks --protocol=3.1 --preset=mobile --port=51820 --subnet=10.66.66.0/24 --route-all'
run_locked() {
  local ip=$1 script=$2 quoted
  printf -v quoted '%q' "$script"
  ssh "${SSH_OPTS[@]}" root@"$ip" "flock -n -E 75 /run/avari-launch-deploy.lock bash -c $quoted"
}

cmd_all() {
  local n=$1 ip rc=0
  ip="$(node_ip "$n")"
  run_locked "$ip" "$INSTALL_GUARD" || rc=$?
  case "$rc" in
    0)
      [ "$LOCAL_ROOT" = "$HOME/.config/avari/launch" ] || {
        echo "initial all requires the default launch root" >&2; return 1; }
      cmd_base "$n"; cmd_awg "$n" ;;
    74)
      # Configured nodes use the existing AWG identity and prepared bundle.
      # Finalize validates recovery and migration requirements before writing.
      cmd_finalize "$n"
      return ;;
    *) return "$rc" ;;
  esac
  cmd_render "$n"
  cmd_finalize "$n"
}

cmd_status() {
  local n=$1 ip; ip="$(node_ip "$n")"
  echo "== $n ($ip)"
  ssh "${SSH_OPTS[@]}" root@"$ip" 'hostname; uname -r; systemctl is-active avari-server-gate mita avari-hysteria-direct 2>/dev/null | paste -sd" " -; ss -tulpnH | awk "{print \$5}" | grep -E ":(443|28443|8443|51820|28500|8450|28621|8461|51821)$" | sort -u | paste -sd" " -' || echo "unreachable"
}

action="${1:?usage: deploy.sh <base|awg|render|finalize|all|status> [node|all] [--mode managed|legacy] [--root DIR]}"
shift
CREDENTIAL_MODE="${AVARI_LAUNCH_CREDENTIAL_MODE:-managed}"
target=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --mode) CREDENTIAL_MODE="${2:?credential mode required}"; shift ;;
    --root) LOCAL_ROOT="${2:?launch config root required}"; shift ;;
    --*) echo "unknown option $1" >&2; exit 1 ;;
    *) [ -z "$target" ] || { echo "only one target is accepted" >&2; exit 1; }; target="$1" ;;
  esac
  shift
done
case "$CREDENTIAL_MODE" in managed|legacy) ;; *) echo "invalid credential mode" >&2; exit 1 ;; esac
case "$action" in
  render)
    if [ -z "$target" ] || [ "$target" = all ]; then
      # Preserve the renderer's default of skipping nodes with no collected params.
      rendered="$(python3 -c 'import json,sys; s=json.load(open(sys.argv[1])); print(" ".join(n for n,v in s["nodes"].items() if "awg_params" in v))' "$LOCAL_ROOT/secrets.json")"
    else
      rendered="$target"
    fi
    [ -n "$rendered" ] || { echo "no nodes with collected AWG parameters" >&2; exit 1; }
    for n in $rendered; do field "$n" role >/dev/null; done
    cmd_render $rendered
    ;;
  base|awg|finalize|all|status)
    [ -n "$target" ] || { echo "node or all required"; exit 1; }
    for n in $(nodes "$target"); do
      field "$n" role >/dev/null
      "cmd_$action" "$n"
    done ;;
  *) echo "unknown command $action" >&2; exit 1 ;;
esac
