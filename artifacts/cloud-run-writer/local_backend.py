#!/usr/bin/env python3
"""Local stand-in for the deployed GenLabsAPI account thread routes.

It mirrors the route shapes of GenLabsAPI main ae9dd0c (thread_routes.py):
threads, events, runs and run state updates. The deployed API has the
DecaHelperRuns table but no helper routes and no run heartbeat/lease route,
so this server returns 404 for those, exactly like the live API does.

The server binds to 127.0.0.1 only, uses a fake local credential and needs
no production secret or database.
"""
from __future__ import annotations

import argparse
import hmac
import hashlib
import json
import re
import threading
import time
import uuid
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

PROJECT_KEY_RE = re.compile(r"^[a-z0-9][a-z0-9._-]*(?:/[a-z0-9][a-z0-9._-]*){2,}$")
RUN_STATES = ("created", "running", "waiting", "done", "failed", "stopped")
FINAL_RUN_STATES = ("done", "failed", "stopped")
RUN_TOKEN_PREFIX = "deca_run_"
SECRET = b"local-cloud-writer-secret"
SESSION = "sid-local"
API_KEY = "key-local"
OWNER = "local@test"

LOCK = threading.Lock()
THREADS: dict[str, dict] = {}
EVENTS: dict[str, list[dict]] = {}
RUNS: dict[str, dict] = {}
SEQUENCES: dict[str, int] = {}


def now_iso() -> str:
    return datetime.now(timezone.utc).isoformat()


def mint_run_token(thread_id: str) -> str:
    body = json.dumps({"sub": OWNER, "th": thread_id, "exp": int(time.time()) + 3600}, separators=(",", ":")).encode()
    import base64
    encoded = base64.urlsafe_b64encode(body).rstrip(b"=").decode()
    signature = hmac.new(SECRET, encoded.encode(), hashlib.sha256).hexdigest()
    return f"{RUN_TOKEN_PREFIX}{encoded}.{signature}"


