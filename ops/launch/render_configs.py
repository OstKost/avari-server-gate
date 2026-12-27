#!/usr/bin/env python3
"""Render launch-cluster node configs from ~/.config/avari/launch/secrets.json.
All rendered files contain secrets and stay outside the repository.

CP-2 default mode is `managed`: user direct/cascade credentials are owned by
Gate and are not written into node configs; only service credentials, service
tunnels and bootstrap parameters are rendered, plus one reserved breakglass
direct credential per node (outside the Gate API). `--mode legacy` (or
`--legacy-static-direct`) preserves the pre-CP-2 static direct/cascade users for
the first rollout so existing traffic keeps working.
"""
import argparse, json, os, shutil, sys, uuid
from pathlib import Path
from target_cascade import target_cascade
from awg_guard import render_guard

ROOT = Path.home() / ".config/avari/launch"
RENDER = ROOT / "render"
CATALOG = None
SECRETS = None
ENTRY = None
EXITS = []
CASCADE_EXITS = []
MODE = "managed"
HYSTERIA_AUTH_URL = "http://127.0.0.1:8081/api/v1/hysteria/auth"
AWG_CASCADE_NETWORK = "10.66.66.128/25"

AWG_KEYS = ["Jc","Jmin","Jmax","S1","S2","S3","S4","H1","H2","H3","H4","I1","I2","I3","I4","I5","HeaderProtectionKey","ContentPaddingAddition"]
AWG_RU_MARK = "0x51"
AWG_TUNING_DEFAULTS = {"client_mtu": 1280, "upstream_mtu": 1400, "mss": 1100}
AWG_TUNING_KEYS = frozenset(AWG_TUNING_DEFAULTS)
AWG_MTU_RANGE = (1280, 1500)
AWG_MSS_RANGE = (536, 65535)


def _validated_mtu(node, field, value):
    if isinstance(value, bool) or not isinstance(value, int):
        raise ValueError(f"{node}: awg_tuning.{field} must be an integer")
    low, high = AWG_MTU_RANGE
    if not low <= value <= high:
        raise ValueError(f"{node}: awg_tuning.{field} must be between {low} and {high}")
    return value


def _validated_mss(node, value):
    if value == "pmtu":
        return value
    if isinstance(value, bool) or not isinstance(value, int):
        raise ValueError(f'{node}: awg_tuning.mss must be an integer or "pmtu"')
    low, high = AWG_MSS_RANGE
    if not low <= value <= high:
        raise ValueError(f"{node}: awg_tuning.mss must be between {low} and {high} or \"pmtu\"")
    return value


def validate_awg_tuning(raw, node):
    if raw is None:
        raw = {}
    if not isinstance(raw, dict):
        raise ValueError(f"{node}: awg_tuning must be an object")
    unknown = sorted(set(raw) - AWG_TUNING_KEYS)
    if unknown:
        raise ValueError(f"{node}: unsupported awg_tuning field {unknown[0]}")
    tuning = dict(AWG_TUNING_DEFAULTS)
    if "client_mtu" in raw:
        tuning["client_mtu"] = _validated_mtu(node, "client_mtu", raw["client_mtu"])
    if "upstream_mtu" in raw:
        tuning["upstream_mtu"] = _validated_mtu(node, "upstream_mtu", raw["upstream_mtu"])
    if "mss" in raw:
        tuning["mss"] = _validated_mss(node, raw["mss"])
    return tuning


def node_tuning(node):
    return validate_awg_tuning(SECRETS["nodes"][node].get("awg_tuning"), node)


def configure(secrets=None, root=None, render_dir=None, mode=None, catalog=None):
    global ROOT, RENDER, SECRETS, CATALOG, ENTRY, EXITS, CASCADE_EXITS, MODE
    if root is not None:
        ROOT = Path(root)
        if render_dir is None:
            RENDER = ROOT / "render"
    if render_dir is not None:
        RENDER = Path(render_dir)
    if secrets is not None:
        SECRETS = secrets
    if catalog is not None:
        CATALOG = catalog
    elif CATALOG is None:
        CATALOG = json.loads(Path(__file__).with_name("catalog.json").read_text())
    if mode is not None:
        if mode not in ("managed", "legacy"):
            raise ValueError(f"unsupported credential mode {mode!r}")
        MODE = mode
    if SECRETS is not None and CATALOG is not None:
        entry_nodes = [n for n, m in CATALOG.items() if m["role"] == "entry"]
        primary = [n for n in entry_nodes if CATALOG[n].get("primary")]
        ENTRY = (primary or entry_nodes)[0]
        EXITS = [n for n, m in CATALOG.items() if m["role"] == "exit"]
        CASCADE_EXITS = [n for n in EXITS if CATALOG[n].get("cascade_exit")]


def entry_candidates():
    """Entry nodes in preference order (explicit primary first)."""
    entries = [n for n, m in CATALOG.items() if m["role"] == "entry"]
    return [n for n in entries if CATALOG[n].get("primary")] + [
        n for n in entries if not CATALOG[n].get("primary")
    ]


