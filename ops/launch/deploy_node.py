#!/usr/bin/env python3
"""Verify and install a staged launch bundle on a node."""

import argparse
import grp
import json
import os
import pwd
import re
import shutil
import signal
import stat
import subprocess
import sys
import tarfile
import tempfile
import time
from pathlib import Path

from deploy_bundle import (
    AWG0, AWG_DIR, CASCADE, CASCADE_MIERU, DIRECT_MIERU, DOMAIN, GATE, ORDER,
    SYSTEMD, DeployError, awg_configs, expected_files, json_file, unpack,
)

STATE = "var/lib/avari-launch"
IDENTITY = f"{STATE}/node.json"
GATE_UNIT = "avari-server-gate.service"
AWG0_UNIT = "awg-quick@awg0.service"
WEB = "var/www/avari-node-site/index.html"
STUB_FILES = (
    "etc/nginx/sites-available/avari-node-site", "etc/nginx/sites-enabled/avari-node-site",
    "etc/nginx/sites-enabled/default",
)
INSTALLER_CLIENTS = {"my_phone", "my_laptop"}


def present(path):
    return path.exists() or path.is_symlink()


def issued_state(root):
    """Include standalone profiles, durable managed operations and revocation tombstones."""
    standalone = root / "root/awg"
    if any(p.stem not in INSTALLER_CLIENTS for p in standalone.glob("*.conf")):
        return True
    for folder in (root / AWG_DIR, standalone):
        if (any(folder.glob(".gate-awg-*"))
                or any(p.stem not in INSTALLER_CLIENTS for p in (folder / "clients").glob("*.conf"))):
            return True
    credentials = root / "var/lib/avari-server-gate/credentials.json"
    if not present(credentials):
        return False
    try:
        state = json_file(credentials)["state"]
        return (any(record["protocol"] == "awg" for record in state["credentials"])
                or bool(state["operations"]))
    except (KeyError, TypeError):
        raise DeployError("cannot determine whether Gate issued AWG profiles") from None


def existing_node(root):
    if present(root / f"{STATE}/transaction"):
        raise DeployError("an interrupted deployment has a pending rollback in /var/lib/avari-launch/transaction")
    return any(present(root / name) for name in (
        IDENTITY, DOMAIN, ORDER, f"{GATE}/breakglass.json", f"{CASCADE}/hysteria/direct.yaml",
    ))


def parse_awg(raw):
    interface, peers, section = {}, {}, None
    for line in raw.decode().splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        if line == "[Interface]" and section is None:
            section = interface
            continue
        if line == "[Peer]" and section is not None:
            section = {}
            peers[len(peers)] = section
            continue
        key, sep, value = line.partition("=")
        if not sep or section is None:
            raise DeployError("invalid AWG configuration syntax")
        key = key.strip().lower()
        section.setdefault(key, []).append(value.strip())
    if len(interface.get("privatekey", [])) != 1:
        raise DeployError("missing or duplicate AWG interface private key")
    by_key, assigned = {}, set()
    for peer in peers.values():
        keys = peer.pop("publickey", [])
        if len(keys) != 1 or keys[0] in by_key or not peer.get("allowedips"):
            raise DeployError("invalid or duplicate AWG peer")
        peer["allowedips"] = sorted(value.strip() for line in peer["allowedips"] for value in line.split(","))
        if assigned.intersection(peer["allowedips"]):
            raise DeployError("duplicate AWG peer address")
        assigned.update(peer["allowedips"])
        by_key[keys[0]] = peer
    return interface, by_key


def compatible_awg(live_path, staged_path, dynamic):
    old_iface, old_peers = parse_awg(live_path.read_bytes())
    new_iface, new_peers = parse_awg(staged_path.read_bytes())
    for key in old_iface.keys() | new_iface.keys():
        if old_iface.get(key) != new_iface.get(key):
            field = key if re.fullmatch(r"[a-z][a-z0-9]{0,40}", key) else "unknown field"
            raise DeployError(f"{live_path.name} interface field {field} changed; separate AWG migration required")
    if any(old_peers.get(key) != peer for key, peer in new_peers.items()) or (
            not dynamic and old_peers != new_peers):
        raise DeployError(f"{live_path.name} breakglass or service peer changed; separate AWG migration required")


