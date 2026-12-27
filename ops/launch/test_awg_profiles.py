"""Portable AWG profiles must capture IPv6 on both routes."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from test_render_configs import fixture_secrets


class AWGProfileTest(unittest.TestCase):
    def test_static_profiles(self):
        with tempfile.TemporaryDirectory() as home:
            root = Path(home) / ".config/avari/launch"
            root.mkdir(parents=True)
            data = fixture_secrets()
            data["generated_at"] = "2026-12-27T00:00:00Z"
            (root / "secrets.json").write_text(json.dumps(data))
            subprocess.run(
                [sys.executable, Path(__file__).with_name("generate_profiles.py")],
                env=dict(os.environ, HOME=home), check=True, capture_output=True,
            )
            for route in ("direct", "cascade"):
                path = root / "profiles" / route / f"awg-{route}-rivendell.conf"
                self.assertEqual(
                    [line for line in path.read_text().splitlines() if line.startswith("AllowedIPs")],
                    ["AllowedIPs = 0.0.0.0/0, ::/0"],
                )