def legacy_mode():
    return MODE == "legacy"


def write(node, path, content, mode=0o600):
    dst = RENDER / node / "rootfs" / path.lstrip("/")
    dst.parent.mkdir(parents=True, exist_ok=True)
    dst.write_text(content)
    os.chmod(dst, mode)


def awg_params_lines(params):
    return "\n".join(f"{k} = {params[k]}" for k in AWG_KEYS if k in params)


def awg_config(private_key, address, listen_port, params, peers, table_off=False, mtu=1280, extra_interface=None):
    lines = ["[Interface]", f"PrivateKey = {private_key}", f"Address = {address}", f"MTU = {mtu}"]
    if listen_port:
        lines.append(f"ListenPort = {listen_port}")
    if table_off:
        lines.append("Table = off")
    lines.append("SaveConfig = false")
    for k, v in (extra_interface or []):
        lines.append(f"{k} = {v}")
    lines.append(awg_params_lines(params))
    for p in peers:
        lines += ["", "[Peer]"]
        if p.get("name"):
            lines.append(f"#_Name = {p['name']}")
        lines += [f"PublicKey = {p['public']}", f"PresharedKey = {p['preshared']}", f"AllowedIPs = {p['allowed']}"]
        if p.get("endpoint"):
            lines.append(f"Endpoint = {p['endpoint']}")
        if p.get("keepalive"):
            lines.append(f"PersistentKeepalive = {p['keepalive']}")
    return "\n".join(lines) + "\n"


def systemd_unit(desc, exec_start, user="root", group="root", env=None, after=None,
                 supplementary=None, ambient=None, private_mounts=False, bind_resolv=False,
                 exec_start_post=None, exec_stop_post=None, runtime_dir=None, restart="on-failure"):
    lines = ["[Unit]", f"Description={desc}"]
    if after:
        lines.append(f"After={after}")
    lines.append("Wants=network-online.target")
    lines += ["", "[Service]", "Type=simple", f"User={user}", f"Group={group}"]
    if supplementary:
        lines.append(f"SupplementaryGroups={supplementary}")
    if ambient:
        lines.append(f"AmbientCapabilities={ambient}")
        lines.append(f"CapabilityBoundingSet={ambient}")
    if runtime_dir:
        lines.append(f"RuntimeDirectory={runtime_dir}")
        lines.append("RuntimeDirectoryMode=0750")
    for k, v in (env or {}).items():
        lines.append(f'Environment="{k}={v}"')
    if private_mounts:
        lines.append("PrivateMounts=yes")
    if bind_resolv:
        lines.append("BindReadOnlyPaths=/etc/avari-cascade/resolv.conf:/etc/resolv.conf")
    lines.append(f"ExecStart={exec_start}")
    if exec_start_post:
        lines.append(f"ExecStartPost={exec_start_post}")
    if exec_stop_post:
        lines.append(f"ExecStopPost={exec_stop_post}")
    lines.append(f"Restart={restart}")
    lines.append("RestartSec=3")
    lines += ["", "[Install]", "WantedBy=multi-user.target", ""]
    return "\n".join(lines)


def mita_config(ports_users):
    users, seen, bindings = [], set(), []
    for port, accounts in ports_users:
        bindings.append({"port": port, "protocol": "TCP"})
        for u, p in accounts:
            if u not in seen:
                users.append({"name": u, "password": p}); seen.add(u)
    return json.dumps({
        "portBindings": bindings, "users": users, "loggingLevel": "INFO", "mtu": 1400,
        "dns": {"dualStack": "PREFER_IPv4"}
    }, indent=2) + "\n"


def hysteria_yaml(node, port, password):
    dom = SECRETS["nodes"][node]["domain"]
    if legacy_mode():
        auth = f'auth:\n  type: password\n  password: "{password}"\n'
    else:
        auth = f'auth:\n  type: http\n  http:\n    url: "{HYSTERIA_AUTH_URL}"\n'
    return (f"listen: :{port}\n"
            f"tls:\n  cert: /etc/avari-cascade/tls/{node}/fullchain.pem\n  key: /etc/avari-cascade/tls/{node}/key.pem\n"
            + auth)


def egress_config(entry, protocol, exit_name):
    c = SECRETS["nodes"][entry]["cascade"][protocol][exit_name]
    ex = SECRETS["nodes"][exit_name]
    if protocol == "mieru":
        out = {"type": "mieru", "tag": "exit", "server": ex["domain"], "server_port": ex["ports"]["mieru_service"],
               "transport": "TCP", "username": ex["service"]["mieru_user"], "password": ex["service"]["mieru_password"]}
    else:
        out = {"type": "hysteria2", "tag": "exit", "server": ex["domain"], "server_port": ex["ports"]["hy2_service"],
               "password": ex["service"]["hy2_password"], "tls": {"enabled": True, "server_name": ex["domain"]}}
    return json.dumps({
        "log": {"level": "warn", "timestamp": True},
        "inbounds": [{"type": "tun", "tag": "tun-in", "interface_name": c["tun"], "address": [c["tun_ip"]],
                      "mtu": 1400, "auto_route": False, "strict_route": False, "stack": "gvisor"}],
        "outbounds": [out],
        "route": {"final": "exit"}
    }, indent=2) + "\n"


