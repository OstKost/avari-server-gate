#!/usr/bin/env python3
"""Generate fresh launch-cluster credentials outside the repository."""
import base64, json, os, secrets, string, sys, uuid
from datetime import datetime
from pathlib import Path
from cryptography.hazmat.primitives.asymmetric.x25519 import X25519PrivateKey
from cryptography.hazmat.primitives import serialization

ROOT = Path.home() / ".config/avari/launch"
OUT = ROOT / "secrets.json"

def password(n=32):
    alphabet = string.ascii_letters + string.digits
    return "".join(secrets.choice(alphabet) for _ in range(n))

def wg_keypair():
    raw = bytearray(secrets.token_bytes(32))
    raw[0] &= 248; raw[31] &= 127; raw[31] |= 64
    priv = bytes(raw)
    pub = X25519PrivateKey.from_private_bytes(priv).public_key().public_bytes(
        serialization.Encoding.Raw, serialization.PublicFormat.Raw)
    return {"private": base64.b64encode(priv).decode(), "public": base64.b64encode(pub).decode()}

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from local_nodes import node_ip

NODES = [
    ("mirkwood", "mirkwood.avari.dev", "entry"),
    ("rivendell", "rivendell.avari.dev", "exit"),
    ("bree", "bree.avari.dev", "exit"),
    ("isengard", "isengard.avari.dev", "exit"),
    ("narsil", "narsil.avari.dev", "exit"),
    ("angmar", "angmar.avari.dev", "exit"),
    ("mithlond", "mithlond.avari.dev", "exit"),
    ("entmoot", "entmoot.avari.dev", "exit"),
    ("dolguldur", "dolguldur.avari.dev", "exit"),
    ("fangorn", "fangorn.avari.dev", "exit"),
]
ENTRY = "mirkwood"
CASCADE_EXITS = ["bree", "isengard", "dolguldur", "fangorn"]

def main():
    if OUT.exists():
        print(f"refusing to overwrite existing {OUT}", file=sys.stderr)
        sys.exit(1)
    data = {"cluster": "avari-launch", "generated_at": datetime.now().astimezone().isoformat(), "nodes": {}}
    ports = {"mieru_direct": 28443, "hy2_direct": 8443, "awg_direct": 51820,
             "mieru_cascade": 28500, "hy2_cascade": 8450,
             "mieru_service": 28621, "hy2_service": 8461, "awg_service": 51821,
             "awg_cascade_table": 2199}
    for name, domain, role in NODES:
        ip = node_ip(name)
        n = {
            "name": name, "domain": domain, "ip": ip, "role": role,
            "primary": name == ENTRY,
            "ports": dict(ports),
            "direct": {
                "mieru_user": f"{name}-direct",
                "mieru_password": password(),
                "hy2_password": password(),
                "awg": {"client_ip": "10.66.66.11", **wg_keypair(),
                        "preshared": base64.b64encode(secrets.token_bytes(32)).decode()},
            },
        }
        if role == "exit":
            n["service"] = {
                "mieru_user": f"svc-{ENTRY}",
                "mieru_password": password(),
                "hy2_password": password(),
            }
        data["nodes"][name] = n

    # AWG service interfaces on cascade exits + upstream clients on entry.
    specs = [
        # exit, idx, tunnel svc addr, peer ip, upstream client ip, awg table,
        # mieru tun, mieru tun ip, mieru table, hy2 tun, hy2 tun ip, hy2 table
        ("bree", 1, "10.67.1.1/30", "10.67.1.2", "10.66.66.21", 2101,
         "avm-bree", "172.30.1.1/30", 2211, "avh-bree", "172.30.3.1/30", 2221),
        ("isengard", 2, "10.67.2.1/30", "10.67.2.2", "10.66.66.22", 2102,
         "avm-iseng", "172.30.2.1/30", 2212, "avh-iseng", "172.30.4.1/30", 2222),
        ("dolguldur", 3, "10.67.3.1/30", "10.67.3.2", "10.66.66.23", 2103,
         "avm-dolguldur", "172.30.5.1/30", 2213, "avh-dolguldur", "172.30.7.1/30", 2223),
        ("fangorn", 4, "10.67.4.1/30", "10.67.4.2", "10.66.66.24", 2104,
         "avm-fangorn", "172.30.6.1/30", 2214, "avh-fangorn", "172.30.8.1/30", 2224),
    ]
    for (ex, idx, svc_addr, entry_tunnel_ip, client_ip, table,
         mtun, mtun_ip, mtable, htun, htun_ip, htable) in specs:
        server = wg_keypair()
        client = wg_keypair()
        psk = base64.b64encode(secrets.token_bytes(32)).decode()
        data["nodes"][ex]["awg_service"] = {
            "interface": "awg1", "port": 51821,
            "address": svc_addr, "peer_ip": entry_tunnel_ip,
            **server, "preshared": psk,
        }
        data["nodes"][ENTRY].setdefault("awg_upstream", {})[ex] = {
            "interface": f"awg-{ex}", "port": 51821,
            "address": f"{entry_tunnel_ip}/30", "peer_ip": svc_addr.rsplit("/", 1)[0],
            "client_ip": client_ip, "table": table, "exit_idx": idx,
            **client, "preshared": psk,
        }
        data["nodes"][ENTRY].setdefault("cascade", {}).setdefault("mieru", {})[ex] = {
            "table": mtable, "tun": mtun, "tun_ip": mtun_ip}
        data["nodes"][ENTRY].setdefault("cascade", {}).setdefault("hy2", {})[ex] = {
            "table": htable, "tun": htun, "tun_ip": htun_ip}

    entry = data["nodes"][ENTRY]
    entry["target_cascade"] = {
        "mieru": {"port": 28500, "user": "casc-target", "password": password()},
        "hy2": {"port": 8450, "password": password()},
        "awg": {"client_ip": "10.66.66.200", "table": 2199,
                **wg_keypair(), "preshared": base64.b64encode(secrets.token_bytes(32)).decode()},
        "nft_table": "avari_cascade",
        "mieru_map": "cascade_marks_mieru",
        "hy2_map": "cascade_marks_hy2",
        "mieru_uid": 9100,
        "hy2_uid": 9200,
    }
    OUT.parent.mkdir(parents=True, exist_ok=True)
    fd = os.open(OUT, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as f:
        json.dump(data, f, indent=2)
        f.write("\n")
    print(f"wrote {OUT} (0600)")

if __name__ == "__main__":
    main()
