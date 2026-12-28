import subprocess, sys, time, json, os, tempfile
def run(binary):
    home = tempfile.mkdtemp(prefix="wt-home-")
    env = dict(os.environ)
    env.update({"HOME": home, "XDG_CONFIG_HOME": home+"/.config", "XDG_DATA_HOME": home+"/.local/share", "XDG_CACHE_HOME": home+"/.cache"})
    t0 = time.monotonic()
    p = subprocess.run([binary, "watchtower", "--json"], capture_output=True, text=True, env=env, timeout=90)
    wall = round(time.monotonic()-t0, 3)
    d = json.loads(p.stdout)
    return wall, d
def canon(d):
    d = json.loads(json.dumps(d))
    d.pop("at", None)
    for s in d.get("sessions") or []:
        for ev in s.get("recent") or []:
            ev.pop("at", None)
        acc = s.get("access")
        if isinstance(acc, dict) and isinstance(acc.get("permissions"), list):
            # The API returns the same permission set in a different order
            # per response; compare it as a set.
            acc["permissions"] = sorted(acc["permissions"])
    d["sessions"] = sorted(d.get("sessions") or [], key=lambda x: x.get("id", ""))
    return d
wb, b = run("/tmp/star-core-before")
wa, a = run("/tmp/star-core-after")
cb, ca = canon(b), canon(a)
same = cb == ca
diff = []
if not same:
    for i, (x, y) in enumerate(zip(cb["sessions"], ca["sessions"])):
        if x != y:
            keys = sorted(k for k in set(x)|set(y) if x.get(k) != y.get(k))
            diff.append({"index": i, "keys": keys})
    if len(cb["sessions"]) != len(ca["sessions"]): diff.append({"len_before": len(cb["sessions"]), "len_after": len(ca["sessions"])})
    for k in set(cb)|set(ca):
        if k != "sessions" and cb.get(k) != ca.get(k): diff.append({"top_key": k})
out = {"before_wall": wb, "after_wall": wa, "sessions": len(ca["sessions"]), "identical_canonical": same, "diffs": diff[:10], "order_differences_ignored": "sessions compared by id; equal LastActivity ties use pre-existing map order"}
with open(sys.argv[1], "w") as f: json.dump(out, f, indent=2)
print(json.dumps(out, indent=2))
