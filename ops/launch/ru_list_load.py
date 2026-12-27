#!/usr/bin/env python3
"""Atomically load RU-direct split sets on the entry node."""
import fcntl, hashlib, ipaddress, json, os, re, shlex, subprocess, sys, tempfile
from datetime import datetime, timezone
from pathlib import Path
from time import monotonic

DIR = Path("/var/lib/avari")
ZONE = DIR / "ru.zone"
CACHE_META = DIR / "ru.zone.metadata.json"
STATUS = DIR / "ru-split-status.json"
FALLBACK = Path("/usr/share/avari-gate/ru.zone")
ENV = Path("/etc/avari-cascade/split.env")
URL = "https://www.ipdeny.com/ipblocks/data/aggregated/ru-aggregated.zone"
NFT = "/usr/sbin/nft"
ZONE_RE = re.compile(r"^[0-9]{1,3}(\.[0-9]{1,3}){3}/[0-9]{1,2}$")


class LoadError(Exception):
    pass


def timestamp():
    return datetime.now(timezone.utc).isoformat()


def zone_digest(nets):
    return hashlib.sha256("\n".join(nets).encode()).hexdigest()


def read_json(path):
    try:
        value = json.loads(path.read_text())
        return value if isinstance(value, dict) else {}
    except (OSError, ValueError):
        return {}


def write_json(path, value):
    fd, tmp = tempfile.mkstemp(dir=path.parent, prefix=path.name + ".")
    try:
        with os.fdopen(fd, "w") as out:
            json.dump(value, out)
            out.write("\n")
        os.replace(tmp, path)
    finally:
        Path(tmp).unlink(missing_ok=True)


def run(command, timeout, input_text=None):
    kwargs = {"timeout": timeout, "check": True,
              "stdout": subprocess.DEVNULL, "stderr": subprocess.DEVNULL}
    if input_text is not None:
        kwargs["input"] = input_text
        kwargs["text"] = True
    try:
        subprocess.run(command, **kwargs)
        return True
    except (OSError, subprocess.SubprocessError):
        return False


def valid_zone(path):
    if not path.is_file():
        return []
    try:
        raw_lines = path.read_text(errors="replace").splitlines()
    except OSError:
        return []
    lines = {}
    for raw in raw_lines:
        line = raw.strip()
        if not line:
            continue
        if not ZONE_RE.match(line):
            return []
        try:
            if ipaddress.IPv4Network(line).prefixlen == 0:
                return []
        except ValueError:
            return []
        lines[line] = None
    return list(lines) if len(lines) >= 1000 else []


def fetch_zone():
    with tempfile.TemporaryDirectory(dir=DIR, prefix="ru.zone.tmp.") as work:
        candidate = Path(work) / "download"
        if run(["curl", "-fsS", "--retry", "2", "--retry-max-time", "45",
                "--connect-timeout", "10", "--max-time", "30",
                "--max-filesize", "2097152", "-o", str(candidate), URL], 72):
            nets = valid_zone(candidate)
            if nets:
                return "ipdeny", nets, timestamp()
    for source, path in (("local", ZONE), ("bundled", FALLBACK)):
        nets = valid_zone(path)
        if nets:
            if source == "local":
                metadata = read_json(CACHE_META)
                data_at = metadata.get("data_at") if metadata.get("sha256") == zone_digest(nets) else None
                return source, nets, data_at
            return source, nets, None
    return "none", [], None


def save_zone(nets, data_at):
    with tempfile.TemporaryDirectory(dir=DIR, prefix="ru.zone.tmp.") as work:
        path = Path(work) / "validated"
        path.write_text("\n".join(nets) + "\n")
        path.chmod(0o600)
        path.replace(ZONE)
    if data_at is not None:
        write_json(CACHE_META, {"sha256": zone_digest(nets), "data_at": data_at})
    else:
        CACHE_META.unlink(missing_ok=True)


def parse_env(path):
    out = {"EXTRA_RU_NETS": "", "EXTRA_FOREIGN_NETS": ""}
    if not path.is_file():
        return out
    for line in path.read_text().splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        if k in out:
            out[k] = " ".join(shlex.split(v, comments=True))
    return out


def parse_nets(value):
    nets = []
    for token in value.split():
        net = ipaddress.IPv4Network(token, strict=False)
        if net.prefixlen == 0:
            raise ValueError("default route forbidden in split overrides")
        nets.append(str(net))
    return nets


def chunks(items, n=500):
    for i in range(0, len(items), n):
        yield items[i:i+n]


def apply_zone(nets):
    env = parse_env(ENV)
    extra_ru = parse_nets(env["EXTRA_RU_NETS"])
    extra_foreign = parse_nets(env["EXTRA_FOREIGN_NETS"])
    lines = [
        "flush set inet avari_cascade ru_nets",
        "flush set inet avari_cascade extra_ru_nets",
        "flush set inet avari_cascade extra_foreign_nets",
    ]
    for chunk in chunks(nets):
        lines.append("add element inet avari_cascade ru_nets { " + ", ".join(chunk) + " }")
    for chunk in chunks(extra_ru):
        lines.append("add element inet avari_cascade extra_ru_nets { " + ", ".join(chunk) + " }")
    for chunk in chunks(extra_foreign):
        lines.append("add element inet avari_cascade extra_foreign_nets { " + ", ".join(chunk) + " }")
    if not run([NFT, "-f", "-"], 8, "\n".join(lines) + "\n"):
        raise LoadError("nft_apply_failed")


def main():
    start = monotonic()
    source, nets, result = "none", [], "failed"
    DIR.mkdir(parents=True, exist_ok=True)
    with (DIR / "ru-list.lock").open("w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        status = read_json(STATUS)
        status.update(last_attempt_at=timestamp(), result="error")
        try:
            if not run([NFT, "list", "table", "inet", "avari_cascade"], 5):
                status["last_error"] = "nft_table_unavailable"
                raise LoadError("nft_table_unavailable")
            source, nets, data_at = fetch_zone()
            if not nets:
                # The boot ruleset starts with empty sets. Keep live sets on refresh.
                status["last_error"] = "list_unavailable"
                result = "degraded-no-valid-zone"
                return
            apply_zone(nets)
            if source != "local":
                save_zone(nets, data_at)
            result = "ok" if source == "ipdeny" else "fallback"
            status.update(
                result="ok",
                last_error=None,
                last_applied_at=timestamp(),
                data_at=data_at,
                source={"ipdeny": "ipdeny", "bundled": "bundled", "local": "cache"}.get(source, ""),
                loaded_prefixes=len(nets),
            )
        except LoadError as err:
            status["last_error"] = str(err)
            raise SystemExit(f"ru-list: {err}") from err
        except ValueError as err:
            status["last_error"] = "nft_apply_failed"
            raise SystemExit(f"ru-list: {err}") from err
        except OSError as err:
            status["last_error"] = "io_failed"
            raise SystemExit(f"ru-list: {err}") from err
        finally:
            write_json(STATUS, status)
            print(f"ru-list: source={source} networks={len(nets)} result={result} "
                  f"elapsed={monotonic() - start:.3f}s", file=sys.stderr)


if __name__ == "__main__":
    main()
