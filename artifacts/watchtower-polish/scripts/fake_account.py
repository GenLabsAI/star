#!/usr/bin/env python3
"""Local stand-in for the GenLabsAPI account routes Watchtower reads.

Serves twelve old sessions (waiting, running, done, failed, stopped) so a
fresh open has many cards on one canvas. A control route adds one new
finished session after the first look, to prove only new activity is unread.
"""
import json
import sys
import threading
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse

LOCK = threading.Lock()
THREADS = []
RUNS = []
EVENTS = {}
SEQUENCE = 0
NEW_RUN_NUMBER = 0


def iso(value):
    if isinstance(value, timedelta):
        value = datetime.now(timezone.utc) + value
    return value.isoformat()


def add_event(thread_id, role, text):
    global SEQUENCE
    SEQUENCE += 1
    payload = {
        "message_id": "m-%d" % SEQUENCE,
        "role": role,
        "parts": [{"type": "text", "text": text}],
    }
    EVENTS.setdefault(thread_id, []).append({
        "id": SEQUENCE,
        "thread_id": thread_id,
        "sequence": SEQUENCE,
        "kind": "message",
        "payload": payload,
        "created_at": iso(timedelta(days=-1)),
    })


def add_session(thread_id, title, state, ended, machine, model, result, failure=""):
    started = ended - timedelta(minutes=8)
    thread = {
        "id": thread_id,
        "project_key": "github.com/genlabsai/star",
        "source": "cloud",
        "title": title,
        "state": "inactive" if state in ("done", "failed", "stopped") else "active",
        "created_at": iso(started),
        "updated_at": iso(ended),
        "last_event_at": iso(ended),
    }
    run = {
        "id": "run-" + thread_id,
        "thread_id": thread_id,
        "machine": machine,
        "model": model,
        "state": state,
        "started_at": iso(started),
        "ended_at": "" if state in ("running", "waiting") else iso(ended),
        "failure_reason": failure,
    }
    THREADS.append(thread)
    RUNS.append(run)
    add_event(thread_id, "user", "Work on " + title + " and report the result.")
    add_event(thread_id, "assistant", result)


def seed():
    day = 24 * 60
    week = 7 * day
    add_session("t-wait-cloud", "Release upload", "waiting", datetime.now(timezone.utc) - timedelta(minutes=2),
                "deca cloud", "deca-2.6-mini", "Waiting for your approval.")
    add_session("t-wait-remote", "Fix checkout retry", "waiting", datetime.now(timezone.utc) - timedelta(minutes=4),
                "y047lixs97", "deca-2.6-mini", "Need an answer before the next edit.")
    add_session("t-run-cloud", "Nightly build check", "running", datetime.now(timezone.utc) - timedelta(minutes=1),
                "deca cloud", "deca-2.6-mini", "Running the build checks.")
    add_session("t-run-remote", "Docs cleanup", "running", datetime.now(timezone.utc) - timedelta(minutes=3),
                "2a9e7br45r", "deca-2.6-mini", "Reading the docs tree.")
    done = [
        ("t-done-1", "Cloud proof", 14 * day, "deca-2.6-mini", "Checksums published."),
        ("t-done-2", "Pass 5 star clone", 13 * day, "deca-2.6-mini", "All recorder tests pass."),
        ("t-done-3", "Untitled Session", 9 * day, "deca-2.6-mini", "Copy updated and tests pass."),
        ("t-done-4", "watchtower live cancel", 7 * day, "Qwen/Qwen3.8-27B:cerebras", "Run cancelled and recorded."),
    ]
    for thread_id, title, age, model, result in done:
        add_session(thread_id, title, "done", datetime.now(timezone.utc) - timedelta(minutes=age),
                    "deca cloud", model, result)
    add_session("t-fail-1", "Migration retry", "failed", datetime.now(timezone.utc) - timedelta(minutes=10 * day),
                "deca cloud", "deca-2.6-mini", "The stage database refused the migration.", "Runner timed out")
    add_session("t-fail-2", "Deploy smoke test", "failed", datetime.now(timezone.utc) - timedelta(minutes=7 * day),
                "deca cloud", "deca-2.6-mini", "The deploy smoke test failed.", "Permission denied")
    add_session("t-stop-1", "Old triage", "stopped", datetime.now(timezone.utc) - timedelta(minutes=16 * day),
                "deca cloud", "deca-2.5-mini", "Stopped by the owner.")
    add_session("t-stop-2", "Stopped run", "stopped", datetime.now(timezone.utc) - timedelta(minutes=15 * day),
                "deca cloud", "deca-2.5-mini", "Stopped by the owner.")


