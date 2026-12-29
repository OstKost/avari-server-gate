#!/usr/bin/env python3
"""Build reproducible local release artifacts and the version manifest.

The command builds all six release components for the workflow target
(linux/amd64) and writes the archives plus ``latest-avari-server-gate.json``
into the output directory. It never talks to GitHub, pushes tags or publishes a
release; the workflow uploads the produced files only after a tag push.
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
VERSION_RE = re.compile(
    r"^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)"
    r"(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$"
)
DEFAULT_REPO = "OstKost/avari-server-gate"
MANIFEST_NAME = "latest-avari-server-gate.json"
GATE_ASSET = "avari-server-gate-linux-amd64.tar.gz"
ARTIFACT_SPECS = (
    ("avari-server-gate", GATE_ASSET),
    ("avari-control-plane", "avari-control-plane-linux-amd64.tar.gz"),
    ("avari-server-gate-mcp", "avari-server-gate-mcp-linux-amd64.tar.gz"),
    ("avari-bot", "avari-bot-linux-amd64.tar.gz"),
    ("avari-probe-sensor", "avari-probe-sensor-linux-amd64.tar.gz"),
    ("avari-web", "avari-web-linux-amd64.tar.gz"),
)
REQUIRED_ARTIFACTS = tuple(name for name, _ in ARTIFACT_SPECS)


def version_file_text(root: Path) -> str:
    try:
        return (root / "VERSION").read_text(encoding="utf-8").strip()
    except OSError as exc:
        raise SystemExit(f"error: read VERSION: {exc}") from exc


def validate_version(version: str) -> str:
    if not VERSION_RE.fullmatch(version):
        raise SystemExit(f"error: invalid release version {version!r}")
    return version


def release_version(root: Path, supplied: str | None = None) -> str:
    root_version = validate_version(version_file_text(Path(root)))
    if supplied is not None:
        supplied = validate_version(supplied)
        if supplied != root_version:
            raise SystemExit(
                f"error: supplied version {supplied!r} does not match root VERSION "
                f"{root_version!r}"
            )
    return root_version


def validate_tag(version: str, tag: str) -> str:
    expected = f"v{version}"
    if tag != expected:
        raise SystemExit(
            f"error: release tag {tag!r} does not match version {version!r}; "
            f"expected {expected!r}"
        )
    return tag


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def artifact_url(repo: str, tag: str, filename: str) -> str:
    return f"https://github.com/{repo}/releases/download/{tag}/{filename}"


def build_manifest(
    version: str,
    tag: str,
    repo: str,
    output: Path,
    notes: str = "",
    artifacts: dict[str, Path] | None = None,
) -> dict:
    """Create and validate the release manifest from produced archives."""
    validate_version(version)
    if not repo:
        raise SystemExit("error: repo is required for the release manifest")
    validate_tag(version, tag)
    output = Path(output)
    if artifacts is None:
        artifacts = {
            name: output / filename for name, filename in ARTIFACT_SPECS
        }
    missing = [
        name
        for name in REQUIRED_ARTIFACTS
        if name not in artifacts or not Path(artifacts[name]).is_file()
    ]
    if missing:
        raise SystemExit(
            "error: missing release artifact(s): " + ", ".join(sorted(missing))
        )
    unknown = sorted(set(artifacts) - set(REQUIRED_ARTIFACTS))
    if unknown:
        raise SystemExit(
            "error: unknown release artifact(s): " + ", ".join(unknown)
        )
    files = dict(ARTIFACT_SPECS)
    entries: dict[str, dict[str, str]] = {}
    for name in REQUIRED_ARTIFACTS:
        path = Path(artifacts[name])
        if not path.is_file():
            raise SystemExit(f"error: release artifact is missing: {path}")
        filename = files[name]
        digest = sha256_file(path)
        entries[name] = {
            "file": filename,
            "sha256": digest,
            "url": artifact_url(repo, tag, filename),
        }
    gate = entries["avari-server-gate"]
    manifest = {
        "version": version,
        "url": gate["url"],
        "sha256": gate["sha256"],
        "notes": notes,
        "artifacts": entries,
    }
    # Self-update manifest fields stay at the top level; verify the whole
    # document is deterministic JSON before returning it.
    encoded = json.dumps(manifest, indent=2, ensure_ascii=False) + "\n"
    decoded = json.loads(encoded)
    if decoded["version"] != version or decoded["sha256"] != gate["sha256"]:
        raise SystemExit("error: generated manifest failed validation")
    if set(decoded["artifacts"]) != set(REQUIRED_ARTIFACTS):
        raise SystemExit("error: generated manifest is missing artifacts")
    return manifest


def write_manifest(manifest: dict, output: Path) -> Path:
    path = Path(output) / MANIFEST_NAME
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(
        json.dumps(manifest, indent=2, ensure_ascii=False) + "\n",
        encoding="utf-8",
    )
    return path


def run_checked(command: list[str], cwd: Path, env: dict[str, str] | None = None) -> None:
    print("+", " ".join(command), flush=True)
    merged = os.environ.copy()
    if env:
        merged.update(env)
    result = subprocess.run(command, cwd=cwd, env=merged)
    if result.returncode != 0:
        raise SystemExit(f"error: command failed ({result.returncode}): {' '.join(command)}")


def build_go_binary(
    output: Path,
    module_dir: Path,
    package: str,
    binary_name: str,
    ldflags: list[str],
) -> Path:
    target = output / binary_name
    flags = "-s -w -buildid= " + " ".join(f"-X {entry}" for entry in ldflags)
    env = {"GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "0"}
    run_checked(
        [
            "go",
            "build",
            "-trimpath",
            f"-ldflags={flags}",
            "-o",
            str(target),
            package,
        ],
        cwd=module_dir,
        env=env,
    )
    return target


def build_web_assets(root: Path, output: Path) -> Path:
    web = root / "web"
    if not (web / "node_modules").is_dir():
        run_checked(["npm", "ci"], cwd=web)
    run_checked(["npm", "run", "build"], cwd=web)
    dist = web / "dist"
    if not (dist / "index.html").is_file():
        raise SystemExit("error: web build did not produce dist/index.html")
    target = output / "web-dist"
    if target.exists():
        shutil.rmtree(target)
    shutil.copytree(dist, target)
    return target


def write_reproducible_tar(
    archive: Path,
    entries: list[tuple[str, Path]],
    directories: list[tuple[str, Path]] | None = None,
) -> None:
    """Write a deterministic tar.gz: sorted files, zero mtime/uid, fixed modes."""
    archive.parent.mkdir(parents=True, exist_ok=True)
    temp = archive.with_name(archive.name + ".tmp")
    with temp.open("wb") as raw:
        with gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as gz:
            with tarfile.open(fileobj=gz, mode="w") as tar:
                for arcname, source in sorted(entries, key=lambda item: item[0]):
                    if not source.is_file():
                        raise SystemExit(f"error: missing release input: {source}")
                    info = tarfile.TarInfo(arcname)
                    info.size = source.stat().st_size
                    info.mtime = 0
                    info.uid = 0
                    info.gid = 0
                    info.uname = ""
                    info.gname = ""
                    info.mode = 0o755 if source.stat().st_mode & 0o111 else 0o644
                    with source.open("rb") as handle:
                        tar.addfile(info, handle)
                for arcname, source_dir in sorted(directories or []):
                    if not source_dir.is_dir():
                        raise SystemExit(f"error: missing release directory: {source_dir}")
                    for path in sorted(source_dir.rglob("*")):
                        if path.is_dir():
                            continue
                        rel = path.relative_to(source_dir).as_posix()
                        arc = f"{arcname.rstrip('/')}/{rel}" if arcname else rel
                        info = tarfile.TarInfo(arc)
                        info.size = path.stat().st_size
                        info.mtime = 0
                        info.uid = 0
                        info.gid = 0
                        info.uname = ""
                        info.gname = ""
                        info.mode = 0o755 if path.stat().st_mode & 0o111 else 0o644
                        with path.open("rb") as handle:
                            tar.addfile(info, handle)
    temp.replace(archive)


def build_release(root: Path, version: str, tag: str, repo: str, output: Path, notes: str = "") -> dict:
    root = Path(root)
    version = release_version(root, version)
    validate_tag(version, tag)
    output = Path(output)
    output.mkdir(parents=True, exist_ok=True)
    staging = Path(tempfile.mkdtemp(prefix=".release-", dir=str(output)))
    try:
        gate = build_go_binary(
            staging,
            root,
            "./cmd/avari-server-gate",
            "avari-server-gate",
            [f"main.Version={version}"],
        )
        cp = build_go_binary(
            staging,
            root / "control-plane",
            "./cmd/avari-control-plane",
            "avari-control-plane",
            [f"main.version={version}"],
        )
        mcp = build_go_binary(
            staging,
            root / "mcp",
            "./cmd/avari-server-gate-mcp",
            "avari-server-gate-mcp",
            [
                f"main.version={version}",
                f"avari-mcp/internal/server.serverVersion={version}",
                f"avari-mcp/internal/cpclient.clientVersion={version}",
            ],
        )
        bot = build_go_binary(
            staging,
            root,
            "./cmd/avari-bot",
            "avari-bot",
            [f"main.version={version}"],
        )
        probe = build_go_binary(
            staging,
            root,
            "./cmd/avari-probe-sensor",
            "avari-probe-sensor",
            [f"main.version={version}"],
        )
        web_dist = build_web_assets(root, staging)

        archives = {name: output / filename for name, filename in ARTIFACT_SPECS}
        write_reproducible_tar(
            archives["avari-server-gate"],
            [
                ("avari-server-gate", gate),
                ("avari-server-gate.service", root / "packaging" / "avari-server-gate.service"),
                ("README.md", root / "packaging" / "README.md"),
            ],
        )
        write_reproducible_tar(
            archives["avari-control-plane"],
            [
                ("avari-control-plane", cp),
                ("avari-control-plane.service", root / "control-plane" / "ops" / "systemd" / "avari-control-plane.service"),
                ("config.example.yaml", root / "control-plane" / "ops" / "config.example.yaml"),
                ("nodes.example.yaml", root / "control-plane" / "ops" / "nodes.example.yaml"),
                ("README.md", root / "control-plane" / "README.md"),
            ],
        )
        write_reproducible_tar(
            archives["avari-server-gate-mcp"],
            [
                ("avari-server-gate-mcp", mcp),
                ("avari-server-gate-mcp.service", root / "mcp" / "ops" / "systemd" / "avari-server-gate-mcp.service"),
                ("mcp-location.conf", root / "mcp" / "ops" / "nginx" / "mcp-location.conf"),
                ("README.md", root / "mcp" / "README.md"),
            ],
        )
        write_reproducible_tar(
            archives["avari-bot"],
            [
                ("avari-bot", bot),
                ("avari-bot.service", root / "packaging" / "avari-bot.service"),
                ("avari-bot.config.example.json", root / "packaging" / "avari-bot.config.example.json"),
            ],
        )
        write_reproducible_tar(
            archives["avari-probe-sensor"],
            [
                ("avari-probe-sensor", probe),
                ("avari-probe-sensor.service", root / "packaging" / "avari-probe-sensor.service"),
                ("avari-probe-sensor.env.example", root / "packaging" / "avari-probe-sensor.env.example"),
                ("avari-probe-sensor.nginx.conf", root / "packaging" / "avari-probe-sensor.nginx.conf"),
            ],
        )
        write_reproducible_tar(
            archives["avari-web"],
            [],
            directories=[("", web_dist)],
        )
        manifest = build_manifest(version, tag, repo, output, notes, archives)
        write_manifest(manifest, output)
        return manifest
    finally:
        shutil.rmtree(staging, ignore_errors=True)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--version",
        default=os.environ.get("VERSION") or None,
        help="release version (default: contents of VERSION)",
    )
    parser.add_argument(
        "--tag",
        default=os.environ.get("TAG") or None,
        help="release tag (default: vVERSION)",
    )
    parser.add_argument(
        "--repo",
        default=os.environ.get("REPO") or os.environ.get("GITHUB_REPOSITORY") or DEFAULT_REPO,
        help="GitHub repository used for manifest URLs (no network access)",
    )
    parser.add_argument(
        "--output",
        default=os.environ.get("RELEASE_OUTPUT", "dist"),
        help="output directory (default: dist)",
    )
    parser.add_argument(
        "--notes",
        default=os.environ.get("RELEASE_NOTES", ""),
        help="manifest release notes",
    )
    parser.add_argument(
        "--root",
        default=str(ROOT),
        help="repository root (default: repository containing this script)",
    )
    parser.add_argument(
        "--manifest-only",
        action="store_true",
        help="only verify artifacts and write the manifest into output",
    )
    args = parser.parse_args()
    root = Path(args.root).resolve()
    version = release_version(root, args.version)
    tag = args.tag or f"v{version}"
    validate_tag(version, tag)
    output = Path(args.output)
    if not output.is_absolute():
        output = root / output
    if args.manifest_only:
        manifest = build_manifest(version, tag, args.repo, output, args.notes)
        write_manifest(manifest, output)
    else:
        manifest = build_release(root, version, tag, args.repo, output, args.notes)
    print(
        f"Release artifacts and {MANIFEST_NAME} written to {output} "
        f"(version {manifest['version']}, {len(manifest['artifacts'])} artifacts; no publishing)."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
