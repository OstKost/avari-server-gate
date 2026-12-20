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
for p in manifest["profiles"]:
    if p["protocol"] == "vless-reality" and not CAT[p["node"]]["has_vless"]:
        errors.append(f"profile manifest still has VLESS for {p['node']}")
if errors:
    print("FAIL"); print("\n".join(errors)); sys.exit(1)
print("PASS catalog/render/profiles agree: Play2Go nodes exclude VLESS config, unit and profile")