def state_for(thread, run):
    return {
        "thread_id": thread["id"],
        "run_id": run["id"] if run else "",
        "state": run["state"] if run else "done",
        "run_state": run["state"] if run else "done",
        "live": bool(run and run["state"] in ("running", "waiting")),
        "attached": bool(run and run["state"] in ("running", "waiting")),
        "pending_question": None,
        "queued_prompts": [],
        "failure_reason": run.get("failure_reason", "") if run else "",
        "role": "owner",
        "thread": dict(thread),
        "run": dict(run) if run else None,
    }


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        sys.stderr.write("fake-account: " + (fmt % args) + "\n")

    def reply(self, status, payload):
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def authorised(self):
        return bool(self.headers.get("Authorization") or self.headers.get("Cookie"))

    def do_GET(self):
        if not self.authorised():
            return self.reply(401, {"error": "Unauthorized"})
        path = urlparse(self.path).path
        if path == "/":
            return self.reply(200, {"status": "Healthy"})
        if path == "/deca/v1/threads":
            with LOCK:
                return self.reply(200, {"threads": list(THREADS)})
        if path == "/deca/v1/runs":
            with LOCK:
                return self.reply(200, {"runs": list(RUNS)})
        if path == "/deca/v1/teams":
            return self.reply(200, {"teams": []})
        if path.startswith("/deca/v1/threads/"):
            rest = path[len("/deca/v1/threads/"):]
            parts = rest.split("/")
            thread_id = parts[0]
            with LOCK:
                thread = next((t for t in THREADS if t["id"] == thread_id), None)
                runs = [r for r in RUNS if r["thread_id"] == thread_id]
                events = list(EVENTS.get(thread_id, []))
            if not thread:
                return self.reply(404, {"error": "not found"})
            runs.sort(key=lambda r: r["started_at"], reverse=True)
            if len(parts) == 1:
                return self.reply(200, {
                    "thread": thread, "runs": runs, "events": events,
                    "last_sequence": len(events),
                })
            if parts[1] == "state":
                return self.reply(200, state_for(thread, runs[0] if runs else None))
            if parts[1] == "question":
                return self.reply(200, {
                    "thread_id": thread_id, "state": runs[0]["state"] if runs else "done",
                    "run_id": runs[0]["id"] if runs else "", "answered": True,
                    "pending_question": None, "question": None, "last_question": None,
                })
        return self.reply(404, {"error": "not found"})

    def do_POST(self):
        if not self.authorised():
            return self.reply(401, {"error": "Unauthorized"})
        path = urlparse(self.path).path
        if path == "/control/new-finished":
            global NEW_RUN_NUMBER
            with LOCK:
                NEW_RUN_NUMBER += 1
                ended = datetime.now(timezone.utc) - timedelta(seconds=1)
                add_session("t-new-%d" % NEW_RUN_NUMBER, "Fresh cloud proof", "done", ended,
                            "deca cloud", "deca-2.6-mini", "New run finished after the first look.")
            return self.reply(200, {"ok": True, "id": "t-new-%d" % NEW_RUN_NUMBER})
        return self.reply(404, {"error": "not found"})


if __name__ == "__main__":
    seed()
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8990
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
