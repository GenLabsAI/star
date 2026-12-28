import subprocess, sys, time, json, os, tempfile
binary = sys.argv[1]
mode = sys.argv[2] if len(sys.argv) > 2 else "signedin"
home = tempfile.mkdtemp(prefix="wt-home-")
env = dict(os.environ)
env.update({"HOME": home, "XDG_CONFIG_HOME": home+"/.config", "XDG_DATA_HOME": home+"/.local/share", "XDG_CACHE_HOME": home+"/.cache"})
if mode == "signedout":
    for k in ("DECA_API_KEY", "DECA_SESSION_ID"): env.pop(k, None)
t0 = time.monotonic()
p = subprocess.run([binary, "watchtower", "--json"], capture_output=True, text=True, env=env, timeout=90)
elapsed = round(time.monotonic()-t0, 3)
d = json.loads(p.stdout)
sessions = d.get("sessions") or []
from collections import Counter
print(json.dumps({"binary": os.path.basename(binary), "mode": mode, "wall": elapsed, "signed_in": d.get("signed_in"), "sessions": len(sessions), "unread_count": d.get("unread_count"), "account_err": d.get("account_err",""), "states": dict(Counter(s.get("state") for s in sessions)), "failed_with_reason": sum(1 for s in sessions if s.get("state")=="failed" and s.get("failure_reason")), "prompts": sum(1 for s in sessions if s.get("prompt")), "recent_sessions": sum(1 for s in sessions if s.get("recent"))}))
