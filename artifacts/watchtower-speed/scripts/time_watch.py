import subprocess, sys, time, json, os, tempfile
binary, out = sys.argv[1], sys.argv[2]
seconds = float(sys.argv[3]) if len(sys.argv) > 3 else 30
home = tempfile.mkdtemp(prefix="wt-home-")
env = dict(os.environ)
env.update({"HOME": home, "XDG_CONFIG_HOME": home+"/.config", "XDG_DATA_HOME": home+"/.local/share", "XDG_CACHE_HOME": home+"/.cache"})
p = subprocess.Popen([binary, "watchtower", "--json", "--watch"], stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env, text=True)
start = time.monotonic()
rows = []
try:
    while time.monotonic() - start < seconds:
        line = p.stdout.readline()
        if not line:
            break
        t = time.monotonic() - start
        try:
            d = json.loads(line)
            rows.append({"at": round(t, 3), "sessions": len(d.get("sessions", [])), "signed_in": d.get("signed_in"), "unread": d.get("unread_count"), "err": d.get("account_err","")})
        except Exception as e:
            rows.append({"at": round(t,3), "parse_error": str(e)})
        if len(rows) >= 8:
            break
finally:
    p.terminate()
    try: p.wait(timeout=5)
    except Exception: p.kill()
gaps = [round(rows[i]["at"] - rows[i-1]["at"], 3) for i in range(1, len(rows))]
result = {"binary": binary, "rows": rows, "gaps": gaps}
print(json.dumps(result, indent=2))
with open(out, "w") as f: json.dump(result, f, indent=2)
