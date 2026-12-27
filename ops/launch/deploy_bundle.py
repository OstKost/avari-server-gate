#!/usr/bin/env python3
"""Describe and verify an exact, mode-specific launch rootfs."""

import argparse
import hashlib
import io
import json
import os
import re
import stat
import sys
import tarfile
import tempfile
from pathlib import Path, PurePosixPath

AWG_DIR = "etc/amnezia/amneziawg"
AWG0 = f"{AWG_DIR}/awg0.conf"
GATE = "etc/avari-server-gate"
SYSTEMD = "etc/systemd/system"
DOMAIN = f"{SYSTEMD}/avari-server-gate.service.d/node-domain.conf"
ORDER = f"{SYSTEMD}/avari-server-gate.service.d/cascade-order.conf"
CASCADE = "etc/avari-cascade"
DIRECT_MIERU = "etc/mita/server_config.json"
CASCADE_MIERU = f"{CASCADE}/mieru-cascade/server_config.json"
NAMES = re.compile(r"[a-z0-9][a-z0-9-]*\Z")
DOMAINS = re.compile(r"[a-z0-9][a-z0-9.-]*\Z")
MAX_FILE = 8 * 1024 * 1024
MAX_BUNDLE = 32 * 1024 * 1024


class DeployError(Exception):
    pass


def json_file(path):
    try:
        return json.loads(path.read_bytes())
    except (ValueError, OSError):
        raise DeployError(f"cannot read {path.name}") from None


def awg_configs(files):
    return {name for name in files if name.startswith(AWG_DIR + "/")}


def expected_files(mode, role, cascade, node, domain):
    if (mode not in ("managed", "legacy") or role not in ("entry", "exit")
            or cascade not in ("0", "1") or (role == "entry" and cascade == "1")
            or not NAMES.fullmatch(node) or not DOMAINS.fullmatch(domain)):
        raise DeployError("invalid deployment mode, role or target")
    return dict(mode=mode, role=role, cascade=cascade, node=node, domain=domain)


def validate_tree(root, target, files):
    def need(*names):
        for name in names:
            if name not in files:
                raise DeployError(f"incomplete render: missing {name}")

    def no(*names):
        for name in names:
            if name in files:
                raise DeployError(f"render contains unexpected {name}")

    def units(*names):
        need(*(f"{SYSTEMD}/avari-{name}.service" for name in names))

    need(AWG0, DOMAIN, DIRECT_MIERU, f"{CASCADE}/nftables.conf",
         f"{CASCADE}/resolv.conf", "etc/sysctl.d/99-avari.conf",
         "usr/local/sbin/avari-route-awg", "usr/local/sbin/avari-route-tun")
    units("nftables", "hysteria-direct")
    guard = (f"{CASCADE}/awg-guard.nft", f"{SYSTEMD}/avari-awg-guard.service",
             f"{SYSTEMD}/awg-quick@awg0.service.d/guard.conf")
    missing_guard = [name for name in guard if name not in files]
    if any(name in files for name in guard) and missing_guard:
        need(*missing_guard)
    domain_line = f'Environment="AVARI_NODE_DOMAIN={target["domain"]}"'
    if domain_line not in (root / DOMAIN).read_text().splitlines():
        raise DeployError("rendered node domain does not match target")

    managed = target["mode"] == "managed"
    modes_marker = f"{GATE}/awg-modes.enabled"
    if managed:
        need(f"{GATE}/breakglass.json", f"{GATE}/service-hy2.json")
    else:
        no(f"{GATE}/breakglass.json", f"{GATE}/service-hy2.json")
    if managed and target["role"] == "entry":
        need(modes_marker)
    else:
        no(modes_marker)
    marker = b"#_Name = breakglass" if managed else b"#_Name = direct"
    if marker not in (root / AWG0).read_bytes().splitlines():
        raise DeployError("rendered awg0.conf does not match credential mode")

    listeners = ["direct"]
    if target["role"] == "entry":
        need(ORDER, CASCADE_MIERU, f"{CASCADE}/cascade-nftables.conf",
             f"{CASCADE}/split.env", "usr/local/sbin/avari-ru-list-load",
             "usr/local/sbin/avari-routing-setup", f"{SYSTEMD}/avari-ru-list.timer",
             f"{GATE}/cascade-actuator.json")
        units("cascade-nftables", "routing", "ru-list", "mieru-cascade", "hysteria-cascade")
        cascade_nft = (root / f"{CASCADE}/cascade-nftables.conf").read_text()
        if managed:
            if "set awg_split_clients {" not in cascade_nft or "type ipv4_addr;" not in cascade_nft:
                raise DeployError("rendered managed Entry split set is missing")
            if cascade_nft.count("ip saddr @awg_split_clients") != 2:
                raise DeployError("rendered managed Entry split set is not gating RU marks")
        elif "awg_split_clients" in cascade_nft:
            raise DeployError("legacy render unexpectedly contains managed Entry split set")
        binding = json_file(root / GATE / "cascade-actuator.json")
        try:
            interfaces = binding["awg"]["exit_interfaces"]
            prefix = binding["awg"]["peer_cidr"].split("/")[-1]
            if (not interfaces or prefix != ("25" if managed else "32")
                    or not all(NAMES.fullmatch(exit_name) and re.fullmatch(r"awg-[a-z0-9-]+", iface)
                               for exit_name, iface in interfaces.items())):
                raise ValueError
        except (KeyError, AttributeError, TypeError, ValueError):
            raise DeployError("invalid rendered AWG cascade binding") from None
        tunnels = {f"{AWG_DIR}/{iface}.conf" for iface in interfaces.values()}
        for exit_name in interfaces:
            for protocol in ("mieru", "hy2"):
                need(f"{CASCADE}/egress/{protocol}-{exit_name}.json")
                units(f"egress-{protocol}-{exit_name}")
        listeners.append("cascade-target")
    else:
        no(ORDER, CASCADE_MIERU, f"{GATE}/cascade-actuator.json")
        tunnels = set()
        if target["cascade"] == "1":
            tunnels.add(f"{AWG_DIR}/awg1.conf")
            units("hysteria-service")
            listeners.append("service")
    if awg_configs(files) != tunnels | {AWG0}:
        raise DeployError("rendered AWG service tunnel set does not match node role")
    for listener in listeners:
        name = f"{CASCADE}/hysteria/{listener}.yaml"
        need(name)
        config = (root / name).read_text()
        if (f"/tls/{target['node']}/" not in config
                or ("  type: http\n" if managed else "  type: password\n") not in config):
            raise DeployError(f"rendered {listener} Hysteria listener does not match target or mode")


