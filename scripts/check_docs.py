#!/usr/bin/env python3
"""Check local Markdown links and anchors in the repository.

External URLs and links that resolve outside this repository (for example the
sibling `avari-cluster` checkout) are intentionally ignored.
"""

from __future__ import annotations

import re
import sys
import unicodedata
from pathlib import Path
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parents[1]
IGNORED_DIRS = {".git", "node_modules", "dist", ".venv"}
SKIP_SCHEMES = ("http://", "https://", "mailto:", "tel:", "data:", "javascript:")
FENCE_RE = re.compile(r"^\s*(```|~~~)")
INLINE_CODE_RE = re.compile(r"`+[^`]*`+")
LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)\n]+)\)")
HEADING_RE = re.compile(r"^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$")
HTML_ANCHOR_RE = re.compile(r'<a\s+[^>]*\bid=["\']([^"\']+)["\']', re.I)


def iter_markdown_files() -> list[Path]:
    files: list[Path] = []
    for path in ROOT.rglob("*.md"):
        if any(part in IGNORED_DIRS for part in path.relative_to(ROOT).parts):
            continue
        files.append(path)
    return sorted(files)


def collect_anchors(path: Path) -> set[str]:
    text = path.read_text(encoding="utf-8")
    anchors: set[str] = set()
    duplicates: dict[str, int] = {}
    in_fence = False
    for line in text.splitlines():
        if FENCE_RE.match(line):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        for match in HTML_ANCHOR_RE.finditer(line):
            anchors.add(match.group(1))
        heading = HEADING_RE.match(line)
        if not heading:
            continue
        raw = heading.group(1).strip()
        raw = re.sub(r"<[^>]+>", "", raw)
        raw = raw.replace("`", "")
        raw = re.sub(r"!?\[([^\]]*)\]\([^)]*\)", r"\1", raw)
        slug = slugify(raw)
        if slug in duplicates:
            count = duplicates[slug]
            duplicates[slug] = count + 1
            candidate = f"{slug}-{count}"
            while candidate in anchors:
                count += 1
                candidate = f"{slug}-{count}"
            anchors.add(candidate)
        else:
            duplicates[slug] = 1
            anchors.add(slug)
    return anchors


def slugify(value: str) -> str:
    value = value.strip().lower()
    result: list[str] = []
    for ch in value:
        if ch.isalnum() or ch in {"-", "_"}:
            result.append(ch)
        elif ch.isspace():
            result.append("-")
    return "".join(result)


def normalize_link(raw: str) -> str:
    target = raw.strip()
    if target.startswith("<") and ">" in target:
        return target[1 : target.index(">")]
    # Drop an optional Markdown title: [text](path "title")
    if " " in target or "\t" in target:
        target = re.split(r"\s+", target, maxsplit=1)[0]
    return target


def iter_links(path: Path):
    text = path.read_text(encoding="utf-8")
    in_fence = False
    for number, line in enumerate(text.splitlines(), start=1):
        if FENCE_RE.match(line):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        line = INLINE_CODE_RE.sub("", line)
        for match in LINK_RE.finditer(line):
            yield number, normalize_link(match.group(1))


def within_root(path: Path) -> bool:
    try:
        path.resolve().relative_to(ROOT)
        return True
    except ValueError:
        return False


def main() -> int:
    errors: list[str] = []
    anchor_cache: dict[Path, set[str]] = {}

    for source in iter_markdown_files():
        for line_no, link in iter_links(source):
            if not link or link.startswith(SKIP_SCHEMES) or link.startswith("/"):
                continue
            if link.startswith("#"):
                encoded_path, fragment = "", link[1:]
            else:
                encoded_path, sep, fragment = link.partition("#")
                fragment = fragment if sep else ""
            decoded_path = unquote(encoded_path)
            target = (source.parent / decoded_path).resolve() if decoded_path else source
            if not within_root(target):
                continue
            if not target.exists():
                errors.append(f"{source.relative_to(ROOT)}:{line_no}: missing target {link!r}")
                continue
            if fragment and target.is_file() and target.suffix.lower() == ".md":
                anchors = anchor_cache.get(target)
                if anchors is None:
                    anchors = collect_anchors(target)
                    anchor_cache[target] = anchors
                if unquote(fragment).lower() not in {a.lower() for a in anchors}:
                    errors.append(
                        f"{source.relative_to(ROOT)}:{line_no}: missing anchor #{fragment} in "
                        f"{target.relative_to(ROOT)}"
                    )

    if errors:
        print("Documentation check failed:", file=sys.stderr)
        for error in errors:
            print(f"  - {error}", file=sys.stderr)
        return 1
    print(f"Documentation links OK ({len(iter_markdown_files())} Markdown files checked).")
    return 0


if __name__ == "__main__":
    sys.exit(main())
