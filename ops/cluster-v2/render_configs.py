#!/usr/bin/env python3
"""Render Cluster v2 node configs from ~/.config/avari/cluster-v2/secrets.json.
All rendered files contain secrets and must stay outside the repository.
"""
import json, os, shutil, stat
from pathlib import Path
from target_cascade import target_cascade

ROOT = Path.home() / ".config/avari/cluster-v2"
RENDER = ROOT / "render"
SECRETS = json.loads((ROOT / "secrets.json").read_text())
CATALOG = json.loads(Path(__file__).with_name("catalog.json").read_text())
ENTRY = "moria"
EXIT_NAMES = [name for name, meta in CATALOG.items() if meta.get("role") == "exit"]
MOIRA_IP = SECRETS["nodes"][ENTRY]["ip"]

AWG_KEYS = ["Jc","Jmin","Jmax","S1","S2","S3","S4","H1","H2","H3","H4","I1","I2","I3","I4","I5","HeaderProtectionKey","ContentPaddingAddition"]

def write(node, path, content, mode=0o600):
    dst = RENDER / node / "rootfs" / path.lstrip("/")
    dst.parent.mkdir(parents=True, exist_ok=True)
    dst.write_text(content)
    os.chmod(dst, mode)

def awg_params_lines(params):
    return "\n".join(f"{k} = {params[k]}" for k in AWG_KEYS if k in params)

def systemd_unit(desc, exec_start, user="root", group="root", env=None, after=None,
                 supplementary=None, ambient=None, private_mounts=False, bind_resolv=False,
                 exec_start_post=None, exec_stop_post=None, runtime_dir=None, restart="on-failure"):
    lines = ["[Unit]", f"Description={desc}"]
    if after:
        lines.append(f"After={after}")
    lines.append(f"Wants=network-online.target")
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
        lines.append("BindReadOnlyPaths=/etc/cv2/resolv.conf:/etc/resolv.conf")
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
    # ports_users: list of (port, [(user, password), ...])
    users = []
    seen = set()
    bindings = []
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
    return (f"listen: :{port}\n"
            f"tls:\n  cert: /etc/cv2/tls/{node}/fullchain.pem\n  key: /etc/cv2/tls/{node}/key.pem\n"
            f"auth:\n  type: password\n  password: \"{password}\"\n")

def xray_config(node):
    n = SECRETS["nodes"][node]
    r = n["reality"]
    cfg = {
        "log": {"loglevel": "warning"},
        "inbounds": [{
            "tag": "vless-direct", "listen": "0.0.0.0", "port": n["ports"]["vless_direct"], "protocol": "vless",
            "settings": {"clients": [{"id": n["direct"]["vless_uuid"], "email": "direct", "flow": r["flow"]}], "decryption": "none"},
            "streamSettings": {"network": "tcp", "security": "reality", "realitySettings": {
                "show": False, "dest": r["dest"], "xver": 0, "serverNames": [r["sni"]],
                "privateKey": r["private"], "shortIds": [r["short_id"]]}},
            "sniffing": {"enabled": True, "destOverride": ["http", "tls", "quic"]}
        }],
        "outbounds": [{"tag": "direct", "protocol": "freedom"}, {"tag": "block", "protocol": "blackhole"}]
    }
    return json.dumps(cfg, indent=2) + "\n"

def awg_config(private_key, address, listen_port, params, peers, table_off=False, mtu=1280, extra_interface=None):
    lines = ["[Interface]", f"PrivateKey = {private_key}", f"Address = {address}", f"MTU = {mtu}"]
    if listen_port: lines.append(f"ListenPort = {listen_port}")
    if table_off: lines.append("Table = off")
    lines.append("SaveConfig = false")
    for k, v in (extra_interface or []): lines.append(f"{k} = {v}")
    lines.append(awg_params_lines(params))
    for p in peers:
        lines += ["", "[Peer]"]
        if p.get("name"): lines.append(f"#_Name = {p['name']}")
        lines += [f"PublicKey = {p['public']}", f"PresharedKey = {p['preshared']}", f"AllowedIPs = {p['allowed']}"]
        if p.get("endpoint"): lines.append(f"Endpoint = {p['endpoint']}")
        if p.get("keepalive"): lines.append(f"PersistentKeepalive = {p['keepalive']}")
    return "\n".join(lines) + "\n"

