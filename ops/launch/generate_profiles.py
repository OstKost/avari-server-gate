#!/usr/bin/env python3
"""Generate portable launch profiles outside the repository."""
import json, os, shutil, urllib.parse, hashlib
from pathlib import Path
from target_cascade import primary_entry, target_cascade

ROOT = Path.home() / ".config/avari/launch"
OUT = ROOT / "profiles"
S = json.loads((ROOT / "secrets.json").read_text())
CATALOG = json.loads(Path(__file__).with_name("catalog.json").read_text())
ENTRY = primary_entry(S)
AWG_KEYS = ["Jc","Jmin","Jmax","S1","S2","S3","S4","H1","H2","H3","H4","I1","I2","I3","I4","I5","HeaderProtectionKey","ContentPaddingAddition"]

def awg_lines(params):
    return "\n".join(f"{k} = {params[k]}" for k in AWG_KEYS if k in params)

def write(sub, name, content, mode=0o600):
    d = OUT / sub; d.mkdir(parents=True, exist_ok=True)
    p = d / name; p.write_text(content); os.chmod(p, mode)
    return p

def direct_profile(node):
    n = S["nodes"][node]; dom = n["domain"]; d = n["direct"]
    sub = "admin/mithlond" if CATALOG[node].get("admin_only") else "direct"
    prof = {"server": dom, "server_port": n["ports"]["mieru_direct"], "transport": "TCP",
            "username": d["mieru_user"], "password": d["mieru_password"]}
    write(sub, f"mieru-direct-{node}.json", json.dumps(prof, indent=2)+"\n")
    pw = urllib.parse.quote(d["hy2_password"], safe="")
    write(sub, f"hy2-direct-{node}.uri", f"hy2://{pw}@{dom}:{n['ports']['hy2_direct']}/?sni={dom}#Hy2%20direct%20{node}\n")
    write(sub, f"hy2-direct-{node}.yaml", f"server: {dom}:{n['ports']['hy2_direct']}\nauth: {d['hy2_password']}\ntls:\n  sni: {dom}\n  insecure: false\n")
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
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 25
"""
    write(sub, f"awg-direct-{node}.conf", conf)
    items = [
        {"id": f"mieru-direct-{node}", "protocol": "mieru", "path": "direct", "mode": "direct", "node": node, "exit": node, "file": f"{sub}/mieru-direct-{node}.json", "import": "JSON profile"},
        {"id": f"hy2-direct-{node}", "protocol": "hysteria2", "path": "direct", "mode": "direct", "node": node, "exit": node, "file": f"{sub}/hy2-direct-{node}.uri", "import": "hy2:// URI"},
        {"id": f"awg-direct-{node}", "protocol": "amneziawg", "path": "direct", "mode": "direct", "node": node, "exit": node, "file": f"{sub}/awg-direct-{node}.conf", "import": "AmneziaWG .conf"},
    ]
    for it in items:
        it["admin_only"] = bool(CATALOG[node].get("admin_only"))
    return items

def main():
    if OUT.exists(): shutil.rmtree(OUT)
    manifest = []
    for node in S["nodes"]:
        n = S["nodes"][node]
        if "awg_params" not in n or "awg_server_public" not in n:
            print(f"skipping direct profiles for {node}: awg_params missing (run collect_awg.py)")
            continue
        manifest += direct_profile(node)
    m = S["nodes"][ENTRY]; dom = m["domain"]; target = target_cascade(S, ENTRY)
    tm = target["mieru"]
    write("cascade", f"mieru-cascade-{ENTRY}.json", json.dumps({
        "server": dom, "server_port": tm["port"], "transport": "TCP",
        "username": tm["user"], "password": tm["password"],
    }, indent=2)+"\n")
    th = target["hy2"]
    pw = urllib.parse.quote(th["password"], safe="")
    write("cascade", f"hy2-cascade-{ENTRY}.uri", f"hy2://{pw}@{dom}:{th['port']}/?sni={dom}#Hy2%20cascade%20{ENTRY}\n")
    write("cascade", f"hy2-cascade-{ENTRY}.yaml", f"server: {dom}:{th['port']}\nauth: {th['password']}\ntls:\n  sni: {dom}\n  insecure: false\n")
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
Endpoint = {dom}:{m['ports']['awg_direct']}
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 25
"""
    write("cascade", f"awg-cascade-{ENTRY}.conf", conf)
    manifest += [
        {"id": f"mieru-cascade-{ENTRY}", "protocol": "mieru", "path": "cascade", "mode": "target", "node": ENTRY, "exit": "pool", "admin_only": False, "file": f"cascade/mieru-cascade-{ENTRY}.json", "import": "JSON profile"},
        {"id": f"hy2-cascade-{ENTRY}", "protocol": "hysteria2", "path": "cascade", "mode": "target", "node": ENTRY, "exit": "pool", "admin_only": False, "file": f"cascade/hy2-cascade-{ENTRY}.uri", "import": "hy2:// URI"},
        {"id": f"awg-cascade-{ENTRY}", "protocol": "amneziawg", "path": "cascade", "mode": "target", "node": ENTRY, "exit": "pool", "admin_only": False, "file": f"cascade/awg-cascade-{ENTRY}.conf", "import": "AmneziaWG .conf"},
    ]
    meta = []
    for item in manifest:
        p = OUT / item["file"]
        if item["protocol"] == "mieru":
            d = json.loads(p.read_text()); host = d["server"]; port = d["server_port"]
        elif item["protocol"] == "hysteria2":
            hp = p.read_text().strip().split("@", 1)[1].split("/", 1)[0]
            host, port = hp.rsplit(":", 1); port = int(port)
        else:
            ep = [l for l in p.read_text().splitlines() if l.startswith("Endpoint")][0].split("=", 1)[1].strip()
            host, port = ep.rsplit(":", 1); port = int(port)
        meta.append({**item, "endpoint": f"{host}:{port}", "sha256": hashlib.sha256(p.read_bytes()).hexdigest()})
    (ROOT / "profiles-manifest.json").write_text(json.dumps({"cluster": "avari-launch", "generated_at": S["generated_at"], "profiles": meta}, indent=2) + "\n")
    os.chmod(ROOT / "profiles-manifest.json", 0o600)
    print(f"generated {len(manifest)} profiles in {OUT}")

if __name__ == "__main__":
    main()
