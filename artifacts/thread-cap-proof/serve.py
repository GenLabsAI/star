#!/usr/bin/env python3
"""A stand-in for the GenLabs threads API, for the 256 KiB cut proof.

The client under test is the real Star binary. This server only answers the
four thread routes and the run routes, with the same shapes the Go client
parses (see internal/threads/api.go), and it is the thing that keeps the
events Star sends. Every appended event is written to events.jsonl exactly
as it arrived, so the recorded `shortened` field can be read back instead of
believed.

Usage: serve.py <port> <out-dir>
"""

import json
import os
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

LOCK = threading.Lock()
THREADS = {}
EVENTS = {}
RUNS = {}
OUT = None


def write_json(path, value):
    tmp = path + ".tmp"
    with open(tmp, "w") as f:
        json.dump(value, f, indent=2, sort_keys=True)
        f.write("\n")
    os.replace(tmp, path)


def record_event(thread_id, event):
    with open(os.path.join(OUT, "events.jsonl"), "a") as f:
        f.write(json.dumps(event) + "\n")
    payload = event["payload"]
    if isinstance(payload, dict) and "shortened" in payload:
        write_json(os.path.join(OUT, "shortened-event.json"), event)
    write_json(
        os.path.join(OUT, "api-report.json"),
        {
            "threads": len(THREADS),
            "events": {tid: [e["sequence"] for e in rows] for tid, rows in EVENTS.items()},
            "runs": {rid: run["state"] for rid, run in RUNS.items()},
            "shortened_events": sum(
                1
                for rows in EVENTS.values()
                for e in rows
                if isinstance(e["payload"], dict) and "shortened" in e["payload"]
            ),
        },
    )


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def read_json(self):
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length) if length else b"{}"
        try:
            return json.loads(raw or b"{}")
        except json.JSONDecodeError:
            return None

    def send_json(self, status, value):
        body = json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def authed(self):
        cookie = self.headers.get("Cookie", "")
        return (
            "sessionid=" in cookie
            or self.headers.get("Authorization", "").startswith("Bearer ")
        )

    def thread_id(self, path):
        parts = [p for p in path.split("/") if p]
        # /deca/v1/threads/<id>/events
        return parts[3] if len(parts) >= 4 else ""

    def do_POST(self):
        path = urlparse(self.path).path
        if not self.authed():
            return self.send_json(401, {"error": "Unauthorized"})
        body = self.read_json()
        if body is None:
            return self.send_json(400, {"error": "invalid JSON"})
        with LOCK:
            if path == "/deca/v1/threads":
                thread_id = "thread-%d" % (len(THREADS) + 1)
                thread = {
                    "id": thread_id,
                    "project_key": body.get("project_key", ""),
                    "source": body.get("source", "local"),
                    "title": body.get("title", ""),
                    "state": "active",
                    "created_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                    "updated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                    "last_event_at": "",
                }
                THREADS[thread_id] = thread
                EVENTS[thread_id] = []
                return self.send_json(201, {"thread": thread})
            if path.endswith("/events"):
                return self.append_events(path, body)
            if path.endswith("/runs"):
                thread_id = self.thread_id(path)
                run_id = "run-%d" % (len(RUNS) + 1)
                run = {
                    "id": run_id,
                    "thread_id": thread_id,
                    "machine": body.get("machine", ""),
                    "model": body.get("model", ""),
                    "state": "created",
                    "started_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                    "ended_at": "",
                }
                RUNS[run_id] = run
                return self.send_json(
                    201,
                    {
                        "run": run,
                        "run_token": "deca_run_%s.proof" % thread_id,
                        "run_expires_at": "2099-01-01T00:00:00Z",
                    },
                )
        self.send_json(404, {"error": "not found"})

    def append_events(self, path, body):
        thread_id = self.thread_id(path)
        if thread_id not in EVENTS:
            return self.send_json(404, {"error": "not found"})
        rows = body.get("events") or []
        if not rows:
            return self.send_json(400, {"error": "events must be a non-empty list"})
        existing = EVENTS[thread_id]
        last = existing[-1]["sequence"] if existing else 0
        previous = 0
        batch = []
        for raw in rows:
            sequence = raw.get("sequence")
            if not isinstance(sequence, int) or sequence < 1:
                return self.send_json(400, {"error": "sequence must be an integer of at least 1"})
            if sequence <= previous:
                return self.send_json(400, {"error": "sequences in one batch must go up"})
            previous = sequence
            payload = raw.get("payload")
            if not isinstance(payload, dict):
                return self.send_json(400, {"error": "payload must be a JSON object"})
            batch.append(
                {
                    "id": len(existing) + len(batch) + 1,
                    "thread_id": thread_id,
                    "sequence": sequence,
                    "kind": raw.get("kind", ""),
                    "payload": payload,
                    "created_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                }
            )
            if sequence > last:
                continue
        if batch and batch[0]["sequence"] <= last:
            return self.send_json(
                409, {"reason": "stale", "current": {"last_sequence": last}}
            )
        for event in batch:
            existing.append(event)
            record_event(thread_id, event)
        self.send_json(200, {"appended": len(batch), "last_sequence": existing[-1]["sequence"]})

    def do_GET(self):
        path = urlparse(self.path).path
        if not self.authed():
            return self.send_json(401, {"error": "Unauthorized"})
        with LOCK:
            if path == "/deca/v1/threads":
                return self.send_json(200, {"threads": list(THREADS.values())})
            if path == "/deca/v1/runs":
                return self.send_json(200, {"runs": list(RUNS.values())})
            thread_id = self.thread_id(path)
            if thread_id in THREADS:
                rows = EVENTS[thread_id]
                return self.send_json(
                    200,
                    {
                        "thread": THREADS[thread_id],
                        "runs": [r for r in RUNS.values() if r["thread_id"] == thread_id],
                        "events": rows,
                        "last_sequence": rows[-1]["sequence"] if rows else 0,
                    },
                )
        self.send_json(404, {"error": "not found"})

    def do_PATCH(self):
        path = urlparse(self.path).path
        if not self.authed():
            return self.send_json(401, {"error": "Unauthorized"})
        body = self.read_json() or {}
        with LOCK:
            run_id = path.rsplit("/", 1)[-1]
            run = RUNS.get(run_id)
            if run is None:
                return self.send_json(404, {"error": "not found"})
            run["state"] = body.get("state", run["state"])
            if run["state"] in ("done", "failed", "stopped"):
                run["ended_at"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
            write_json(os.path.join(OUT, "runs.json"), {"runs": list(RUNS.values())})
            return self.send_json(200, {"run": run})


def main():
    global OUT
    port = int(sys.argv[1])
    OUT = sys.argv[2]
    os.makedirs(OUT, exist_ok=True)
    open(os.path.join(OUT, "events.jsonl"), "w").close()
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()


if __name__ == "__main__":
    main()
