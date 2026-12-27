#!/usr/bin/env python3
"""Isolated tests for ops/launch/render_configs.py CP-2 managed/legacy modes."""
import base64
import json
import sys
import tempfile
import unittest
import uuid
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import render_configs as rc


def b64(n):
    return base64.b64encode(bytes([n]) * 32).decode()


def fixture_secrets():
    ports = {
        "mieru_direct": 28443, "hy2_direct": 8443, "awg_direct": 51820,
        "mieru_cascade": 28500, "hy2_cascade": 8450,
        "mieru_service": 28621, "hy2_service": 8461, "awg_service": 51821,
        "awg_cascade_table": 2199,
    }
    awg_params = {
        "Jc": 4, "Jmin": 40, "Jmax": 70, "S1": 10, "S2": 20, "S3": 30, "S4": 40,
        "H1": 1, "H2": 2, "H3": 3, "H4": 4, "I1": 5, "I2": 6, "I3": 7, "I4": 8, "I5": 9,
        "HeaderProtectionKey": "example", "ContentPaddingAddition": 0,
    }
    nodes = {}
    for idx, (name, role, cascade, admin_only) in enumerate([
        ("rivendell", "entry", False, False),
        ("bree", "exit", True, False),
        ("isengard", "exit", True, False),
        ("narsil", "exit", False, False),
    ]):
        node = {
            "name": name, "domain": f"{name}.example.test", "role": role,
            "ports": dict(ports), "awg_params": dict(awg_params, PrivateKey=b64(3 + idx)),
            "direct": {
                "mieru_user": f"{name}-direct", "mieru_password": f"{name}-mieru-secret",
                "hy2_password": f"{name}-hy2-secret",
                "awg": {"client_ip": "10.66.66.11", "private": b64(20 + idx),
                        "public": b64(40 + idx), "preshared": b64(60 + idx)},
            },
        }
        if role == "exit":
            node["service"] = {
                "mieru_user": "svc-rivendell", "mieru_password": "svc-mieru-secret",
                "hy2_password": "svc-hy2-secret",
            }
        nodes[name] = node
    entry = nodes["rivendell"]
    entry["cascade"] = {"mieru": {}, "hy2": {}}
    entry["awg_upstream"] = {}
    for idx, ex in enumerate(["bree", "isengard"]):
        entry["cascade"]["mieru"][ex] = {"table": 2211 + idx, "tun": f"avm-{ex}", "tun_ip": f"172.30.{idx+1}.1/30"}
        entry["cascade"]["hy2"][ex] = {"table": 2221 + idx, "tun": f"avh-{ex}", "tun_ip": f"172.30.{idx+3}.1/30"}
        entry["awg_upstream"][ex] = {
            "interface": f"awg-{ex}", "table": 2101 + idx, "client_ip": f"10.66.66.{21+idx}",
            "address": f"10.67.{idx+1}.2/30", "private": b64(70 + idx), "public": b64(80 + idx),
            "preshared": b64(90 + idx),
        }
        nodes[ex]["awg_service"] = {
            "interface": "awg1", "address": f"10.67.{idx+1}.1/30", "port": 51821,
            "private": b64(100 + idx), "public": b64(110 + idx), "preshared": b64(90 + idx),
        }
    entry["awg_server_public"] = b64(120)
    entry["target_cascade"] = {
        "mieru": {"port": 28500, "user": "casc-target", "password": "target-mieru-secret"},
        "hy2": {"port": 8450, "password": "target-hy2-secret"},
        "awg": {"client_ip": "10.66.66.200", "table": 2199, "private": b64(130),
                "public": b64(140), "preshared": b64(150)},
        "nft_table": "avari_cascade", "mieru_map": "cascade_marks_mieru",
        "hy2_map": "cascade_marks_hy2", "mieru_uid": 9100, "hy2_uid": 9200,
    }
    return {"cluster": "test", "nodes": nodes}


