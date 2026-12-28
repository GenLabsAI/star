import json, os, time, urllib.request, urllib.error, concurrent.futures, sys
BASE = "https://api.genlabs.dev"
KEY = os.environ["DECA_API_KEY"]

def call(path, headers=None, timeout=30):
    req = urllib.request.Request(BASE + path, headers={"Authorization": "Bearer "+KEY, "User-Agent": "star-threads", **(headers or {})})
    t0 = time.monotonic()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            body = r.read()
            return {"path": path, "status": r.status, "time": round(time.monotonic()-t0,3), "size": len(body), "body": body}
    except urllib.error.HTTPError as e:
        body = e.read()
        return {"path": path, "status": e.code, "time": round(time.monotonic()-t0,3), "size": len(body), "body": body}

res = {}
r = call("/deca/v1/threads"); res["list_threads"] = {k:r[k] for k in ("status","time","size")}
threads = json.loads(r["body"])["threads"]
r = call("/deca/v1/runs"); res["list_runs"] = {k:r[k] for k in ("status","time","size")}
runs = json.loads(r["body"])["runs"]
by = {}
for run in runs: by.setdefault(run["thread_id"], []).append(run)
for lst in by.values(): lst.sort(key=lambda x: x.get("started_at",""), reverse=True)
failed = [t["id"] for t in threads if by.get(t["id"]) and by[t["id"]][0]["state"] == "failed"]
res["counts"] = {"threads": len(threads), "runs": len(runs), "failed_latest": len(failed)}
# hub state calls, all failed threads, concurrency 8 like the app
def state(tid):
    return call("/deca/v1/threads/"+tid+"/state")
t0 = time.monotonic()
with concurrent.futures.ThreadPoolExecutor(max_workers=8) as ex:
    states = list(ex.map(state, failed[:14]))
wall = round(time.monotonic()-t0,3)
res["hub_state_14"] = {"wall_concurrency_8": wall, "calls": [{"status":s["status"], "time":s["time"], "size":s["size"]} for s in states]}
# one thread detail events=60
r = call("/deca/v1/threads/"+threads[0]["id"]+"?events=60")
res["thread_detail_60"] = {k:r[k] for k in ("status","time","size")}
# unread with retry behavior (5 attempts, 1,2,4,8 backoff)
t0 = time.monotonic()
attempts = []
delay = 1.0
for i in range(5):
    r = call("/deca/v1/threads/unread", {"X-Star-Device-Id":"star-speed-probe"})
    attempts.append({"status":r["status"], "time":r["time"], "size":r["size"]})
    if i < 4: time.sleep(delay); delay *= 2
res["unread_retry"] = {"wall": round(time.monotonic()-t0,3), "attempts": attempts}
with open(sys.argv[1], "w") as f: json.dump(res, f, indent=2)
print(json.dumps(res, indent=2))