def verify_run_token(token: str) -> str | None:
    if not token.startswith(RUN_TOKEN_PREFIX):
        return None
    rest = token[len(RUN_TOKEN_PREFIX):]
    encoded, sep, signature = rest.rpartition(".")
    if not sep:
        return None
    expected = hmac.new(SECRET, encoded.encode(), hashlib.sha256).hexdigest()
    if not hmac.compare_digest(expected, signature):
        return None
    import base64
    try:
        payload = json.loads(base64.urlsafe_b64decode(encoded + "=" * (-len(encoded) % 4)))
    except Exception:
        return None
    if payload.get("exp", 0) < int(time.time()):
        return None
    return str(payload.get("th") or "") or None


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        import sys
        sys.stderr.write("local-backend: " + (fmt % args) + "\n")
        sys.stderr.flush()

    def reply(self, status: int, payload: dict | None = None):
        if payload is None:
            body = b"<!doctype html><title>404 Not Found</title><h1>Not Found</h1>"
            content_type = "text/html; charset=utf-8"
        else:
            body = json.dumps(payload).encode()
            content_type = "application/json"
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def identity(self):
        """Return (owner, run_token_thread_id or None), or (None, None)."""
        auth = self.headers.get("Authorization", "")
        bearer = auth.split(" ", 1)[1].strip() if auth.lower().startswith("bearer ") else ""
        if bearer.startswith(RUN_TOKEN_PREFIX):
            thread_id = verify_run_token(bearer)
            if thread_id:
                return OWNER, thread_id
            return None, None
        cookie = self.headers.get("Cookie", "")
        if SESSION in cookie:
            return OWNER, None
        if bearer == API_KEY:
            return OWNER, None
        return None, None

    def read_json(self):
        length = int(self.headers.get("Content-Length") or 0)
        if length <= 0:
            return None
        try:
            data = json.loads(self.rfile.read(length).decode())
        except Exception:
            return None
        return data if isinstance(data, dict) else None

    def do_GET(self):
        owner, scope = self.identity()
        if owner is None:
            return self.reply(401, {"error": "Unauthorized"})
        url = urlparse(self.path)
        path = url.path
        qs = parse_qs(url.query)
        with LOCK:
            if path == "/deca/v1/threads":
                threads = list(THREADS.values())
                project = (qs.get("project_key") or [""])[0]
                state = (qs.get("state") or [""])[0]
                if project:
                    threads = [t for t in threads if t["project_key"] == project]
                if state:
                    threads = [t for t in threads if t["state"] == state]
                if scope is not None:
                    threads = [t for t in threads if t["id"] == scope]
                return self.reply(200, {"threads": threads})
            if path == "/deca/v1/runs":
                runs = list(RUNS.values())
                state = (qs.get("state") or [""])[0]
                machine = (qs.get("machine") or [""])[0]
                if state:
                    runs = [r for r in runs if r["state"] == state]
                if machine:
                    runs = [r for r in runs if r["machine"] == machine]
                if scope is not None:
                    runs = [r for r in runs if r["thread_id"] == scope]
                return self.reply(200, {"runs": runs})
            if path.startswith("/deca/v1/threads/") and path.count("/") == 4:
                thread_id = path.split("/")[4]
                if scope is not None and scope != thread_id:
                    return self.reply(403, {"error": "Forbidden"})
                thread = THREADS.get(thread_id)
                if not thread:
                    return self.reply(404, {"error": "not found"})
                events = EVENTS.get(thread_id, [])
                runs = [r for r in RUNS.values() if r["thread_id"] == thread_id]
                return self.reply(200, {
                    "thread": thread,
                    "runs": runs,
                    "events": events,
                    "last_sequence": SEQUENCES.get(thread_id, 0),
                })
        return self.reply(404)

    def do_POST(self):
        owner, scope = self.identity()
        if owner is None:
            return self.reply(401, {"error": "Unauthorized"})
        path = urlparse(self.path).path
        body = self.read_json()
        if path == "/deca/v1/threads":
            if scope is not None:
                return self.reply(403, {"error": "Forbidden"})
            if not isinstance(body, dict):
                return self.reply(400, {"error": "JSON body required"})
            project_key = str(body.get("project_key") or "").strip()
            if not PROJECT_KEY_RE.fullmatch(project_key):
                return self.reply(400, {"error": "project_key must look like github.com/owner/name"})
            source = str(body.get("source") or "local").strip().lower()
            if source not in ("local", "cloud"):
                return self.reply(400, {"error": "source must be 'local' or 'cloud'"})
            title = str(body.get("title") or "")
            with LOCK:
                thread_id = str(uuid.uuid4())
                now = now_iso()
                thread = {
                    "id": thread_id, "project_key": project_key, "source": source,
                    "title": title, "state": "active", "created_at": now,
                    "updated_at": now, "last_event_at": now,
                }
                THREADS[thread_id] = thread
                EVENTS[thread_id] = []
                SEQUENCES[thread_id] = 0
            return self.reply(201, {"thread": thread})
        if path.startswith("/deca/v1/threads/") and path.endswith("/events"):
            thread_id = path.split("/")[4]
            if scope is not None and scope != thread_id:
                return self.reply(403, {"error": "Forbidden"})
            if not isinstance(body, dict) or not isinstance(body.get("events"), list) or not body["events"]:
                return self.reply(400, {"error": "events must be a non-empty list"})
            with LOCK:
                if thread_id not in THREADS:
                    return self.reply(404, {"error": "not found"})
                last = SEQUENCES.get(thread_id, 0)
                previous = 0
                batch = []
                for raw in body["events"]:
                    if not isinstance(raw, dict):
                        return self.reply(400, {"error": "each event must be an object"})
                    seq = raw.get("sequence")
                    if not isinstance(seq, int) or isinstance(seq, bool) or seq < 1 or seq <= previous:
                        return self.reply(400, {"error": "sequence must be an integer of at least 1"})
                    previous = seq
                    if seq <= last:
                        return self.reply(409, {"reason": "stale", "current": {"last_sequence": last}})
                    kind = raw.get("kind")
                    payload = raw.get("payload")
                    if not isinstance(kind, str) or not kind or not isinstance(payload, dict):
                        return self.reply(400, {"error": "kind and payload are required"})
                    batch.append({
                        "id": len(EVENTS[thread_id]) + len(batch) + 1,
                        "thread_id": thread_id, "sequence": seq, "kind": kind,
                        "payload": payload, "created_at": now_iso(),
                    })
                created = now_iso()
                EVENTS[thread_id].extend(batch)
                SEQUENCES[thread_id] = previous
                THREADS[thread_id]["last_event_at"] = created
                THREADS[thread_id]["updated_at"] = created
            return self.reply(200, {"appended": len(batch), "last_sequence": previous})
        if path.startswith("/deca/v1/threads/") and path.endswith("/runs"):
            if scope is not None:
                return self.reply(403, {"error": "Forbidden"})
            thread_id = path.split("/")[4]
            with LOCK:
                thread = THREADS.get(thread_id)
                if not thread:
                    return self.reply(404, {"error": "not found"})
                active = [r for r in RUNS.values() if r["thread_id"] == thread_id and r["state"] in ("created", "running", "waiting")]
                if active:
                    return self.reply(409, {"error": "another run is active in this thread", "code": "run_active", "active_run_id": active[0]["id"]})
                run_id = str(uuid.uuid4())
                run = {
                    "id": run_id, "thread_id": thread_id,
                    "machine": str((body or {}).get("machine") or ""),
                    "model": str((body or {}).get("model") or ""),
                    "state": "created", "started_at": now_iso(), "ended_at": "",
                }
                RUNS[run_id] = run
            return self.reply(201, {"run": run, "run_token": mint_run_token(thread_id), "run_expires_at": now_iso()})
        # No helper routes exist on the deployed API.
        return self.reply(404)

    def do_PATCH(self):
        owner, scope = self.identity()
        if owner is None:
            return self.reply(401, {"error": "Unauthorized"})
        path = urlparse(self.path).path
        if not path.startswith("/deca/v1/runs/") or path.count("/") != 4:
            return self.reply(404)
        run_id = path.split("/")[4]
        body = self.read_json()
        if not isinstance(body, dict):
            return self.reply(400, {"error": "JSON body required"})
        state = str(body.get("state") or "").strip().lower()
        if state not in RUN_STATES:
            return self.reply(400, {"error": "state must be one of: " + ", ".join(RUN_STATES)})
        with LOCK:
            run = RUNS.get(run_id)
            if not run:
                return self.reply(404, {"error": "not found"})
            if scope is not None and scope != run["thread_id"]:
                return self.reply(403, {"error": "Forbidden"})
            run["state"] = state
            if state in FINAL_RUN_STATES:
                if not run.get("ended_at"):
                    run["ended_at"] = now_iso()
            else:
                run["ended_at"] = ""
            updated = dict(run)
        return self.reply(200, {"run": updated})

    def do_OPTIONS(self):
        return self.reply(404)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=8973)
    args = parser.parse_args()
    server = ThreadingHTTPServer(("127.0.0.1", args.port), Handler)
    print(f"local account backend on http://127.0.0.1:{args.port}", flush=True)
    server.serve_forever()


if __name__ == "__main__":
    main()