def egress_config(protocol, exit_name):
    c = SECRETS["nodes"][ENTRY]["cascade"][protocol][exit_name]
    ex = SECRETS["nodes"][exit_name]
    if protocol == "mieru":
        out = {"type": "mieru", "tag": "exit", "server": ex["domain"], "server_port": ex["ports"]["mieru_service"],
               "transport": "TCP", "username": ex["service"]["mieru_user"], "password": ex["service"]["mieru_password"]}
    else:
        out = {"type": "hysteria2", "tag": "exit", "server": ex["domain"], "server_port": ex["ports"]["hy2_service"],
               "password": ex["service"]["hy2_password"], "tls": {"enabled": True, "server_name": ex["domain"]}}
    cfg = {
        "log": {"level": "warn", "timestamp": True},
        "inbounds": [{"type": "tun", "tag": "tun-in", "interface_name": c["tun"], "address": [c["tun_ip"]],
                      "mtu": 1400, "auto_route": False, "strict_route": False, "stack": "gvisor"}],
        "outbounds": [out],
        "route": {"final": "exit"}
    }
    return json.dumps(cfg, indent=2) + "\n"

def render_common(node):
    n = SECRETS["nodes"][node]
    wan = CATALOG.get(node, {}).get("wan", "ens3")
    upstream = sorted(v["interface"] for v in n.get("awg_upstream", {}).values())
    awg0_out = ", ".join([f'"{wan}"'] + [f'"{iface}"' for iface in upstream])
    output_lines = []
    for proto in ("mieru", "hy2"):
        for ex, c in n.get("cascade", {}).get(proto, {}).items():
            output_lines.append(f'    meta skuid {c["uid"]} ct direction original meta mark set 0x{c["table"]:x}')
    post_lines = [f'    oifname "{wan}" ip saddr {{ 10.66.66.0/24, 10.67.0.0/16 }} masquerade']
    for iface in upstream:
        post_lines.append(f'    oifname "{iface}" ip saddr 10.66.66.0/24 masquerade')
    nft = f'''table inet cv2 {{
  chain forward {{
    type filter hook forward priority -20; policy accept;
    tcp flags syn tcp option maxseg size set 1100
    ct state established,related accept
    iifname "awg0" oifname {{ {awg0_out} }} accept
    iifname "awg1" oifname "{wan}" accept
  }}
  chain output {{
    type route hook output priority -150; policy accept;
{chr(10).join(output_lines)}
  }}
  chain postrouting {{
    type nat hook postrouting priority 110; policy accept;
{chr(10).join(post_lines)}
  }}
}}
'''
    write(node, "/etc/cv2/nftables.conf", nft, 0o600)
    # wait helper for tun routes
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
    write(node, "/usr/local/sbin/cv2-route-tun", route_tun, 0o755)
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
    write(node, "/usr/local/sbin/cv2-route-awg", route_awg, 0o755)
    sysctl = "net.ipv4.ip_forward=1\nnet.ipv4.conf.all.rp_filter=0\nnet.ipv4.conf.default.rp_filter=0\nnet.ipv6.conf.all.forwarding=0\n"
    write(node, "/etc/sysctl.d/99-cv2.conf", sysctl, 0o644)
    write(node, "/etc/cv2/resolv.conf", "nameserver 1.1.1.1\nnameserver 8.8.8.8\n", 0o644)
    # Load nft table at boot before UFW.
    nft_unit = '''[Unit]
Description=Cluster v2 forwarding and NAT table
After=network.target
Wants=network.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStartPre=-/usr/sbin/nft delete table inet cv2
ExecStart=/usr/sbin/nft -f /etc/cv2/nftables.conf

[Install]
WantedBy=multi-user.target
'''
    write(node, "/etc/systemd/system/cv2-nftables.service", nft_unit, 0o644)

