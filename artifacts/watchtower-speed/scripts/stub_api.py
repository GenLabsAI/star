import json, os, sys, time, threading
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler
N = int(sys.argv[2]) if len(sys.argv) > 2 else 112
LATENCY = float(sys.argv[3]) if len(sys.argv) > 3 else 0.0
if LATENCY: time.sleep(0)  # per-request delay applied below
threads = []
runs = []
for i in range(N):
    tid = f"stub-thread-{i:04d}"
    state = "active"
    threads.append({"id": tid, "project_key": "github.com/genlabsai/star", "source": "cloud" if i % 2 else "local",
        "title": f"Stub session {i:04d} with a realistic title length", "state": state,
        "created_at": "2026-12-20T10:00:00Z", "updated_at": "2026-12-28T10:00:00Z", "last_event_at": "2026-12-28T10:00:00Z",
        "visibility": "private", "role": "owner", "permissions": {"can_view": True, "can_prompt": True, "can_answer": True, "can_cancel": True, "can_comment": True, "can_steer": True}})
    if 14 <= i < 22:
        continue  # no run, thread stays active like the live account
    rstate = "failed" if i < 14 else ("done" if i % 3 == 0 else "stopped")
    runs.append({"id": f"stub-run-{i:04d}", "thread_id": tid, "machine": "deca cloud", "model": "deca-2.6-mini",
        "state": rstate, "started_at": "2026-12-28T09:50:00Z", "ended_at": "2026-12-28T09:58:00Z",
        "device_id": "", "local": False})
unread = {"count": min(3, N), "threads": [{"thread_id": f"stub-thread-{i:04d}", "last_activity_at": "2026-12-28T09:58:00Z"} for i in range(min(3, N))]}
event_payload = json.dumps({"role":"user","parts":[{"type":"text","text":"A realistic prompt line for the watchtower stub session."}]})
COUNTS = {}
class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def _send(self, code, obj):
        body = json.dumps(obj).encode()
        self.send_response(code); self.send_header("Content-Type","application/json"); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
    def do_GET(self):
        if LATENCY: time.sleep(LATENCY)
        p = self.path.split("?")[0]
        key = "state" if p.endswith("/state") else ("thread_detail" if p.startswith("/deca/v1/threads/") and p not in ("/deca/v1/threads/unread",) and p != "/deca/v1/threads" else p)
        COUNTS[key] = COUNTS.get(key,0)+1
        if os.environ.get("STUB_LOG"): print("GET", key, COUNTS[key], flush=True)
        if p == "/deca/v1/threads": return self._send(200, {"threads": threads})
        if p == "/deca/v1/runs": return self._send(200, {"runs": runs})
        if p == "/deca/v1/threads/unread": return self._send(200, unread)
        if p.startswith("/deca/v1/threads/") and p.endswith("/state"):
            tid = p.split("/")[-2]
            idx = int(tid.rsplit("-",1)[-1])
            if 14 <= idx < 22:
                return self._send(200, {"thread_id": tid, "run_id": "", "state": "unknown", "run_state": None,
                    "live": False, "attached": False, "pending_question": None, "queued_prompts": [],
                    "failure_reason": None, "role": "owner", "thread": {"id": tid, "role": "owner", "state": "active"}})
            r = runs[[x["thread_id"] for x in runs].index(tid)]
            return self._send(200, {"thread_id": tid, "run_id": r["id"], "state": r["state"], "run_state": r["state"],
                "live": r["state"] == "running", "attached": False, "pending_question": None, "queued_prompts": [],
                "failure_reason": "Cloud setup failed: clone error." if r["state"] == "failed" else "",
                "role": "owner", "thread": {"id": tid, "role": "owner", "state": "active"}})
        if p.startswith("/deca/v1/threads/"):
            tid = p.split("/")[-1]
            try: idx = int(tid.rsplit("-",1)[-1])
            except Exception: idx = 0
            evs = [{"id": 1, "thread_id": tid, "sequence": 1, "kind": "message", "payload": json.loads(event_payload), "created_at": "2026-12-28T09:51:00Z"},
                   {"id": 2, "thread_id": tid, "sequence": 2, "kind": "message", "payload": {"role":"assistant","parts":[{"type":"text","text":"Assistant reply text for the session."}]}, "created_at": "2026-12-28T09:52:00Z"}]
            trun = [x for x in runs if x["thread_id"] == tid]
            return self._send(200, {"thread": threads[idx % max(N,1)] if N else {}, "runs": trun, "events": evs, "last_sequence": 2})
        return self._send(404, {"error": "not found"})
srv = ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), H)
print("stub ready", N, flush=True)
srv.serve_forever()