CATALOG = {
    "rivendell": {"role": "entry", "cascade_exit": False, "admin_only": False},
    "bree": {"role": "exit", "cascade_exit": True, "admin_only": False},
    "isengard": {"role": "exit", "cascade_exit": True, "admin_only": False},
    "narsil": {"role": "exit", "cascade_exit": False, "admin_only": False},
}


class RenderConfigsCP2Test(unittest.TestCase):
    def render(self, mode):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        render_dir = root / "render"
        secrets = fixture_secrets()
        rc.configure(secrets=secrets, root=root, render_dir=render_dir, mode=mode, catalog=CATALOG)
        rc.render_nodes(list(secrets["nodes"]))
        return render_dir, secrets

    def test_relay_via_adds_policy_rule_to_exit_ip_through_upstream(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        render_dir = root / "render"
        secrets = fixture_secrets()
        secrets["nodes"]["isengard"]["ip"] = "203.0.113.10"
        catalog = {**CATALOG, "isengard": {**CATALOG["isengard"], "relay_via": "bree"}}
        rc.configure(secrets=secrets, root=root, render_dir=render_dir, mode="managed", catalog=catalog)
        rc.render_nodes(["rivendell"])
        routing = (render_dir / "rivendell" / "rootfs" / "usr/local/sbin/avari-routing-setup").read_text()
        self.assertIn("ip -4 rule del pref 2090 2>/dev/null || true", routing)
        self.assertIn("ip -4 rule add to 203.0.113.10/32 lookup 2101 pref 2090", routing)
        self.assertNotIn("lookup 2102 pref 2090", routing)

    def read(self, render_dir, node, path):
        return (render_dir / node / "rootfs" / path.lstrip("/")).read_text()

    def path(self, render_dir, node, path):
        return render_dir / node / "rootfs" / path.lstrip("/")

    def mode(self, render_dir, node, path):
        return self.path(render_dir, node, path).stat().st_mode & 0o777

    def test_managed_mode_creates_only_service_and_breakglass_credentials(self):
        render_dir, secrets = self.render("managed")
        # Direct Mieru users are not rendered; cascade listener has no shared static user.
        direct_cfg = json.loads(self.read(render_dir, "rivendell", "/etc/mita/server_config.json"))
        self.assertEqual(direct_cfg["users"], [])
        cascade_cfg = json.loads(self.read(render_dir, "rivendell", "/etc/avari-cascade/mieru-cascade/server_config.json"))
        self.assertEqual(cascade_cfg["users"], [])
        # Service credential on cascade exit listeners is still rendered.
        exit_cfg = json.loads(self.read(render_dir, "bree", "/etc/mita/server_config.json"))
        self.assertEqual([u["name"] for u in exit_cfg["users"]], ["svc-rivendell"])
        # Hysteria configs use Gate-owned loopback HTTP auth, not static passwords.
        for node, path, port in [
            ("rivendell", "/etc/avari-cascade/hysteria/direct.yaml", 8443),
            ("rivendell", "/etc/avari-cascade/hysteria/cascade-target.yaml", 8450),
            ("bree", "/etc/avari-cascade/hysteria/direct.yaml", 8443),
            ("bree", "/etc/avari-cascade/hysteria/service.yaml", 8461),
        ]:
            text = self.read(render_dir, node, path)
            self.assertIn("type: http", text, path)
            self.assertIn(rc.HYSTERIA_AUTH_URL, text, path)
            self.assertNotIn("type: password", text, path)
            self.assertNotIn("password:", text, path)
        # AWG direct static peers are replaced by one breakglass peer.
        awg0 = self.read(render_dir, "rivendell", "/etc/amnezia/amneziawg/awg0.conf")
        self.assertIn("#_Name = breakglass", awg0)
        self.assertNotIn("#_Name = direct", awg0)
        self.assertNotIn("#_Name = cascade-target", awg0)
        self.assertIn("#_Name = cascade-bree", awg0)  # service tunnel preserved
        exit_awg = self.read(render_dir, "bree", "/etc/amnezia/amneziawg/awg0.conf")
        self.assertIn("#_Name = breakglass", exit_awg)
        self.assertNotIn("#_Name = direct", exit_awg)
        # Gate actuator/split match the whole cascade pool (/25).
        actuator = json.loads(self.read(render_dir, "rivendell", "/etc/avari-server-gate/cascade-actuator.json"))
        self.assertEqual(actuator["awg"]["peer_cidr"], "10.66.66.128/25")
        nft = self.read(render_dir, "rivendell", "/etc/avari-cascade/cascade-nftables.conf")
        self.assertIn("ip saddr 10.66.66.128/25", nft)
        routing = self.read(render_dir, "rivendell", "/usr/local/sbin/avari-routing-setup")
        self.assertIn("from 10.66.66.128/25 lookup 2199", routing)
        self.assertIn("fwmark 0x51 lookup main", routing)
        # Separate breakglass seed is a valid single reserved direct credential.
        bg = json.loads(self.read(render_dir, "rivendell", "/etc/avari-server-gate/breakglass.json"))
        self.assertEqual(len(bg), 1)
        self.assertEqual(bg[0]["protocol"], "awg")
        self.assertEqual(bg[0]["route"], "direct")
        self.assertEqual(uuid.UUID(bg[0]["credential_id"]).version, 5)
        self.assertEqual(bg[0]["client_ip"], "10.66.66.11")
        self.assertEqual(bg[0]["private_key"], secrets["nodes"]["rivendell"]["direct"]["awg"]["private"])
        self.assertEqual(self.mode(render_dir, "rivendell", "/etc/avari-server-gate/breakglass.json"), 0o600)
        self.assertEqual(self.mode(render_dir, "bree", "/etc/avari-server-gate/breakglass.json"), 0o600)
        # Gate dropin carries public node domain for client profile export.
        for node in ("rivendell", "bree", "isengard", "narsil"):
            dropin = "/etc/systemd/system/avari-server-gate.service.d/node-domain.conf"
            self.assertIn(
                f'Environment="AVARI_NODE_DOMAIN={secrets["nodes"][node]["domain"]}"',
                self.read(render_dir, node, dropin),
                node,
            )
            self.assertEqual(self.mode(render_dir, node, dropin), 0o644, node)
        # Entry Gate must start after cascade nftables/routing/AWG and restore state.
        entry_order = self.read(render_dir, "rivendell", "/etc/systemd/system/avari-server-gate.service.d/cascade-order.conf")
        self.assertIn("After=avari-cascade-nftables.service avari-routing.service awg-quick@awg0.service awg-quick@awg-bree.service awg-quick@awg-isengard.service", entry_order)
        self.assertFalse((render_dir / "bree" / "rootfs" / "etc/systemd/system/avari-server-gate.service.d/cascade-order.conf").exists())
        # Bootstrap service-hy2.json is rendered 0600 alongside breakglass.
        for node in ("rivendell", "bree", "isengard", "narsil"):
            p = self.path(render_dir, node, "/etc/avari-server-gate/service-hy2.json")
            self.assertTrue(p.exists(), node)
            self.assertEqual(self.mode(render_dir, node, "/etc/avari-server-gate/service-hy2.json"), 0o600, node)
        self.assertEqual(json.loads(self.read(render_dir, "rivendell", "/etc/avari-server-gate/service-hy2.json")), [])
        self.assertEqual(json.loads(self.read(render_dir, "narsil", "/etc/avari-server-gate/service-hy2.json")), [])
        bree_svc = json.loads(self.read(render_dir, "bree", "/etc/avari-server-gate/service-hy2.json"))
        self.assertEqual(len(bree_svc), 1)
        self.assertEqual(bree_svc[0]["name"], "hy2-service-bree")
        self.assertEqual(bree_svc[0]["token"], secrets["nodes"]["bree"]["service"]["hy2_password"])
        self.assertTrue(bree_svc[0]["username"])
        # Entry egress to bree uses the same service token that Exit Gate accepts.
        egress = json.loads(self.read(render_dir, "rivendell", "/etc/avari-cascade/egress/hy2-bree.json"))
        self.assertEqual(egress["outbounds"][0]["password"], bree_svc[0]["token"])
        # Exit service listener uses Gate HTTP auth, not the static token.
        service_yaml = self.read(render_dir, "bree", "/etc/avari-cascade/hysteria/service.yaml")
        self.assertIn("type: http", service_yaml)
        self.assertIn(rc.HYSTERIA_AUTH_URL, service_yaml)
        self.assertNotIn(secrets["nodes"]["bree"]["service"]["hy2_password"], service_yaml)

    def test_legacy_mode_preserves_static_direct_and_cascade_users(self):
        render_dir, _ = self.render("legacy")
        direct_cfg = json.loads(self.read(render_dir, "rivendell", "/etc/mita/server_config.json"))
        self.assertEqual([u["name"] for u in direct_cfg["users"]], ["rivendell-direct"])
        cascade_cfg = json.loads(self.read(render_dir, "rivendell", "/etc/avari-cascade/mieru-cascade/server_config.json"))
        self.assertEqual([u["name"] for u in cascade_cfg["users"]], ["casc-target"])
        direct_yaml = self.read(render_dir, "rivendell", "/etc/avari-cascade/hysteria/direct.yaml")
        self.assertIn("type: password", direct_yaml)
        self.assertNotIn("type: http", direct_yaml)
        awg0 = self.read(render_dir, "rivendell", "/etc/amnezia/amneziawg/awg0.conf")
        self.assertIn("#_Name = direct", awg0)
        self.assertIn("#_Name = cascade-target", awg0)
        actuator = json.loads(self.read(render_dir, "rivendell", "/etc/avari-server-gate/cascade-actuator.json"))
        self.assertEqual(actuator["awg"]["peer_cidr"], "10.66.66.200/32")
        nft = self.read(render_dir, "rivendell", "/etc/avari-cascade/cascade-nftables.conf")
        self.assertIn("ip saddr 10.66.66.200", nft)
        self.assertFalse((render_dir / "rivendell" / "rootfs" / "etc/avari-server-gate/breakglass.json").exists())
        for node in ("rivendell", "bree", "isengard", "narsil"):
            self.assertFalse(self.path(render_dir, node, "/etc/avari-server-gate/service-hy2.json").exists(), node)
        self.assertFalse(self.path(render_dir, "bree", "/etc/avari-server-gate/breakglass.json").exists())
        service_yaml = self.read(render_dir, "bree", "/etc/avari-cascade/hysteria/service.yaml")
        self.assertIn("type: password", service_yaml)
        self.assertNotIn("type: http", service_yaml)

    def test_cli_legacy_flag_and_managed_default(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            (root / "secrets.json").write_text(json.dumps(fixture_secrets()))
            # The launch catalog is not checked into the repository; reuse the
            # synthetic catalog for the CLI path (main only loads catalog.json
            # when none is configured yet).
            rc.configure(catalog=CATALOG)
            rc.main(["--root", str(root), "--mode", "managed", "rivendell"])
            direct_cfg = json.loads((root / "render/rivendell/rootfs/etc/mita/server_config.json").read_text())
            self.assertEqual(direct_cfg["users"], [])
            rc.main(["--root", str(root), "--legacy-static-direct", "rivendell"])
            direct_cfg = json.loads((root / "render/rivendell/rootfs/etc/mita/server_config.json").read_text())
            self.assertEqual([u["name"] for u in direct_cfg["users"]], ["rivendell-direct"])


if __name__ == "__main__":
    unittest.main()
