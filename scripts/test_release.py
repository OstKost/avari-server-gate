#!/usr/bin/env python3
"""Unit tests for the local release manifest helpers (no builds, no network)."""

from __future__ import annotations

import importlib.util
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).resolve().with_name("release.py")
SPEC = importlib.util.spec_from_file_location("release_script", SCRIPT)
assert SPEC and SPEC.loader
release = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(release)


def write_version(root: Path, version: str) -> None:
    (root / "VERSION").write_text(version + "\n", encoding="utf-8")


class ReleaseManifestTests(unittest.TestCase):
    def make_artifacts(self, directory: Path) -> dict[str, Path]:
        artifacts: dict[str, Path] = {}
        for name, filename in release.ARTIFACT_SPECS:
            path = directory / filename
            path.write_bytes(("payload:" + name + "\n").encode("utf-8"))
            artifacts[name] = path
        return artifacts

    def test_manifest_contains_all_six_artifacts_and_preserves_gate_fields(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            artifacts = self.make_artifacts(root)
            manifest = release.build_manifest(
                "3.6.0",
                "v3.6.0",
                "OstKost/avari-server-gate",
                root,
                "notes",
                artifacts,
            )
            self.assertEqual(manifest["version"], "3.6.0")
            self.assertEqual(manifest["notes"], "notes")
            self.assertEqual(
                manifest["url"],
                "https://github.com/OstKost/avari-server-gate/releases/download/v3.6.0/"
                "avari-server-gate-linux-amd64.tar.gz",
            )
            self.assertEqual(
                manifest["sha256"],
                release.sha256_file(artifacts["avari-server-gate"]),
            )
            self.assertEqual(set(manifest["artifacts"]), set(release.REQUIRED_ARTIFACTS))
            for name in release.REQUIRED_ARTIFACTS:
                entry = manifest["artifacts"][name]
                self.assertEqual(
                    entry["sha256"], release.sha256_file(artifacts[name])
                )
                self.assertIn("releases/download/v3.6.0/", entry["url"])

    def test_manifest_accepts_custom_repo_and_tag(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            artifacts = self.make_artifacts(root)
            manifest = release.build_manifest(
                "3.6.1", "v3.6.1", "example/avari", root, "", artifacts
            )
            self.assertTrue(manifest["url"].startswith("https://github.com/example/avari/"))
            self.assertIn("example/avari", manifest["artifacts"]["avari-web"]["url"])

    def test_missing_artifact_is_rejected(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            artifacts = self.make_artifacts(root)
            artifacts.pop("avari-web")
            with self.assertRaises(SystemExit) as caught:
                release.build_manifest(
                    "3.6.0", "v3.6.0", "OstKost/avari-server-gate", root, "", artifacts
                )
            self.assertIn("missing release artifact", str(caught.exception))

    def test_missing_file_on_disk_is_rejected(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            artifacts = self.make_artifacts(root)
            artifacts["avari-bot"].unlink()
            with self.assertRaises(SystemExit) as caught:
                release.build_manifest(
                    "3.6.0", "v3.6.0", "OstKost/avari-server-gate", root, "", artifacts
                )
            self.assertIn("avari-bot", str(caught.exception))

    def test_unknown_artifact_is_rejected(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            artifacts = self.make_artifacts(root)
            extra = root / "unexpected.tar.gz"
            extra.write_bytes(b"extra")
            artifacts["avari-extra"] = extra
            with self.assertRaises(SystemExit) as caught:
                release.build_manifest(
                    "3.6.0", "v3.6.0", "OstKost/avari-server-gate", root, "", artifacts
                )
            self.assertIn("unknown release artifact", str(caught.exception))

    def test_invalid_version_is_rejected(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            artifacts = self.make_artifacts(root)
            with self.assertRaises(SystemExit) as caught:
                release.build_manifest(
                    "3.6", "v3.6", "OstKost/avari-server-gate", root, "", artifacts
                )
            self.assertIn("invalid release version", str(caught.exception))

    def test_invalid_tag_is_rejected_before_build(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_version(root, "3.6.0")
            out = root / "out"
            with self.assertRaises(SystemExit) as caught:
                release.build_release(
                    root,
                    "3.6.0",
                    "v3.5.0",
                    "OstKost/avari-server-gate",
                    out,
                )
            self.assertIn("does not match version", str(caught.exception))
            self.assertFalse(out.exists())

    def test_build_manifest_rejects_tag_without_v_or_wrong_version(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            artifacts = self.make_artifacts(root)
            for tag in ("3.6.0", "v3.6.1"):
                with self.subTest(tag=tag):
                    with self.assertRaises(SystemExit) as caught:
                        release.build_manifest(
                            "3.6.0",
                            tag,
                            "OstKost/avari-server-gate",
                            root,
                            "",
                            artifacts,
                        )
                    self.assertIn("does not match version", str(caught.exception))

    def test_build_release_rejects_supplied_version_mismatch_before_output(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_version(root, "3.6.0")
            out = root / "out"
            with self.assertRaises(SystemExit) as caught:
                release.build_release(
                    root,
                    "3.6.1",
                    "v3.6.1",
                    "OstKost/avari-server-gate",
                    out,
                )
            self.assertIn("does not match root VERSION", str(caught.exception))
            self.assertFalse(out.exists())

    def test_manifest_only_rejects_version_override_before_output(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_version(root, "3.6.0")
            out = root / "out"
            result = subprocess.run(
                [
                    sys.executable,
                    str(SCRIPT),
                    "--root",
                    str(root),
                    "--manifest-only",
                    "--version",
                    "3.6.1",
                    "--tag",
                    "v3.6.1",
                    "--output",
                    str(out),
                ],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("does not match root VERSION", result.stderr)
            self.assertNotIn("missing release artifact", result.stderr)
            self.assertFalse(out.exists())

    def test_manifest_only_rejects_tag_mismatch_before_output(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_version(root, "3.6.0")
            out = root / "out"
            result = subprocess.run(
                [
                    sys.executable,
                    str(SCRIPT),
                    "--root",
                    str(root),
                    "--manifest-only",
                    "--tag",
                    "v3.6.1",
                    "--output",
                    str(out),
                ],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("does not match version", result.stderr)
            self.assertNotIn("missing release artifact", result.stderr)
            self.assertFalse(out.exists())

    def test_build_release_rejects_tag_mismatch_before_output(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_version(root, "3.6.0")
            out = root / "out"
            with self.assertRaises(SystemExit) as caught:
                release.build_release(
                    root,
                    "3.6.0",
                    "v3.6.1",
                    "OstKost/avari-server-gate",
                    out,
                )
            self.assertIn("does not match version", str(caught.exception))
            self.assertFalse(out.exists())

    def test_reproducible_tar_is_deterministic(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            source = root / "binary"
            source.write_bytes(b"binary-content")
            source.chmod(0o755)
            first = root / "first.tar.gz"
            second = root / "second.tar.gz"
            entries = [("binary", source)]
            release.write_reproducible_tar(first, entries)
            release.write_reproducible_tar(second, entries)
            self.assertEqual(first.read_bytes(), second.read_bytes())


if __name__ == "__main__":
    unittest.main()
