#!/usr/bin/env python3
"""Generate portable launch profiles outside the repository."""
import argparse
import fcntl
import hashlib
import json
import os
import shutil
import sys
import tempfile
import urllib.parse
from pathlib import Path

from target_cascade import primary_entry, target_cascade

CATALOG = Path(__file__).with_name("catalog.json")
MODES = ("managed", "legacy")
AWG_KEYS = (
    "Jc", "Jmin", "Jmax", "S1", "S2", "S3", "S4", "H1", "H2", "H3", "H4",
    "I1", "I2", "I3", "I4", "I5", "HeaderProtectionKey", "ContentPaddingAddition",
)
AWG_TUNING_DEFAULTS = {"client_mtu": 1280, "upstream_mtu": 1400, "mss": 1100}
AWG_MTU_RANGE = (1280, 1500)
AWG_MSS_RANGE = (536, 65535)


def validate_awg_tuning(raw, node):
    if raw is None:
        raw = {}
    if not isinstance(raw, dict):
        raise ValueError(f"{node}: awg_tuning must be an object")
    unknown = sorted(set(raw) - set(AWG_TUNING_DEFAULTS))
    if unknown:
        raise ValueError(f"{node}: unsupported awg_tuning field {unknown[0]}")
    tuning = dict(AWG_TUNING_DEFAULTS)
    for field in ("client_mtu", "upstream_mtu"):
        if field not in raw:
            continue
        value = raw[field]
        if isinstance(value, bool) or not isinstance(value, int):
            raise ValueError(f"{node}: awg_tuning.{field} must be an integer")
        low, high = AWG_MTU_RANGE
        if not low <= value <= high:
            raise ValueError(f"{node}: awg_tuning.{field} must be between {low} and {high}")
        tuning[field] = value
    if "mss" in raw:
        value = raw["mss"]
        if value == "pmtu":
            tuning["mss"] = value
        elif isinstance(value, bool) or not isinstance(value, int):
            raise ValueError(f'{node}: awg_tuning.mss must be an integer or "pmtu"')
        else:
            low, high = AWG_MSS_RANGE
            if not low <= value <= high:
                raise ValueError(f"{node}: awg_tuning.mss must be between {low} and {high} or \"pmtu\"")
            tuning["mss"] = value
    return tuning


def mkdir_private(path):
    if not path.is_dir():
        mkdir_private(path.parent)
        path.mkdir(mode=0o700)


def write_private(path, content):
    mkdir_private(path.parent)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as file:
        os.fchmod(file.fileno(), 0o600)
        file.write(content)


def export_profile(out, relative, content, details, protocol, import_format, endpoint):
    path = out / relative
    write_private(path, content)
    return {
        **details,
        "id": path.stem,
        "protocol": protocol,
        "file": relative,
        "import": import_format,
        "endpoint": endpoint,
        "sha256": hashlib.sha256(path.read_bytes()).hexdigest(),
    }


def export_proxies(out, sub, details, domain, mieru, hy2):
    route = details["path"]
    node = details["node"]
    profile = json.dumps({
        "server": domain,
        "server_port": mieru["port"],
        "transport": "TCP",
        "username": mieru["user"],
        "password": mieru["password"],
    }, indent=2) + "\n"
    endpoint = f"{domain}:{hy2['port']}"
    hy2_name = f"{sub}/hy2-{route}-{node}"
    password = urllib.parse.quote(hy2["password"], safe="")
    uri = f"hy2://{password}@{endpoint}/?sni={domain}#Hy2%20{route}%20{node}\n"
    write_private(out / f"{hy2_name}.yaml", (
        f"server: {endpoint}\nauth: {hy2['password']}\ntls:\n"
        f"  sni: {domain}\n  insecure: false\n"
    ))
    return [
        export_profile(
            out, f"{sub}/mieru-{route}-{node}.json", profile, details,
            "mieru", "JSON profile", f"{domain}:{mieru['port']}",
        ),
        export_profile(out, f"{hy2_name}.uri", uri, details, "hysteria2", "hy2:// URI", endpoint),
    ]


def export_awg(out, sub, details, node, credential):
    params = node["awg_params"]
    tuning = validate_awg_tuning(node.get("awg_tuning"), details["node"])
    awg_lines = "\n".join(f"{key} = {params[key]}" for key in AWG_KEYS if key in params)
    endpoint = f"{node['domain']}:{node['ports']['awg_direct']}"
    conf = f"""[Interface]
PrivateKey = {credential['private']}
Address = {credential['client_ip']}/32
DNS = 1.1.1.1
MTU = {tuning['client_mtu']}
{awg_lines}

[Peer]
PublicKey = {node['awg_server_public']}
PresharedKey = {credential['preshared']}
Endpoint = {endpoint}
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 25
"""
    route = "breakglass" if details["mode"] == "breakglass" else details["path"]
    relative = f"{sub}/awg-{route}-{details['node']}.conf"
    return export_profile(out, relative, conf, details, "amneziawg", "AmneziaWG .conf", endpoint)