def render_ufw(node, role, target=None):
    n = SECRETS["nodes"][node]
    wan = CATALOG.get(node, {}).get("wan", "ens3")
    lines = ["#!/usr/bin/env bash", "set -euo pipefail", "# Generated by cluster-v2; apply only on this node.", "ufw default deny incoming >/dev/null", "ufw default allow outgoing >/dev/null"]
    if role == "entry":
        tcp_ports = sorted({n["ports"]["mieru_direct"], target["mieru"]["port"], *[n["cascade"]["mieru"][ex]["port"] for ex in EXIT_NAMES]})
        udp_ports = sorted({n["ports"]["hy2_direct"], target["hy2"]["port"], n["ports"]["awg_direct"], *[n["cascade"]["hy2"][ex]["port"] for ex in EXIT_NAMES]})
        for port in tcp_ports:
            lines.append(f"ufw allow {port}/tcp comment 'cv2 cascade entry tcp'")
        for port in udp_ports:
            lines.append(f"ufw allow {port}/udp comment 'cv2 cascade entry udp'")
        if CATALOG.get(node, {}).get("has_vless"):
            lines.append(f"ufw allow {n['ports']['vless_direct']}/tcp comment 'cv2 vless direct'")
        lines.append(f"ufw route allow in on awg0 out on {wan} comment 'cv2 awg direct'")
        for up in n.get("awg_upstream", {}).values():
            lines.append(f"ufw route allow in on awg0 out on {up['interface']} comment 'cv2 cascade awg'")
        lines.append("ufw reload >/dev/null")
    else:
        lines.append(f"ufw allow {n['ports']['mieru_direct']}/tcp comment 'cv2 mieru direct'")
        lines.append(f"ufw allow {n['ports']['hy2_direct']}/udp comment 'cv2 hy2 direct'")
        lines.append(f"ufw allow {n['ports']['awg_direct']}/udp comment 'cv2 awg direct'")
        lines.append("ufw allow 443/tcp comment 'cv2 https status/vless'")
        sources = [SECRETS["nodes"][ENTRY]["ip"]]
        relay = CATALOG.get(node, {}).get("relay_via")
        if relay and relay in SECRETS["nodes"]:
            sources.append(SECRETS["nodes"][relay]["ip"])
        for src in sorted(set(sources)):
            lines.append(f"ufw allow from {src} to any port {n['ports']['mieru_service']} proto tcp comment 'cv2 service mieru'")
            lines.append(f"ufw allow from {src} to any port {n['ports']['hy2_service']} proto udp comment 'cv2 service hy2'")
            if n.get("ports", {}).get("awg_service"):
                lines.append(f"ufw allow from {src} to any port {n['ports']['awg_service']} proto udp comment 'cv2 service awg'")
        if n.get("awg_service", {}).get("interface"):
            lines.append(f"ufw route allow in on {n['awg_service']['interface']} out on {wan} comment 'cv2 cascade awg service'")
        lines.append("ufw reload >/dev/null")
    write(node, "/etc/cv2/ufw-cascade-setup.sh", "\n".join(lines) + "\n", 0o755)