def descriptor(path):
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode):
        raise DeployError(f"unsafe rendered file {path.name}")
    mode = stat.S_IMODE(info.st_mode)
    if mode not in (0o600, 0o644, 0o755) or not 0 < info.st_size <= MAX_FILE:
        raise DeployError(f"invalid rendered file metadata for {path.name}")
    return [mode, hashlib.sha256(path.read_bytes()).hexdigest()]


def inventory(root):
    files = {}
    if not root.is_dir() or root.is_symlink():
        raise DeployError("missing rendered rootfs")
    for path in root.rglob("*"):
        if path.is_dir() and not path.is_symlink():
            continue
        name = path.relative_to(root).as_posix()
        if not allowed(name):
            raise DeployError(f"unexpected rendered path {path.name}")
        files[name] = descriptor(path)
    return files


def allowed(name):
    path = PurePosixPath(name)
    if path.as_posix() != name or path.is_absolute() or ".." in path.parts:
        return False
    return bool(re.fullmatch(
        r"etc/(?:amnezia/amneziawg/awg(?:0|1|-[a-z0-9-]+)\.conf|"
        r"avari-cascade/(?!tls/)[a-z0-9/_-]+\.[a-z0-9]+|"
        r"avari-server-gate/(?:(?:breakglass|service-hy2|cascade-actuator)\.json|awg-modes\.enabled)|"
        r"mita/server_config\.json|sysctl\.d/99-avari\.conf|"
        r"systemd/system/(?:avari-[a-z0-9-]+\.(?:service|timer)|"
        r"avari-server-gate\.service\.d/(?:node-domain|cascade-order)\.conf|"
        r"awg-quick@awg0\.service\.d/guard\.conf))|"
        r"usr/(?:local/sbin/avari-[a-z0-9-]+|share/avari-gate/ru\.zone)", name))


def metadata(root, target):
    files = inventory(root)
    validate_tree(root, target, files)
    return {"version": 1, **target, "files": files}


def pack(root, manifest, archive):
    with tarfile.open(fileobj=archive, mode="w|") as tar:
        data = json.dumps(manifest).encode()
        member = tarfile.TarInfo("manifest.json")
        member.size, member.mode = len(data), 0o600
        tar.addfile(member, io.BytesIO(data))
        for name in sorted(manifest["files"]):
            tar.add(root / name, arcname=name, recursive=False)


def unpack(archive, root, target):
    total, seen = 0, set()
    with tarfile.open(fileobj=archive, mode="r|") as tar:
        for member in tar:
            name = member.name
            total += member.size
            if (not member.isreg() or name in seen or not (name == "manifest.json" or allowed(name))
                    or not 0 < member.size <= MAX_FILE or total > MAX_BUNDLE):
                raise DeployError("unsafe deployment archive")
            dst = root / name
            dst.parent.mkdir(parents=True, exist_ok=True)
            with dst.open("xb") as file:
                file.write(tar.extractfile(member).read())
            dst.chmod(member.mode & 0o777)
            seen.add(name)
    manifest_path = root / "manifest.json"
    manifest = json_file(manifest_path)
    manifest_path.unlink()
    if metadata(root, target) != manifest:
        raise DeployError("archive does not match the prepared node manifest")
    return manifest["files"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("record", "pack"))
    parser.add_argument("node_dir", type=Path)
    for name in ("mode", "role", "cascade", "node", "domain"):
        parser.add_argument(name)
    args = parser.parse_args()
    target = expected_files(args.mode, args.role, args.cascade, args.node, args.domain)
    root = args.node_dir / "rootfs"
    manifest_path = args.node_dir / "deploy-manifest.json"
    manifest = metadata(root, target)
    if args.action == "record":
        fd, temp = tempfile.mkstemp(dir=args.node_dir, prefix=".deploy-manifest-")
        try:
            with os.fdopen(fd, "w") as file:
                json.dump(manifest, file)
                file.flush()
                os.fsync(file.fileno())
            os.replace(temp, manifest_path)
        except BaseException:
            Path(temp).unlink(missing_ok=True)
            raise
    else:
        if manifest != json_file(manifest_path):
            raise DeployError("render is stale or was prepared for another mode; rerun deploy.sh render")
        pack(root, manifest, sys.stdout.buffer)


if __name__ == "__main__":
    os.umask(0o077)
    try:
        main()
    except DeployError as error:
        sys.exit(str(error))
    except (OSError, ValueError, tarfile.TarError):
        sys.exit("could not prepare deployment bundle")
