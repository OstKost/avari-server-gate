#!/usr/bin/env python3
"""Exercise the rendered managed guard with actual packets in disposable Linux netns."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
from contextlib import ExitStack

from test_render_configs import CATALOG, fixture_secrets, rc


def run(*args, stdin=None):
    return subprocess.run(args, input=stdin, text=True, check=True,
                          stdout=subprocess.PIPE).stdout


def main():
    with ExitStack() as cleanup:
        tmp = Path(cleanup.enter_context(tempfile.TemporaryDirectory()))
        rc.configure(secrets=fixture_secrets(), root=tmp, mode="managed", catalog=CATALOG)
        rc.render_nodes(["rivendell"])
        cfg = tmp / "render/rivendell/rootfs/etc/avari-cascade"
        gw, client, wan, exit_ns = [f"guard-{os.getpid()}-{n}" for n in range(4)]
        for ns in (gw, client, wan, exit_ns):
            run("ip", "netns", "add", ns)
            cleanup.callback(run, "ip", "netns", "del", ns)
            run("ip", "-n", ns, "link", "set", "lo", "up")

        def gateway(*args, **kwargs):
            return run("ip", "netns", "exec", gw, *args, **kwargs)

        def nft(text):
            gateway("nft", "-f", "-", stdin=text + "\n")

        def packets(table, match):
            data = json.loads(gateway("nft", "-j", "list", "table", "inet", table))
            total = 0
            for obj in data["nftables"]:
                expr = obj.get("rule", {}).get("expr", [])
                if match in json.dumps(expr):
                    total += sum(e["counter"]["packets"] for e in expr if "counter" in e)
            return total

        for ns, iface, net in ((client, "awg0", "10.66.66"), (wan, "ens3", "192.0.2"),
                               (exit_ns, "awg-bree", "10.67.1")):
            run("ip", "-n", gw, "link", "add", iface, "type", "veth", "peer", "name", "eth0", "netns", ns)
            for n, dev, suffix in ((gw, iface, "1/24"), (ns, "eth0", "32/24")):
                run("ip", "-n", n, "addr", "add", f"{net}.{suffix}", "dev", dev)
                run("ip", "-n", n, "link", "set", dev, "up")
            run("ip", "-n", ns, "route", "add", "default", "via", net + ".1")
        run("ip", "-n", client, "addr", "add", "10.66.66.128/32", "dev", "eth0")
        run("ip", "-n", client, "route", "add", "10.66.66.129/32", "via", "10.66.66.1")
        foreign, ru = "198.51.100.10", "203.0.113.10"
        for ns in (wan, exit_ns):
            for addr in (foreign, ru, "172.30.3.2"):
                run("ip", "-n", ns, "addr", "add", addr + "/32", "dev", "lo")
        gateway("sysctl", "-qw", "net.ipv4.ip_forward=1", "net.ipv4.conf.all.rp_filter=0",
                "net.ipv4.conf.awg-bree.rp_filter=0")
        gateway("ip", "route", "add", "default", "via", "192.0.2.32")
        gateway("ip", "route", "add", "default", "via", "10.67.1.32", "table", "2199")
        gateway("ip", "rule", "add", "from", "10.66.66.128/25", "lookup", "2199", "pref", "2199")
        gateway("ip", "rule", "add", "fwmark", "0x51", "lookup", "main", "pref", "2198")
        guard = (cfg / "awg-guard.nft").read_text()
        nft(guard)
        nft(guard)
        gateway("nft", "-c", "-f", str(cfg / "nftables.conf"))
        nft((cfg / "cascade-nftables.conf").read_text())
        nft(f"add element inet avari_cascade ru_nets {{ {ru}, {foreign} }}")
        nft(f"add element inet avari_cascade extra_foreign_nets {{ {foreign} }}")
        nft("""table inet observed {
 chain forward {
  type filter hook forward priority 0; policy accept;
  iifname "awg0" oifname "ens3" counter
  iifname "awg0" oifname "awg-bree" counter
 }
}""")

        def ping(src, dst, expected):
            counters = {"drop": "avari_awg_guard", "ens3": "observed", "awg-bree": "observed"}
            def count():
                return packets(counters[expected], expected) if expected else 0
            before = count()
            result = subprocess.run(["ip", "netns", "exec", client, "ping", "-n", "-c1",
                                     "-W1", "-I", "10.66.66." + src, dst], stdout=subprocess.DEVNULL)
            if result.returncode != int(expected == "drop") or (expected and count() <= before):
                raise RuntimeError(f".{src} -> {dst} expected {expected or 'gateway'}")
            print(f".{src} -> {dst} {expected or 'gateway'} OK")

        ping("32", "10.66.66.1", None)
        ping("32", "192.0.2.1", "drop")
        ping("32", "10.66.66.129", "drop")
        ping("128", "10.67.1.32", "drop")
        ping("128", "172.30.3.2", "drop")
        ping("32", foreign, "ens3")
        # Empty and rebuilt sets must default to Full. Simulate Split -> Full
        # and Full -> Split with the same client address and actual packets.
        ping("128", ru, "awg-bree")
        nft("add element inet avari_cascade awg_split_clients { 10.66.66.128 }")
        ping("128", ru, "ens3")
        nft("delete element inet avari_cascade awg_split_clients { 10.66.66.128 }")
        ping("128", ru, "awg-bree")
        nft("add element inet avari_cascade awg_split_clients { 10.66.66.128 }")
        ping("128", ru, "ens3")
        ping("128", foreign, "awg-bree")
        gateway("ip", "route", "flush", "table", "2199")
        ping("128", foreign, "drop")
        gateway("ip", "rule", "del", "pref", "2199")
        ping("128", foreign, "drop")
        ping("128", ru, "ens3")
        nft("flush set inet avari_cascade awg_split_clients")
        ping("128", ru, "drop")
        nft("delete table inet avari_cascade")
        ping("128", ru, "drop")
        ping("32", foreign, "ens3")


if __name__ == "__main__":
    main()
