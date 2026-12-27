#!/usr/bin/env python3
"""Atomically load RU-direct split sets on the entry node."""
import fcntl, ipaddress, re, shlex, subprocess, sys, tempfile
from pathlib import Path
from time import monotonic

DIR = Path("/var/lib/avari")
ZONE = DIR / "ru.zone"
FALLBACK = Path("/usr/share/avari-gate/ru.zone")
ENV = Path("/etc/avari-cascade/split.env")
URL = "https://www.ipdeny.com/ipblocks/data/aggregated/ru-aggregated.zone"
NFT = "/usr/sbin/nft"
ZONE_RE = re.compile(r"^[0-9]{1,3}(\.[0-9]{1,3}){3}/[0-9]{1,2}$")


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
        try:
            subprocess.run(["curl", "-fsS", "--retry", "2", "--retry-max-time", "45",
                            "--connect-timeout", "10", "--max-time", "30",
                            "--max-filesize", "2097152", "-o", str(candidate), URL],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
        except (OSError, subprocess.CalledProcessError):
            pass
        else:
            nets = valid_zone(candidate)
            if nets:
                return "ipdeny", nets
    for source, path in (("local", ZONE), ("bundled", FALLBACK)):
        nets = valid_zone(path)
        if nets:
            return source, nets
    return "none", []


def save_zone(nets):
    with tempfile.TemporaryDirectory(dir=DIR, prefix="ru.zone.tmp.") as work:
        path = Path(work) / "validated"
        path.write_text("\n".join(nets) + "\n")
        path.chmod(0o600)
        path.replace(ZONE)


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
    subprocess.run([NFT, "-f", "-"], input="\n".join(lines) + "\n", text=True, check=True)


def main():
    start = monotonic()
    source, nets = "none", []
    result = "failed"
    try:
        DIR.mkdir(parents=True, exist_ok=True)
        with (DIR / "ru-list.lock").open("w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            subprocess.run([NFT, "list", "table", "inet", "avari_cascade"],
                           stdout=subprocess.DEVNULL, check=True)
            source, nets = fetch_zone()
            if not nets:
                # The boot ruleset starts with empty sets. Keep live sets on refresh.
                result = "degraded-no-valid-zone"
                return
            apply_zone(nets)
            if source != "local":
                save_zone(nets)
            result = "ok" if source == "ipdeny" else "fallback"
    except (OSError, ValueError, subprocess.CalledProcessError) as err:
        raise SystemExit(f"ru-list: {err}") from err
    finally:
        print(f"ru-list: source={source} networks={len(nets)} result={result} "
              f"elapsed={monotonic() - start:.3f}s", file=sys.stderr)


if __name__ == "__main__":
    main()
