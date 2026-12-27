#!/usr/bin/env python3
"""Collect AmneziaWG server params from a node's generated awg0.conf into local secrets."""
import base64, json, re, subprocess, sys
from pathlib import Path
from cryptography.hazmat.primitives.asymmetric.x25519 import X25519PrivateKey
from cryptography.hazmat.primitives import serialization

ROOT = Path.home() / ".config/avari/launch"
SECRETS = ROOT / "secrets.json"
CATALOG = json.loads(Path(__file__).with_name("catalog.json").read_text())
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from local_nodes import node_ip
KEYS = ["Jc","Jmin","Jmax","S1","S2","S3","S4","H1","H2","H3","H4","I1","I2","I3","I4","I5","HeaderProtectionKey","ContentPaddingAddition"]

def main():
    if len(sys.argv) < 2:
        raise SystemExit("usage: collect_awg.py <node>")
    node = sys.argv[1]
    if node not in CATALOG:
        raise SystemExit(f"unknown node {node!r}")
    ip = node_ip(node)
    out = subprocess.run(["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", f"root@{ip}",
                          "cat /etc/amnezia/amneziawg/awg0.conf"], capture_output=True, text=True, check=True).stdout
    section = None; vals = {}
    for line in out.splitlines():
        s = line.strip()
        if s.startswith("["):
            section = s.strip("[]"); continue
        if section == "Interface" and "=" in s:
            k, v = [x.strip() for x in s.split("=", 1)]
            vals[k] = v
    priv_b64 = vals.get("PrivateKey")
    if not priv_b64:
        raise SystemExit(f"{node}: PrivateKey not found in awg0.conf")
    raw = base64.b64decode(priv_b64)
    pub = X25519PrivateKey.from_private_bytes(raw).public_key().public_bytes(
        serialization.Encoding.Raw, serialization.PublicFormat.Raw)
    params = {"PrivateKey": priv_b64}
    for k in KEYS:
        if k in vals:
            params[k] = vals[k]
    data = json.loads(SECRETS.read_text())
    data["nodes"][node]["awg_params"] = params
    data["nodes"][node]["awg_server_public"] = base64.b64encode(pub).decode()
    SECRETS.write_text(json.dumps(data, indent=2) + "\n")
    print(f"collected awg params for {node}: keys={len(params)-1}")

if __name__ == "__main__":
    main()
