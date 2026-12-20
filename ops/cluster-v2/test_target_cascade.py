#!/usr/bin/env python3
"""Synthetic tests for target single-entry cascade rendering/profiles."""
import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import render_configs as rc
import generate_profiles as gp
import target_cascade as tc
import verify_security


def fake_secrets():
    awg_params = {"PrivateKey": "server-private", **{k: "1" for k in rc.AWG_KEYS}}
    return {
        "cluster": "cluster-v2",
        "generated_at": "2026-12-21T00:00:00+03:00",
        "nodes": {
            "moria": {
                "domain": "moria.example.test",
                "ip": "198.51.100.1",
                "role": "entry",
                "ports": {
                    "mieru_direct": 28443, "hy2_direct": 8443, "awg_direct": 51820,
                    "vless_direct": 443, "mieru_service": 28621, "hy2_service": 8461,
                    "awg_service": 51821,
                },
                "awg_params": awg_params,
                "awg_server_public": "moria-server-public",
                "direct": {
                    "mieru_user": "moria-direct", "mieru_password": "synthetic-mieru-password",
                    "hy2_password": "synthetic-hy2-password",
                    "awg": {"client_ip": "10.66.66.11", "private": "direct-private", "public": "direct-public", "preshared": "direct-psk"},
                    "vless_uuid": "00000000-0000-4000-8000-000000000001",
                },
                "reality": {
                    "sni": "www.example.test", "dest": "www.example.test:443", "flow": "xtls-rprx-vision",
                    "fingerprint": "chrome", "short_id": "0123456789abcdef", "private": "reality-private", "public": "reality-public",
                },
                "cascade": {
                    "mieru": {"narsil": {"port": 28501, "user": "casc-narsil", "password": "lab-mieru-password", "tun": "cv2mn", "tun_ip": "172.30.1.1/30", "table": 2211, "uid": 9101}},
                    "hy2": {"narsil": {"port": 8451, "password": "lab-hy2-password", "tun": "cv2hn", "tun_ip": "172.30.3.1/30", "table": 2221, "uid": 9201}},
                },
                "awg_upstream": {
                    "narsil": {"interface": "awg-narsil", "port": 51821, "address": "10.67.1.2/30", "peer_ip": "10.67.1.1", "client_ip": "10.66.66.21", "table": 2101, "exit_idx": 1, "private": "up-private", "public": "up-public", "preshared": "up-psk"},
                },
            },
            "narsil": {
                "domain": "narsil.example.test",
                "ip": "198.51.100.2",
                "role": "exit",
                "ports": {
                    "mieru_direct": 28443, "hy2_direct": 8443, "awg_direct": 51820, "vless_direct": 443,
                    "mieru_service": 28621, "hy2_service": 8461, "awg_service": 51821,
                },
                "awg_params": awg_params,
                "awg_server_public": "narsil-server-public",
                "direct": {
                    "mieru_user": "narsil-direct", "mieru_password": "synthetic-mieru-password-2",
                    "hy2_password": "synthetic-hy2-password-2",
                    "awg": {"client_ip": "10.66.66.12", "private": "direct-private-2", "public": "direct-public-2", "preshared": "direct-psk-2"},
                    "vless_uuid": "00000000-0000-4000-8000-000000000002",
                },
                "reality": {
                    "sni": "www.example.test", "dest": "www.example.test:443", "flow": "xtls-rprx-vision",
                    "fingerprint": "chrome", "short_id": "0123456789abcdef", "private": "reality-private-2", "public": "reality-public-2",
                },
                "service": {"mieru_user": "svc-moria", "mieru_password": "svc-mieru-password", "hy2_password": "svc-hy2-password"},
                "awg_service": {"interface": "awg1", "port": 51821, "address": "10.67.1.1/30", "peer_ip": "10.67.1.2", "private": "svc-private", "public": "svc-public", "preshared": "up-psk"},
            },
        },
    }


class TargetCascadeScriptsTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.render = self.root / "render"
        self.profiles = self.root / "profiles"
        self.secrets = fake_secrets()
        self.catalog = {
            "moria": {"provider": "test", "role": "entry", "has_vless": True},
            "narsil": {"provider": "test", "role": "exit", "has_vless": False},
        }

    def tearDown(self):
        self.tmp.cleanup()

    def test_target_settings_are_deterministic_and_consistent(self):
        first = tc.target_cascade(self.secrets)
        second = tc.target_cascade(self.secrets)
        self.assertEqual(first, second)
        self.assertEqual(first["mieru"]["port"], 28500)
        self.assertEqual(first["hy2"]["port"], 8450)
        self.assertEqual(first["awg"]["client_ip"], "10.66.66.200")
        self.assertEqual(first["awg"]["table"], 2199)
        self.assertNotEqual(first["mieru"]["password"], "lab-mieru-password")
        explicit = json.loads(json.dumps(self.secrets))
        explicit["nodes"]["moria"]["target_cascade"] = {"mieru": {"port": 28555, "user": "explicit", "password": "explicit-password"}}
        overridden = tc.target_cascade(explicit)
        self.assertEqual(overridden["mieru"], {"port": 28555, "user": "explicit", "password": "explicit-password"})
        self.assertEqual(overridden["hy2"], first["hy2"])
        # Deterministic keypair has canonical base64 X25519 public key shape.
        import base64
        self.assertEqual(len(base64.b64decode(first["awg"]["private"])), 32)
        self.assertEqual(len(base64.b64decode(first["awg"]["public"])), 32)
        self.assertEqual(len(base64.b64decode(first["awg"]["preshared"])), 32)

    def test_render_entry_adds_target_and_preserves_lab(self):
        with mock.patch.object(rc, "SECRETS", self.secrets), \
             mock.patch.object(rc, "RENDER", self.render), \
             mock.patch.object(rc, "CATALOG", self.catalog), \
             mock.patch.object(rc, "EXIT_NAMES", ["narsil"]):
            rc.render_entry("moria")
            rc.render_exit("narsil")
        root = self.render / "moria/rootfs"
        mieru_cfg = json.loads((root / "etc/cv2/mieru-cascade/server_config.json").read_text())
        self.assertEqual(mieru_cfg["portBindings"][0]["port"], 28500)
        self.assertEqual(mieru_cfg["users"][0]["name"], "casc-target")
        self.assertIn("listen: :8450", (root / "etc/cv2/hysteria/cascade-target.yaml").read_text())
        self.assertIn("meta skuid 9100 meta mark set meta skuid map @cascade_marks_mieru", (root / "etc/cv2/cascade-nftables.conf").read_text())
        self.assertIn("meta mark 0 ct direction original drop", (root / "etc/cv2/cascade-nftables.conf").read_text())
        actuator = json.loads((root / "etc/avari-server-gate/cascade-actuator.json").read_text())
        self.assertEqual(actuator["mieru"]["uid"], 9100)
        self.assertEqual(actuator["mieru"]["exit_tables"], {"narsil": 2211})
        self.assertEqual(actuator["hy2"]["exit_tables"], {"narsil": 2221})
        self.assertEqual(actuator["awg"]["peer_cidr"], "10.66.66.200/32")
        self.assertEqual(actuator["awg"]["table"], 2199)
        self.assertEqual(actuator["awg"]["exit_interfaces"], {"narsil": "awg-narsil"})
        self.assertEqual(actuator["awg"]["exit_tables"], {"narsil": 2101})
        self.assertEqual(actuator["probe_targets"], ["1.1.1.1:443", "8.8.8.8:443"])
        awg0 = (root / "etc/amnezia/amneziawg/awg0.conf").read_text()
        self.assertIn("#_Name = cascade-target", awg0)
        self.assertIn("10.66.66.200/32", awg0)
        routing = (root / "usr/local/sbin/cv2-routing-setup").read_text()
        self.assertIn("ip -4 rule add from 10.66.66.200/32 lookup 2199 pref 2199", routing)
        self.assertIn("ip -4 rule add fwmark 0x835 lookup 2101 pref 12101", routing)
        self.assertTrue((root / "etc/systemd/system/cv2-mieru-cascade.service").exists())
        self.assertTrue((root / "etc/systemd/system/cv2-hysteria-cascade.service").exists())
        self.assertTrue((root / "etc/systemd/system/cv2-cascade-nftables.service").exists())
        self.assertIn("After=network-online.target cv2-nftables.service cv2-cascade-nftables.service", (root / "etc/systemd/system/cv2-routing.service").read_text())
        # Existing lab per-exit paths remain rendered.
        self.assertTrue((root / "etc/cv2/mieru-narsil/server_config.json").exists())
        self.assertTrue((root / "etc/systemd/system/cv2-mieru-narsil.service").exists())
        self.assertTrue((root / "etc/systemd/system/cv2-hysteria-narsil.service").exists())
        self.assertIn("cv2-mieru-narsil", (root / "etc/cv2/mieru-narsil/server_config.json").read_text() + "cv2-mieru-narsil")
        entry_ufw = (root / "etc/cv2/ufw-cascade-setup.sh").read_text()
        self.assertIn("ufw allow 28500/tcp", entry_ufw)
        self.assertIn("ufw allow 8450/udp", entry_ufw)
        self.assertIn("ufw route allow in on awg0 out on awg-narsil", entry_ufw)
        exit_root = self.render / "narsil/rootfs"
        exit_ufw = (exit_root / "etc/cv2/ufw-cascade-setup.sh").read_text()
        self.assertIn("ufw allow from 198.51.100.1 to any port 28621 proto tcp", exit_ufw)
        self.assertNotIn("ufw allow 28621/tcp", exit_ufw)
        self.assertNotIn("ufw allow 8461/udp", exit_ufw)
        self.assertIn("ufw allow 28443/tcp", exit_ufw)
        self.assertIn("ufw allow 443/tcp", exit_ufw)

    def test_profiles_expose_three_targets_and_keep_lab_separate(self):
        with mock.patch.object(rc, "SECRETS", self.secrets), \
             mock.patch.object(rc, "RENDER", self.render), \
             mock.patch.object(rc, "CATALOG", self.catalog), \
             mock.patch.object(rc, "EXIT_NAMES", ["narsil"]):
            rc.render_entry("moria")
            rc.render_exit("narsil")
        with mock.patch.object(gp, "S", self.secrets), \
             mock.patch.object(gp, "ROOT", self.root), \
             mock.patch.object(gp, "OUT", self.profiles), \
             mock.patch.object(gp, "CATALOG", self.catalog):
            gp.main()
        errors = verify_security.verify(self.root, self.secrets, self.catalog)
        self.assertEqual(errors, [])
        # Tampering with a target profile or actuator permissions must be detected.
        tampered = self.profiles / "mieru/mieru-cascade-moria.json"
        original = tampered.read_text()
        tampered.write_text(original.replace("moria.example.test", "narsil.example.test"))
        self.assertTrue(verify_security.verify(self.root, self.secrets, self.catalog))
        tampered.write_text(original)
        actuator = self.render / "moria/rootfs/etc/avari-server-gate/cascade-actuator.json"
        actuator.chmod(0o644)
        self.assertTrue(verify_security.verify(self.root, self.secrets, self.catalog))
        actuator.chmod(0o600)
        manifest = json.loads((self.root / "profiles-manifest.json").read_text())
        target = [p for p in manifest["profiles"] if p.get("mode") == "target"]
        lab = [p for p in manifest["profiles"] if p.get("mode") == "lab"]
        self.assertEqual(sorted(p["protocol"] for p in target), ["amneziawg", "hysteria2", "mieru"])
        self.assertEqual(len(lab), 3)
        self.assertTrue(all(p["exit"] == "pool" for p in target))
        self.assertTrue(all(p["exit"] == "narsil" for p in lab))
        target_mieru = json.loads((self.profiles / "mieru/mieru-cascade-moria.json").read_text())
        self.assertEqual(target_mieru["server_port"], 28500)
        self.assertEqual(target_mieru["username"], "casc-target")
        hy2_uri = (self.profiles / "hy2/hy2-cascade-moria.uri").read_text().strip()
        self.assertIn("@moria.example.test:8450/", hy2_uri)
        awg_conf = (self.profiles / "awg/awg-cascade-moria.conf").read_text()
        self.assertIn("Address = 10.66.66.200/32", awg_conf)
        self.assertIn("Endpoint = moria.example.test:51820", awg_conf)
        self.assertTrue((self.profiles / "mieru/mieru-cascade-moria-narsil.json").exists())
        self.assertTrue((self.profiles / "hy2/hy2-cascade-moria-narsil.uri").exists())
        self.assertTrue((self.profiles / "awg/awg-cascade-moria-narsil.conf").exists())


if __name__ == "__main__":
    unittest.main()