def service_hy2_entries(node):
    """Bootstrap service Hysteria 2 tokens consumed only by Gate's loopback auth."""
    entries = []
    n = SECRETS["nodes"][node]
    if n.get("role") == "exit" and CATALOG[node].get("cascade_exit"):
        svc = n.get("service", {})
        token = svc.get("hy2_password", "")
        if token:
            name = f"hy2-service-{node}"
            entries.append({
                "name": name,
                "token": token,
                "username": svc.get("hy2_user") or name,
            })
    return entries


def render_common(node):
    n = SECRETS["nodes"][node]
    meta = CATALOG[node]
    wan = meta.get("wan", "ens3")
    upstream = sorted(v["interface"] for v in n.get("awg_upstream", {}).values())
    source = None
    if n["role"] == "entry":
        source = target_cascade(SECRETS, node)["awg"]["client_ip"] + "/32" if legacy_mode() else AWG_CASCADE_NETWORK
    render_guard(write, node, SECRETS, wan, upstream, source, AWG_RU_MARK)
    awg0_out = ", ".join([f'"{wan}"'] + [f'"{iface}"' for iface in upstream])
    post_lines = [f'    oifname "{wan}" ip saddr {{ 10.66.66.0/24, 10.67.0.0/16 }} masquerade']
    for iface in upstream:
        post_lines.append(f'    oifname "{iface}" ip saddr 10.66.66.0/24 masquerade')
    forward_extra = []
    if meta.get("cascade_exit"):
        forward_extra.append(f'    iifname "awg1" oifname "{wan}" accept')
    tuning = node_tuning(node)
    awg_ifaces = ["awg0", *upstream]
    if meta.get("cascade_exit"):
        awg_ifaces.append("awg1")
    if len(awg_ifaces) == 1:
        iif_match = f'iifname "{awg_ifaces[0]}"'
        oif_match = f'oifname "{awg_ifaces[0]}"'
    else:
        rendered = ", ".join(f'"{iface}"' for iface in awg_ifaces)
        iif_match = f"iifname {{ {rendered} }}"
        oif_match = f"oifname {{ {rendered} }}"
    if tuning["mss"] == "pmtu":
        mss_clause = "tcp flags syn tcp option maxseg size set rt mtu"
    else:
        mss = tuning["mss"]
        mss_clause = (
            f"tcp flags syn tcp option maxseg size > {mss} "
            f"tcp option maxseg size set {mss}"
        )
    mss_rules = "\n".join((
        f"    {iif_match} {mss_clause}",
        f"    {oif_match} {mss_clause}",
    ))
    nft = f'''table inet avari {{
  chain forward {{
    type filter hook forward priority -20; policy accept;
{mss_rules}
    ct state established,related accept
    iifname "awg0" oifname {{ {awg0_out} }} accept
{chr(10).join(forward_extra)}
  }}
  chain postrouting {{
    type nat hook postrouting priority 110; policy accept;
{chr(10).join(post_lines)}
  }}
}}
'''
    write(node, "/etc/avari-cascade/nftables.conf", nft, 0o600)
    gate_domain = n["domain"]
    write(node, "/etc/systemd/system/avari-server-gate.service.d/node-domain.conf",
          f'[Service]\nEnvironment="AVARI_NODE_DOMAIN={gate_domain}"\n', 0o644)
    if SECRETS["nodes"][node]["role"] == "entry":
        # Cascade runtime tables/routes are recreated on boot; Gate must restore
        # durable cascade state after nftables/routing/AWG interfaces are ready.
        upstream_units = " ".join(
            f"awg-quick@{up['interface']}.service"
            for up in SECRETS["nodes"][node].get("awg_upstream", {}).values()
        )
        order_units = "avari-cascade-nftables.service avari-routing.service awg-quick@awg0.service"
        if upstream_units:
            order_units += " " + upstream_units
        write(node, "/etc/systemd/system/avari-server-gate.service.d/cascade-order.conf",
              f"[Unit]\nAfter={order_units}\nWants={order_units}\n", 0o644)
    route_tun = '''#!/usr/bin/env bash
set -euo pipefail
action="$1"; iface="$2"; table="$3"; src="${4:-}"
case "$action" in
  up)
    for _ in $(seq 1 100); do ip link show dev "$iface" >/dev/null 2>&1 && break; sleep 0.1; done
    ip link show dev "$iface" >/dev/null 2>&1
    ip -4 route replace default dev "$iface" src "$src" metric 100 table "$table"
    ;;
  down)
    ip -4 route del default dev "$iface" table "$table" 2>/dev/null || true
    ;;
esac
'''
    write(node, "/usr/local/sbin/avari-route-tun", route_tun, 0o755)
    route_awg = '''#!/usr/bin/env bash
set -euo pipefail
action="$1"; iface="$2"; table="$3"
case "$action" in
  up)
    ip -4 route replace unreachable default table "$table" metric 1000
    ip -4 route replace default dev "$iface" metric 100 table "$table"
    ;;
  down)
    ip -4 route del default dev "$iface" table "$table" 2>/dev/null || true
    ;;
esac
'''
    write(node, "/usr/local/sbin/avari-route-awg", route_awg, 0o755)
    sysctl = "net.ipv4.ip_forward=1\nnet.ipv4.conf.all.rp_filter=0\nnet.ipv4.conf.default.rp_filter=0\nnet.ipv6.conf.all.disable_ipv6=1\nnet.ipv6.conf.default.disable_ipv6=1\nnet.ipv6.conf.all.forwarding=0\n"
    write(node, "/etc/sysctl.d/99-avari.conf", sysctl, 0o644)
    write(node, "/etc/avari-cascade/resolv.conf", "nameserver 1.1.1.1\nnameserver 8.8.8.8\n", 0o644)
    nft_unit = '''[Unit]
Description=Avari forwarding and NAT table
After=network.target
Wants=network.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStartPre=-/usr/sbin/nft delete table inet avari
ExecStart=/usr/sbin/nft -f /etc/avari-cascade/nftables.conf

[Install]
WantedBy=multi-user.target
'''
    write(node, "/etc/systemd/system/avari-nftables.service", nft_unit, 0o644)


