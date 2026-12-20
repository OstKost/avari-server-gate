#!/usr/bin/env python3
"""Verify cascade secret boundaries and isolation in rendered cluster-v2 data (no secrets printed)."""
import json
import os
import re
import stat
import sys
from pathlib import Path

ROOT = Path.home() / ".config/avari/cluster-v2"
CATALOG = json.loads(Path(__file__).with_name("catalog.json").read_text())
SECRETS = json.loads((ROOT / "secrets.json").read_text())

SECRET_KEYS = ("password", "private", "secret", "credential", "preshared", "token")


def secret_strings(secrets):
    values = set()
    for name, node in secrets["nodes"].items():
        for section in ("direct", "service", "awg_service"):
            block = node.get(section, {})
            if isinstance(block, dict):
                for value in block.values():
                    if isinstance(value, str) and len(value) >= 8:
                        values.add(value)
        reality = node.get("reality", {})
        if isinstance(reality, dict) and isinstance(reality.get("private"), str):
            values.add(reality["private"])
    return values


def contains_forbidden_key(value):
    if isinstance(value, dict):
        for key, item in value.items():
            low = key.lower()
            if any(word in low for word in SECRET_KEYS):
                return key
            found = contains_forbidden_key(item)
            if found:
                return found
    elif isinstance(value, list):
        for item in value:
            found = contains_forbidden_key(item)
            if found:
                return found
    return None


