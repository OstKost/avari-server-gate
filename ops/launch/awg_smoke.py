#!/usr/bin/env python3
"""Check one managed AWG route using a short-lived peer and isolated Linux client.

Usage: python3 ops/launch/awg_smoke.py mirkwood cascade
Requires host keys already pinned by IP on operator workstation.
"""
import argparse
import ipaddress
import json
from pathlib import Path
import shlex
import signal
import subprocess
import sys
import time
import uuid

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from local_nodes import node_ip

SSH = ["ssh", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes", "-oUpdateHostKeys=no",
       "-oConnectTimeout=10", "-oForwardAgent=no", "-oClearAllForwardings=yes",
       "-oLogLevel=ERROR", "-oControlPath=none"]
CATALOG = json.loads(Path(__file__).with_name("catalog.json").read_text())


def address(node):
    return str(ipaddress.IPv4Address(node_ip(node)))


def remote(node, command, payload=b""):
    ssh = SSH.copy()
    if node == "mirkwood":
        # Explicit ProxyCommand keeps strict host checking on the jump itself.
        ssh.append("-oProxyCommand=" + shlex.join(SSH + ["-W", "%h:%p", "root@" + address("moria")]))
    result = subprocess.run(ssh + ["root@" + address(node), command],
                            input=payload, capture_output=True, timeout=60, check=True)
    return result.stdout


GATE = """
import http.client,json,sys
from pathlib import Path
path, body = json.load(sys.stdin)
client = http.client.HTTPConnection('127.0.0.1',9081, timeout=20)
headers = {'Authorization':'Bearer '+Path('/etc/avari-server-gate/token').read_text().strip(),
           'Content-Type':'application/json'}
client.request('POST' if body is not None else 'GET', '/v1/'+path,
               None if body is None else json.dumps(body), headers)
response = client.getresponse()
if response.status not in (200,201):
    sys.exit(1)
sys.stdout.buffer.write(response.read())
"""


def gate(node, path, body=None):
    return json.loads(remote(node, "python3 -c " + shlex.quote(GATE),
                             json.dumps([path, body]).encode()))


CLIENT = r'''
set -Eeuo pipefail
stage=setup
trap 'printf "AWG_SMOKE_STAGE=%s\n" "$stage" >&2' ERR
umask 077
dir=$(mktemp -d /run/avari-test.XXXXXXXX)
dev="at${dir##*.}"
ns="awg-test-$dev"
made_ns=0
made_dev=0
cleanup(){
    status=$?
    trap - EXIT
    set +e
    if (( made_ns )); then
        ip netns del "$ns" || status=1
    fi
    if (( made_dev )); then ip link del "$dev" || status=1; fi
    rm -rf "$dir"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 1' HUP TERM INT
cat > "$dir/$dev.conf"
ip4=$(awk '$1=="Address"{print $3}' "$dir/$dev.conf")
mtu=$(awk '$1=="MTU"{print $3}' "$dir/$dev.conf")
stage=strip
awg-quick strip "$dir/$dev.conf" > "$dir/stripped"
stage=namespace
ip netns add "$ns"
made_ns=1
ip link add "$dev" type amneziawg
made_dev=1
stage=configure
awg setconf "$dev" "$dir/stripped"
stage=namespace
ip link set "$dev" netns "$ns"
made_dev=0
ip -n "$ns" link set lo up
ip -n "$ns" addr add "$ip4" dev "$dev"
ip -n "$ns" link set "$dev" mtu "$mtu" up
ip -n "$ns" route add default dev "$dev"
# Resolve the test service from outside the isolated IPv4-only namespace.
stage=dns
host=$(getent ahostsv4 api4.ipify.org | awk 'NR==1{print $1}')
stage=egress
rc=0
ip netns exec "$ns" curl -q --noproxy '*' -4fsS --max-time 12 \
    --resolve "api4.ipify.org:443:$host" https://api4.ipify.org || rc=$?
stage=handshake
ip netns exec "$ns" awg show "$dev" latest-handshakes | awk '$2>0{ok=1} END{exit !ok}'
if (( rc )); then
    printf "AWG_SMOKE_STAGE=egress\n" >&2
    exit "$rc"
fi
'''


def interrupted(*_):
    raise InterruptedError()


def smoke(node, route, client, baseline=False):
    stage = "preflight"
    credential = str(uuid.uuid4())
    path = "credentials/" + credential
    revoke = dict(operation_id=str(uuid.uuid4()), expected_revision=1, reason="AWG smoke cleanup")
    try:
        remote(client, "command -v awg awg-quick ip curl getent >/dev/null")
        exit_node = node
        if route == "cascade":
            exit_node = gate(node, "cascades/awg")["active_exit"]
            if not CATALOG[exit_node]["cascade_exit"]:
                raise ValueError()
        expected = address(exit_node)
        stage = "create"
        print(f"{node} {route} temporary credential_id={credential}", flush=True)
        try:
            gate(node, "credentials", dict(credential_id=credential, operation_id=str(uuid.uuid4()),
                 protocol="awg", route=route, label="awg-smoke", spec={}))
            stage = "export"
            profile = gate(node, path + "/secret", {"format": "awg_conf"})["payload"]
            allowed = [x for x in profile.splitlines() if x.startswith("AllowedIPs")]
            if allowed != ["AllowedIPs = 0.0.0.0/0, ::/0"] and not (
                baseline and allowed == ["AllowedIPs = 0.0.0.0/0"]
            ):
                raise ValueError()
            stage = "client SSH or setup"
            try:
                public = remote(client, "bash -c " + shlex.quote(CLIENT), profile.encode())
            except subprocess.CalledProcessError as err:
                stages = (err.stderr or b"").splitlines()
                for step in ("setup", "strip", "namespace", "configure", "dns", "handshake", "egress"):
                    if f"AWG_SMOKE_STAGE={step}".encode() in stages:
                        stage = "client " + step
                raise
            stage = "egress"
            if public.strip() != expected.encode():
                raise ValueError()
        finally:
            for sig in (signal.SIGTERM, signal.SIGHUP, signal.SIGINT):
                signal.signal(sig, signal.SIG_IGN)
            for attempt in range(3):
                try:
                    gate(node, path + "/revoke", revoke)
                    if gate(node, path)["state"] == "revoked":
                        break
                except Exception:
                    time.sleep(2)
            else:
                print(f"ALERT cleanup unconfirmed for {credential}", file=sys.stderr)
                raise RuntimeError("cleanup failed")
        print(f"OK {node} {route} via {exit_node}, peer revoked")
        return 0
    except Exception:
        print(f"FAIL {node} {route} at {stage}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("node", choices=CATALOG)
    parser.add_argument("route", choices=("direct", "cascade"))
    parser.add_argument("--client", choices=["moria", *CATALOG], default="moria")
    parser.add_argument("--baseline", action="store_true", help="accept legacy IPv4-only exports")
    args = parser.parse_args()
    if args.route == "cascade" and CATALOG[args.node]["role"] != "entry":
        parser.error("cascade requires Entry")
    if args.node == args.client:
        parser.error("client and server must differ")
    for sig in (signal.SIGTERM, signal.SIGHUP, signal.SIGINT):
        signal.signal(sig, interrupted)
    sys.exit(smoke(args.node, args.route, args.client, args.baseline))
