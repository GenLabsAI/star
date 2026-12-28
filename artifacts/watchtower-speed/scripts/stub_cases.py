import subprocess, sys, time, json, os, tempfile, socket, signal
repo = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
stub = os.path.join(repo, "artifacts", "watchtower-speed", "scripts", "stub_api.py")
def free_port():
    s = socket.socket(); s.bind(("127.0.0.1", 0)); p = s.getsockname()[1]; s.close(); return p
def run_case(binary, n, ticks=3):
    port = free_port()
    env = dict(os.environ)
    env["DECA_AGENT_API_BASE_URL"] = f"http://127.0.0.1:{port}"
    env.pop("DECA_SESSION_ID", None)
    srv = subprocess.Popen([sys.executable, stub, str(port), str(n), "0.05"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    time.sleep(0.4)
    home = tempfile.mkdtemp(prefix="wt-home-")
    env.update({"HOME": home, "XDG_CONFIG_HOME": home+"/.config", "XDG_DATA_HOME": home+"/.local/share", "XDG_CACHE_HOME": home+"/.cache", "DECA_API_KEY": "stub-key"})
    t0 = time.monotonic()
    p = subprocess.Popen([binary, "watchtower", "--json", "--watch"], stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env, text=True)
    rows = []
    try:
        while len(rows) < ticks and time.monotonic() - t0 < 60:
            line = p.stdout.readline()
            if not line: break
            t = time.monotonic() - t0
            d = json.loads(line)
            rows.append({"at": round(t,3), "sessions": len(d.get("sessions") or []), "unread": d.get("unread_count"), "err": d.get("account_err","")})
    finally:
        p.terminate()
        try: p.wait(timeout=5)
        except Exception: p.kill()
        srv.terminate(); srv.wait(timeout=5)
    gaps = [round(rows[i]["at"]-rows[i-1]["at"],3) for i in range(1,len(rows))]
    return {"binary": os.path.basename(binary), "n": n, "rows": rows, "gaps": gaps}
out = sys.argv[1]
res = []
for n in (0, 1, 400):
    for b in ("/tmp/star-core-before", "/tmp/star-core-after"):
        res.append(run_case(b, n))
with open(out, "w") as f: json.dump(res, f, indent=2)
print(json.dumps(res, indent=2))
