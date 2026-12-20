#!/usr/bin/env python3
"""Verify the rendered deployment and profiles agree with catalog.json (no secrets printed)."""
import json, sys
from pathlib import Path
ROOT = Path.home() / ".config/avari/cluster-v2"
CAT = json.loads(Path(__file__).with_name("catalog.json").read_text())
errors = []
for node, meta in CAT.items():
    render = ROOT / "render" / node / "rootfs"
    has_config = (render / "etc/xray/config.json").exists()
    has_unit = (render / "etc/systemd/system/xray.service").exists()
    has_profile = (ROOT / "profiles/vless" / f"vless-direct-{node}.uri").exists()
    if meta["has_vless"]:
        if not (has_config and has_unit and has_profile): errors.append(f"{node}: VLESS enabled but config/unit/profile missing")
    else:
        if has_config or has_unit or has_profile: errors.append(f"{node}: VLESS disabled but config/unit/profile present")
manifest = json.loads((ROOT / "profiles-manifest.json").read_text())
entry = next((name for name, meta in CAT.items() if meta.get("role") == "entry"), None)
if entry:
    render = ROOT / "render" / entry / "rootfs"
    required = [
        "etc/cv2/mieru-cascade/server_config.json",
        "etc/cv2/hysteria/cascade-target.yaml",
        "etc/cv2/cascade-nftables.conf",
        "etc/avari-server-gate/cascade-actuator.json",
        "etc/systemd/system/cv2-mieru-cascade.service",
        "etc/systemd/system/cv2-hysteria-cascade.service",
        "etc/systemd/system/cv2-cascade-nftables.service",
        "etc/cv2/ufw-cascade-setup.sh",
    ]
    for rel in required:
        if not (render / rel).exists():
            errors.append(f"{entry}: missing target cascade render {rel}")
    awg0 = render / "etc/amnezia/amneziawg/awg0.conf"
    if not awg0.exists() or "#_Name = cascade-target" not in awg0.read_text():
        errors.append(f"{entry}: awg0 missing target cascade peer")
    target_profiles = [p for p in manifest["profiles"] if p.get("mode") == "target" and p.get("path") == "cascade"]
    if sorted(p["protocol"] for p in target_profiles) != ["amneziawg", "hysteria2", "mieru"]:
        errors.append(f"{entry}: manifest must contain exactly 3 target cascade profiles")
    for p in target_profiles:
        if not (ROOT / "profiles" / p["file"]).exists():
            errors.append(f"{entry}: missing target profile {p['file']}")
    lab = [p for p in manifest["profiles"] if p.get("mode") == "lab" and p.get("path") == "cascade"]
    if len(lab) != 3 * len([n for n, m in CAT.items() if m.get("role") == "exit"]):
        errors.append(f"{entry}: lab cascade profiles are not preserved separately")
for node in CAT:
    render = ROOT / "render" / node / "rootfs"
    if not (render / "etc/cv2/ufw-cascade-setup.sh").exists():
        errors.append(f"{node}: missing rendered UFW cascade setup")
for p in manifest["profiles"]:
    if p["protocol"] == "vless-reality" and not CAT[p["node"]]["has_vless"]:
        errors.append(f"profile manifest still has VLESS for {p['node']}")
if errors:
    print("FAIL"); print("\n".join(errors)); sys.exit(1)
print("PASS catalog/render/profiles agree: VLESS config, unit and profile follow has_vless")