def compatible_mieru(live_path, staged_path):
    try:
        old, new = json_file(live_path), json_file(staged_path)
        old_users, new_users = old.pop("users"), new.pop("users")
        compatible = old == new and all(user in old_users for user in new_users)
    except (TypeError, KeyError, AttributeError):
        compatible = False
    if not compatible:
        raise DeployError("Mieru listener configuration or static service account changed; separate migration required")


def initial_awg(live_path, staged_path, root):
    """Keep the bundled installer's two seed profiles from the current disk state."""
    raw = live_path.read_bytes()
    _, peers = parse_awg(raw)
    if issued_state(root):
        raise DeployError("AWG profiles appeared during initial deployment; separate migration required")
    if not peers:
        return
    blocks = re.split(rb"(?m)^[ \t]*\[Peer\][ \t]*$", raw)[1:]
    names = set()
    for block in blocks:
        matches = re.findall(rb"(?m)^\s*#_Name\s*=\s*(\w+)\s*$", block)
        if len(matches) != 1 or matches[0].decode() not in INSTALLER_CLIENTS or matches[0] in names:
            raise DeployError("the installer interface has issued peers; separate migration required")
        names.add(matches[0])
    combined = staged_path.read_bytes() + b"\n" + b"".join(b"[Peer]" + block for block in blocks)
    parse_awg(combined)
    staged_path.write_bytes(combined)


def preflight(root, staged, files, target):
    configured = existing_node(root)
    issued = issued_state(root)
    if not (root / AWG0).is_file() or (root / AWG0).is_symlink():
        if configured or issued:
            raise DeployError("awg0.conf is missing or unsafe on a configured node; restore current Gate state before deploying")
        raise DeployError("initial AWG installation is required before finalize")
    if present(root / IDENTITY) and json_file(root / IDENTITY) != target:
        raise DeployError("deployed node identity, role or credential mode conflicts with the bundle")
    old_iface, _ = parse_awg((root / AWG0).read_bytes())
    new_iface, _ = parse_awg((staged / AWG0).read_bytes())
    if old_iface["privatekey"] != new_iface["privatekey"]:
        raise DeployError("AWG server identity differs; check the target node or plan a separate key migration")
    if not configured:
        if issued:
            raise DeployError("AWG profiles or Gate credentials exist without configured node state; separate migration required")
        return False, set()
    def regular(name):
        path = root / name
        return path.is_file() and not path.is_symlink()
    if not regular(DOMAIN) or not regular(f"{CASCADE}/hysteria/direct.yaml"):
        raise DeployError("configured node state is incomplete; restore current node files before deploying")
    if (root / DOMAIN).read_bytes() != (staged / DOMAIN).read_bytes():
        raise DeployError("configured node domain does not match target")
    if present(root / ORDER) != (target["role"] == "entry"):
        raise DeployError("configured node role does not match target")
    managed = present(root / GATE / "breakglass.json") or (
        b"  type: http\n" in (root / CASCADE / "hysteria/direct.yaml").read_bytes()
    )
    if managed != (target["mode"] == "managed"):
        raise DeployError("configured credential mode conflicts with the bundle; separate migration required")
    tunnels = awg_configs(files)
    live_tunnels = {p.relative_to(root).as_posix() for p in (root / AWG_DIR).glob("awg*.conf")}
    if tunnels != live_tunnels:
        raise DeployError("AWG service tunnel topology changed; separate migration required")
    for name in sorted(tunnels):
        if not regular(name):
            raise DeployError(f"{Path(name).name} is missing or unsafe; restore AWG state before deploying")
        compatible_awg(root / name, staged / name, dynamic=name == AWG0)
    preserved = tunnels | ({DIRECT_MIERU, CASCADE_MIERU} & files.keys())
    for name in sorted(preserved - tunnels):
        if not regular(name):
            raise DeployError(f"{Path(name).name} is missing or unsafe; restore node configuration before deploying")
        compatible_mieru(root / name, staged / name)
    if managed and (
            not regular(f"{GATE}/breakglass.json")
            or (root / GATE / "breakglass.json").read_bytes() != (staged / GATE / "breakglass.json").read_bytes()):
        raise DeployError("Gate breakglass seed changed; separate migration required")
    return True, preserved