def render_entry(node):
    n = SECRETS["nodes"][node]
    target = target_cascade(SECRETS)
    render_ufw(node, "entry", target)
    # Target single-entry cascade nftables maps. Unknown mark-0 traffic from
    # the dedicated UIDs is dropped fail closed; Gate updates only map elements.
    t = target["nft_table"]
    cascade_nft = f'''table inet {t} {{
  map {target["mieru_map"]} {{
    type uid : mark;
  }}
  map {target["hy2_map"]} {{
    type uid : mark;
  }}
  chain output {{
    type route hook output priority -200; policy accept;
    meta skuid {target["mieru_uid"]} meta mark set meta skuid map @{target["mieru_map"]}
    meta skuid {target["hy2_uid"]} meta mark set meta skuid map @{target["hy2_map"]}
    meta skuid {{ {target["mieru_uid"]}, {target["hy2_uid"]} }} meta mark 0 ct direction original drop
  }}
}}
'''
    write(node, "/etc/cv2/cascade-nftables.conf", cascade_nft, 0o600)
    cascade_nft_unit = f'''[Unit]
Description=Cluster v2 target cascade nftables maps
After=network.target
Wants=network.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStartPre=-/usr/sbin/nft delete table inet {t}
ExecStart=/usr/sbin/nft -f /etc/cv2/cascade-nftables.conf

[Install]
WantedBy=multi-user.target
'''
    write(node, "/etc/systemd/system/cv2-cascade-nftables.service", cascade_nft_unit, 0o644)
    # Mieru client-facing direct
    write(node, "/etc/mita/server_config.json", mita_config([(n["ports"]["mieru_direct"], [(n["direct"]["mieru_user"], n["direct"]["mieru_password"])])]))
    # Hysteria direct
    write(node, "/etc/cv2/hysteria/direct.yaml", hysteria_yaml(node, n["ports"]["hy2_direct"], n["direct"]["hy2_password"]))
    write(node, "/etc/systemd/system/hysteria-direct.service", systemd_unit(
        "Hysteria 2 direct", "/usr/local/bin/hysteria server -c /etc/cv2/hysteria/direct.yaml --disable-update-check",
        user="hysteria", group="hysteria", supplementary="cv2-cert", after="network-online.target"))
    # VLESS direct only where the deployment catalog permits it.
    if CATALOG[node]["has_vless"]:
        write(node, "/etc/xray/config.json", xray_config(node))
        write(node, "/etc/systemd/system/xray.service", systemd_unit(
            "Xray VLESS Reality", "/usr/local/bin/xray run -config /etc/xray/config.json", user="xray", group="xray",
            ambient="CAP_NET_BIND_SERVICE", env={"XRAY_LOCATION_ASSET": "/usr/local/share/xray"}, after="network-online.target"))
    # Mieru cascade listeners (dedicated UID each)
    for ex in EXIT_NAMES:
        c = n["cascade"]["mieru"][ex]
        unit = f"cv2-mieru-{ex}"
        write(node, f"/etc/cv2/mieru-{ex}/server_config.json", mita_config([(c["port"], [(c["user"], c["password"])])]))
        write(node, f"/etc/systemd/system/{unit}.service", systemd_unit(
            f"Mieru cascade to {ex}", "/usr/bin/mita run", user=f"cv2m{ex[0]}", group=f"cv2m{ex[0]}",
            env={"MITA_CONFIG_JSON_FILE": f"/etc/cv2/mieru-{ex}/server_config.json", "MITA_UDS_PATH": f"/run/cv2-mieru-{ex}/mita.sock", "MITA_LOG_NO_TIMESTAMP": "true"},
            after="network-online.target cv2-routing.service", private_mounts=True, bind_resolv=True, runtime_dir=f"cv2-mieru-{ex}",
            ambient="CAP_CHOWN CAP_FOWNER"))
        # Hysteria cascade listener
        h = n["cascade"]["hy2"][ex]
        write(node, f"/etc/cv2/hysteria/cascade-{ex}.yaml", hysteria_yaml(node, h["port"], h["password"]))
        hunit = f"cv2-hysteria-{ex}"
        write(node, f"/etc/systemd/system/{hunit}.service", systemd_unit(
            f"Hysteria 2 cascade to {ex}", f"/usr/local/bin/hysteria server -c /etc/cv2/hysteria/cascade-{ex}.yaml --disable-update-check",
            user=f"cv2h{ex[0]}", group=f"cv2h{ex[0]}", supplementary="cv2-cert",
            after="network-online.target cv2-routing.service", private_mounts=True, bind_resolv=True))
        # Egress client to exit, one tunnel per path
        for proto in ("mieru", "hy2"):
            cpath = n["cascade"][proto][ex]
            pfx = "m" if proto == "mieru" else "h"
            eunit = f"cv2-egress-{proto}-{ex}"
            write(node, f"/etc/cv2/egress/{proto}-{ex}.json", egress_config(proto, ex))
            write(node, f"/etc/systemd/system/{eunit}.service", systemd_unit(
                f"Egress {proto} to {ex}", f"/usr/local/bin/sing-box run -c /etc/cv2/egress/{proto}-{ex}.json --disable-color",
                user="cv2egress", group="cv2egress", ambient="CAP_NET_ADMIN", after="network-online.target cv2-routing.service",
                exec_start_post=f"/usr/local/sbin/cv2-route-tun up {cpath['tun']} {cpath['table']} {cpath['tun_ip'].split('/')[0]}",
                exec_stop_post=f"/usr/local/sbin/cv2-route-tun down {cpath['tun']} {cpath['table']}"))
    # Target single-entry cascade listeners (one public endpoint per protocol).
    tm = target["mieru"]
    write(node, "/etc/cv2/mieru-cascade/server_config.json", mita_config([(tm["port"], [(tm["user"], tm["password"])])]))
    write(node, "/etc/systemd/system/cv2-mieru-cascade.service", systemd_unit(
        "Mieru target cascade entry", "/usr/bin/mita run", user="cv2mc", group="cv2mc",
        env={"MITA_CONFIG_JSON_FILE": "/etc/cv2/mieru-cascade/server_config.json", "MITA_UDS_PATH": "/run/cv2-mieru-cascade/mita.sock", "MITA_LOG_NO_TIMESTAMP": "true"},
        after="network-online.target cv2-routing.service", private_mounts=True, bind_resolv=True, runtime_dir="cv2-mieru-cascade",
        ambient="CAP_CHOWN CAP_FOWNER"))
    th = target["hy2"]
    write(node, "/etc/cv2/hysteria/cascade-target.yaml", hysteria_yaml(node, th["port"], th["password"]))
    write(node, "/etc/systemd/system/cv2-hysteria-cascade.service", systemd_unit(
        "Hysteria 2 target cascade entry", "/usr/local/bin/hysteria server -c /etc/cv2/hysteria/cascade-target.yaml --disable-update-check",
        user="cv2hc", group="cv2hc", supplementary="cv2-cert",
        after="network-online.target cv2-routing.service", private_mounts=True, bind_resolv=True))
    # AWG client-facing awg0 and upstream awg-exit interfaces
    p = n["awg_params"]
    peers = [
        {"name": "direct", "public": n["direct"]["awg"]["public"], "preshared": n["direct"]["awg"]["preshared"], "allowed": n["direct"]["awg"]["client_ip"] + "/32"},
    ]
    peers.append({"name": "cascade-target", "public": target["awg"]["public"], "preshared": target["awg"]["preshared"], "allowed": target["awg"]["client_ip"] + "/32"})
    for ex in EXIT_NAMES:
        up = n["awg_upstream"][ex]
        peers.append({"name": f"cascade-{ex}", "public": up["public"], "preshared": up["preshared"], "allowed": up["client_ip"] + "/32"})
        exn = SECRETS["nodes"][ex]
        ex_params = exn.get("awg_params")
        if ex_params:
            exsvc = exn["awg_service"]
            ep = [("PostUp", f"/usr/local/sbin/cv2-route-awg up {up['interface']} {up['table']}"),
                  ("PostDown", f"/usr/local/sbin/cv2-route-awg down {up['interface']} {up['table']}")]
            for relayed, relay_meta in CATALOG.items():
                if relay_meta.get("role") == "exit" and relay_meta.get("relay_via") == ex:
                    rip = SECRETS["nodes"][relayed]["ip"]
                    ep += [("PostUp", f"ip -4 route replace {rip}/32 dev {up['interface']}"),
                           ("PostDown", f"ip -4 route del {rip}/32 dev {up['interface']} 2>/dev/null || true")]
            cfg = awg_config(up["private"], up["address"], None, ex_params,
                             [{"public": exsvc["public"], "preshared": up["preshared"], "allowed": "0.0.0.0/0",
                               "endpoint": f"{exn['domain']}:{exn['ports']['awg_service']}", "keepalive": 25}],
                             table_off=True, mtu=1400, extra_interface=ep)
            write(node, f"/etc/amnezia/amneziawg/{up['interface']}.conf", cfg)
    cfg0 = awg_config(p["PrivateKey"], "10.66.66.1/24", n["ports"]["awg_direct"], p, peers)
    write(node, "/etc/amnezia/amneziawg/awg0.conf", cfg0)
    # Policy routing setup
    rules = []
    for ex in EXIT_NAMES:
        up = n["awg_upstream"][ex]
        probe_pref = 10000 + up["table"]
        rules += [f"ip -4 route replace unreachable default table {up['table']} metric 1000",
                  f"ip -4 rule del pref {up['table']} 2>/dev/null || true",
                  f"ip -4 rule add from {up['client_ip']}/32 lookup {up['table']} pref {up['table']}",
                  f"ip -4 rule del pref {probe_pref} 2>/dev/null || true",
                  f"ip -4 rule add fwmark 0x{up['table']:x} lookup {up['table']} pref {probe_pref}"]
    for proto in ("mieru", "hy2"):
        for ex in EXIT_NAMES:
            c = n["cascade"][proto][ex]; t=c["table"]; u=c["uid"]
            rules += [f"ip -4 route replace unreachable default table {t} metric 1000",
                      f"ip -6 route replace unreachable default table {t}",
                      f"ip -4 rule del pref {t} 2>/dev/null || true",
                      f"ip -4 rule add fwmark 0x{t:x} lookup {t} pref {t}",
                      f"ip -6 rule del pref {t} 2>/dev/null || true",
                      f"ip -6 rule add fwmark 0x{t:x} lookup {t} pref {t}"]
    tawg = target["awg"]
    rules += [f"ip -4 route replace unreachable default table {tawg['table']} metric 1000",
              f"ip -4 rule del pref {tawg['table']} 2>/dev/null || true",
              f"ip -4 rule add from {tawg['client_ip']}/32 lookup {tawg['table']} pref {tawg['table']}"]
    script = "#!/usr/bin/env bash\nset -euo pipefail\n" + "\n".join(rules) + "\n"
    write(node, "/usr/local/sbin/cv2-routing-setup", script, 0o755)
    actuator = {
        "mieru": {
            "uid": target["mieru_uid"],
            "exit_tables": {ex: n["cascade"]["mieru"][ex]["table"] for ex in EXIT_NAMES},
            "nft_table": t,
            "nft_map": target["mieru_map"],
        },
        "hy2": {
            "uid": target["hy2_uid"],
            "exit_tables": {ex: n["cascade"]["hy2"][ex]["table"] for ex in EXIT_NAMES},
            "nft_table": t,
            "nft_map": target["hy2_map"],
        },
        "awg": {
            "peer_cidr": target["awg"]["client_ip"] + "/32",
            "table": target["awg"]["table"],
            "exit_interfaces": {ex: n["awg_upstream"][ex]["interface"] for ex in EXIT_NAMES},
            "exit_tables": {ex: n["awg_upstream"][ex]["table"] for ex in EXIT_NAMES},
        },
        "probe_targets": ["1.1.1.1:443", "8.8.8.8:443"],
    }
    write(node, "/etc/avari-server-gate/cascade-actuator.json", json.dumps(actuator, indent=2, sort_keys=True) + "\n", 0o600)
    routing_unit = """[Unit]
Description=Cluster v2 policy routing
After=network-online.target cv2-nftables.service cv2-cascade-nftables.service
Wants=network-online.target cv2-cascade-nftables.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/cv2-routing-setup

[Install]
WantedBy=multi-user.target
"""
    write(node, "/etc/systemd/system/cv2-routing.service", routing_unit, 0o644)

