#!/usr/bin/env python3
"""Isolated tests for launch deployment staging, preservation and rollback."""
import base64
import io
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import deploy_bundle as db
import deploy_node as dn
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
        "HeaderProtectionKey": "synthetic-example", "ContentPaddingAddition": 0,
    }
    nodes = {}
    for idx, (name, role, cascade, domain) in enumerate([
        ("rivendell", "entry", False, "rivendell.example.test"),
        ("bree", "exit", True, "bree.example.test"),
        ("isengard", "exit", True, "isengard.example.test"),
        ("narsil", "exit", False, "narsil.example.test"),
    ]):
        node = {
            "name": name, "domain": domain, "role": role, "ports": dict(ports),
            "awg_params": dict(awg_params, PrivateKey=b64(3 + idx)),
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
    return {"cluster": "test", "generated_at": "2026-01-01T00:00:00Z", "nodes": nodes}


def fixture_catalog():
    return {
        "rivendell": {"role": "entry", "cascade_exit": False, "admin_only": False,
                      "domain": "rivendell.example.test", "slug": "rivendell"},
        "bree": {"role": "exit", "cascade_exit": True, "admin_only": False,
                 "domain": "bree.example.test", "slug": "bree"},
        "isengard": {"role": "exit", "cascade_exit": True, "admin_only": False,
                     "domain": "isengard.example.test", "slug": "isengard"},
        "narsil": {"role": "exit", "cascade_exit": False, "admin_only": False,
                   "domain": "narsil.example.test", "slug": "narsil"},
    }


CATALOG = fixture_catalog()


def target_for(node, mode, secrets=None):
    secrets = secrets or fixture_secrets()
    meta = CATALOG[node]
    return db.expected_files(
        mode, meta["role"], "1" if meta["cascade_exit"] else "0", node,
        secrets["nodes"][node]["domain"],
    )


def render_case(parent, mode="managed", node="rivendell", secrets=None,
                adjust=None, record=True):
    case = Path(tempfile.mkdtemp(prefix="case-", dir=parent))
    secrets = secrets or fixture_secrets()
    render_dir = case / "render"
    rc.configure(secrets=secrets, root=case, render_dir=render_dir, mode=mode, catalog=CATALOG)
    rc.render_nodes(list(secrets["nodes"]))
    rootfs = render_dir / node / "rootfs"
    target = target_for(node, mode, secrets)
    if adjust:
        changed_target = adjust(rootfs, target)
        if changed_target is not None:
            target = changed_target
    manifest = None
    manifest_path = render_dir / node / "deploy-manifest.json"
    if record:
        manifest = db.metadata(rootfs, target)
        manifest_path.write_text(json.dumps(manifest))
    return SimpleNamespace(case=case, rootfs=rootfs, target=target, manifest=manifest,
                           manifest_path=manifest_path, mode=mode, node=node)


def strict_pack(case):
    manifest = db.metadata(case.rootfs, case.target)
    saved = json.loads(case.manifest_path.read_text())
    if manifest != saved:
        raise db.DeployError("render is stale or was prepared for another mode; rerun deploy.sh render")
    buf = io.BytesIO()
    db.pack(case.rootfs, manifest, buf)
    return buf.getvalue()


def make_stage(parent, case, site=b"<!doctype html><title>node</title>\n"):
    stage = Path(tempfile.mkdtemp(prefix="stage-", dir=parent))
    stage.chmod(0o700)
    (stage / "rootfs.tar").write_bytes(strict_pack(case))
    (stage / "node-site-index.html").write_bytes(site)
    (stage / "apply_node.sh").write_text("#!/usr/bin/env bash\nexit 0\n")
    (stage / "apply_node.sh").chmod(0o755)
    return stage


def install_tree(root, source):
    root = Path(root)
    for path in sorted(Path(source).rglob("*")):
        if path.is_dir():
            continue
        rel = path.relative_to(source).as_posix()
        dst = root / rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        dst.write_bytes(path.read_bytes())
        mode = stat.S_IMODE(path.stat().st_mode)
        if rel.startswith(db.CASCADE + "/hysteria/"):
            mode = 0o640
        dst.chmod(mode)


def write_file(root, name, content, mode=0o600):
    dst = Path(root) / name
    dst.parent.mkdir(parents=True, exist_ok=True)
    dst.write_bytes(content if isinstance(content, bytes) else content.encode())
    dst.chmod(mode)
    return dst


def setup_configured(root, case, site=b"<!doctype html><title>node</title>\n"):
    install_tree(root, case.rootfs)
    write_file(root, dn.IDENTITY, json.dumps(case.target), 0o600)
    write_file(root, dn.WEB, site, 0o644)


def peer_names(text):
    return re.findall(r"(?m)^\s*#_Name\s*=\s*(\S+)\s*$", text)


def append_peer(path, name, public, psk, allowed):
    text = Path(path).read_text()
    if not text.endswith("\n"):
        text += "\n"
    text += (
        "\n[Peer]\n"
        f"#_Name = {name}\n"
        f"PublicKey = {public}\n"
        f"PresharedKey = {psk}\n"
        f"AllowedIPs = {allowed}\n"
    )
    Path(path).write_text(text)


def remove_peer(path, name):
    text = Path(path).read_text()
    parts = re.split(r"(?m)(?=^\[Peer\]\s*$)", text)
    kept = [part for part in parts if f"#_Name = {name}\n" not in part]
    Path(path).write_text("".join(kept))


def gate_credentials(root, records):
    write_file(root, "var/lib/avari-server-gate/credentials.json", json.dumps({
        "version": 1,
        "checksum": "synthetic",
        "state": {"generation": 1, "credentials": records, "operations": []},
    }), 0o600)


class FakeResult:
    def __init__(self, returncode=0, stdout=b"", stderr=b""):
        self.returncode = returncode
        self.stdout = stdout if isinstance(stdout, bytes) else stdout.encode()
        self.stderr = stderr if isinstance(stderr, bytes) else stderr.encode()


class FakeRuntime:
    """Small command runner covering only commands issued by deploy_node.py."""

    def __init__(self, root, active=None, enabled=None):
        self.root = Path(root)
        self.calls = []
        self.active = dict(active or {dn.GATE_UNIT: True})
        self.enabled = dict(enabled or {dn.GATE_UNIT: "enabled"})
        self.sysctl = {
            "net.ipv4.ip_forward": "1",
            "net.ipv4.conf.all.rp_filter": "1",
            "net.ipv4.conf.default.rp_filter": "1",
            "net.ipv6.conf.all.disable_ipv6": "0",
            "net.ipv6.conf.default.disable_ipv6": "0",
            "net.ipv6.conf.all.forwarding": "0",
        }
        self.sysctl_writes = []
        self.awg_overrides = {}
        self.before = None

    def __call__(self, *args, check=True):
        args = tuple(str(arg) for arg in args)
        self.calls.append(args)
        if self.before is not None:
            self.before(self, args)
        if args[0] == "systemctl":
            return self._systemctl(args)
        if args[0] == "sysctl":
            return self._sysctl(args)
        if args[0] == "awg":
            return self._awg(args)
        if args[0] == "bash" and args[1].endswith("apply_node.sh"):
            phase, rootfs = args[6], Path(args[7]) / "rootfs"
            self.simulate_apply(phase, rootfs)
            return FakeResult(0)
        raise AssertionError(f"unexpected command in test: {args[:2]}")

    def simulate_apply(self, phase, rootfs):
        units_dir = rootfs / "etc/systemd/system"
        if units_dir.is_dir():
            for path in sorted(units_dir.iterdir()):
                if path.suffix in (".service", ".timer") and path.is_file():
                    self.enabled[path.name] = "enabled"
                    self.active[path.name] = True
        if phase == "initial":
            for unit in ("mita.service", "nginx.service"):
                self.enabled[unit] = "enabled"
                self.active[unit] = True
            awg_dir = rootfs / "etc/amnezia/amneziawg"
            if awg_dir.is_dir():
                for path in sorted(awg_dir.glob("awg*.conf")):
                    unit = f"awg-quick@{path.stem}.service"
                    self.enabled[unit] = "enabled"
                    self.active[unit] = True

    def _systemctl(self, args):
        cmd = args[1]
        if cmd == "is-enabled":
            unit = args[-1]
            state = self.enabled.get(unit, "disabled")
            return FakeResult(0 if state.startswith("enabled") else 1, state + "\n")
        if cmd == "is-active":
            unit = args[-1]
            active = self.active.get(unit, False)
            text = b"" if "--quiet" in args else (b"active\n" if active else b"inactive\n")
            return FakeResult(0 if active else 3, text)
        if cmd in ("start", "restart", "reload-or-restart"):
            self.active[args[-1]] = True
            return FakeResult(0)
        if cmd == "stop":
            self.active[args[-1]] = False
            return FakeResult(0)
        if cmd == "enable":
            runtime = "--runtime" in args
            for unit in (a for a in args[2:] if not a.startswith("-")):
                self.enabled[unit] = "enabled-runtime" if runtime else "enabled"
            return FakeResult(0)
        if cmd == "disable":
            for unit in (a for a in args[2:] if not a.startswith("-")):
                self.enabled[unit] = "disabled"
            return FakeResult(0)
        if cmd == "daemon-reload":
            return FakeResult(0)
        raise AssertionError(f"unsupported systemctl command: {args}")

    def _sysctl(self, args):
        if args[1] == "-n":
            key = args[2]
            if key in self.sysctl:
                return FakeResult(0, self.sysctl[key] + "\n")
            return FakeResult(1)
        if args[1] == "-w":
            key, _, value = args[2].partition("=")
            self.sysctl[key] = value
            self.sysctl_writes.append((key, value))
            return FakeResult(0)
        if args[1] == "-p":
            return FakeResult(0)
        raise AssertionError(f"unsupported sysctl command: {args}")

    def _awg(self, args):
        iface = args[2]
        if iface in self.awg_overrides:
            value = self.awg_overrides[iface]
            if callable(value):
                value = value(self, iface)
            if value is None:
                return FakeResult(1)
            return FakeResult(0, value)
        path = self.root / db.AWG_DIR / f"{iface}.conf"
        if path.is_file():
            return FakeResult(0, path.read_bytes())
        return FakeResult(1)


def current_owner(_name):
    return os.getuid(), os.getgid()


def deploy(root, stage, target, runtime):
    dn.deploy(root, stage, target, run=runtime, ownership=current_owner)


class DeployBundleTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="deploy-bundle-"))
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)

    def test_round_trip_for_modes_and_roles_and_stale_manifest_rejection(self):
        for mode, node in (("managed", "rivendell"), ("managed", "bree"),
                           ("managed", "narsil"), ("legacy", "rivendell"),
                           ("legacy", "bree"), ("legacy", "narsil")):
            with self.subTest(mode=mode, node=node):
                case = render_case(self.tmp, mode, node)
                archive = strict_pack(case)
                manifest = json.loads(case.manifest_path.read_text())
                self.assertEqual(manifest["mode"], mode)
                self.assertEqual(manifest["role"], case.target["role"])
                self.assertEqual(manifest["node"], node)
                unpacked = self.tmp / f"unpack-{mode}-{node}"
                unpacked.mkdir(mode=0o700)
                files = db.unpack(io.BytesIO(archive), unpacked, case.target)
                self.assertEqual(files, manifest["files"])
                self.assertEqual(db.metadata(unpacked, case.target), manifest)
        case = render_case(self.tmp, "managed", "rivendell")
        node_dir = case.manifest_path.parent
        case.manifest_path.unlink()
        subprocess.run([sys.executable, "-B", str(HERE / "deploy_bundle.py"), "record",
                        str(node_dir), "managed", "entry", "0", "rivendell",
                        "rivendell.example.test"], check=True)
        (case.rootfs / "etc/avari-cascade/resolv.conf").write_text("nameserver 192.0.2.1\n")
        packed = subprocess.run([sys.executable, "-B", str(HERE / "deploy_bundle.py"), "pack",
                                 str(node_dir), "managed", "entry", "0", "rivendell",
                                 "rivendell.example.test"], capture_output=True)
        self.assertNotEqual(packed.returncode, 0)
        self.assertIn(b"stale or was prepared for another mode", packed.stderr)
        self.assertEqual(packed.stdout, b"")
        wrong_mode = subprocess.run([sys.executable, "-B", str(HERE / "deploy_bundle.py"), "pack",
                                     str(node_dir), "legacy", "entry", "0", "rivendell",
                                     "rivendell.example.test"], capture_output=True)
        self.assertNotEqual(wrong_mode.returncode, 0)
        self.assertEqual(wrong_mode.stdout, b"")

    def test_tree_validation_rejects_incomplete_mode_and_role_mismatches(self):
        base = render_case(self.tmp, "managed", "rivendell", record=False)
        target = base.target
        self.assertEqual(db.metadata(base.rootfs, target)["node"], "rivendell")
        # Required file missing.
        broken = self.tmp / "missing"
        shutil.copytree(base.rootfs, broken)
        (broken / "etc/avari-server-gate/breakglass.json").unlink()
        with self.assertRaisesRegex(db.DeployError, "incomplete render: missing"):
            db.metadata(broken, target)
        # Managed marker replaced by legacy marker.
        broken = self.tmp / "marker"
        shutil.copytree(base.rootfs, broken)
        awg = broken / db.AWG0
        awg.write_text(awg.read_text().replace("#_Name = breakglass", "#_Name = direct"))
        with self.assertRaisesRegex(db.DeployError, "does not match credential mode"):
            db.metadata(broken, target)
        # Domain check.
        broken = self.tmp / "domain"
        shutil.copytree(base.rootfs, broken)
        dom = broken / db.DOMAIN
        dom.write_text(dom.read_text().replace("rivendell.example.test", "other.example.test"))
        with self.assertRaisesRegex(db.DeployError, "domain does not match target"):
            db.metadata(broken, target)
        # Actuator CIDR/mode binding.
        broken = self.tmp / "binding"
        shutil.copytree(base.rootfs, broken)
        actor_path = broken / db.GATE / "cascade-actuator.json"
        actor = json.loads(actor_path.read_text())
        actor["awg"]["peer_cidr"] = "10.66.66.200/32"
        actor_path.write_text(json.dumps(actor))
        with self.assertRaisesRegex(db.DeployError, "invalid rendered AWG cascade binding"):
            db.metadata(broken, target)
        # Unsafe/unexpected path and invalid target parameters.
        extra = self.tmp / "extra"
        shutil.copytree(base.rootfs, extra)
        write_file(extra, "etc/avari-cascade/tls/rivendell/key.pem", "secret")
        with self.assertRaisesRegex(db.DeployError, "unexpected rendered path"):
            db.metadata(extra, target)
        with self.assertRaisesRegex(db.DeployError, "invalid deployment mode"):
            db.expected_files("other", "entry", "0", "rivendell", "rivendell.example.test")
        with self.assertRaisesRegex(db.DeployError, "invalid deployment mode"):
            db.expected_files("managed", "entry", "1", "rivendell", "rivendell.example.test")
        with self.assertRaisesRegex(db.DeployError, "invalid deployment mode"):
            db.expected_files("managed", "exit", "0", "bad/node", "rivendell.example.test")

    def test_allowed_paths_include_rendered_entry_files_and_p0_guard(self):
        allowed = (
            "etc/avari-cascade/mieru-cascade/server_config.json",
            "etc/avari-cascade/awg-guard.nft",
            "etc/systemd/system/avari-awg-guard.service",
            "etc/systemd/system/awg-quick@awg0.service.d/guard.conf",
            "etc/avari-cascade/egress/hy2-bree.json",
            "usr/local/sbin/avari-ru-list-load",
            "etc/avari-server-gate/awg-modes.enabled",
        )
        for name in allowed:
            self.assertTrue(db.allowed(name), name)
        rejected = (
            "etc/avari-cascade/tls/rivendell/key.pem",
            "../etc/avari-cascade/resolv.conf",
            "/etc/avari-cascade/resolv.conf",
            "etc/passwd",
            "etc/systemd/system/other.service",
        )
        for name in rejected:
            self.assertFalse(db.allowed(name), name)
        # Optional P0 guard files are accepted as a complete set and rejected when partial.
        case = render_case(self.tmp, "managed", "rivendell")
        extra = self.tmp / "with-p0-guard"
        shutil.copytree(case.rootfs, extra)
        for name, content, mode in (
            ("etc/avari-cascade/awg-guard.nft", "table inet avari_awg_guard {}\n", 0o600),
            ("etc/systemd/system/avari-awg-guard.service", "[Service]\n", 0o644),
            ("etc/systemd/system/awg-quick@awg0.service.d/guard.conf", "[Unit]\n", 0o644),
        ):
            write_file(extra, name, content, mode)
        meta = db.metadata(extra, case.target)
        self.assertIn("etc/systemd/system/avari-awg-guard.service", meta["files"])
        (extra / "etc/systemd/system/awg-quick@awg0.service.d/guard.conf").unlink()
        with self.assertRaisesRegex(db.DeployError, "incomplete render: missing .*guard.conf"):
            db.metadata(extra, case.target)

    def test_awg_modes_marker_and_split_set_are_managed_entry_only(self):
        for mode, node in (("managed", "rivendell"), ("managed", "bree"), ("legacy", "rivendell")):
            case = render_case(self.tmp, mode, node)
            marker = case.rootfs / db.GATE / "awg-modes.enabled"
            self.assertEqual(marker.exists(), mode == "managed" and node == "rivendell", (mode, node))
            self.assertEqual(db.metadata(case.rootfs, case.target)["mode"], mode)
        managed = render_case(self.tmp, "managed", "rivendell", record=False)
        broken = self.tmp / "missing-marker"
        shutil.copytree(managed.rootfs, broken)
        (broken / db.GATE / "awg-modes.enabled").unlink()
        with self.assertRaisesRegex(db.DeployError, "incomplete render: missing .*awg-modes.enabled"):
            db.metadata(broken, managed.target)
        broken = self.tmp / "missing-split-set"
        shutil.copytree(managed.rootfs, broken)
        nft = broken / db.CASCADE / "cascade-nftables.conf"
        nft.write_text(nft.read_text().replace("set awg_split_clients {", "set other_clients {"))
        with self.assertRaisesRegex(db.DeployError, "managed Entry split set is missing"):
            db.metadata(broken, managed.target)
        legacy = render_case(self.tmp, "legacy", "rivendell", record=False)
        broken = self.tmp / "legacy-marker"
        shutil.copytree(legacy.rootfs, broken)
        write_file(broken, f"{db.GATE}/awg-modes.enabled", "1\n", 0o600)
        with self.assertRaisesRegex(db.DeployError, "render contains unexpected .*awg-modes.enabled"):
            db.metadata(broken, legacy.target)

    def test_unpack_rejects_unsafe_archive_members(self):
        case = render_case(self.tmp, "managed", "bree")
        target = case.target
        for label, build in (
            ("traversal", lambda tar: tar.addfile(tarfile.TarInfo("../escaped"), io.BytesIO(b"x"))),
            ("absolute", lambda tar: tar.addfile(tarfile.TarInfo("/etc/passwd"), io.BytesIO(b"x"))),
            ("symlink", lambda tar: tar.addfile(
                tarfile.TarInfo("etc/avari-cascade/symlink"), io.BytesIO(b"x"))),
        ):
            buf = io.BytesIO()
            with tarfile.open(fileobj=buf, mode="w") as tar:
                if label == "symlink":
                    info = tarfile.TarInfo("etc/avari-cascade/symlink")
                    info.type = tarfile.SYMTYPE
                    info.linkname = "/etc/passwd"
                    tar.addfile(info)
                else:
                    build(tar)
            dest = self.tmp / f"unsafe-{label}"
            dest.mkdir(mode=0o700)
            with self.assertRaisesRegex(db.DeployError, "unsafe deployment archive"):
                db.unpack(io.BytesIO(buf.getvalue()), dest, target)
        # An archive prepared for managed mode is refused when finalize targets legacy.
        archive = strict_pack(case)
        dest = self.tmp / "wrong-mode-unpack"
        dest.mkdir(mode=0o700)
        legacy = db.expected_files("legacy", "exit", "1", "bree", "bree.example.test")
        with self.assertRaises(db.DeployError):
            db.unpack(io.BytesIO(archive), dest, legacy)


class DeployNodeTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="deploy-node-"))
        self.root = self.tmp / "root"
        self.root.mkdir(mode=0o755)
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)

    def test_initial_deploy_keeps_installer_seed_peers(self):
        case = render_case(self.tmp, "managed", "rivendell")
        stage = make_stage(self.tmp, case)
        staged0 = (case.rootfs / db.AWG0).read_text()
        interface = staged0.split("\n[Peer]", 1)[0].rstrip("\n") + "\n"
        installer = interface + (
            "\n[Peer]\n#_Name = my_phone\n"
            f"PublicKey = {b64(200)}\nPresharedKey = {b64(201)}\nAllowedIPs = 10.66.66.2/32\n\n"
            "[Peer]\n#_Name = my_laptop\n"
            f"PublicKey = {b64(202)}\nPresharedKey = {b64(203)}\nAllowedIPs = 10.66.66.3/32\n"
        )
        write_file(self.root, db.AWG0, installer, 0o600)
        write_file(self.root, f"{db.AWG_DIR}/clients/my_phone.conf", "synthetic installer client")
        write_file(self.root, "root/awg/my_phone.conf", "synthetic installer client")
        write_file(self.root, "root/awg/my_laptop.conf", "synthetic installer client")
        runtime = FakeRuntime(self.root)
        deploy(self.root, stage, case.target, runtime)
        raw = (self.root / db.AWG0).read_text()
        names = peer_names(raw)
        self.assertEqual(sorted(names), sorted(["breakglass", "cascade-bree", "cascade-isengard",
                                                "my_phone", "my_laptop"]))
        self.assertEqual(len(names), len(set(names)))
        _, peers = dn.parse_awg(raw.encode())
        self.assertEqual(len(peers), 5)
        self.assertNotIn(".avari-deploy-", " ".join(p.name for p in self.root.rglob("*")))
        self.assertFalse((self.root / dn.STATE / "transaction").exists())
        identity = self.root / dn.IDENTITY
        self.assertEqual(json.loads(identity.read_text()), case.target)
        self.assertEqual(stat.S_IMODE(identity.stat().st_mode), 0o600)
        self.assertTrue((self.root / dn.WEB).is_file())
        self.assertEqual(stat.S_IMODE((self.root / "etc/avari-cascade/hysteria/direct.yaml").stat().st_mode), 0o640)
        self.assertTrue(any(call[0] == "bash" and call[6] == "initial" for call in runtime.calls))
        self.assertTrue(any(call[:2] == ("systemctl", "start") and call[2] == dn.GATE_UNIT
                            for call in runtime.calls))

    def test_missing_awg0_or_issued_state_without_node_markers_is_blocked(self):
        case = render_case(self.tmp, "managed", "rivendell")
        stage = make_stage(self.tmp, case)
        # Issued state but no awg0.conf.
        gate_credentials(self.root, [{
            "protocol": "awg", "state": "revoked", "credential_id": "synthetic",
            "spec": {"client_ip": "10.66.66.99"},
        }])
        runtime = FakeRuntime(self.root)
        before = sorted(p.relative_to(self.root).as_posix() for p in self.root.rglob("*"))
        with self.assertRaisesRegex(dn.DeployError, "awg0.conf is missing or unsafe"):
            deploy(self.root, stage, case.target, runtime)
        self.assertEqual(runtime.calls, [])
        self.assertEqual(sorted(p.relative_to(self.root).as_posix() for p in self.root.rglob("*")), before)
        # Issued state with awg0.conf present but without configured node markers.
        stage2 = make_stage(self.tmp, case)
        write_file(self.root, db.AWG0, (case.rootfs / db.AWG0).read_text(), 0o600)
        write_file(self.root, "root/awg/clients/alice.conf", "synthetic issued profile")
        with self.assertRaisesRegex(dn.DeployError, "without configured node state"):
            deploy(self.root, stage2, case.target, FakeRuntime(self.root))
        empty = Path(tempfile.mkdtemp(prefix="empty-", dir=self.tmp))
        with self.assertRaisesRegex(dn.DeployError, "initial AWG installation is required"):
            deploy(empty, make_stage(self.tmp, case), case.target, FakeRuntime(empty))

    def test_managed_double_finalize_preserves_gate_peers_and_reapply_is_noop(self):
        case = render_case(self.tmp, "managed", "rivendell")
        setup_configured(self.root, case)
        awg_path = self.root / db.AWG0
        append_peer(awg_path, "u-active-direct", b64(210), b64(211), "10.66.66.31/32")
        append_peer(awg_path, "u-active-cascade", b64(212), b64(213), "10.66.66.141/32")
        # A revoked credential tombstone must never reappear as a peer.
        gate_credentials(self.root, [
            {"protocol": "awg", "state": "active", "credential_id": "active",
             "spec": {"client_ip": "10.66.66.31"}},
            {"protocol": "awg", "state": "revoked", "credential_id": "revoked",
             "spec": {"client_ip": "10.66.66.99"}},
        ])
        mita_live = self.root / db.DIRECT_MIERU
        mita = json.loads(mita_live.read_text())
        mita["users"].append({"name": "u-mieru-active", "password": "synthetic"})
        mita_live.write_text(json.dumps(mita))
        cascade_mita = self.root / db.CASCADE_MIERU
        cm = json.loads(cascade_mita.read_text())
        cm["users"].append({"name": "u-cascade-active", "password": "synthetic"})
        cascade_mita.write_text(json.dumps(cm))
        # Force one ordinary file change so the first update exercises the transaction.
        resolv = self.root / "etc/avari-cascade/resolv.conf"
        resolv.write_text("nameserver 192.0.2.53\n")
        awg_before = awg_path.read_bytes()
        mita_before = mita_live.read_bytes()
        cascade_before = cascade_mita.read_bytes()
        creds_before = (self.root / "var/lib/avari-server-gate/credentials.json").read_bytes()
        runtime = FakeRuntime(self.root)
        stage1 = make_stage(self.tmp, case)
        deploy(self.root, stage1, case.target, runtime)
        self.assertEqual(awg_path.read_bytes(), awg_before)
        self.assertEqual(mita_live.read_bytes(), mita_before)
        self.assertEqual(cascade_mita.read_bytes(), cascade_before)
        self.assertEqual((self.root / "var/lib/avari-server-gate/credentials.json").read_bytes(), creds_before)
        self.assertIn("nameserver 1.1.1.1", resolv.read_text())
        self.assertNotIn("10.66.66.99", awg_path.read_text())
        self.assertNotIn("u-revoked", awg_path.read_text())
        self.assertTrue(any(call[0] == "bash" and call[6] == "update" for call in runtime.calls))
        self.assertFalse(any("awg-quick@awg0" in " ".join(call) for call in runtime.calls))
        self.assertFalse((self.root / dn.STATE / "transaction").exists())
        self.assertEqual(list(self.root.rglob(".avari-deploy-*")), [])
        # Second finalize is a no-op: no apply/restart and all Gate state stays intact.
        runtime.calls.clear()
        stage2 = make_stage(self.tmp, case)
        deploy(self.root, stage2, case.target, runtime)
        self.assertEqual(awg_path.read_bytes(), awg_before)
        self.assertEqual(mita_live.read_bytes(), mita_before)
        self.assertEqual(cascade_mita.read_bytes(), cascade_before)
        self.assertEqual((self.root / "var/lib/avari-server-gate/credentials.json").read_bytes(), creds_before)
        self.assertFalse(any(call[0] in ("bash", "systemctl") for call in runtime.calls))
        self.assertTrue(all(call[0] == "awg" for call in runtime.calls))

    def test_existing_node_without_identity_is_adopted_without_rewriting_gate_files(self):
        case = render_case(self.tmp, "managed", "rivendell")
        setup_configured(self.root, case)
        append_peer(self.root / db.AWG0, "u-preexisting", b64(224), b64(225), "10.66.66.61/32")
        (self.root / dn.IDENTITY).unlink()
        awg_before = (self.root / db.AWG0).read_bytes()
        mieru_before = (self.root / db.DIRECT_MIERU).read_bytes()
        runtime = FakeRuntime(self.root)
        stage = make_stage(self.tmp, case)
        deploy(self.root, stage, case.target, runtime)
        self.assertEqual((self.root / db.AWG0).read_bytes(), awg_before)
        self.assertEqual((self.root / db.DIRECT_MIERU).read_bytes(), mieru_before)
        self.assertEqual(json.loads((self.root / dn.IDENTITY).read_text()), case.target)
        # Only identity changed, so no runtime restart or apply was needed.
        self.assertFalse(any(call[0] == "bash" for call in runtime.calls))
        self.assertFalse(any(call[0] == "systemctl" and call[1] in ("start", "restart")
                             for call in runtime.calls))

    def test_preexisting_node_without_identity_is_recognized_and_preserved(self):
        case = render_case(self.tmp, "managed", "rivendell")
        setup_configured(self.root, case)
        (self.root / dn.IDENTITY).unlink()
        append_peer(self.root / db.AWG0, "u-issued", b64(218), b64(219), "10.66.66.42/32")
        awg_before = (self.root / db.AWG0).read_bytes()
        runtime = FakeRuntime(self.root)
        deploy(self.root, make_stage(self.tmp, case), case.target, runtime)
        self.assertEqual((self.root / db.AWG0).read_bytes(), awg_before)
        self.assertEqual(json.loads((self.root / dn.IDENTITY).read_text()), case.target)
        self.assertFalse(any(call[0] == "bash" for call in runtime.calls))
        self.assertFalse(any(call[0] == "systemctl" for call in runtime.calls))

    def test_exit_cascade_finalize_preserves_peers_and_verifies_awg1(self):
        case = render_case(self.tmp, "managed", "bree")
        setup_configured(self.root, case)
        awg0 = self.root / db.AWG0
        awg1 = self.root / f"{db.AWG_DIR}/awg1.conf"
        append_peer(awg0, "u-exit-direct", b64(216), b64(217), "10.66.66.41/32")
        awg0_before = awg0.read_bytes()
        awg1_before = awg1.read_bytes()
        (self.root / "etc/avari-cascade/resolv.conf").write_text("nameserver 192.0.2.53\n")
        runtime = FakeRuntime(self.root)
        stage = make_stage(self.tmp, case)
        deploy(self.root, stage, case.target, runtime)
        self.assertEqual(awg0.read_bytes(), awg0_before)
        self.assertEqual(awg1.read_bytes(), awg1_before)
        self.assertIn("u-exit-direct", peer_names(awg0.read_text()))
        verified = [call[2] for call in runtime.calls if call[0] == "awg" and call[1] == "showconf"]
        self.assertIn("awg0", verified)
        self.assertIn("awg1", verified)
        self.assertTrue(any(call[0] == "bash" and call[6] == "update" for call in runtime.calls))
        runtime.calls.clear()
        deploy(self.root, make_stage(self.tmp, case), case.target, runtime)
        self.assertEqual(awg0.read_bytes(), awg0_before)
        self.assertFalse(any(call[0] in ("bash", "systemctl") for call in runtime.calls))

    def test_mode_conflict_and_incompatible_awg_changes_stop_before_writes(self):
        managed = render_case(self.tmp, "managed", "rivendell")
        legacy = render_case(self.tmp, "legacy", "rivendell")
        setup_configured(self.root, managed)
        awg_path = self.root / db.AWG0
        before = awg_path.read_bytes()
        runtime = FakeRuntime(self.root)
        with self.assertRaisesRegex(dn.DeployError, "credential mode conflicts"):
            deploy(self.root, make_stage(self.tmp, legacy), legacy.target, runtime)
        self.assertEqual(awg_path.read_bytes(), before)
        self.assertEqual(runtime.calls, [])
        self.assertFalse((self.root / dn.STATE / "transaction").exists())
        # Reverse direction: legacy node cannot silently become managed.
        root2 = self.tmp / "root-legacy"
        root2.mkdir()
        setup_configured(root2, legacy)
        before_legacy = (root2 / db.AWG0).read_bytes()
        with self.assertRaisesRegex(dn.DeployError, "credential mode conflicts"):
            deploy(root2, make_stage(self.tmp, managed), managed.target, FakeRuntime(root2))
        self.assertEqual((root2 / db.AWG0).read_bytes(), before_legacy)

        # Changed breakglass seed.
        def change_breakglass(rootfs, _target):
            path = rootfs / db.GATE / "breakglass.json"
            data = json.loads(path.read_text())
            data[0]["label"] = "changed"
            path.write_text(json.dumps(data, indent=2) + "\n")
        rotated = render_case(self.tmp, "managed", "rivendell", adjust=change_breakglass)
        with self.assertRaisesRegex(dn.DeployError, "breakglass seed changed"):
            deploy(self.root, make_stage(self.tmp, rotated), rotated.target, FakeRuntime(self.root))
        self.assertEqual(awg_path.read_bytes(), before)

        # Changed base interface parameter.
        def change_interface(rootfs, _target):
            path = rootfs / db.AWG0
            path.write_text(path.read_text().replace("MTU = 1280", "MTU = 1380"))
        iface_case = render_case(self.tmp, "managed", "rivendell", adjust=change_interface)
        with self.assertRaisesRegex(dn.DeployError, "interface field mtu changed; separate AWG migration required"):
            deploy(self.root, make_stage(self.tmp, iface_case), iface_case.target, FakeRuntime(self.root))
        self.assertEqual(awg_path.read_bytes(), before)

        # Changed service peer in the managed interface.
        def change_service_peer(rootfs, _target):
            path = rootfs / db.AWG0
            text = path.read_text()
            text = re.sub(r"(#_Name = cascade-bree\nPublicKey = [^\n]+\nPresharedKey = )[^\n]+",
                          r"\g<1>" + b64(222), text)
            path.write_text(text)
        peer_case = render_case(self.tmp, "managed", "rivendell", adjust=change_service_peer)
        with self.assertRaisesRegex(dn.DeployError, "breakglass or service peer changed"):
            deploy(self.root, make_stage(self.tmp, peer_case), peer_case.target, FakeRuntime(self.root))
        self.assertEqual(awg_path.read_bytes(), before)

    def test_update_failure_rolls_back_files_units_but_not_concurrent_gate_peers(self):
        case = render_case(self.tmp, "managed", "rivendell")
        setup_configured(self.root, case)
        awg_path = self.root / db.AWG0
        append_peer(awg_path, "u-active-direct", b64(210), b64(211), "10.66.66.31/32")
        append_peer(awg_path, "u-active-cascade", b64(212), b64(213), "10.66.66.141/32")
        gate_credentials(self.root, [
            {"protocol": "awg", "state": "revoked", "credential_id": "revoked",
             "spec": {"client_ip": "10.66.66.31"}},
        ])
        credentials_path = self.root / "var/lib/avari-server-gate/credentials.json"
        credentials_before = credentials_path.read_bytes()
        mita_live = self.root / db.DIRECT_MIERU
        mita = json.loads(mita_live.read_text())
        mita["users"].append({"name": "u-mieru-active", "password": "synthetic"})
        mita_live.write_text(json.dumps(mita))
        mita_before = mita_live.read_bytes()
        resolv = self.root / "etc/avari-cascade/resolv.conf"
        resolv.write_text("nameserver 192.0.2.53\n")
        runtime = FakeRuntime(self.root)
        def fail_during_apply(rt, args):
            if args[0] == "bash" and args[1].endswith("apply_node.sh"):
                # Simulate a concurrent Gate revocation and issuance while deploy is applying.
                remove_peer(awg_path, "u-active-direct")
                append_peer(awg_path, "u-active-cascade", b64(214), b64(215), "10.66.66.142/32")
                rt.simulate_apply(args[6], Path(args[7]) / "rootfs")
                raise dn.DeployError("injected apply failure")
        runtime.before = fail_during_apply
        stage = make_stage(self.tmp, case)
        with self.assertRaisesRegex(dn.DeployError, "injected apply failure"):
            deploy(self.root, stage, case.target, runtime)
        self.assertEqual(resolv.read_text(), "nameserver 192.0.2.53\n")
        self.assertEqual(mita_live.read_bytes(), mita_before)
        live_awg = awg_path.read_text()
        self.assertNotIn("u-active-direct", live_awg)
        self.assertIn("u-active-cascade", live_awg)
        self.assertIn(b64(214), live_awg)
        self.assertNotIn("10.66.66.99", live_awg)
        self.assertFalse((self.root / dn.STATE / "transaction").exists())
        self.assertEqual(list(self.root.rglob(".avari-deploy-*")), [])
        # Units activated by the failed apply are rolled back; Gate was active before.
        self.assertFalse(runtime.active.get("avari-nftables.service", False))
        self.assertNotEqual(runtime.enabled.get("avari-nftables.service"), "enabled")
        self.assertTrue(runtime.active.get(dn.GATE_UNIT, False))

    def test_initial_failure_rolls_back_to_installer_state(self):
        case = render_case(self.tmp, "managed", "rivendell")
        staged0 = (case.rootfs / db.AWG0).read_text()
        interface = staged0.split("\n[Peer]", 1)[0].rstrip("\n") + "\n"
        installer = interface + (
            "\n[Peer]\n#_Name = my_phone\n"
            f"PublicKey = {b64(200)}\nPresharedKey = {b64(201)}\nAllowedIPs = 10.66.66.2/32\n"
        )
        write_file(self.root, db.AWG0, installer, 0o600)
        runtime = FakeRuntime(self.root)
        def fail_initial(rt, args):
            if args[0] == "bash" and args[1].endswith("apply_node.sh"):
                rt.simulate_apply("initial", Path(args[7]) / "rootfs")
                raise dn.DeployError("initial apply failed")
        runtime.before = fail_initial
        stage = make_stage(self.tmp, case)
        with self.assertRaisesRegex(dn.DeployError, "initial apply failed"):
            deploy(self.root, stage, case.target, runtime)
        self.assertEqual((self.root / db.AWG0).read_text(), installer)
        self.assertFalse((self.root / db.DOMAIN).exists())
        self.assertFalse((self.root / db.GATE / "breakglass.json").exists())
        self.assertFalse((self.root / dn.IDENTITY).exists())
        self.assertFalse((self.root / dn.WEB).exists())
        self.assertFalse((self.root / dn.STATE / "transaction").exists())
        self.assertTrue(runtime.active.get(dn.GATE_UNIT, False))
        self.assertFalse(runtime.active.get("avari-nftables.service", False))

    def test_initial_rollback_refuses_after_gate_issued_awg_state(self):
        case = render_case(self.tmp, "managed", "rivendell")
        staged0 = (case.rootfs / db.AWG0).read_text()
        interface = staged0.split("\n[Peer]", 1)[0].rstrip("\n") + "\n"
        write_file(self.root, db.AWG0, interface, 0o600)
        runtime = FakeRuntime(self.root)
        state = {"issued": False, "failed": False}
        def gate_hook(rt, args):
            if (args[0] == "systemctl" and args[1] in ("start", "restart")
                    and args[-1] == dn.GATE_UNIT and not state["issued"]):
                gate_credentials(self.root, [{
                    "protocol": "awg", "state": "active", "credential_id": "issued",
                    "spec": {"client_ip": "10.66.66.31"},
                }])
                state["issued"] = True
            elif (args[:4] == ("systemctl", "is-active", "--quiet", dn.GATE_UNIT)
                  and state["issued"] and not state["failed"]):
                state["failed"] = True
                raise dn.DeployError("injected gate health failure")
        runtime.before = gate_hook
        stage = make_stage(self.tmp, case)
        with self.assertRaisesRegex(dn.DeployError, "rollback incomplete; backups retained"):
            deploy(self.root, stage, case.target, runtime)
        self.assertTrue((self.root / dn.STATE / "transaction").exists())
        self.assertTrue((self.root / "var/lib/avari-server-gate/credentials.json").is_file())
        self.assertIn("breakglass", (self.root / db.AWG0).read_text())
        self.assertTrue((self.root / db.DOMAIN).is_file())
        stage2 = make_stage(self.tmp, case)
        with self.assertRaisesRegex(dn.DeployError, "pending rollback"):
            deploy(self.root, stage2, case.target, FakeRuntime(self.root))

    def test_verify_awg_tolerates_concurrent_gate_peer_change_and_detects_drift(self):
        case = render_case(self.tmp, "managed", "rivendell")
        setup_configured(self.root, case)
        awg_path = self.root / db.AWG0
        runtime = FakeRuntime(self.root)
        calls = {"n": 0}
        def race(rt, iface):
            calls["n"] += 1
            if calls["n"] == 1:
                append_peer(awg_path, "u-issued", b64(230), b64(231), "10.66.66.51/32")
            return awg_path.read_bytes()
        runtime.awg_overrides["awg0"] = race
        with mock.patch.object(dn.time, "sleep", lambda _seconds: None):
            dn.verify_awg(self.root, {db.AWG0}, runtime)
        self.assertEqual(calls["n"], 2)
        # Runtime lagging behind disk fails after bounded retries without writing either side.
        before = awg_path.read_bytes()
        stale = before.replace(b"AllowedIPs = 10.66.66.11/32", b"AllowedIPs = 10.66.66.52/32")
        self.assertNotEqual(stale, before)
        runtime.awg_overrides["awg0"] = stale
        with mock.patch.object(dn.time, "sleep", lambda _seconds: None):
            with self.assertRaisesRegex(dn.DeployError, "runtime and disk did not converge"):
                dn.verify_awg(self.root, {db.AWG0}, runtime)
        self.assertEqual(awg_path.read_bytes(), before)

    def test_stage_directory_must_be_private(self):
        case = render_case(self.tmp, "managed", "rivendell")
        stage = make_stage(self.tmp, case)
        stage.chmod(0o755)
        with self.assertRaisesRegex(dn.DeployError, "stage directory is not private"):
            deploy(self.root, stage, case.target, FakeRuntime(self.root))


class DeployScriptTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="deploy-script-"))
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)
        self.layout = self.make_layout()

    def make_layout(self):
        layout = self.tmp / "layout"
        launch = layout / "ops/launch"
        launch.mkdir(parents=True)
        for name in ("deploy.sh", "deploy_bundle.py", "target_cascade.py",
                     "awg_guard.py", "awg_isolation.py", "ru_list_load.py"):
            source = HERE / name
            if source.is_file():
                shutil.copy2(source, launch / name)
        shutil.copy2(HERE / "render_configs.py", launch / "render_configs_real.py")
        (launch / "render_configs.py").write_text(
            "import json, os, runpy, sys\n"
            "from pathlib import Path\n"
            "with open(os.environ['STUB_LOG'], 'a') as f:\n"
            "    f.write(json.dumps({'script': 'render_configs', 'argv': sys.argv[1:]}) + '\\n')\n"
            "real = Path(__file__).with_name('render_configs_real.py')\n"
            "runpy.run_path(str(real), run_name='__main__')\n"
        )
        (launch / "generate_profiles.py").write_text(
            "import json, os, sys\n"
            "with open(os.environ['STUB_LOG'], 'a') as f:\n"
            "    f.write(json.dumps({'script': 'generate_profiles', 'argv': sys.argv[1:]}) + '\\n')\n"
        )
        (launch / "catalog.json").write_text(json.dumps(CATALOG))
        assets = HERE / "assets"
        if assets.is_dir():
            shutil.copytree(assets, launch / "assets")
        (layout / "ops/local_nodes.py").write_text("import sys\nprint('192.0.2.10')\n")
        return layout

    def launch_env(self, root, mode=None, log=None):
        env = dict(os.environ)
        env.pop("AVARI_LAUNCH_CREDENTIAL_MODE", None)
        if mode is not None:
            env["AVARI_LAUNCH_CREDENTIAL_MODE"] = mode
        env["STUB_LOG"] = str(log)
        return env

    def log_entries(self, log):
        return [json.loads(line) for line in Path(log).read_text().splitlines() if line.strip()]

    def test_render_passes_identical_root_and_mode_and_precedence(self):
        launch = self.layout / "ops/launch"
        cases = [
            ("default", None, None, "managed"),
            ("env-legacy", "legacy", None, "legacy"),
            ("cli-managed", "legacy", "managed", "managed"),
            ("cli-legacy", "managed", "legacy", "legacy"),
        ]
        for label, env_mode, cli_mode, expected in cases:
            with self.subTest(label=label):
                root = self.tmp / f"root-{label}"
                root.mkdir()
                (root / "secrets.json").write_text(json.dumps(fixture_secrets()))
                log = self.tmp / f"log-{label}"
                args = ["bash", str(launch / "deploy.sh"), "render", "rivendell",
                        "--root", str(root)]
                if cli_mode is not None:
                    args += ["--mode", cli_mode]
                result = subprocess.run(args, env=self.launch_env(root, env_mode, log),
                                        capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                entries = self.log_entries(log)
                self.assertEqual([e["script"] for e in entries], ["render_configs", "generate_profiles"])
                render_argv, gen_argv = entries[0]["argv"], entries[1]["argv"]
                self.assertEqual(render_argv[:4], ["--root", str(root), "--mode", expected])
                self.assertEqual(gen_argv, ["--root", str(root), "--mode", expected])
                self.assertEqual(render_argv[4:], ["rivendell"])
                manifest = json.loads((root / "render/rivendell/deploy-manifest.json").read_text())
                self.assertEqual(manifest["mode"], expected)
                self.assertEqual(manifest["node"], "rivendell")
                awg0 = (root / "render/rivendell/rootfs" / db.AWG0).read_text()
                marker = "#_Name = breakglass" if expected == "managed" else "#_Name = direct"
                self.assertIn(marker, awg0)
        # Invalid mode is rejected before either generator runs.
        root = self.tmp / "root-invalid"
        root.mkdir()
        log = self.tmp / "log-invalid"
        result = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "render", "rivendell", "--root", str(root),
             "--mode", "broken"], env=self.launch_env(root, None, log), capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("invalid credential mode", result.stderr)
        self.assertFalse(log.exists())

    def make_fake_ssh(self, directory, log, guard_rc=0):
        fakebin = Path(directory) / "fakebin"
        fakebin.mkdir(parents=True)
        ssh = fakebin / "ssh"
        ssh.write_text(
            "#!/usr/bin/env bash\n"
            f"printf 'ssh %s\\n' \"$*\" >> {str(log)!r}\n"
            "case \"$*\" in\n"
            "  *'mktemp -d /root/.avari-deploy'*) echo /root/.avari-deploy.ABC123; exit 0 ;;\n"
            "esac\n"
            f"case \"$*\" in *'nullglob'*) exit {guard_rc} ;; esac\n"
            "exit 0\n"
        )
        ssh.chmod(0o755)
        scp = fakebin / "scp"
        scp.write_text(
            "#!/usr/bin/env bash\n"
            f"printf 'scp %s\\n' \"$*\" >> {str(log)!r}\n"
            "exit 0\n"
        )
        scp.chmod(0o755)
        return fakebin

    def test_finalize_rejects_stale_or_wrong_mode_before_ssh(self):
        launch = self.layout / "ops/launch"
        root = self.tmp / "root-finalize"
        root.mkdir()
        (root / "secrets.json").write_text(json.dumps(fixture_secrets()))
        log = self.tmp / "render-log"
        rendered = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "render", "rivendell", "--root", str(root),
             "--mode", "managed"], env=self.launch_env(root, None, log), capture_output=True, text=True)
        self.assertEqual(rendered.returncode, 0, rendered.stderr)
        (root / "render/rivendell/rootfs/etc/avari-cascade/resolv.conf").write_text("nameserver 192.0.2.1\n")
        sshlog = self.tmp / "ssh-stale"
        fakebin = self.make_fake_ssh(self.tmp / "stale-tools", sshlog)
        env = self.launch_env(root, "managed", log)
        env["PATH"] = str(fakebin) + os.pathsep + env["PATH"]
        (root / "profiles-manifest.json").write_text(json.dumps({"credential_mode": "legacy"}))
        profile_mismatch = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "finalize", "rivendell", "--root", str(root),
             "--mode", "managed"], env=env, capture_output=True, text=True)
        self.assertNotEqual(profile_mismatch.returncode, 0)
        self.assertIn("profiles manifest credential_mode does not match", profile_mismatch.stderr)
        self.assertFalse(sshlog.exists())
        (root / "profiles-manifest.json").write_text(json.dumps({"credential_mode": "managed"}))
        stale = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "finalize", "rivendell", "--root", str(root),
             "--mode", "managed"], env=env, capture_output=True, text=True)
        self.assertNotEqual(stale.returncode, 0)
        self.assertIn("stale or was prepared for another mode", stale.stderr)
        self.assertFalse(sshlog.exists())
        # Render managed, ask finalize with legacy mode.
        rendered = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "render", "rivendell", "--root", str(root),
             "--mode", "managed"], env=self.launch_env(root, None, log), capture_output=True, text=True)
        self.assertEqual(rendered.returncode, 0, rendered.stderr)
        wrong = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "finalize", "rivendell", "--root", str(root),
             "--mode", "legacy"], env=env, capture_output=True, text=True)
        self.assertNotEqual(wrong.returncode, 0)
        self.assertFalse(sshlog.exists())
        # A mismatch with the global profile manifest is rejected before SSH too.
        (root / "profiles-manifest.json").write_text(json.dumps({"credential_mode": "legacy"}))
        wrong_profile = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "finalize", "rivendell", "--root", str(root),
             "--mode", "managed"], env=env, capture_output=True, text=True)
        self.assertNotEqual(wrong_profile.returncode, 0)
        self.assertIn("profiles manifest credential_mode does not match", wrong_profile.stderr)
        self.assertFalse(sshlog.exists())

    def test_finalize_uploads_private_stage_and_uses_remote_flock(self):
        launch = self.layout / "ops/launch"
        root = self.tmp / "root-ok"
        root.mkdir()
        (root / "secrets.json").write_text(json.dumps(fixture_secrets()))
        log = self.tmp / "render-ok"
        rendered = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "render", "rivendell", "--root", str(root),
             "--mode", "managed"], env=self.launch_env(root, None, log), capture_output=True, text=True)
        self.assertEqual(rendered.returncode, 0, rendered.stderr)
        sshlog = self.tmp / "ssh-ok"
        fakebin = self.make_fake_ssh(self.tmp / "ok-tools", sshlog)
        env = self.launch_env(root, "managed", log)
        env["PATH"] = str(fakebin) + os.pathsep + env["PATH"]
        result = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "finalize", "rivendell", "--root", str(root),
             "--mode", "managed"], env=env, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        lines = sshlog.read_text().splitlines()
        self.assertTrue(any("umask 077; mktemp -d /root/.avari-deploy.XXXXXXXX" in line for line in lines))
        uploaded = "\n".join(line for line in lines if line.startswith("scp "))
        for name in ("setup_https_stub.sh", "apply_node.sh", "deploy_bundle.py", "deploy_node.py",
                     "node-site-index.html", "rootfs.tar"):
            self.assertIn(name, uploaded)
        final = next(line for line in lines if line.startswith("ssh ") and "deploy_node.py" in line)
        self.assertIn("flock -n -E 75 /run/avari-launch-deploy.lock", final)
        self.assertIn("/root/.avari-deploy.ABC123/deploy_node.py", final)
        for word in ("managed", "entry", "0", "rivendell", "rivendell.example.test"):
            self.assertIn(word, final)
        self.assertTrue(any("rm -rf -- /root/.avari-deploy.ABC123" in line for line in lines))

    def test_all_on_configured_node_never_runs_installer(self):
        launch = self.layout / "ops/launch"
        root = self.tmp / "root-all"
        root.mkdir()
        (root / "secrets.json").write_text(json.dumps(fixture_secrets()))
        log = self.tmp / "render-all"
        rendered = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "render", "rivendell", "--root", str(root),
             "--mode", "managed"], env=self.launch_env(root, None, log), capture_output=True, text=True)
        self.assertEqual(rendered.returncode, 0, rendered.stderr)
        sshlog = self.tmp / "ssh-all"
        fakebin = self.make_fake_ssh(self.tmp / "all-tools", sshlog, guard_rc=74)
        env = self.launch_env(root, "managed", log)
        env["PATH"] = str(fakebin) + os.pathsep + env["PATH"]
        result = subprocess.run(
            ["bash", str(launch / "deploy.sh"), "all", "rivendell", "--root", str(root),
             "--mode", "managed"], env=env, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        text = sshlog.read_text()
        lines = text.splitlines()
        self.assertIn("nullglob", lines[0])
        self.assertIn("deploy_node.py", text)
        self.assertNotIn("install_amneziawg.sh", text)
        self.assertNotIn("bootstrap_base.sh", text)
        self.assertNotIn("sing-box-linux-amd64", text)


class ApplyNodeScriptTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="apply-node-"))
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)
        self.fakebin = self.tmp / "fakebin"
        self.fakebin.mkdir()
        for name in ("systemctl", "sysctl", "mita", "install"):
            script = self.fakebin / name
            script.write_text(
                "#!/usr/bin/env bash\n"
                f"printf '{name} %s\\n' \"$*\" >> \"$FAKE_LOG\"\n"
                "exit 0\n"
            )
            script.chmod(0o755)
        source = (HERE / "apply_node.sh").read_text()
        source = source.replace(
            "export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
            'export PATH="$FAKE_BIN:$PATH"',
        )
        self.script = self.tmp / "apply_node.sh"
        self.script.write_text(source)
        self.script.chmod(0o755)
        self.stage = self.tmp / "stage"
        self.stage.mkdir()
        setup = self.stage / "setup_https_stub.sh"
        setup.write_text("#!/usr/bin/env bash\nprintf 'setup_https_stub %s\\n' \"$*\" >> \"$FAKE_LOG\"\n")
        setup.chmod(0o755)
        awgdir = self.stage / "rootfs/etc/amnezia/amneziawg"
        awgdir.mkdir(parents=True)
        (awgdir / "awg-bree.conf").write_text("synthetic")
        unitdir = self.stage / "rootfs/etc/systemd/system"
        unitdir.mkdir(parents=True)
        (unitdir / "avari-egress-mieru-bree.service").write_text("synthetic")
        self.log = self.tmp / "calls.log"

    def run_apply(self, role, cascade, phase):
        self.log.write_text("")
        env = dict(os.environ)
        env["FAKE_BIN"] = str(self.fakebin)
        env["FAKE_LOG"] = str(self.log)
        result = subprocess.run(["bash", str(self.script), role, cascade, "rivendell",
                                 "rivendell.example.test", phase, str(self.stage)],
                                env=env, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        return self.log.read_text().splitlines()

    def test_entry_update_skips_awg0_mieru_cascade_and_initial_setup(self):
        lines = self.run_apply("entry", "0", "update")
        joined = "\n".join(lines)
        self.assertIn("sysctl -p /etc/sysctl.d/99-avari.conf", joined)
        self.assertNotIn("sysctl --system", joined)
        for unit in ("avari-nftables.service", "avari-cascade-nftables.service",
                     "avari-routing.service", "avari-ru-list.service",
                     "avari-ru-list.timer", "avari-egress-mieru-bree",
                     "avari-hysteria-cascade.service", "avari-hysteria-direct.service"):
            self.assertIn(f"systemctl restart {unit}", lines, unit)
        for skipped in ("awg-quick@awg0", "awg-quick@awg-bree", "avari-mieru-cascade.service",
                        "install", "setup_https_stub", "mita "):
            self.assertNotIn(skipped, joined, skipped)

    def test_entry_initial_enables_awg_tunnels_and_mieru_cascade(self):
        lines = self.run_apply("entry", "0", "initial")
        joined = "\n".join(lines)
        for expected in ("systemctl enable awg-quick@awg0", "systemctl restart awg-quick@awg0",
                         "systemctl enable awg-quick@awg-bree", "systemctl restart awg-quick@awg-bree",
                         "systemctl restart avari-mieru-cascade.service",
                         "setup_https_stub", "mita replace config"):
            self.assertIn(expected, joined)
        self.assertIn("install -d -m 0755 /etc/avari-cascade/tls", joined)

    def test_exit_update_skips_awg_and_mita_but_restarts_service_listener(self):
        lines = self.run_apply("exit", "1", "update")
        joined = "\n".join(lines)
        self.assertIn("systemctl restart avari-hysteria-service.service", joined)
        self.assertIn("systemctl restart avari-hysteria-direct.service", joined)
        for skipped in ("awg-quick@awg0", "awg-quick@awg1", "mita ", "setup_https_stub",
                        "avari-cascade-nftables", "avari-routing"):
            self.assertNotIn(skipped, joined, skipped)
        lines0 = self.run_apply("exit", "0", "update")
        joined0 = "\n".join(lines0)
        self.assertNotIn("avari-hysteria-service.service", joined0)
        self.assertIn("systemctl restart avari-hysteria-direct.service", joined0)

    def test_exit_initial_starts_service_tunnel_and_mita(self):
        lines = self.run_apply("exit", "1", "initial")
        joined = "\n".join(lines)
        for expected in ("systemctl restart awg-quick@awg0", "systemctl restart awg-quick@awg1",
                         "systemctl restart avari-hysteria-service.service",
                         "systemctl restart avari-hysteria-direct.service",
                         "mita replace config", "setup_https_stub"):
            self.assertIn(expected, joined)


if __name__ == "__main__":
    unittest.main()