def verify(root, secrets, catalog):
    errors = []
    root = Path(root)
    entry = next((name for name, meta in catalog.items() if meta.get("role") == "entry"), None)
    if entry is None:
        return ["catalog has no entry node"]
    entry_node = secrets["nodes"][entry]
    entry_ip = entry_node["ip"]
    entry_domain = entry_node["domain"]
    exit_nodes = [name for name, meta in catalog.items() if meta.get("role") == "exit"]
    secret_values = secret_strings(secrets)
    profiles = root / "profiles"
    manifest_path = root / "profiles-manifest.json"
    if not manifest_path.exists():
        return ["profiles manifest missing"]
    manifest = json.loads(manifest_path.read_text())
    target_profiles = [p for p in manifest.get("profiles", []) if p.get("mode") == "target"]
    if sorted(p.get("protocol") for p in target_profiles) != ["amneziawg", "hysteria2", "mieru"]:
        errors.append("manifest must contain exactly 3 target profiles")
    for item in target_profiles:
        path = profiles / item["file"]
        if not path.exists():
            errors.append(f"missing target profile {item['file']}")
            continue
        text = path.read_text()
        for exit_name in exit_nodes:
            exit_node = secrets["nodes"][exit_name]
            for marker in (exit_node["domain"], exit_node["ip"]):
                if marker and marker in text:
                    errors.append(f"{item['file']}: contains exit endpoint {marker}")
        for value in secret_values:
            if value and value in text:
                errors.append(f"{item['file']}: contains forbidden service/direct secret")
                break
        if item["protocol"] == "mieru":
            data = json.loads(text)
            if data.get("server") != entry_domain:
                errors.append(f"{item['file']}: server is not entry domain")
        elif item["protocol"] == "hysteria2":
            host = text.strip().split("@", 1)[-1].split("/", 1)[0].rsplit(":", 1)[0]
            if host != entry_domain:
                errors.append(f"{item['file']}: host is not entry domain")
        elif item["protocol"] == "amneziawg":
            endpoints = [line.split("=", 1)[1].strip() for line in text.splitlines() if line.startswith("Endpoint")]
            if not endpoints or not endpoints[0].startswith(entry_domain + ":"):
                errors.append(f"{item['file']}: endpoint is not entry domain")

    actuator_path = root / "render" / entry / "rootfs/etc/avari-server-gate/cascade-actuator.json"
    if not actuator_path.exists():
        errors.append("entry actuator config missing")
    else:
        if stat.S_IMODE(actuator_path.stat().st_mode) != 0o600:
            errors.append("actuator config mode is not 0600")
        try:
            actuator = json.loads(actuator_path.read_text())
        except Exception:
            errors.append("actuator config is not valid JSON")
            actuator = {}
        bad_key = contains_forbidden_key(actuator)
        if bad_key:
            errors.append(f"actuator config contains forbidden key {bad_key}")
        actuator_text = actuator_path.read_text()
        for value in secret_values:
            if value and value in actuator_text:
                errors.append("actuator config contains secret value")
                break

    nft_path = root / "render" / entry / "rootfs/etc/cv2/cascade-nftables.conf"
    if not nft_path.exists():
        errors.append("entry cascade nftables config missing")
    else:
        nft = nft_path.read_text()
        if "meta mark 0 ct direction original drop" not in nft:
            errors.append("cascade nftables config lacks fail-closed drop")
        if "cascade_marks_mieru" not in nft or "cascade_marks_hy2" not in nft:
            errors.append("cascade nftables config lacks isolation maps")
        if "vmap" in nft:
            errors.append("cascade nftables config contains invalid verdict-map syntax")

    routing_path = root / "render" / entry / "rootfs/usr/local/sbin/cv2-routing-setup"
    if not routing_path.exists():
        errors.append("entry routing setup missing")
    else:
        routing = routing_path.read_text()
        for proto in ("mieru", "hy2"):
            for exit_name in exit_nodes:
                table = entry_node["cascade"][proto][exit_name]["table"]
                if f"unreachable default table {table}" not in routing:
                    errors.append(f"routing setup missing fail-closed table {table}")
        for exit_name in exit_nodes:
            table = entry_node["awg_upstream"][exit_name]["table"]
            if f"unreachable default table {table}" not in routing:
                errors.append(f"routing setup missing AWG fail-closed table {table}")
            if f"rule add fwmark 0x{table:x} lookup {table}" not in routing:
                errors.append(f"routing setup missing probe rule for AWG table {table}")

    # UFW isolation: exit service ports must only be reachable from Entry (and relay node).
    for node, meta in catalog.items():
        script = root / "render" / node / "rootfs/etc/cv2/ufw-cascade-setup.sh"
        if not script.exists():
            errors.append(f"{node}: UFW cascade setup missing")
            continue
        text = script.read_text()
        n = secrets["nodes"][node]
        if meta.get("role") == "exit":
            services = [n["ports"]["mieru_service"], n["ports"]["hy2_service"], n.get("ports", {}).get("awg_service")]
            for port in services:
                if not port:
                    continue
                pattern = re.compile(rf"^ufw allow (?:{port}/|.*to any port {port} ).*$", re.M)
                matches = pattern.findall(text)
                if not matches:
                    errors.append(f"{node}: UFW rule for service port {port} missing")
                for line in matches:
                    if "from " not in line:
                        errors.append(f"{node}: service port {port} exposed without source restriction")
            for port in (n["ports"]["mieru_direct"], n["ports"]["hy2_direct"], n["ports"]["awg_direct"]):
                if f"{port}/" not in text:
                    errors.append(f"{node}: public direct port {port} missing from UFW setup")
        elif meta.get("role") == "entry":
            target = json.loads((root / "render" / entry / "rootfs/etc/avari-server-gate/cascade-actuator.json").read_text())
            # Public target/lab cascade ports and route allowances.
            for port in (28500, 8450):
                if f"ufw allow {port}/" not in text:
                    errors.append(f"{node}: target cascade port {port} missing from UFW setup")
            for exit_name in exit_nodes:
                up = n["awg_upstream"][exit_name]
                if f"ufw route allow in on awg0 out on {up['interface']}" not in text:
                    errors.append(f"{node}: missing AWG route allow for {up['interface']}")
    return errors


def main():
    errors = verify(ROOT, SECRETS, CATALOG)
    if errors:
        print("FAIL")
        print("\n".join(errors))
        sys.exit(1)
    print("PASS cascade security/isolation checks: profiles, actuator, nftables, routing and UFW")


if __name__ == "__main__":
    main()
