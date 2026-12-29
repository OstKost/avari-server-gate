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
LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)\n]+)\)")
HEADING_RE = re.compile(r"^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$")
HTML_ANCHOR_RE = re.compile(r'<a\s+[^>]*\bid=["\']([^"\']+)["\']', re.I)


def iter_markdown_files(root: Path | None = None) -> list[Path]:
    base = ROOT if root is None else root
    files: list[Path] = []
    for path in base.rglob("*.md"):
        if any(part in IGNORED_DIRS for part in path.relative_to(base).parts):
            continue
        files.append(path)
    return sorted(files)


def mask_inline_code(line: str) -> str:
    """Replace inline code spans with spaces, preserving length and offsets."""
    out = list(line)
    i = 0
    while i < len(line):
        if line[i] != "`":
            i += 1
            continue
        start = i
        while i < len(line) and line[i] == "`":
            i += 1
        run = i - start
        search = i
        found = -1
        while search < len(line):
            if line[search] != "`":
                search += 1
                continue
            end = search
            while end < len(line) and line[end] == "`":
                end += 1
            if end - search == run:
                found = end
                break
            search = end
        if found != -1:
            for pos in range(start, found):
                out[pos] = " "
            i = found
    return "".join(out)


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
        line = mask_inline_code(line)
        for match in LINK_RE.finditer(line):
            yield number, normalize_link(match.group(1))


def iter_malformed_links(path: Path):
    """Yield inline links with an opening '[' and target '(...)' but no closing ']'."""
    text = path.read_text(encoding="utf-8")
    in_fence = False
    for number, raw in enumerate(text.splitlines(), start=1):
        if FENCE_RE.match(raw):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        line = mask_inline_code(raw)
        i = 0
        while i < len(line):
            if line[i] == "\\":
                i += 2
                continue
            if line[i] != "[":
                i += 1
                continue
            j = i + 1
            close = -1
            next_open = len(line)
            while j < len(line):
                if line[j] == "\\":
                    j += 2
                    continue
                if line[j] == "[":
                    next_open = j
                    break
                if line[j] == "]":
                    close = j
                    break
                j += 1
            if close != -1:
                i = close + 1
                continue
            k = i + 1
            while k < next_open:
                if line[k] == "(":
                    end = line.find(")", k + 1)
                    if end != -1 and raw[k + 1 : end].strip():
                        yield number, raw.strip()
                    break
                k += 1
            i += 1


def within_root(path: Path, root: Path | None = None) -> bool:
    base = ROOT if root is None else root
    try:
        path.resolve().relative_to(base.resolve())
        return True
    except ValueError:
        return False


def check_links(root: Path | None = None) -> tuple[list[str], int]:
    base = ROOT if root is None else root
    errors: list[str] = []
    anchor_cache: dict[Path, set[str]] = {}
    files = iter_markdown_files(base)

    for source in files:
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
            if not within_root(target, base):
                continue
            if not target.exists():
                errors.append(f"{source.relative_to(base)}:{line_no}: missing target {link!r}")
                continue
            if fragment and target.is_file() and target.suffix.lower() == ".md":
                anchors = anchor_cache.get(target)
                if anchors is None:
                    anchors = collect_anchors(target)
                    anchor_cache[target] = anchors
                if unquote(fragment).lower() not in {a.lower() for a in anchors}:
                    errors.append(
                        f"{source.relative_to(base)}:{line_no}: missing anchor #{fragment} in "
                        f"{target.relative_to(base)}"
                    )
        for line_no, raw in iter_malformed_links(source):
            errors.append(
                f"{source.relative_to(base)}:{line_no}: malformed Markdown link "
                f"(missing ']'): {raw}"
            )
    return errors, len(files)


def main() -> int:
    errors, file_count = check_links(ROOT)
    if errors:
        print("Documentation check failed:", file=sys.stderr)
        for error in errors:
            print(f"  - {error}", file=sys.stderr)
        return 1
    print(f"Documentation links OK ({file_count} Markdown files checked).")
    return 0


if __name__ == "__main__":
    sys.exit(main())
