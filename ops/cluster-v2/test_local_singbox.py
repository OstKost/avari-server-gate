#!/usr/bin/env python3
"""Run protocol-level egress checks locally with pinned mbox sing-box over SOCKS5."""
import json, os, socket, subprocess, sys, tempfile, time, urllib.parse, urllib.request
from pathlib import Path

ROOT = Path.home() / ".config/avari/cluster-v2"
SING = Path("/Volumes/KingstonM2/Projects/avari-gate-core/core/dist/sing-box-aarch64-apple-darwin")
PROFILES = ROOT / "profiles"

def find_free_port():
    s = socket.socket(); s.bind(("127.0.0.1", 0)); p = s.getsockname()[1]; s.close(); return p

def outbound_from_profile(protocol, path, filename):
    p = PROFILES / path / filename
    if protocol == "mieru":
        d = json.loads(p.read_text())
        return {"type":"mieru","tag":"out","server":d["server"],"server_port":d["server_port"],"transport":d["transport"],"username":d["username"],"password":d["password"]}
    if protocol == "hy2":
        u = urllib.parse.urlsplit(p.read_text().strip())
        return {"type":"hysteria2","tag":"out","server":u.hostname,"server_port":u.port,"password":urllib.parse.unquote(u.username),"tls":{"enabled":True,"server_name":urllib.parse.parse_qs(u.query).get("sni",[u.hostname])[0]}}
    if protocol == "vless":
        u = urllib.parse.urlsplit(p.read_text().strip()); q=urllib.parse.parse_qs(u.query)
        return {"type":"vless","tag":"out","server":u.hostname,"server_port":u.port,"uuid":urllib.parse.unquote(u.username),"flow":q.get("flow",["xtls-rprx-vision"])[0],
          "tls":{"enabled":True,"server_name":q["sni"][0],"utls":{"enabled":True,"fingerprint":q.get("fp",["chrome"])[0]},
          "reality":{"enabled":True,"public_key":q["pbk"][0],"short_id":q.get("sid",[""])[0]}}}
    raise ValueError(protocol)

def run_one(protocol, subdir, filename, expect_ip, wrong_password=False):
    out = outbound_from_profile(protocol, subdir, filename)
    if wrong_password:
        out["password"] = "wrong-password-test"
    port = find_free_port()
    cfg = {"log":{"level":"warn"},"inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":port}],"outbounds":[out],"route":{"final":"out"}}
    with tempfile.TemporaryDirectory(prefix="cv2-sb-") as td:
        os.chmod(td, 0o700)
        cfgp=Path(td)/"config.json"; cfgp.write_text(json.dumps(cfg)); os.chmod(cfgp,0o600)
        logp=Path(td)/"sing.log"
        with open(logp,"wb") as lf:
            proc=subprocess.Popen([str(SING),"run","-c",str(cfgp),"--disable-color"],stdout=lf,stderr=subprocess.STDOUT)
            try:
                for _ in range(100):
                    if proc.poll() is not None: break
                    try:
                        s=socket.create_connection(("127.0.0.1",port),timeout=0.2); s.close(); break
                    except OSError: time.sleep(0.1)
                if proc.poll() is not None:
                    return False, f"sing-box exited {proc.returncode}: {logp.read_text()[-300:]}"
                r=subprocess.run(["curl","-4","-sS","--fail","--max-time","20","-x",f"socks5h://127.0.0.1:{port}","https://api.ipify.org"],capture_output=True,text=True,timeout=25)
                got=r.stdout.strip()
                if wrong_password:
                    return (r.returncode != 0), (f"rejected as expected rc={r.returncode}" if r.returncode != 0 else f"ACCEPTED wrong password, ip={got}")
                ok=(r.returncode==0 and got==expect_ip)
                return ok, f"ip={got or '-'} rc={r.returncode}" + ("" if ok else f" log={logp.read_text()[-250:]}")
            finally:
                proc.terminate()
                try: proc.wait(timeout=3)
                except subprocess.TimeoutExpired: proc.kill()

if __name__ == "__main__":
    tests = []
    catalog = json.loads(Path(__file__).with_name("catalog.json").read_text())
    secrets_data = json.loads((ROOT / "secrets.json").read_text())
    # direct tests (all catalog nodes; unreachable nodes reported separately)
    for node, meta in catalog.items():
        ip = secrets_data["nodes"][node]["ip"]
        tests += [("mieru",f"mieru-direct-{node}.json","mieru",ip),("hy2",f"hy2-direct-{node}.uri","hy2",ip)]
        if meta.get("has_vless"):
            tests += [("vless",f"vless-direct-{node}.uri","vless",ip)]
    for ex, meta in catalog.items():
        if meta.get("role") != "exit":
            continue
        ip = secrets_data["nodes"][ex]["ip"]
        tests += [("mieru",f"mieru-cascade-moria-{ex}.json","mieru",ip),("hy2",f"hy2-cascade-moria-{ex}.uri","hy2",ip)]
    only = sys.argv[1:] 
    for proto,fn,sub,ip in tests:
        if not (PROFILES / sub / fn).exists():
            continue
        if only and not any(o in fn for o in only): continue
        ok,msg=run_one(proto,sub,fn,ip)
        print(f"{'PASS' if ok else 'FAIL'} {fn}: {msg}")
