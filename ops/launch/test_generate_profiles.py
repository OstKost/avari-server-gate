"""Exercise the launch profile export contract using temporary fixtures."""
import hashlib
import json
import os
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
from urllib.parse import quote

import generate_profiles as gp
import render_configs as rc
from test_render_configs import CATALOG, b64, fixture_secrets


def parse_awg(path):
    sections = []
    for line in path.read_text().splitlines():
        if line.startswith("["):
            fields = {}
            sections.append((line, fields))
        elif "=" in line:
            key, value = line.split("=", 1)
            fields[key.strip()] = value.strip()
    return sections[0][1], [fields for section, fields in sections[1:] if section == "[Peer]"]


class GenerateProfilesTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.out = self.root / "profiles"
        self.manifest_path = self.root / "profiles-manifest.json"
        self.render_dir = self.root / "render"
        self.secrets = fixture_secrets()
        self.secrets["generated_at"] = "2026-01-01T00:00:00Z"
        self.entry = "rivendell"
        nodes = self.secrets["nodes"]
        nodes["mithlond"] = dict(nodes.pop("narsil"), domain="mithlond.example.test")
        for idx, node in enumerate(nodes.values()):
            node["awg_server_public"] = b64(120 + idx)
            node["ports"]["awg_direct"] += idx
        self.catalog = {**CATALOG, "mithlond": {"role": "exit", "admin_only": True}}
        nodes[self.entry]["direct"]["hy2_password"] = "fixture p@ss/#"
        self.write_secrets()

    def write_secrets(self):
        (self.root / "secrets.json").write_text(json.dumps(self.secrets))

    def cli(self, *args, env_mode=None):
        env = dict(os.environ)
        env.pop("AVARI_LAUNCH_CREDENTIAL_MODE", None)
        if env_mode is not None:
            env["AVARI_LAUNCH_CREDENTIAL_MODE"] = env_mode
        return subprocess.run(
            [sys.executable, "-B", str(Path(gp.__file__).resolve()), "--root", str(self.root), *args],
            env=env, capture_output=True, text=True,
        )

    def manifest(self):
        return json.loads(self.manifest_path.read_text())

    def snapshot(self):
        return self.manifest_path.read_bytes(), {
            p.relative_to(self.out): p.read_bytes() for p in self.out.rglob("*") if p.is_file()
        }

    def assert_matches_server(self, item, server, name, credential):
        server_interface, server_peers = parse_awg(server)
        client_interface, [client_peer] = parse_awg(self.out / item["file"])
        node = self.secrets["nodes"][item["node"]]
        server_peer = next(peer for peer in server_peers if peer["#_Name"] == name)
        self.assertEqual(client_interface["PrivateKey"], credential["private"])
        self.assertEqual(server_peer["PublicKey"], credential["public"])
        self.assertEqual(server_interface["PrivateKey"], node["awg_params"]["PrivateKey"])
        self.assertEqual(client_peer["PublicKey"], node["awg_server_public"])
        self.assertEqual(client_peer["PresharedKey"], credential["preshared"])
        self.assertEqual(client_peer["PresharedKey"], server_peer["PresharedKey"])
        self.assertEqual(client_interface["Address"], credential["client_ip"] + "/32")
        self.assertEqual(client_interface["Address"], server_peer["AllowedIPs"])
        self.assertEqual(client_peer["Endpoint"], f"{node['domain']}:{server_interface['ListenPort']}")
        self.assertEqual(item["endpoint"], client_peer["Endpoint"])
        self.assertEqual(client_peer["AllowedIPs"], "0.0.0.0/0, ::/0")
        self.assertEqual(client_peer["PersistentKeepalive"], "25")
        params = node["awg_params"].keys() - {"PrivateKey"}
        self.assertEqual({key: client_interface[key] for key in params},
                         {key: server_interface[key] for key in params})

    def assert_manifest_files(self, manifest):
        files = set()
        for item in manifest["profiles"]:
            path = self.out / item["file"]
            self.assertNotIn(path, files)
            self.assertEqual(item["sha256"], hashlib.sha256(path.read_bytes()).hexdigest())
            files.add(path)
            if item["protocol"] == "hysteria2":
                files.add(path.with_suffix(".yaml"))
        self.assertEqual(files, {p for p in self.out.rglob("*") if p.is_file()})
        for path in files | {self.manifest_path}:
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600, path.name)
        for path in (self.out, *self.out.rglob("*")):
            if path.is_dir():
                self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o700, path.name)

    def test_round_trip_matches_rendered_peers_and_preserves_proxy_exports(self):
        old_umask = os.umask(0)
        self.addCleanup(os.umask, old_umask)
        proxy_baseline = None
        first_legacy = None
        first_managed = None
        for mode in ("legacy", "managed", "managed", "legacy"):
            with self.subTest(mode=mode):
                result = self.cli("--mode", mode)
                self.assertEqual(result.returncode, 0, result.stderr)
                manifest = self.manifest()
                self.assertEqual(manifest["credential_mode"], mode)
                self.assert_manifest_files(manifest)
                self.assertEqual(list(self.root.glob(".profiles-*")), [])
                rc.configure(secrets=self.secrets, root=self.root, render_dir=self.render_dir,
                             mode=mode, catalog=self.catalog)
                rc.render_nodes(list(self.secrets["nodes"]))
                awg = {item["id"]: item for item in manifest["profiles"] if item["protocol"] == "amneziawg"}
                expected_awg = set()
                for node, data in self.secrets["nodes"].items():
                    server = self.render_dir / node / "rootfs/etc/amnezia/amneziawg/awg0.conf"
                    if mode == "managed":
                        item_id = f"awg-breakglass-{node}"
                        item = awg[item_id]
                        self.assertEqual(item["mode"], "breakglass")
                        self.assertTrue(item["admin_only"])
                        self.assertEqual(item["file"], f"admin/breakglass/{item_id}.conf")
                        self.assert_matches_server(item, server, "breakglass", data["direct"]["awg"])
                    else:
                        item_id = f"awg-direct-{node}"
                        item = awg[item_id]
                        sub = "admin/mithlond" if node == "mithlond" else "direct"
                        self.assertEqual(item["file"], f"{sub}/{item_id}.conf")
                        self.assertEqual(item["mode"], "direct")
                        self.assertEqual(item["admin_only"], node == "mithlond")
                        self.assert_matches_server(item, server, "direct", data["direct"]["awg"])
                    expected_awg.add(item_id)
                entry_server = self.render_dir / self.entry / "rootfs/etc/amnezia/amneziawg/awg0.conf"
                if mode == "legacy":
                    item_id = f"awg-cascade-{self.entry}"
                    item = awg[item_id]
                    self.assertEqual(item["file"], f"cascade/{item_id}.conf")
                    self.assertFalse(item["admin_only"])
                    credential = self.secrets["nodes"][self.entry]["target_cascade"]["awg"]
                    self.assertEqual(credential["client_ip"], "10.66.66.200")
                    self.assert_matches_server(item, entry_server, "cascade-target", credential)
                    expected_awg.add(item_id)
                else:
                    self.assertNotIn("cascade-target", [peer["#_Name"] for peer in parse_awg(entry_server)[1]])
                    self.assertNotIn("10.66.66.200/32", entry_server.read_text())
                self.assertEqual(set(awg), expected_awg)

                snapshot = self.snapshot()
                proxy_snapshot = (
                    [item for item in manifest["profiles"] if item["protocol"] != "amneziawg"],
                    {path: content for path, content in snapshot[1].items() if path.suffix != ".conf"},
                )
                if proxy_baseline is None:
                    proxy_baseline = proxy_snapshot
                self.assertEqual(proxy_snapshot, proxy_baseline)
                if mode == "legacy":
                    if first_legacy is None:
                        first_legacy = snapshot
                    self.assertEqual(snapshot, first_legacy)
                else:
                    if first_managed is None:
                        first_managed = snapshot
                    self.assertEqual(snapshot, first_managed)

        password = self.secrets["nodes"][self.entry]["direct"]["hy2_password"]
        direct_hy2 = self.out / f"direct/hy2-direct-{self.entry}"
        self.assertIn(f"hy2://{quote(password, safe='')}@", direct_hy2.with_suffix(".uri").read_text())
        self.assertIn(f"auth: {password}\n", direct_hy2.with_suffix(".yaml").read_text())

    def test_mode_precedence_and_safe_invalid_mode_diagnostic(self):
        for args, env_mode, expected in [
            ((), None, "managed"),
            ((), "legacy", "legacy"),
            (("--mode", "managed"), "legacy", "managed"),
            (("--mode", "legacy"), "fixture-invalid-mode-secret", "legacy"),
        ]:
            result = self.cli(*args, env_mode=env_mode)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(self.manifest()["credential_mode"], expected)
        before = self.snapshot()
        result = self.cli(env_mode="fixture-invalid-mode-secret")
        self.assertEqual(result.returncode, 2)
        self.assertNotIn("fixture-invalid-mode-secret", result.stderr)
        self.assertEqual(self.snapshot(), before)

    def test_managed_export_does_not_need_static_cascade_awg_credentials(self):
        del self.secrets["nodes"][self.entry]["target_cascade"]["awg"]
        self.write_secrets()
        result = self.cli()
        self.assertEqual(result.returncode, 0, result.stderr)
        manifest = self.manifest()
        self.assert_manifest_files(manifest)
        awg = [item for item in manifest["profiles"] if item["protocol"] == "amneziawg"]
        self.assertEqual(len(awg), len(self.secrets["nodes"]))
        self.assertTrue(all(item["mode"] == "breakglass" and item["admin_only"] for item in awg))

    def test_generation_failure_keeps_previous_profiles_and_hides_secrets(self):
        self.assertEqual(self.cli("--mode", "legacy").returncode, 0)
        before = self.snapshot()
        credential = self.secrets["nodes"][self.entry]["direct"]["awg"]
        del credential["private"]
        self.write_secrets()
        result = self.cli("--mode", "managed")
        self.assertEqual(result.returncode, 1)
        self.assertIn("profile generation failed", result.stderr)
        self.assertNotIn("Traceback", result.stderr)
        self.assertNotIn(credential["preshared"], result.stdout + result.stderr)
        self.assertNotIn("fixture p@ss/#", result.stdout + result.stderr)
        self.assertEqual(self.snapshot(), before)
        self.assertEqual(list(self.root.glob(".profiles-*")), [])

    def test_publish_failure_restores_previous_profiles(self):
        self.assertEqual(self.cli("--mode", "legacy").returncode, 0)
        before = self.snapshot()
        replace = os.replace

        def fail_manifest_replace(source, dest):
            if dest == self.manifest_path:
                raise OSError("fixture-secret-in-error")
            return replace(source, dest)

        with patch.object(gp.os, "replace", side_effect=fail_manifest_replace):
            with patch("sys.stderr") as stderr:
                self.assertEqual(gp.main(["--root", str(self.root), "--mode", "managed"]), 1)
                self.assertNotIn("fixture-secret-in-error", str(stderr.write.call_args_list))
        self.assertEqual(self.snapshot(), before)
        self.assertEqual(list(self.root.glob(".profiles-*")), [])

    def test_awg_client_mtu_tuning_is_used_in_static_and_managed_profiles(self):
        self.secrets["nodes"][self.entry]["awg_tuning"] = {"client_mtu": 1320}
        self.secrets["nodes"]["bree"]["awg_tuning"] = {"client_mtu": 1300}
        self.write_secrets()
        for mode in ("legacy", "managed"):
            with self.subTest(mode=mode):
                result = self.cli("--mode", mode)
                self.assertEqual(result.returncode, 0, result.stderr)
                manifest = self.manifest()
                awg = {item["id"]: item for item in manifest["profiles"] if item["protocol"] == "amneziawg"}
                if mode == "legacy":
                    entry_item = awg[f"awg-direct-{self.entry}"]
                    bree_item = awg["awg-direct-bree"]
                else:
                    entry_item = awg[f"awg-breakglass-{self.entry}"]
                    bree_item = awg["awg-breakglass-bree"]
                self.assertIn("MTU = 1320\n", (self.out / entry_item["file"]).read_text())
                self.assertIn("MTU = 1300\n", (self.out / bree_item["file"]).read_text())
                if mode == "legacy":
                    cascade_item = awg[f"awg-cascade-{self.entry}"]
                    self.assertIn("MTU = 1320\n", (self.out / cascade_item["file"]).read_text())

    def test_invalid_awg_tuning_fails_without_replacing_profiles(self):
        self.assertEqual(self.cli("--mode", "legacy").returncode, 0)
        before = self.snapshot()
        for tuning in (
            {"client_mtu": 1200},
            {"client_mtu": "1280"},
            {"client_mtu": True},
            {"upstream_mtu": 1700},
            {"mss": "bad"},
            {"mss": 10},
            {"unknown": 1},
            "invalid",
        ):
            with self.subTest(tuning=tuning):
                self.secrets["nodes"][self.entry]["awg_tuning"] = tuning
                self.write_secrets()
                result = self.cli("--mode", "managed")
                self.assertEqual(result.returncode, 1)
                self.assertIn("profile generation failed", result.stderr)
                self.assertNotIn("Traceback", result.stderr)
                self.assertEqual(self.snapshot(), before)
                self.assertEqual(list(self.root.glob(".profiles-*")), [])
        self.secrets["nodes"][self.entry].pop("awg_tuning", None)
        self.write_secrets()

    def test_import_does_not_read_inputs(self):
        result = subprocess.run(
            [sys.executable, "-B", "-c",
             "from pathlib import Path; from unittest.mock import patch; "
             "import sys; sys.path.insert(0, sys.argv[1]); "
             "guard = patch.object(Path, 'read_text', side_effect=AssertionError); "
             "guard.start(); import generate_profiles",
             str(Path(gp.__file__).resolve().parent)],
            cwd=self.root, capture_output=True, text=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