def build_profiles(out, secrets, catalog, mode):
    entry = primary_entry(secrets)
    nodes = secrets["nodes"]
    profiles = []
    for name, node in nodes.items():
        if "awg_params" not in node or "awg_server_public" not in node:
            if name == entry:
                raise RuntimeError("Entry AWG parameters missing")
            print("skipping direct profiles for a node without AWG parameters from collect_awg.py",
                  file=sys.stderr)
            continue
        direct = node["direct"]
        ports = node["ports"]
        admin_only = bool(catalog[name].get("admin_only"))
        sub = "admin/mithlond" if admin_only else "direct"
        details = {
            "path": "direct", "mode": "direct", "node": name, "exit": name, "admin_only": admin_only,
        }
        profiles.extend(export_proxies(
            out, sub, details, node["domain"],
            {"port": ports["mieru_direct"], "user": direct["mieru_user"], "password": direct["mieru_password"]},
            {"port": ports["hy2_direct"], "password": direct["hy2_password"]},
        ))
        if mode == "managed":
            sub = "admin/breakglass"
            details = {**details, "mode": "breakglass", "admin_only": True}
        profiles.append(export_awg(out, sub, details, node, direct["awg"]))

    target = target_cascade(secrets, entry)
    details = {
        "path": "cascade", "mode": "target", "node": entry, "exit": "pool", "admin_only": False,
    }
    node = nodes[entry]
    profiles.extend(export_proxies(out, "cascade", details, node["domain"], target["mieru"], target["hy2"]))
    if mode == "legacy":
        profiles.append(export_awg(out, "cascade", details, node, target["awg"]))
    return profiles


def publish(root, stage):
    """Replace the profile tree, then commit it by replacing the manifest."""
    profiles = root / "profiles"
    staged_profiles = stage / "profiles"
    previous = stage / "previous-profiles"
    if os.path.lexists(profiles):
        os.replace(profiles, previous)
    try:
        os.replace(staged_profiles, profiles)
        os.replace(stage / "profiles-manifest.json", root / "profiles-manifest.json")
    except OSError:
        if not staged_profiles.exists():
            os.replace(profiles, staged_profiles)
        if os.path.lexists(previous):
            os.replace(previous, profiles)
        raise


def generate(root, mode):
    # Serialize writers for the same root without creating another output file.
    root_fd = os.open(root, os.O_RDONLY)
    try:
        fcntl.flock(root_fd, fcntl.LOCK_EX)
        secrets = json.loads((root / "secrets.json").read_text(encoding="utf-8"))
        catalog = json.loads(CATALOG.read_text(encoding="utf-8"))
        stage = Path(tempfile.mkdtemp(prefix=".profiles-", dir=root))
        published = False
        try:
            profiles = build_profiles(stage / "profiles", secrets, catalog, mode)
            manifest = {
                "cluster": "avari-launch",
                "generated_at": secrets["generated_at"],
                "credential_mode": mode,
                "profiles": profiles,
            }
            write_private(stage / "profiles-manifest.json", json.dumps(manifest, indent=2) + "\n")
            publish(root, stage)
            published = True
        finally:
            if published or not os.path.lexists(stage / "previous-profiles"):
                shutil.rmtree(stage, ignore_errors=True)
            else:
                print(f"previous profiles preserved in {stage.name}/previous-profiles", file=sys.stderr)
        return len(profiles)
    finally:
        os.close(root_fd)


def main(argv=None):
    parser = argparse.ArgumentParser(description="Generate Avari launch client profiles")
    parser.add_argument("--root", type=Path, default=Path.home() / ".config/avari/launch",
                        help="Launch config root (contains secrets.json)")
    parser.add_argument("--mode", metavar="{managed,legacy}",
                        default=os.environ.get("AVARI_LAUNCH_CREDENTIAL_MODE", "managed"),
                        help="managed: export AWG breakglass for admins; legacy: export static AWG clients")
    args = parser.parse_args(argv)
    if args.mode not in MODES:
        parser.error("--mode must be managed or legacy")
    try:
        count = generate(args.root, args.mode)
    except (OSError, ValueError, KeyError, TypeError, AttributeError, RuntimeError):
        # Input values and exception messages may contain credentials.
        print("profile generation failed; check the launch secrets, collected AWG parameters, and output permissions",
              file=sys.stderr)
        return 1
    print(f"generated {count} profiles ({args.mode})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