def render_split_loader(node):
    loader = Path(__file__).with_name("ru_list_load.py").read_text()
    write(node, "/usr/local/sbin/avari-ru-list-load", loader, 0o755)
    unit = '''[Unit]
Description=Avari RU direct split set loader
After=network-online.target avari-cascade-nftables.service
Wants=network-online.target avari-cascade-nftables.service

[Service]
Type=oneshot
RemainAfterExit=no
TimeoutStartSec=90
ExecStart=/usr/local/sbin/avari-ru-list-load

[Install]
WantedBy=multi-user.target
'''
    write(node, "/etc/systemd/system/avari-ru-list.service", unit, 0o644)
    timer = '''[Unit]
Description=Daily refresh of Avari RU split list

[Timer]
OnCalendar=*-*-* 04:17:00
RandomizedDelaySec=600
Persistent=true
Unit=avari-ru-list.service

[Install]
WantedBy=timers.target
'''
    write(node, "/etc/systemd/system/avari-ru-list.timer", timer, 0o644)


def render_entry(node):
    n = SECRETS["nodes"][node]
    target = target_cascade(SECRETS, node)
    t = target["nft_table"]
    mu, hu = target["mieru_uid"], target["hy2_uid"]
    mu_map, hu_map = target["mieru_map"], target["hy2_map"]
    bree = "bree" if "bree" in CASCADE_EXITS else CASCADE_EXITS[0]
    m_default = n["cascade"]["mieru"][bree]["table"]
    h_default = n["cascade"]["hy2"][bree]["table"]
    target_awg_ip = target["awg"]["client_ip"]
    awg_cascade_match = AWG_CASCADE_NETWORK if not legacy_mode() else target_awg_ip
    awg_ru_source = "@awg_split_clients" if not legacy_mode() else awg_cascade_match
    awg_split_set = ""
    if not legacy_mode():
        awg_split_set = '''  set awg_split_clients {
    type ipv4_addr;
  }
'''

    # Base cascade table with destination split sets and fail-closed rules.
    cascade_nft = f'''table inet {t} {{
  set ru_nets {{
    type ipv4_addr;
    flags interval;
    auto-merge;
  }}
{awg_split_set}  set extra_ru_nets {{
    type ipv4_addr;
    flags interval;
    auto-merge;
  }}
  set extra_foreign_nets {{
    type ipv4_addr;
    flags interval;
    auto-merge;
  }}
  map {mu_map} {{
    type uid : mark;
  }}
  map {hu_map} {{
    type uid : mark;
  }}
  chain output {{
    type route hook output priority -200; policy accept;
    meta skuid {mu} ip daddr @extra_foreign_nets meta mark set meta skuid map @{mu_map}
    meta skuid {mu} ip daddr @extra_foreign_nets meta mark 0 drop
    meta skuid {mu} ip daddr @extra_foreign_nets accept
    meta skuid {mu} ip daddr @ru_nets accept
    meta skuid {mu} ip daddr @extra_ru_nets accept
    meta skuid {mu} meta mark set meta skuid map @{mu_map}
    meta skuid {mu} meta mark 0 drop
    meta skuid {mu} accept
    meta skuid {hu} ip daddr @extra_foreign_nets meta mark set meta skuid map @{hu_map}
    meta skuid {hu} ip daddr @extra_foreign_nets meta mark 0 drop
    meta skuid {hu} ip daddr @extra_foreign_nets accept
    meta skuid {hu} ip daddr @ru_nets accept
    meta skuid {hu} ip daddr @extra_ru_nets accept
    meta skuid {hu} meta mark set meta skuid map @{hu_map}
    meta skuid {hu} meta mark 0 drop
    meta skuid {hu} accept
  }}
  chain prerouting {{
    type filter hook prerouting priority -200; policy accept;
    iifname "awg0" ip saddr {awg_cascade_match} ip daddr @extra_foreign_nets meta mark set 0 accept
    iifname "awg0" ip saddr {awg_ru_source} ip daddr @ru_nets meta mark set {AWG_RU_MARK} accept
    iifname "awg0" ip saddr {awg_ru_source} ip daddr @extra_ru_nets meta mark set {AWG_RU_MARK} accept
  }}
}}
add element inet {t} {mu_map} {{ {mu} : 0x{m_default:x} }}
add element inet {t} {hu_map} {{ {hu} : 0x{h_default:x} }}
'''
    write(node, f"/etc/avari-cascade/cascade-nftables.conf", cascade_nft, 0o600)
    cascade_nft_unit = f'''[Unit]
Description=Avari cascade destination split and exit maps
After=network.target
Wants=network.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStartPre=-/usr/sbin/nft delete table inet {t}
ExecStart=/usr/sbin/nft -f /etc/avari-cascade/cascade-nftables.conf

[Install]
WantedBy=multi-user.target
'''
    write(node, "/etc/systemd/system/avari-cascade-nftables.service", cascade_nft_unit, 0o644)

    split = n.get("split", {})
    write(node, "/etc/avari-cascade/split.env",
          f'EXTRA_RU_NETS="{split.get("extra_ru_nets", "")}"\n'
          f'EXTRA_FOREIGN_NETS="{split.get("extra_foreign_nets", "")}"\n', 0o600)
    render_split_loader(node)
    fallback = Path(__file__).with_name("assets") / "ru.zone"
    if fallback.is_file():
        write(node, "/usr/share/avari-gate/ru.zone", fallback.read_text(), 0o644)

    # Mieru direct + Hysteria direct. In managed mode user direct credentials
    # are created only through CP -> Gate; legacy mode preserves static users.
    mita_direct_users = [] if not legacy_mode() else [(n["direct"]["mieru_user"], n["direct"]["mieru_password"])]
    write(node, "/etc/mita/server_config.json", mita_config([
        (n["ports"]["mieru_direct"], mita_direct_users)]))
    write(node, "/etc/avari-cascade/hysteria/direct.yaml", hysteria_yaml(node, n["ports"]["hy2_direct"], n["direct"]["hy2_password"]))
    write(node, "/etc/systemd/system/avari-hysteria-direct.service", systemd_unit(
        "Hysteria 2 direct", "/usr/local/bin/hysteria server -c /etc/avari-cascade/hysteria/direct.yaml --disable-update-check",
        user="hysteria", group="hysteria", supplementary="avari-cert", after="network-online.target"))

    # Target cascade listeners: single public entry endpoint per protocol.
    tm = target["mieru"]
    mita_cascade_users = [] if not legacy_mode() else [(tm["user"], tm["password"])]
    write(node, "/etc/avari-cascade/mieru-cascade/server_config.json", mita_config([(tm["port"], mita_cascade_users)]))
    write(node, "/etc/systemd/system/avari-mieru-cascade.service", systemd_unit(
        "Mieru cascade entry", "/usr/bin/mita run", user="avari-mc", group="avari-mc",
        env={"MITA_CONFIG_JSON_FILE": "/etc/avari-cascade/mieru-cascade/server_config.json",
             "MITA_UDS_PATH": "/run/avari-mieru-cascade/mita.sock", "MITA_LOG_NO_TIMESTAMP": "true"},
        after="network-online.target avari-routing.service avari-cascade-nftables.service avari-ru-list.service",
        private_mounts=True, bind_resolv=True, runtime_dir="avari-mieru-cascade",
        ambient="CAP_CHOWN CAP_FOWNER"))
    th = target["hy2"]
    write(node, "/etc/avari-cascade/hysteria/cascade-target.yaml", hysteria_yaml(node, th["port"], th["password"]))
    write(node, "/etc/systemd/system/avari-hysteria-cascade.service", systemd_unit(
        "Hysteria 2 cascade entry", "/usr/local/bin/hysteria server -c /etc/avari-cascade/hysteria/cascade-target.yaml --disable-update-check",
        user="avari-hc", group="avari-hc", supplementary="avari-cert",
        after="network-online.target avari-routing.service avari-cascade-nftables.service avari-ru-list.service",
        private_mounts=True, bind_resolv=True))

    # Egress clients to cascade exits.
    for proto in ("mieru", "hy2"):
        for ex in CASCADE_EXITS:
            c = n["cascade"][proto][ex]
            unit = f"avari-egress-{proto}-{ex}"
            write(node, f"/etc/avari-cascade/egress/{proto}-{ex}.json", egress_config(node, proto, ex))
            write(node, f"/etc/systemd/system/{unit}.service", systemd_unit(
                f"Avari egress {proto} to {ex}", f"/usr/local/bin/sing-box run -c /etc/avari-cascade/egress/{proto}-{ex}.json --disable-color",
                user="avari-egress", group="avari-egress", ambient="CAP_NET_ADMIN",
                after="network-online.target avari-routing.service",
                exec_start_post=f"/usr/local/sbin/avari-route-tun up {c['tun']} {c['table']} {c['tun_ip'].split('/')[0]}",
                exec_stop_post=f"/usr/local/sbin/avari-route-tun down {c['tun']} {c['table']}"))

    # AWG awg0 and upstream interfaces.
    p = n["awg_params"]
    tuning = node_tuning(node)
    peers = []
    if legacy_mode():
        peers += [
            {"name": "direct", "public": n["direct"]["awg"]["public"], "preshared": n["direct"]["awg"]["preshared"],
             "allowed": n["direct"]["awg"]["client_ip"] + "/32"},
            {"name": "cascade-target", "public": target["awg"]["public"], "preshared": target["awg"]["preshared"],
             "allowed": target["awg"]["client_ip"] + "/32"},
        ]
    else:
        # One reserved breakglass direct peer per node (outside CP/TMA); it is
        # also recorded in the separate Gate breakglass seed file.
        peers.append({"name": "breakglass", "public": n["direct"]["awg"]["public"],
                      "preshared": n["direct"]["awg"]["preshared"],
                      "allowed": n["direct"]["awg"]["client_ip"] + "/32"})
    for ex in CASCADE_EXITS:
        up = n["awg_upstream"][ex]
        peers.append({"name": f"cascade-{ex}", "public": up["public"], "preshared": up["preshared"],
                      "allowed": up["client_ip"] + "/32"})
        exn = SECRETS["nodes"][ex]
        exsvc = exn["awg_service"]
        ex_params = exn["awg_params"]
        upstream_mtu = node_tuning(ex)["upstream_mtu"]
        ep = [("PostUp", f"/usr/local/sbin/avari-route-awg up {up['interface']} {up['table']}"),
              ("PostDown", f"/usr/local/sbin/avari-route-awg down {up['interface']} {up['table']}")]
        cfg = awg_config(up["private"], up["address"], None, ex_params,
                         [{"public": exsvc["public"], "preshared": up["preshared"], "allowed": "0.0.0.0/0",
                           "endpoint": f"{exn['domain']}:{exn['ports']['awg_service']}", "keepalive": 25}],
                         table_off=True, mtu=upstream_mtu, extra_interface=ep)
        write(node, f"/etc/amnezia/amneziawg/{up['interface']}.conf", cfg)
    cfg0 = awg_config(p["PrivateKey"], "10.66.66.1/24", n["ports"]["awg_direct"], p, peers,
                      mtu=tuning["client_mtu"])
    write(node, "/etc/amnezia/amneziawg/awg0.conf", cfg0)

    # Policy routing: exit tables, AWG upstream, target AWG, RU-direct fwmark.
    rules = []
    for ex in CASCADE_EXITS:
        up = n["awg_upstream"][ex]
        probe_pref = 10000 + up["table"]
        rules += [f"ip -4 route replace unreachable default table {up['table']} metric 1000",
                  f"ip -4 rule del pref {up['table']} 2>/dev/null || true",
                  f"ip -4 rule add from {up['client_ip']}/32 lookup {up['table']} pref {up['table']}",
                  f"ip -4 rule del pref {probe_pref} 2>/dev/null || true",
                  f"ip -4 rule add fwmark 0x{up['table']:x} lookup {up['table']} pref {probe_pref}"]
    for proto in ("mieru", "hy2"):
        for ex in CASCADE_EXITS:
            c = n["cascade"][proto][ex]
            table = c["table"]
            rules += [f"ip -4 route replace unreachable default table {table} metric 1000",
                      f"ip -4 rule del pref {table} 2>/dev/null || true",
                      f"ip -4 rule add fwmark 0x{table:x} lookup {table} pref {table}"]
    relay_pref = 2090
    for ex in CASCADE_EXITS:
        via = CATALOG.get(ex, {}).get("relay_via")
        if not via:
            continue
        if via not in n.get("awg_upstream", {}):
            raise SystemExit(f"{node}: relay_via {via} has no awg_upstream")
        via_table = n["awg_upstream"][via]["table"]
        ex_ip = SECRETS["nodes"][ex]["ip"]
        rules += [f"ip -4 rule del pref {relay_pref} 2>/dev/null || true",
                  f"ip -4 rule add to {ex_ip}/32 lookup {via_table} pref {relay_pref}"]
        relay_pref += 1
    tawg = target["awg"]
    table = tawg["table"]
    awg_rule_source = AWG_CASCADE_NETWORK if not legacy_mode() else tawg["client_ip"] + "/32"
    rules += [f"ip -4 route replace unreachable default table {table} metric 1000",
              f"ip -4 rule del pref {table} 2>/dev/null || true",
              f"ip -4 rule add from {awg_rule_source} lookup {table} pref {table}",
              f"ip -4 rule del pref {table - 1} 2>/dev/null || true",
              f"ip -4 rule add fwmark {AWG_RU_MARK} lookup main pref {table - 1}"]
    script = "#!/usr/bin/env bash\nset -euo pipefail\n" + "\n".join(rules) + "\n"
    write(node, "/usr/local/sbin/avari-routing-setup", script, 0o755)
    actuator = {
        "mieru": {"uid": mu, "exit_tables": {ex: n["cascade"]["mieru"][ex]["table"] for ex in CASCADE_EXITS},
                  "nft_table": t, "nft_map": mu_map},
        "hy2": {"uid": hu, "exit_tables": {ex: n["cascade"]["hy2"][ex]["table"] for ex in CASCADE_EXITS},
                "nft_table": t, "nft_map": hu_map},
        "awg": {"peer_cidr": AWG_CASCADE_NETWORK if not legacy_mode() else tawg["client_ip"] + "/32",
                "table": tawg["table"],
                "ru_mark": int(AWG_RU_MARK, 0),
                "exit_interfaces": {ex: n["awg_upstream"][ex]["interface"] for ex in CASCADE_EXITS},
                "exit_tables": {ex: n["awg_upstream"][ex]["table"] for ex in CASCADE_EXITS}},
        "probe_targets": ["1.1.1.1:443", "8.8.8.8:443"],
    }
    write(node, "/etc/avari-server-gate/cascade-actuator.json", json.dumps(actuator, indent=2, sort_keys=True) + "\n", 0o600)
    if not legacy_mode():
        # Gate enables split/full per-client cascade modes only on managed Entry
        # nodes that also carry awg_split_clients in inet avari_cascade.
        write(node, "/etc/avari-server-gate/awg-modes.enabled", "1\n", 0o600)
        breakeglass_id = str(uuid.uuid5(uuid.NAMESPACE_URL, f"avari:breakglass:{node}"))
        breakglass = [{
            "credential_id": breakeglass_id,
            "protocol": "awg",
            "route": "direct",
            "label": "breakglass",
            "username": "breakglass",
            "client_ip": n["direct"]["awg"]["client_ip"],
            "private_key": n["direct"]["awg"]["private"],
            "preshared_key": n["direct"]["awg"]["preshared"],
        }]
        write(node, "/etc/avari-server-gate/breakglass.json", json.dumps(breakglass, indent=2) + "\n", 0o600)
        write(node, "/etc/avari-server-gate/service-hy2.json",
              json.dumps(service_hy2_entries(node), indent=2) + "\n", 0o600)
    routing_unit = '''[Unit]
Description=Avari policy routing
After=network-online.target avari-nftables.service avari-cascade-nftables.service
Wants=network-online.target avari-cascade-nftables.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/avari-routing-setup

[Install]
WantedBy=multi-user.target
'''
    write(node, "/etc/systemd/system/avari-routing.service", routing_unit, 0o644)


