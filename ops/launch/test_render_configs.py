#!/usr/bin/env python3
"""Isolated tests for ops/launch/render_configs.py CP-2 managed/legacy modes."""
import base64
import importlib.util
import json
import shutil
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


def zone_lines(prefix="10"):
    return [f"{prefix}.{i // 256}.{i % 256}.0/24" for i in range(1024)]


class FakeLoaderCommands:
    def __init__(self, *, curl_ok=True, table=True, apply=True):
        self.curl_ok = curl_ok
        self.table = table
        self.apply = apply
        self.calls = []

    def run(self, command, timeout, input_text=None):
        self.calls.append(list(command))
        if command and command[0] == "curl":
            if not self.curl_ok:
                return False
            output = command[command.index("-o") + 1]
            Path(output).write_text("\n".join(zone_lines()) + "\n")
            return True
        if command == ["/usr/sbin/nft", "list", "table", "inet", "avari_cascade"]:
            return self.table
        if command == ["/usr/sbin/nft", "-f", "-"]:
            self.input = input_text
            return self.apply
        raise AssertionError(f"unexpected command {command!r}")


class SplitLoaderStatusTest(unittest.TestCase):
    def render(self, mode):
        root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, root, True)
        render_dir = root / "render"
        secrets = fixture_secrets()
        rc.configure(secrets=secrets, root=root, render_dir=render_dir, mode=mode, catalog=CATALOG)
        rc.render_nodes(list(secrets["nodes"]))
        return render_dir, secrets

    def read(self, render_dir, node, path):
        return (render_dir / node / "rootfs" / path.lstrip("/")).read_text()

    def path(self, render_dir, node, path):
        return render_dir / node / "rootfs" / path.lstrip("/")

    def mode(self, render_dir, node, path):
        return self.path(render_dir, node, path).stat().st_mode & 0o777

    def load_loader(self):
        root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, root, True)
        secrets = fixture_secrets()
        rc.configure(secrets=secrets, root=root, render_dir=root / "render", mode="managed", catalog=CATALOG)
        rc.render_nodes(["rivendell"])
        source = root / "render/rivendell/rootfs/usr/local/sbin/avari-ru-list-load"
        data = root / "data"
        data.mkdir()
        script = data / "loader.py"
        script.write_text(source.read_text())
        spec = importlib.util.spec_from_file_location("rendered_split_loader", script)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        mod.DIR = data
        mod.ZONE = data / "ru.zone"
        mod.CACHE_META = data / "ru.zone.metadata.json"
        mod.STATUS = data / "ru-split-status.json"
        mod.FALLBACK = data / "fallback.zone"
        mod.ENV = data / "split.env"
        mod.URL = "https://example.invalid/ru.zone"
        return mod, data

    def test_success_records_distinct_attempt_apply_and_data_times(self):
        mod, data = self.load_loader()
        stamps = iter(["2026-12-27T01:00:00+00:00", "2026-12-27T01:00:01+00:00",
                       "2026-12-27T01:00:02+00:00", "2026-12-27T01:01:00+00:00"])
        mod.timestamp = lambda: next(stamps)
        commands = FakeLoaderCommands()
        mod.run = commands.run

        mod.main()
        status = json.loads((data / "ru-split-status.json").read_text())
        self.assertEqual(status["result"], "ok")
        self.assertEqual(status["source"], "ipdeny")
        self.assertEqual(status["loaded_prefixes"], 1024)
        self.assertEqual(status["last_attempt_at"], "2026-12-27T01:00:00+00:00")
        self.assertEqual(status["data_at"], "2026-12-27T01:00:01+00:00")
        self.assertEqual(status["last_applied_at"], "2026-12-27T01:00:02+00:00")
        self.assertIsNone(status["last_error"])
        self.assertTrue((data / "ru.zone").exists())
        meta = json.loads((data / "ru.zone.metadata.json").read_text())
        self.assertEqual(meta["data_at"], "2026-12-27T01:00:01+00:00")

    def test_cache_reapply_keeps_data_age_and_updates_apply_time(self):
        mod, data = self.load_loader()
        stamps = iter([
            "2026-12-27T01:00:00+00:00", "2026-12-27T01:00:01+00:00", "2026-12-27T01:00:02+00:00",
            "2026-12-27T03:00:00+00:00", "2026-12-27T03:00:02+00:00",
            "2026-12-27T05:00:00+00:00", "2026-12-27T05:00:02+00:00",
        ])
        mod.timestamp = lambda: next(stamps)
        ok = FakeLoaderCommands()
        mod.run = ok.run
        mod.main()
        first = json.loads((data / "ru-split-status.json").read_text())

        offline = FakeLoaderCommands(curl_ok=False)
        mod.run = offline.run
        mod.main()
        second = json.loads((data / "ru-split-status.json").read_text())
        self.assertEqual(second["source"], "cache")
        self.assertEqual(second["data_at"], first["data_at"])
        self.assertEqual(second["last_applied_at"], "2026-12-27T03:00:02+00:00")
        self.assertEqual(second["last_attempt_at"], "2026-12-27T03:00:00+00:00")
        self.assertEqual(second["result"], "ok")

        mod.main()
        third = json.loads((data / "ru-split-status.json").read_text())
        self.assertEqual(third["data_at"], first["data_at"])
        self.assertEqual(third["last_applied_at"], "2026-12-27T05:00:02+00:00")

    def test_bundled_fallback_has_no_data_date(self):
        mod, data = self.load_loader()
        mod.FALLBACK.write_text("\n".join(zone_lines("172")) + "\n")
        stamps = iter(["2026-12-27T01:00:00+00:00", "2026-12-27T01:00:02+00:00"])
        mod.timestamp = lambda: next(stamps)
        mod.run = FakeLoaderCommands(curl_ok=False).run
        mod.main()
        status = json.loads((data / "ru-split-status.json").read_text())
        self.assertEqual(status["result"], "ok")
        self.assertEqual(status["source"], "bundled")
        self.assertEqual(status["loaded_prefixes"], 1024)
        self.assertIsNone(status["data_at"])
        self.assertIsNotNone(status["last_applied_at"])

    def test_errors_keep_last_success_and_safe_error_code(self):
        mod, data = self.load_loader()
        stamps = iter([
            "2026-12-27T01:00:00+00:00", "2026-12-27T01:00:01+00:00", "2026-12-27T01:00:02+00:00",
            "2026-12-27T02:00:00+00:00", "2026-12-27T03:00:00+00:00", "2026-12-27T04:00:00+00:00",
            "2026-12-27T05:00:00+00:00",
        ])
        mod.timestamp = lambda: next(stamps)
        mod.run = FakeLoaderCommands().run
        mod.main()
        success = json.loads((data / "ru-split-status.json").read_text())

        mod.run = FakeLoaderCommands(curl_ok=False, apply=False).run
        with self.assertRaises(SystemExit):
            mod.main()
        failed_apply = json.loads((data / "ru-split-status.json").read_text())
        self.assertEqual(failed_apply["result"], "error")
        self.assertEqual(failed_apply["last_error"], "nft_apply_failed")
        self.assertEqual(failed_apply["last_attempt_at"], "2026-12-27T02:00:00+00:00")
        for key in ("last_applied_at", "data_at", "source", "loaded_prefixes"):
            self.assertEqual(failed_apply[key], success[key], key)

        mod.run = FakeLoaderCommands(table=False).run
        with self.assertRaises(SystemExit):
            mod.main()
        missing_table = json.loads((data / "ru-split-status.json").read_text())
        self.assertEqual(missing_table["last_error"], "nft_table_unavailable")
        self.assertEqual(missing_table["last_applied_at"], success["last_applied_at"])

        mod.ZONE.unlink()
        mod.run = FakeLoaderCommands(curl_ok=False).run
        mod.main()
        unavailable = json.loads((data / "ru-split-status.json").read_text())
        self.assertEqual(unavailable["result"], "error")
        self.assertEqual(unavailable["last_error"], "list_unavailable")
        self.assertEqual(unavailable["loaded_prefixes"], success["loaded_prefixes"])
        self.assertEqual(unavailable["last_applied_at"], success["last_applied_at"])

    def test_actuator_declares_ru_mark_for_gate_and_launch_routing(self):
        render_dir, _ = self.render("managed")
        actuator = json.loads(self.read(render_dir, "rivendell", "/etc/avari-server-gate/cascade-actuator.json"))
        self.assertEqual(actuator["awg"]["ru_mark"], 81)
        routing = self.read(render_dir, "rivendell", "/usr/local/sbin/avari-routing-setup")
        self.assertIn("ip -4 rule add fwmark 0x51 lookup main pref 2198", routing)
        nft = self.read(render_dir, "rivendell", "/etc/avari-cascade/cascade-nftables.conf")
        self.assertIn("ip saddr @awg_split_clients ip daddr @ru_nets meta mark set 0x51 accept", nft)
        self.assertIn("set awg_split_clients {\n    type ipv4_addr;\n  }", nft)
        self.assertIn("ip saddr 10.66.66.128/25 ip daddr @extra_foreign_nets meta mark set 0 accept", nft)
        marker = self.path(render_dir, "rivendell", "/etc/avari-server-gate/awg-modes.enabled")
        self.assertTrue(marker.is_file())
        self.assertEqual(self.mode(render_dir, "rivendell", "/etc/avari-server-gate/awg-modes.enabled"), 0o600)
        self.assertFalse(self.path(render_dir, "bree", "/etc/avari-server-gate/awg-modes.enabled").exists())

    def test_legacy_entry_keeps_awg_ru_rules_and_has_no_mode_marker(self):
        render_dir, _ = self.render("legacy")
        nft = self.read(render_dir, "rivendell", "/etc/avari-cascade/cascade-nftables.conf")
        self.assertNotIn("awg_split_clients", nft)
        self.assertIn("ip saddr 10.66.66.200 ip daddr @ru_nets meta mark set 0x51 accept", nft)
        self.assertIn("ip saddr 10.66.66.200 ip daddr @extra_ru_nets meta mark set 0x51 accept", nft)
        for node in ("rivendell", "bree", "isengard", "narsil"):
            self.assertFalse(
                self.path(render_dir, node, "/etc/avari-server-gate/awg-modes.enabled").exists(), node
            )

    def test_awg_tuning_defaults_and_overrides_cover_mtu_and_awg_only_mss(self):
        # Defaults preserve existing direct/upstream MTUs and clamp numeric MSS.
        render_dir, _ = self.render("managed")
        entry_awg0 = self.read(render_dir, "rivendell", "/etc/amnezia/amneziawg/awg0.conf")
        exit_awg0 = self.read(render_dir, "bree", "/etc/amnezia/amneziawg/awg0.conf")
        self.assertIn("MTU = 1280\n", entry_awg0)
        self.assertIn("MTU = 1280\n", exit_awg0)
        for tunnel in ("awg-bree", "awg-isengard"):
            self.assertIn(
                "MTU = 1400\n",
                self.read(render_dir, "rivendell", f"/etc/amnezia/amneziawg/{tunnel}.conf"),
                tunnel,
            )
        self.assertIn("MTU = 1400\n", self.read(render_dir, "bree", "/etc/amnezia/amneziawg/awg1.conf"))
        nft = self.read(render_dir, "rivendell", "/etc/avari-cascade/nftables.conf")
        self.assertIn(
            'iifname { "awg0", "awg-bree", "awg-isengard" } '
            "tcp flags syn tcp option maxseg size > 1100 tcp option maxseg size set 1100",
            nft,
        )
        self.assertIn(
            'oifname { "awg0", "awg-bree", "awg-isengard" } '
            "tcp flags syn tcp option maxseg size > 1100 tcp option maxseg size set 1100",
            nft,
        )
        self.assertNotIn("tcp flags syn tcp option maxseg size set 1100", nft)
        # Non-AWG forwarding rules/entities stay outside the clamp.
        self.assertNotIn('iifname { "awg0", "awg-bree", "awg-isengard" } tcp flags syn tcp option maxseg size > 1100\n', nft)

        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        tuned_render = root / "render"
        secrets = fixture_secrets()
        secrets["nodes"]["rivendell"]["awg_tuning"] = {
            "client_mtu": 1300, "upstream_mtu": 1440, "mss": 1160,
        }
        secrets["nodes"]["bree"]["awg_tuning"] = {
            "client_mtu": 1320, "upstream_mtu": 1420, "mss": "pmtu",
        }
        rc.configure(secrets=secrets, root=root, render_dir=tuned_render, mode="managed", catalog=CATALOG)
        rc.render_nodes(["rivendell", "bree"])
        self.assertIn(
            "MTU = 1300\n",
            (tuned_render / "rivendell/rootfs/etc/amnezia/amneziawg/awg0.conf").read_text(),
        )
        self.assertIn(
            "MTU = 1320\n",
            (tuned_render / "bree/rootfs/etc/amnezia/amneziawg/awg0.conf").read_text(),
        )
        # Exit upstream MTU is used on both ends of the service tunnel.
        self.assertIn(
            "MTU = 1420\n",
            (tuned_render / "rivendell/rootfs/etc/amnezia/amneziawg/awg-bree.conf").read_text(),
        )
        self.assertIn(
            "MTU = 1400\n",
            (tuned_render / "rivendell/rootfs/etc/amnezia/amneziawg/awg-isengard.conf").read_text(),
        )
        self.assertIn(
            "MTU = 1420\n",
            (tuned_render / "bree/rootfs/etc/amnezia/amneziawg/awg1.conf").read_text(),
        )
        entry_nft = (tuned_render / "rivendell/rootfs/etc/avari-cascade/nftables.conf").read_text()
        self.assertIn("tcp option maxseg size > 1160 tcp option maxseg size set 1160", entry_nft)
        exit_nft = (tuned_render / "bree/rootfs/etc/avari-cascade/nftables.conf").read_text()
        self.assertIn('iifname { "awg0", "awg1" } tcp flags syn tcp option maxseg size set rt mtu', exit_nft)
        self.assertIn('oifname { "awg0", "awg1" } tcp flags syn tcp option maxseg size set rt mtu', exit_nft)
        # Egress/sing-box and Mieru MTUs remain non-AWG defaults.
        egress = json.loads((tuned_render / "rivendell/rootfs/etc/avari-cascade/egress/mieru-bree.json").read_text())
        self.assertEqual(egress["inbounds"][0]["mtu"], 1400)
        mita = json.loads((tuned_render / "rivendell/rootfs/etc/mita/server_config.json").read_text())
        self.assertEqual(mita["mtu"], 1400)

    def test_awg_tuning_validation_rejects_bad_shapes_and_ranges(self):
        bad_values = [
            {"client_mtu": 1279},
            {"client_mtu": 1501},
            {"client_mtu": True},
            {"client_mtu": "1280"},
            {"upstream_mtu": 0},
            {"upstream_mtu": 1600},
            {"mss": "bad"},
            {"mss": 535},
            {"mss": 65536},
            {"mss": False},
            {"unknown": 1},
            "invalid",
        ]
        for tuning in bad_values:
            with self.subTest(tuning=tuning):
                tmp = tempfile.TemporaryDirectory()
                self.addCleanup(tmp.cleanup)
                root = Path(tmp.name)
                secrets = fixture_secrets()
                secrets["nodes"]["rivendell"]["awg_tuning"] = tuning
                rc.configure(secrets=secrets, root=root, render_dir=root / "render",
                             mode="managed", catalog=CATALOG)
                with self.assertRaises((ValueError, SystemExit)):
                    rc.render_nodes(["rivendell"])


if __name__ == "__main__":
    unittest.main()