def render_exit(node):
    n = SECRETS["nodes"][node]
    # Direct Mieru plus source-restricted service port in the same native server.
    write(node, "/etc/mita/server_config.json", mita_config([
        (n["ports"]["mieru_direct"], [(n["direct"]["mieru_user"], n["direct"]["mieru_password"])]),
        (n["ports"]["mieru_service"], [(n["service"]["mieru_user"], n["service"]["mieru_password"])])]))
    write(node, "/etc/cv2/hysteria/direct.yaml", hysteria_yaml(node, n["ports"]["hy2_direct"], n["direct"]["hy2_password"]))
    write(node, "/etc/cv2/hysteria/service.yaml", hysteria_yaml(node, n["ports"]["hy2_service"], n["service"]["hy2_password"]))
    write(node, "/etc/systemd/system/hysteria-direct.service", systemd_unit(
        "Hysteria 2 direct", "/usr/local/bin/hysteria server -c /etc/cv2/hysteria/direct.yaml --disable-update-check",
        user="hysteria", group="hysteria", supplementary="cv2-cert", after="network-online.target"))
    write(node, "/etc/systemd/system/hysteria-service.service", systemd_unit(
        "Hysteria 2 cascade service", "/usr/local/bin/hysteria server -c /etc/cv2/hysteria/service.yaml --disable-update-check",
        user="cv2hsvc", group="cv2hsvc", supplementary="cv2-cert", after="network-online.target"))
    if CATALOG[node]["has_vless"]:
        write(node, "/etc/xray/config.json", xray_config(node))
        write(node, "/etc/systemd/system/xray.service", systemd_unit(
            "Xray VLESS Reality", "/usr/local/bin/xray run -config /etc/xray/config.json", user="xray", group="xray",
            ambient="CAP_NET_BIND_SERVICE", env={"XRAY_LOCATION_ASSET": "/usr/local/share/xray"}, after="network-online.target"))
    # Direct awg0 and service awg1.
    p = n["awg_params"]
    peers = [{"name": "direct", "public": n["direct"]["awg"]["public"], "preshared": n["direct"]["awg"]["preshared"], "allowed": n["direct"]["awg"]["client_ip"] + "/32"}]
    write(node, "/etc/amnezia/amneziawg/awg0.conf", awg_config(p["PrivateKey"], "10.66.66.1/24", n["ports"]["awg_direct"], p, peers))
    svc = n["awg_service"]
    up = SECRETS["nodes"][ENTRY]["awg_upstream"][node]
    cfg1 = awg_config(svc["private"], svc["address"], svc["port"], p,
                      [{"public": up["public"], "preshared": up["preshared"], "allowed": up["address"].split("/")[0] + "/32"}], table_off=True, mtu=1400)
    write(node, "/etc/amnezia/amneziawg/awg1.conf", cfg1)
    render_ufw(node, "exit")

def main():
    if RENDER.exists():
        shutil.rmtree(RENDER)
    for node in SECRETS["nodes"]:
        render_common(node)
        if SECRETS["nodes"][node]["role"] == "entry":
            render_entry(node)
        else:
            render_exit(node)
    print("rendered", ", ".join(sorted(SECRETS["nodes"])))

if __name__ == "__main__":
    main()