def render_exit(node):
    n = SECRETS["nodes"][node]
    cascade = CATALOG[node].get("cascade_exit", False)
    direct_users = [] if not legacy_mode() else [(n["direct"]["mieru_user"], n["direct"]["mieru_password"])]
    mita_ports = [(n["ports"]["mieru_direct"], direct_users)]
    if cascade:
        mita_ports.append((n["ports"]["mieru_service"], [(n["service"]["mieru_user"], n["service"]["mieru_password"])]))
    write(node, "/etc/mita/server_config.json", mita_config(mita_ports))
    write(node, "/etc/avari-cascade/hysteria/direct.yaml", hysteria_yaml(node, n["ports"]["hy2_direct"], n["direct"]["hy2_password"]))
    write(node, "/etc/systemd/system/avari-hysteria-direct.service", systemd_unit(
        "Hysteria 2 direct", "/usr/local/bin/hysteria server -c /etc/avari-cascade/hysteria/direct.yaml --disable-update-check",
        user="hysteria", group="hysteria", supplementary="avari-cert", after="network-online.target"))
    p = n["awg_params"]
    tuning = node_tuning(node)
    if legacy_mode():
        peers = [{"name": "direct", "public": n["direct"]["awg"]["public"], "preshared": n["direct"]["awg"]["preshared"],
                  "allowed": n["direct"]["awg"]["client_ip"] + "/32"}]
    else:
        peers = [{"name": "breakglass", "public": n["direct"]["awg"]["public"], "preshared": n["direct"]["awg"]["preshared"],
                  "allowed": n["direct"]["awg"]["client_ip"] + "/32"}]
    write(node, "/etc/amnezia/amneziawg/awg0.conf",
          awg_config(p["PrivateKey"], "10.66.66.1/24", n["ports"]["awg_direct"], p, peers,
                     mtu=tuning["client_mtu"]))
    if not legacy_mode():
        breakeglass_id = str(uuid.uuid5(uuid.NAMESPACE_URL, f"avari:breakglass:{node}"))
        breakglass = [{
            "credential_id": breakeglass_id,
            "protocol": "awg",
            "route": "direct",
            "label": "breakglass",
            "username": "breakglass",
            "client_ip": n["direct"]["awg"]["client_ip"],
            "private_key": n["direct"]["awg"]["private"],
            "preshared_key": n["direct"]["awg"]["preshared"],
        }]
        write(node, "/etc/avari-server-gate/breakglass.json", json.dumps(breakglass, indent=2) + "\n", 0o600)
        write(node, "/etc/avari-server-gate/service-hy2.json",
              json.dumps(service_hy2_entries(node), indent=2) + "\n", 0o600)
    if cascade:
        write(node, "/etc/avari-cascade/hysteria/service.yaml", hysteria_yaml(node, n["ports"]["hy2_service"], n["service"]["hy2_password"]))
        write(node, "/etc/systemd/system/avari-hysteria-service.service", systemd_unit(
            "Hysteria 2 cascade service", "/usr/local/bin/hysteria server -c /etc/avari-cascade/hysteria/service.yaml --disable-update-check",
            user="avari-hsvc", group="avari-hsvc", supplementary="avari-cert", after="network-online.target"))
        svc = n["awg_service"]
        up = None
        for entry in entry_candidates():
            candidate = SECRETS["nodes"].get(entry, {}).get("awg_upstream", {}).get(node)
            if candidate:
                up = candidate
                break
        if not up:
            raise SystemExit(f"{node}: no entry awg_upstream configured")
        cfg1 = awg_config(svc["private"], svc["address"], svc["port"], p,
                          [{"public": up["public"], "preshared": up["preshared"],
                            "allowed": up["address"].split("/")[0] + "/32"}], table_off=True,
                          mtu=tuning["upstream_mtu"])
        write(node, "/etc/amnezia/amneziawg/awg1.conf", cfg1)