def command(*args, check=True):
    # Keep tool output private. AWG errors can include the offending key or PSK.
    # Initial apply may issue TLS certificates over the network.
    timeout = 900 if args and args[0] == "bash" else 300
    result = subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)
    if check and result.returncode:
        raise DeployError(f"{Path(args[0]).name} failed while applying node configuration")
    return result


def peers_for_runtime(peers):
    return {key: (peer.get("presharedkey"), peer["allowedips"]) for key, peer in peers.items()}


def verify_awg(root, names, run):
    for name in sorted(names):
        path = root / name
        for _ in range(12):
            before = path.read_bytes()
            iface, peers = parse_awg(before)
            runtime = run("awg", "showconf", path.stem, check=False)
            if runtime.returncode == 0:
                running_iface, running_peers = parse_awg(runtime.stdout)
                # Gate writes via atomic replacement and updates runtime separately.
                # Observe convergence without replaying either side over the other.
                settings = ("privatekey", "listenport") if "listenport" in iface else ("privatekey",)
                if (all(iface[key] == running_iface.get(key) for key in settings)
                        and peers_for_runtime(peers) == peers_for_runtime(running_peers)
                        and path.read_bytes() == before):
                    break
            time.sleep(0.25)
        else:
            raise DeployError(f"{path.stem} runtime and disk did not converge; inspect AWG before retrying")


