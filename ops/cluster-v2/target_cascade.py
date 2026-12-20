#!/usr/bin/env python3
"""Deterministic target single-entry cascade settings for Cluster v2.

All values are derived from the existing local secrets file or taken from an
optional explicit `target_cascade` section; nothing is written to the
repository and no new secret file is required for the lab host.
"""
import base64
import hashlib
import json

ENTRY = "moria"


def _seed(secrets):
    node = secrets["nodes"][ENTRY]
    material = {k: node.get(k) for k in ("direct", "awg_params", "awg_upstream", "cascade")}
    return json.dumps(material, sort_keys=True, separators=(",", ":")).encode()


def _derive(secrets, label, length=32):
    return hashlib.sha256(b"cluster-v2:target:" + label.encode() + b":" + _seed(secrets)).digest()[:length]


def _derive_password(secrets, label):
    return hashlib.sha256(b"cluster-v2:target-password:" + label.encode() + b":" + _seed(secrets)).hexdigest()[:32]


def _derive_wg_keypair(secrets, label):
    try:
        from cryptography.hazmat.primitives.asymmetric.x25519 import X25519PrivateKey
        from cryptography.hazmat.primitives import serialization
    except ImportError as exc:
        raise RuntimeError("cryptography is required to derive target AWG keys; add target_cascade.awg explicitly") from exc
    raw = bytearray(_derive(secrets, label, 32))
    raw[0] &= 248
    raw[31] &= 127
    raw[31] |= 64
    private = bytes(raw)
    public = X25519PrivateKey.from_private_bytes(private).public_key().public_bytes(
        serialization.Encoding.Raw, serialization.PublicFormat.Raw
    )
    return base64.b64encode(private).decode(), base64.b64encode(public).decode()


def _used_client_ips(node):
    used = {node["direct"]["awg"]["client_ip"]}
    for up in node.get("awg_upstream", {}).values():
        used.add(up["client_ip"])
    return used


def target_cascade(secrets):
    """Return consistent target settings for render_configs and generate_profiles."""
    node = secrets["nodes"][ENTRY]
    explicit = node.get("target_cascade", {})

    m_ex = explicit.get("mieru", {})
    mieru = {
        "port": int(m_ex.get("port", node.get("ports", {}).get("mieru_cascade", 28500))),
        "user": m_ex.get("user", "casc-target"),
        "password": m_ex.get("password") or _derive_password(secrets, "mieru"),
    }

    h_ex = explicit.get("hy2", {})
    hy2 = {
        "port": int(h_ex.get("port", node.get("ports", {}).get("hy2_cascade", 8450))),
        "password": h_ex.get("password") or _derive_password(secrets, "hy2"),
    }

    a_ex = explicit.get("awg", {})
    client_ip = a_ex.get("client_ip", "10.66.66.200")
    if client_ip in _used_client_ips(node):
        raise ValueError(f"target cascade AWG client_ip {client_ip} conflicts with an existing peer")
    private = a_ex.get("private")
    public = a_ex.get("public")
    if not private or not public:
        private, public = _derive_wg_keypair(secrets, "awg-client")
    awg = {
        "client_ip": client_ip,
        "private": private,
        "public": public,
        "preshared": a_ex.get("preshared") or base64.b64encode(_derive(secrets, "awg-preshared", 32)).decode(),
        "table": int(a_ex.get("table", node.get("ports", {}).get("awg_cascade_table", 2199))),
    }
    return {
        "mieru": mieru,
        "hy2": hy2,
        "awg": awg,
        "nft_table": explicit.get("nft_table", "avari_cascade"),
        "mieru_map": explicit.get("mieru_map", "cascade_marks_mieru"),
        "hy2_map": explicit.get("hy2_map", "cascade_marks_hy2"),
        "mieru_uid": int(explicit.get("mieru_uid", 9100)),
        "hy2_uid": int(explicit.get("hy2_uid", 9200)),
    }