def render_nodes(targets):
    checked = set()
    for node in targets:
        if node not in SECRETS["nodes"]:
            raise SystemExit(f"unknown node {node}")
        if "awg_params" not in SECRETS["nodes"][node]:
            raise SystemExit(f"{node}: awg_params missing; run collect_awg.py first")
        names = [node]
        if SECRETS["nodes"][node]["role"] == "entry":
            names.extend(CASCADE_EXITS)
        for name in names:
            if name in checked:
                continue
            if name not in SECRETS["nodes"]:
                raise SystemExit(f"unknown node {name}")
            node_tuning(name)
            checked.add(name)
    for node in targets:
        node_dir = RENDER / node
        if node_dir.exists():
            shutil.rmtree(node_dir)
        render_common(node)
        if SECRETS["nodes"][node]["role"] == "entry":
            render_entry(node)
        else:
            render_exit(node)


def main(argv=None):
    parser = argparse.ArgumentParser(description="Render Avari launch node configs")
    parser.add_argument("--root", type=Path, default=ROOT, help="Launch config root (contains secrets.json)")
    parser.add_argument("--render-dir", type=Path, default=None, help="Output render directory")
    parser.add_argument("--mode", choices=("managed", "legacy"),
                        default=os.environ.get("AVARI_LAUNCH_CREDENTIAL_MODE", "managed"),
                        help="managed: Gate owns user credentials; legacy: keep static direct/cascade users")
    parser.add_argument("--legacy-static-direct", action="store_true",
                        help="Compatibility alias for --mode legacy on the first rollout")
    parser.add_argument("nodes", nargs="*")
    args = parser.parse_args(argv)
    mode = "legacy" if args.legacy_static_direct else args.mode
    root = args.root
    secrets_path = root / "secrets.json"
    if not secrets_path.is_file():
        raise SystemExit(f"secrets file not found: {secrets_path}")
    secrets = json.loads(secrets_path.read_text())
    configure(secrets=secrets, root=root, render_dir=args.render_dir, mode=mode)
    if args.nodes:
        targets = args.nodes
    else:
        targets = []
        for name in SECRETS["nodes"]:
            if "awg_params" not in SECRETS["nodes"][name]:
                print(f"skipping {name}: awg_params missing (run collect_awg.py)", file=sys.stderr)
                continue
            targets.append(name)
    try:
        render_nodes(targets)
    except ValueError as error:
        raise SystemExit(str(error))
    print("rendered", ", ".join(sorted(targets)), f"({MODE})")


if __name__ == "__main__":
    main()
