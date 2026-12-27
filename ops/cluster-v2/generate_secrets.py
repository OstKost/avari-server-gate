#!/usr/bin/env python3
"""Generate fresh Cluster v2 test credentials. Writes only outside the repository."""
import base64, hashlib, json, os, secrets, string, sys
from pathlib import Path
from cryptography.hazmat.primitives.asymmetric.x25519 import X25519PrivateKey
from cryptography.hazmat.primitives import serialization

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from local_nodes import node_ip

OUT = Path.home() / ".config/avari/cluster-v2/secrets.json"
NODES = {
    "moria": {"domain": "moria.avari.dev", "role": "entry"},
    "narsil": {"domain": "narsil.avari.dev", "role": "exit"},
    "bree": {"domain": "bree.avari.dev", "role": "exit"},
}

def password(n=32):
    alphabet = string.ascii_letters + string.digits
    return "".join(secrets.choice(alphabet) for _ in range(n))

def wg_keypair():
    raw = bytearray(secrets.token_bytes(32))
    raw[0] &= 248; raw[31] &= 127; raw[31] |= 64
    priv = bytes(raw)
    pub = X25519PrivateKey.from_private_bytes(priv).public_key().public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)
    return {"private": base64.b64encode(priv).decode(), "public": base64.b64encode(pub).decode()}

def reality_keypair():
    raw = bytearray(secrets.token_bytes(32))
    raw[0] &= 248; raw[31] &= 127; raw[31] |= 64
    priv = bytes(raw)
    pub = X25519PrivateKey.from_private_bytes(priv).public_key().public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)
    b64u = lambda b: base64.urlsafe_b64encode(b).decode().rstrip("=")
    return {"private": b64u(priv), "public": b64u(pub)}

def main():
    if OUT.exists():
        print(f"refusing to overwrite existing {OUT}", file=sys.stderr)
        sys.exit(1)
    data = {"cluster": "cluster-v2", "generated_at": __import__("datetime").datetime.now().astimezone().isoformat(), "nodes": {}}
    for name, node in NODES.items():
        data["nodes"][name] = {
            **node,
            "ip": node_ip(name),
            "ports": {"mieru_direct": 28443, "hy2_direct": 8443, "hy2_service": 8461, "mieru_service": 28621, "awg_direct": 51820, "awg_service": 51821, "vless_direct": 443},
            "direct": {
                "mieru_user": f"{name}-direct",
                "mieru_password": password(),
                "hy2_password": password(),
                "awg": {"client_ip": "10.66.66.11", **wg_keypair()},
                "vless_uuid": __import__("uuid").uuid4().__str__(),
            },
            "reality": {"sni": "www.microsoft.com", "dest": "www.microsoft.com:443", "flow": "xtls-rprx-vision", "fingerprint": "chrome", "short_id": secrets.token_hex(8), **reality_keypair()},
            "service": {"mieru_user": "svc-moria", "mieru_password": password(), "hy2_password": password()},
        }
    # AWG service interfaces: exit awg1 server key, entry upstream client key.
    for exit_name, idx, client_ip in (("narsil", 1, "10.66.66.21"), ("bree", 2, "10.66.66.31")):
        server = wg_keypair()
        client = wg_keypair()
        data["nodes"][exit_name]["awg_service"] = {
            "interface": "awg1", "port": 51821, "address": f"10.67.{idx}.1/30", "peer_ip": f"10.67.{idx}.2", **server,
        }
        data["nodes"]["moria"].setdefault("awg_upstream", {})[exit_name] = {
            "interface": f"awg-{exit_name}", "port": 51821, "address": f"10.67.{idx}.2/30", "peer_ip": f"10.67.{idx}.1", "client_ip": client_ip,
            "table": 2100 + idx, "exit_idx": idx, **client,
        }
    # Cascade listeners and credentials on entry, plus egress credentials to exits.
    data["nodes"]["moria"]["cascade"] = {
        "mieru": {
            "narsil": {"port": 28501, "user": "casc-narsil", "password": password(), "tun": "cv2mn", "tun_ip": "172.30.1.1/30", "table": 2211, "uid": 9101},
            "bree":   {"port": 28502, "user": "casc-bree",   "password": password(), "tun": "cv2mb", "tun_ip": "172.30.2.1/30", "table": 2212, "uid": 9102},
        },
        "hy2": {
            "narsil": {"port": 8451, "password": password(), "tun": "cv2hn", "tun_ip": "172.30.3.1/30", "table": 2221, "uid": 9201},
            "bree":   {"port": 8452, "password": password(), "tun": "cv2hb", "tun_ip": "172.30.4.1/30", "table": 2222, "uid": 9202},
        },
    }
    OUT.parent.mkdir(parents=True, exist_ok=True)
    fd = os.open(OUT, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as f:
        json.dump(data, f, indent=2)
        f.write("\n")
    print(f"wrote {OUT} (0600)")

if __name__ == "__main__":
    main()
