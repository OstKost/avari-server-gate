#!/usr/bin/env python3
"""Fail if tracked files contain public server IPs, tokens or private keys.

Server IPv4/IPv6 addresses must stay in local-only inventories (`.vps.md`,
`~/.config/avari/nodes.json`, ignored secrets files), never in git. The scan
runs against all tracked files so a new leak is caught before it is merged.
"""

from __future__ import annotations

import ipaddress
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

# Large generated block lists and vendored installers legitimately contain
# public IPv4 ranges/CIDRs. They are not server inventories.
SKIP_PATHS = {
    "ops/launch/assets/ru.zone",
    "internal/protocol/awg/scripts/install_amneziawg.sh",
    "packaging/scripts/install_amneziawg.sh",
}

# Public resolvers/examples that are not server addresses.
ALLOWED_PUBLIC_IPS = {
    "1.0.0.1",
    "1.1.1.1",
    "8.8.4.4",
    "8.8.8.8",
    "9.9.9.9",
}

SKIP_DIRS = {".git", "node_modules", "dist", ".venv", "__pycache__"}

SENSITIVE_FILE_RE = re.compile(
    r"(^|/)(?:\.env(?:\..*)?|.*\.(?:pem|key)|secrets\.json|nodes\.json|"
    r"nodes\.local\.json|\.nodes\.json|\.vps\.md|\.ip-change\.md)$"
)

IPV4_RE = re.compile(r"(?<![\w.])(?:\d{1,3}\.){3}\d{1,3}(?![\w.])")
IPV6_RE = re.compile(r"(?<![\w:])(?:[0-9A-Fa-f]{0,4}:){2,7}[0-9A-Fa-f]{0,4}(?![\w:])")

SECRET_PATTERNS: list[tuple[str, re.Pattern[str]]] = [
    ("Telegram bot token", re.compile(r"\b\d{8,10}:[A-Za-z0-9_-]{35}\b")),
    ("GitHub token", re.compile(r"\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b")),
    ("AWS access key", re.compile(r"\bAKIA[0-9A-Z]{16}\b")),
    ("private key", re.compile(r"-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----")),
    ("API key", re.compile(r"\bsk-(?:ant-)?[A-Za-z0-9_-]{20,}\b")),
    ("Slack token", re.compile(r"\bxox[baprs]-[A-Za-z0-9-]{10,}\b")),
    ("age secret key", re.compile(r"\bAGE-SECRET-KEY-1[0-9A-Z]{50,}\b")),
]


def tracked_files() -> list[str]:
    try:
        raw = subprocess.check_output(
            ["git", "ls-files", "-z"], cwd=ROOT, stderr=subprocess.DEVNULL
        )
        return [part for part in raw.decode("utf-8").split("\0") if part]
    except (OSError, subprocess.CalledProcessError):
        files: list[str] = []
        for path in ROOT.rglob("*"):
            if not path.is_file():
                continue
            rel = path.relative_to(ROOT)
            if any(part in SKIP_DIRS for part in rel.parts):
                continue
            files.append(rel.as_posix())
        return sorted(files)


def is_public_ip(value: str) -> bool:
    try:
        ip = ipaddress.ip_address(value)
    except ValueError:
        return False
    if not ip.is_global:
        return False
    return str(ip) not in ALLOWED_PUBLIC_IPS


def scan_text(path: str, text: str) -> list[str]:
    errors: list[str] = []
    if SENSITIVE_FILE_RE.search(path):
        errors.append(f"{path}: sensitive file name must not be tracked")
    for number, line in enumerate(text.splitlines(), start=1):
        for match in IPV4_RE.finditer(line):
            ip = match.group(0)
            if is_public_ip(ip):
                errors.append(f"{path}:{number}: public IPv4 address {ip}")
        for match in IPV6_RE.finditer(line):
            ip = match.group(0)
            if is_public_ip(ip):
                errors.append(f"{path}:{number}: public IPv6 address {ip}")
        for label, pattern in SECRET_PATTERNS:
            if pattern.search(line):
                errors.append(f"{path}:{number}: possible {label}")
    return errors


def scan_file(path: str) -> list[str]:
    if path in SKIP_PATHS:
        return []
    data = (ROOT / path).read_bytes()
    if b"\0" in data[:4096]:
        return []
    text = data.decode("utf-8", errors="ignore")
    return scan_text(path, text)


def main() -> int:
    files = tracked_files()
    errors: list[str] = []
    for path in files:
        errors.extend(scan_file(path))
    if errors:
        print("Secret/IP check failed:", file=sys.stderr)
        for error in errors:
            print(f"  - {error}", file=sys.stderr)
        return 1
    print(f"Secret/IP check OK ({len(files)} tracked files checked).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
