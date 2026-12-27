#!/usr/bin/env python3
"""Resolve node IPv4 addresses from local-only sources.

Real server addresses must not be committed to the repository. The slug -> IP
map is read from the first available source:

1. AVARI_NODES_JSON environment variable (JSON object).
2. File named by AVARI_NODES_FILE (JSON object).
3. ~/.config/avari/nodes.json (JSON object).
4. .vps.md in the repository root (git-ignored local inventory), merged
   with ~/.config/avari/launch/secrets.json and
   ~/.config/avari/cluster-v2/secrets.json (if already generated).

JSON values may be either "203.0.113.10" or {"ip": "203.0.113.10"}.
"""
from __future__ import annotations

import json
import os
import re
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]


def _normalize(data: object) -> dict[str, str]:
    if not isinstance(data, dict):
        return {}
    nodes = data.get("nodes") if isinstance(data.get("nodes"), dict) else data
    out: dict[str, str] = {}
    for name, value in nodes.items():
        if isinstance(value, str):
            ip = value
        elif isinstance(value, dict):
            ip = value.get("ip", "")
        else:
            continue
        ip = str(ip).strip()
        if ip:
            out[str(name).strip().lower()] = ip
    return out


def _read_json(path: Path) -> dict[str, str]:
    try:
        return _normalize(json.loads(path.read_text()))
    except (OSError, ValueError):
        return {}


def _parse_vps_md(path: Path) -> dict[str, str]:
    try:
        lines = path.read_text().splitlines()
    except OSError:
        return {}
    out: dict[str, str] = {}
    name = domain = ""
    for raw in lines:
        line = raw.replace("\u00a0", " ").strip()
        m = re.match(r"(?i)^Name:\s*(.+?)\s*$", line)
        if m:
            name = m.group(1).strip()
            domain = ""
            continue
        m = re.match(r"(?i)^Domain:\s*(\S+)", line)
        if m:
            domain = m.group(1).strip().lower()
            continue
        m = re.match(r"(?i)^IP:\s*([0-9a-fA-F:.]+)", line)
        if m:
            ip = m.group(1).strip()
            if domain:
                out.setdefault(domain.split(".", 1)[0].lower(), ip)
            if name:
                out.setdefault(re.sub(r"\s+", "", name).lower(), ip)
    return out


def load_node_ips(repo_root: Path | None = None) -> dict[str, str]:
    root = Path(repo_root) if repo_root else REPO_ROOT

    raw = os.environ.get("AVARI_NODES_JSON")
    if raw:
        try:
            return _normalize(json.loads(raw))
        except ValueError as exc:
            raise SystemExit(f"AVARI_NODES_JSON is not valid JSON: {exc}") from exc

    explicit = os.environ.get("AVARI_NODES_FILE")
    if explicit:
        path = Path(explicit).expanduser()
        data = _read_json(path)
        if not data:
            raise SystemExit(
                f"AVARI_NODES_FILE={path} is missing or contains no node IPs"
            )
        return data

    data = _read_json(Path.home() / ".config/avari/nodes.json")
    if data:
        return data

    merged: dict[str, str] = {}
    for path in (
        Path.home() / ".config/avari/launch/secrets.json",
        Path.home() / ".config/avari/cluster-v2/secrets.json",
    ):
        for name, ip in _read_json(path).items():
            merged.setdefault(name, ip)
    for name, ip in _parse_vps_md(root / ".vps.md").items():
        merged[name] = ip
    return merged


def node_ip(slug: str, repo_root: Path | None = None) -> str:
    ips = load_node_ips(repo_root)
    key = slug.strip().lower()
    if key not in ips:
        raise KeyError(
            f"no IP for node {slug!r} in local node map; set AVARI_NODES_JSON, "
            "AVARI_NODES_FILE, create ~/.config/avari/nodes.json, or add the "
            "node to the git-ignored .vps.md"
        )
    return ips[key]


def main() -> int:
    if len(sys.argv) != 2:
        print("usage: local_nodes.py <node>", file=sys.stderr)
        return 2
    try:
        print(node_ip(sys.argv[1]))
    except KeyError as exc:
        print(exc.args[0], file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
