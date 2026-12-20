#!/usr/bin/env python3
"""Render portable AvariGate profiles from generated Cluster v2 secrets (never into git)."""
import json, os, shutil, urllib.parse, hashlib
from pathlib import Path
from target_cascade import target_cascade
ROOT = Path.home() / ".config/avari/cluster-v2"
OUT = ROOT / "profiles"
S = json.loads((ROOT / "secrets.json").read_text())
CATALOG = json.loads(Path(__file__).with_name("catalog.json").read_text())

AWG_KEYS = ["Jc","Jmin","Jmax","S1","S2","S3","S4","H1","H2","H3","H4","I1","I2","I3","I4","I5","HeaderProtectionKey","ContentPaddingAddition"]

def awg_lines(params):
    return "\n".join(f"{k} = {params[k]}" for k in AWG_KEYS if k in params)

def write(sub, name, content, mode=0o600):
    d = OUT / sub; d.mkdir(parents=True, exist_ok=True)
    p = d / name; p.write_text(content); os.chmod(p, mode)
    return p

def main():
    if OUT.exists(): shutil.rmtree(OUT)
    manifest = []
    nodes = S["nodes"]
    # Direct profiles for each node.
    for node in nodes:
        n = nodes[node]; dom = n["domain"]; d = n["direct"]
        # Mieru
        prof = {"server": dom, "server_port": n["ports"]["mieru_direct"], "transport": "TCP",
                "username": d["mieru_user"], "password": d["mieru_password"]}
        write("mieru", f"mieru-direct-{node}.json", json.dumps(prof, indent=2)+"\n")
        # Hysteria 2 URI + YAML
        pw = urllib.parse.quote(d["hy2_password"], safe="")
        uri = f"hy2://{pw}@{dom}:{n['ports']['hy2_direct']}/?sni={dom}#Hy2%20direct%20{node}"
        write("hy2", f"hy2-direct-{node}.uri", uri+"\n")
        yaml = f"server: {dom}:{n['ports']['hy2_direct']}\nauth: {d['hy2_password']}\ntls:\n  sni: {dom}\n  insecure: false\n"
        write("hy2", f"hy2-direct-{node}.yaml", yaml)
        # AmneziaWG
        wg = d["awg"]; sp = n["awg_params"]; pub = n["awg_server_public"]
        conf = f"""[Interface]
PrivateKey = {wg['private']}
Address = {wg['client_ip']}/32
DNS = 1.1.1.1
MTU = 1280
{awg_lines(sp)}

[Peer]
PublicKey = {pub}
PresharedKey = {wg['preshared']}
Endpoint = {dom}:{n['ports']['awg_direct']}
AllowedIPs = 0.0.0.0/0
PersistentKeepalive = 25
"""
        write("awg", f"awg-direct-{node}.conf", conf)
        # VLESS + REALITY only where the deployment catalog permits it.
        if CATALOG[node]["has_vless"]:
            r = n["reality"]
            q = urllib.parse.urlencode({"encryption":"none","flow":r["flow"],"security":"reality","sni":r["sni"],
                "fp":r["fingerprint"],"pbk":r["public"],"sid":r["short_id"],"type":"tcp","headerType":"none"})
            uri = f"vless://{d['vless_uuid']}@{dom}:{n['ports']['vless_direct']}?{q}#VLESS%20Reality%20direct%20{node}"
            write("vless", f"vless-direct-{node}.uri", uri+"\n")
        items = [
            {"id": f"mieru-direct-{node}", "protocol": "mieru", "path": "direct", "mode": "direct", "node": node, "exit": node, "file": f"mieru/mieru-direct-{node}.json", "import": "JSON profile"},
            {"id": f"hy2-direct-{node}", "protocol": "hysteria2", "path": "direct", "mode": "direct", "node": node, "exit": node, "file": f"hy2/hy2-direct-{node}.uri", "import": "hy2:// URI"},
            {"id": f"awg-direct-{node}", "protocol": "amneziawg", "path": "direct", "mode": "direct", "node": node, "exit": node, "file": f"awg/awg-direct-{node}.conf", "import": "AmneziaWG .conf"},
        ]
        if CATALOG[node]["has_vless"]:
            items.append({"id": f"vless-direct-{node}", "protocol": "vless-reality", "path": "direct", "mode": "direct", "node": node, "exit": node, "file": f"vless/vless-direct-{node}.uri", "import": "vless:// URI"})
        manifest += items
    # Target cascade profiles expose only the single moria Entry endpoint. The
    # exit pool is hidden and not encoded in the profile.
    m = nodes["moria"]; moria = m["domain"]
    target = target_cascade(S)
    tm = target["mieru"]
    write("mieru", "mieru-cascade-moria.json", json.dumps({
        "server": moria, "server_port": tm["port"], "transport": "TCP",
        "username": tm["user"], "password": tm["password"],
    }, indent=2)+"\n")
    th = target["hy2"]
    pw = urllib.parse.quote(th["password"], safe="")
    write("hy2", "hy2-cascade-moria.uri", f"hy2://{pw}@{moria}:{th['port']}/?sni={moria}#Hy2%20cascade%20moria\n")
    write("hy2", "hy2-cascade-moria.yaml", f"server: {moria}:{th['port']}\nauth: {th['password']}\ntls:\n  sni: {moria}\n  insecure: false\n")
    ta = target["awg"]; sp = m["awg_params"]
    conf = f"""[Interface]
PrivateKey = {ta['private']}
Address = {ta['client_ip']}/32
DNS = 1.1.1.1
MTU = 1280
{awg_lines(sp)}

[Peer]
PublicKey = {m['awg_server_public']}
PresharedKey = {ta['preshared']}
Endpoint = {moria}:{m['ports']['awg_direct']}
AllowedIPs = 0.0.0.0/0
PersistentKeepalive = 25
"""
    write("awg", "awg-cascade-moria.conf", conf)
    manifest += [
        {"id": "mieru-cascade-moria", "protocol": "mieru", "path": "cascade", "mode": "target", "node": "moria", "exit": "pool", "file": "mieru/mieru-cascade-moria.json", "import": "JSON profile"},
        {"id": "hy2-cascade-moria", "protocol": "hysteria2", "path": "cascade", "mode": "target", "node": "moria", "exit": "pool", "file": "hy2/hy2-cascade-moria.uri", "import": "hy2:// URI"},
        {"id": "awg-cascade-moria", "protocol": "amneziawg", "path": "cascade", "mode": "target", "node": "moria", "exit": "pool", "file": "awg/awg-cascade-moria.conf", "import": "AmneziaWG .conf"},
    ]
    # Lab cascade profiles terminate at moria and keep their fixed Exit for
    # POC-001/004/005; they are marked lab-only in the manifest.
    for ex in [name for name, meta in CATALOG.items() if meta.get("role") == "exit"]:
        # Mieru cascade
        c = m["cascade"]["mieru"][ex]
        prof = {"server": moria, "server_port": c["port"], "transport": "TCP", "username": c["user"], "password": c["password"]}
        write("mieru", f"mieru-cascade-moria-{ex}.json", json.dumps(prof, indent=2)+"\n")
        # Hysteria 2 cascade
        h = m["cascade"]["hy2"][ex]
        pw = urllib.parse.quote(h["password"], safe="")
        uri = f"hy2://{pw}@{moria}:{h['port']}/?sni={moria}#Hy2%20cascade%20moria-{ex}"
        write("hy2", f"hy2-cascade-moria-{ex}.uri", uri+"\n")
        write("hy2", f"hy2-cascade-moria-{ex}.yaml", f"server: {moria}:{h['port']}\nauth: {h['password']}\ntls:\n  sni: {moria}\n  insecure: false\n")
        # AmneziaWG cascade
        up = m["awg_upstream"][ex]; sp = m["awg_params"]; exsvc = nodes[ex]["awg_service"]
        conf = f"""[Interface]
PrivateKey = {up['private']}
Address = {up['client_ip']}/32
DNS = 1.1.1.1
MTU = 1280
{awg_lines(sp)}

[Peer]
PublicKey = {m['awg_server_public']}
PresharedKey = {up['preshared']}
Endpoint = {moria}:{m['ports']['awg_direct']}
AllowedIPs = 0.0.0.0/0
PersistentKeepalive = 25
"""
        write("awg", f"awg-cascade-moria-{ex}.conf", conf)
        manifest += [
            {"id": f"mieru-cascade-moria-{ex}", "protocol": "mieru", "path": "cascade", "mode": "lab", "node": "moria", "exit": ex, "file": f"mieru/mieru-cascade-moria-{ex}.json", "import": "JSON profile"},
            {"id": f"hy2-cascade-moria-{ex}", "protocol": "hysteria2", "path": "cascade", "mode": "lab", "node": "moria", "exit": ex, "file": f"hy2/hy2-cascade-moria-{ex}.uri", "import": "hy2:// URI"},
            {"id": f"awg-cascade-moria-{ex}", "protocol": "amneziawg", "path": "cascade", "mode": "lab", "node": "moria", "exit": ex, "file": f"awg/awg-cascade-moria-{ex}.conf", "import": "AmneziaWG .conf"},
        ]
    # Manifest contains identifiers and non-secret endpoint metadata only.
    meta = []
    for item in manifest:
        if item["protocol"] == "vless-reality":
            host = nodes[item["node"]]["domain"]; port = 443
        elif item["protocol"] == "mieru":
            p = json.loads((OUT/item["file"]).read_text()); host=p["server"]; port=p["server_port"]
        elif item["protocol"] == "hysteria2":
            line = (OUT/item["file"]).read_text().strip(); hp = line.split("@",1)[1].split("/",1)[0]
            host, port = hp.rsplit(":",1); port=int(port)
        else:
            txt=(OUT/item["file"]).read_text()
            ep=[l for l in txt.splitlines() if l.startswith("Endpoint")][0].split("=",1)[1].strip(); host,port=ep.rsplit(":",1); port=int(port)
        meta.append({**item, "endpoint": f"{host}:{port}", "sha256": hashlib.sha256((OUT/item["file"]).read_bytes()).hexdigest()})
    (ROOT/"profiles-manifest.json").write_text(json.dumps({"cluster":"cluster-v2","generated_at":S["generated_at"],"profiles":meta},indent=2)+"\n")
    os.chmod(ROOT/"profiles-manifest.json", 0o600)
    print(f"generated {len(manifest)} profiles in {OUT}")

if __name__ == "__main__":
    main()