def atomic_copy(src, dst, owner=None, mode=None):
    if not dst.parent.exists():
        make_parents(dst.parent)
    fd, temp = tempfile.mkstemp(dir=dst.parent, prefix=".avari-deploy-")
    try:
        with os.fdopen(fd, "wb") as file, src.open("rb") as source:
            shutil.copyfileobj(source, file)
            os.fchmod(file.fileno(), stat.S_IMODE(src.stat().st_mode) if mode is None else mode)
            if owner is not None:
                os.fchown(file.fileno(), *owner)
            file.flush()
            os.fsync(file.fileno())
        os.replace(temp, dst)
        directory = os.open(dst.parent, os.O_RDONLY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    finally:
        Path(temp).unlink(missing_ok=True)


def make_parents(path):
    if not path.parent.exists():
        make_parents(path.parent)
    path.mkdir(mode=0o755)
    path.chmod(0o755)


def file_owner(name):
    if name == DIRECT_MIERU:
        return pwd.getpwnam("mita").pw_uid, grp.getgrnam("mita").gr_gid
    if name == CASCADE_MIERU:
        return pwd.getpwnam("avari-mc").pw_uid, grp.getgrnam("avari-mc").gr_gid
    if name.startswith(f"{CASCADE}/egress/"):
        return pwd.getpwnam("avari-egress").pw_uid, grp.getgrnam("avari-egress").gr_gid
    if name.startswith(f"{CASCADE}/hysteria/"):
        return 0, grp.getgrnam("avari-cert").gr_gid
    return 0, 0


def runtime_units(files, configured):
    units = [Path(name).name for name in sorted(files) if name.startswith(SYSTEMD)
             and name.endswith((".service", ".timer"))]
    if configured:
        units = [unit for unit in units if unit != "avari-mieru-cascade.service"]
    else:
        units += ["mita.service", "nginx.service", *(
            f"awg-quick@{Path(name).stem}.service" for name in sorted(awg_configs(files))
        )]
    return units + [GATE_UNIT]


class Transaction:
    def __init__(self, root, run):
        self.root, self.run = root, run
        self.backup = root / STATE / "transaction"
        self.saved, self.units, self.sysctl = {}, {}, {}

    def save(self, names, units, sysctl):
        for unit in units:
            enabled = self.run("systemctl", "is-enabled", unit, check=False).stdout.decode().strip()
            active = self.run("systemctl", "is-active", "--quiet", unit, check=False).returncode == 0
            self.units[unit] = (enabled, active)
        for line in sysctl.read_text().splitlines():
            key = line.partition("=")[0].strip()
            if re.fullmatch(r"[a-z0-9_.]+", key):
                result = self.run("sysctl", "-n", key, check=False)
                if not result.returncode:
                    self.sysctl[key] = result.stdout.decode().strip()
        self.backup.mkdir(mode=0o700, parents=True)
        self.backup.chmod(0o700)
        for name in names:
            dst, copy = self.root / name, self.backup / name
            self.saved[name] = present(dst)
            if self.saved[name]:
                copy.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(dst, copy, follow_symlinks=False)
                info = dst.lstat()
                os.chown(copy, info.st_uid, info.st_gid, follow_symlinks=False)
        (self.backup / "state.json").write_text(json.dumps({
            "files": self.saved, "units": self.units, "sysctl": self.sysctl,
        }))

    def rollback(self, gate_started, initial):
        # Stop new units while their new configs are still available to ExecStop.
        # Initial Gate has not been started until after disk/runtime verification.
        if GATE_UNIT in self.units:
            self.run("systemctl", "stop", GATE_UNIT)
        if gate_started and initial and issued_state(self.root):
            raise DeployError("Gate issued AWG state after first start; retained current config and rollback files")
        for unit, (enabled, _) in reversed(self.units.items()):
            if unit == GATE_UNIT:
                continue
            if self.run("systemctl", "is-active", "--quiet", unit, check=False).returncode == 0:
                self.run("systemctl", "stop", unit)
            now = self.run("systemctl", "is-enabled", unit, check=False).stdout.decode().strip()
            if now.startswith("enabled") and now != enabled:
                self.run("systemctl", "disable", unit)
        for name, existed in self.saved.items():
            dst, src = self.root / name, self.backup / name
            if not existed:
                dst.unlink(missing_ok=True)
            elif src.is_symlink():
                temp = dst.with_name(f".{dst.name}.avari-restore")
                temp.symlink_to(os.readlink(src))
                os.replace(temp, dst)
            else:
                atomic_copy(src, dst, (src.stat().st_uid, src.stat().st_gid))
        for key, value in self.sysctl.items():
            self.run("sysctl", "-w", f"{key}={value}")
        self.run("systemctl", "daemon-reload")
        for unit, (enabled, active) in self.units.items():
            if enabled in ("enabled", "enabled-runtime"):
                flags = ("--runtime",) if enabled == "enabled-runtime" else ()
                self.run("systemctl", "enable", *flags, unit)
            if active:
                self.run("systemctl", "start", unit)


def deploy(root, stage, target, run=command, ownership=file_owner):
    info = stage.lstat()
    if (not stat.S_ISDIR(info.st_mode) or stat.S_ISLNK(info.st_mode)
            or info.st_uid != os.geteuid() or stat.S_IMODE(info.st_mode) & 0o077):
        raise DeployError("deployment stage directory is not private")
    staged = stage / "rootfs"
    staged.mkdir(mode=0o700)
    with (stage / "rootfs.tar").open("rb") as archive:
        files = unpack(archive, staged, target)
    configured, preserved = preflight(root, staged, files, target)
    def installed_mode(name):
        return 0o640 if name.startswith(f"{CASCADE}/hysteria/") else files[name][0]

    changed = {name: staged / name for name in sorted(files.keys() - preserved)
               if (not configured and name == AWG0)
               or not (root / name).is_file() or (root / name).is_symlink()
               or (root / name).read_bytes() != (staged / name).read_bytes()
               or stat.S_IMODE((root / name).stat().st_mode) != installed_mode(name)}
    site = stage / "node-site-index.html"
    if not site.is_file() or not site.stat().st_size:
        raise DeployError("missing node site")
    site.chmod(0o644)
    if (not configured or not (root / WEB).is_file() or (root / WEB).is_symlink()
            or (root / WEB).read_bytes() != site.read_bytes()):
        changed[WEB] = site
    identity = stage / "node.json"
    identity.write_text(json.dumps(target))
    identity.chmod(0o600)
    if not present(root / IDENTITY):
        changed[IDENTITY] = identity
    runtime_change = not configured or bool(changed.keys() - {IDENTITY, WEB})
    for name in changed:
        for parent in (root / name).parents:
            if parent == root:
                break
            if parent.is_symlink():
                raise DeployError(f"unsafe destination parent for {name}")
    if not changed:
        verify_awg(root, awg_configs(files), run)
        return
    owners = {name: ownership(name) for name in changed}
    if not configured:
        # The provisioner writes these HTTPS files on first installation.
        tls = f"{CASCADE}/tls/{target['node']}"
        stub = (*STUB_FILES, f"{tls}/fullchain.pem", f"{tls}/key.pem")
    else:
        stub = ()
    transaction = Transaction(root, run)
    try:
        transaction.save([*changed, *stub], runtime_units(files, configured) if runtime_change else [],
                         staged / "etc/sysctl.d/99-avari.conf" if runtime_change else Path("/dev/null"))
    except BaseException:
        if transaction.backup.exists():
            shutil.rmtree(transaction.backup)
        raise
    if not configured:
        try:
            run("systemctl", "stop", GATE_UNIT)
            # Recheck once Gate can no longer issue against the installer interface.
            initial_awg(root / AWG0, staged / AWG0, root)
        except BaseException:
            shutil.rmtree(transaction.backup)
            if transaction.units[GATE_UNIT][1]:
                run("systemctl", "start", GATE_UNIT)
            raise
    gate_started = False
    try:
        if not configured:
            run("systemctl", "stop", AWG0_UNIT)
        for name, src in changed.items():
            if name != WEB:
                atomic_copy(src, root / name, owners[name], installed_mode(name) if name in files else None)
        if runtime_change:
            run("bash", str(stage / "apply_node.sh"), target["role"], target["cascade"],
                target["node"], target["domain"], "update" if configured else "initial", str(stage))
        if WEB in changed:
            atomic_copy(changed[WEB], root / WEB, owners[WEB])
        verify_awg(root, awg_configs(files), run)
        if runtime_change:
            gate_started = True
            run("systemctl", "restart" if configured else "start", GATE_UNIT)
            run("systemctl", "is-active", "--quiet", GATE_UNIT)
    except BaseException:
        try:
            transaction.rollback(gate_started, not configured)
        except (DeployError, OSError, subprocess.SubprocessError):
            raise DeployError("deployment interrupted and rollback incomplete; backups retained in /var/lib/avari-launch/transaction") from None
        shutil.rmtree(transaction.backup)
        raise
    shutil.rmtree(transaction.backup)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("stage", type=Path)
    for name in ("mode", "role", "cascade", "node", "domain"):
        parser.add_argument(name)
    args = parser.parse_args()
    target = expected_files(args.mode, args.role, args.cascade, args.node, args.domain)
    deploy(Path("/"), args.stage, target)
    print(f"applied {args.node} ({args.role}, {args.mode})")


def interrupted(signum, _frame):
    raise DeployError(f"deployment interrupted by signal {signum}")


if __name__ == "__main__":
    os.umask(0o077)
    for sig in (signal.SIGHUP, signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, interrupted)
    try:
        main()
    except DeployError as error:
        sys.exit(str(error))
    except (OSError, ValueError, tarfile.TarError, subprocess.SubprocessError):
        sys.exit("deployment could not be completed")
