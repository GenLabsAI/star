#!/usr/bin/env python3
"""Local stand-in for the GenLabsAPI hub/thread routes used by Star.

No production secrets. Serves the same route shapes the deployed backend
(GenLabsAPI ae9dd0c) exposes for cloud threads, and simulates one cloud
run: prompt -> waiting question -> answer -> model-tagged reply -> done.
"""
import json
import queue
import sys
import threading
import time
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

MODEL = "deca-2.6-mini"
PROVIDER = "Deca"
THREAD_ID = "thread-local-1"
PROJECT = "github.com/genlabsai/star"
USER = "local@test"

LOCK = threading.Condition()
SUBSCRIBERS = []
FRAMES = []
NEXT_ID = 1
SEQUENCE = 0
EVENTS = []
RUNS = []
THREAD = {}
STATE = "done"
PENDING = None
RUN_ID = "run-1"
ANSWERED = threading.Event()


def now():
    return datetime.now(timezone.utc).isoformat()


def init_state():
    global THREAD, EVENTS, RUNS, SEQUENCE, NEXT_ID
    THREAD = {
        "id": THREAD_ID, "project_key": PROJECT, "source": "cloud",
        "title": "Local cloud check", "state": "active",
        "created_at": now(), "updated_at": now(), "last_event_at": now(),
    }
    add_event("message", {
        "message_id": "seed-u", "role": "user", "parts": [{"type": "text", "text": "Ready?"}],
    })
    add_event("message", {
        "message_id": "seed-a", "role": "assistant", "model": MODEL, "provider": PROVIDER,
        "parts": [{"type": "text", "text": "Ready."}],
    })
    RUNS.append({"id": RUN_ID, "thread_id": THREAD_ID, "machine": "local-runner",
                 "model": MODEL, "state": "done", "started_at": now(), "ended_at": now()})


def add_event(kind, payload):
    global SEQUENCE
    SEQUENCE += 1
    ev = {"id": SEQUENCE, "thread_id": THREAD_ID, "sequence": SEQUENCE, "kind": kind,
          "payload": payload, "created_at": now()}
    EVENTS.append(ev)
    THREAD["last_event_at"] = now()
    THREAD["updated_at"] = now()
    return ev


def broadcast(event, data):
    global NEXT_ID
    with LOCK:
        fid = NEXT_ID
        NEXT_ID += 1
        FRAMES.append((fid, event, data))
        for q in list(SUBSCRIBERS):
            q.put((fid, event, data))
        LOCK.notify_all()


def state_payload():
    run = next((r for r in RUNS if r["id"] == RUN_ID), None)
    return {
        "thread_id": THREAD_ID,
        "run_id": RUN_ID,
        "state": STATE,
        "run_state": STATE,
        "live": STATE in ("running", "waiting"),
        "attached": STATE in ("running", "waiting"),
        "pending_question": PENDING,
        "queued_prompts": [],
        "thread": dict(THREAD),
        "role": "owner",
        "run": dict(run) if run else None,
    }


def question_payload():
    return {
        "thread_id": THREAD_ID,
        "run_id": RUN_ID,
        "state": STATE,
        "answered": PENDING is None,
        "pending_question": PENDING,
        "question": PENDING,
        "last_question": None,
    }


def frame_text(text):
    return {
        "jsonrpc": "2.0", "method": "session/update",
        "model": MODEL, "provider": PROVIDER,
        "params": {"sessionId": "s", "update": {
            "sessionUpdate": "agent_message_chunk",
            "content": {"type": "text", "text": text},
        }},
    }


def set_waiting_question():
    global PENDING
    PENDING = {
        "id": "q1", "question_id": "q1", "method": "ask",
        "text": "Approve local cloud check?",
        "options": [{"id": "yes", "label": "yes"}, {"id": "no", "label": "no"}],
    }


def run_cloud_turn(prompt):
    global STATE, PENDING, RUN_ID
    time.sleep(0.6)
    set_waiting_question()
    STATE = "waiting"
    for _ in range(3):
        broadcast("state", state_payload())
        time.sleep(0.5)
    ANSWERED.wait(timeout=60)
    PENDING = None
    STATE = "running"
    broadcast("state", state_payload())
    time.sleep(0.8)
    broadcast("acp", frame_text("Local reply: "))
    time.sleep(0.4)
    broadcast("acp", frame_text("the prompt reached the cloud thread."))
    time.sleep(1.0)
    add_event("message", {
        "message_id": "m-answer", "role": "assistant", "model": MODEL, "provider": PROVIDER,
        "parts": [{"type": "text", "text": "Local reply: the prompt reached the cloud thread."}],
    })
    STATE = "done"
    for r in RUNS:
        if r["id"] == RUN_ID:
            r["state"] = "done"
            r["ended_at"] = now()
    broadcast("state", state_payload())
    broadcast("end", {"thread_id": THREAD_ID, "state": "done"})


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        sys.stderr.write("local-backend: " + (fmt % args) + "\n")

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
        url = urlparse(self.path)
        path = url.path
        qs = parse_qs(url.query)
        if path == "/":
            return self.reply(200, {"status": "Healthy"})
        if path == "/deca/v1/threads":
            return self.reply(200, {"threads": [THREAD]})
        if path == "/deca/v1/runs":
            return self.reply(200, {"runs": RUNS})
        if path == "/deca/v1/teams":
            return self.reply(200, {"teams": []})
        if path.startswith("/deca/v1/threads/"):
            rest = path[len("/deca/v1/threads/"):]
            if rest == THREAD_ID:
                return self.reply(200, {
                    "thread": THREAD, "runs": RUNS, "events": EVENTS,
                    "last_sequence": SEQUENCE,
                })
            if rest == THREAD_ID + "/state":
                return self.reply(200, state_payload())
            if rest == THREAD_ID + "/question":
                return self.reply(200, question_payload())
            if rest == THREAD_ID + "/stream":
                return self.stream(qs)
        if path.startswith("/deca/v1/runs/"):
            rest = path[len("/deca/v1/runs/"):]
            if rest == RUN_ID:
                return self.reply(200, state_payload())
        return self.reply(404, {"error": "not found"})

    def stream(self, qs):
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.end_headers()
        q = queue.Queue()
        cursor = qs.get("cursor", [""])[0]
        with LOCK:
            for fid, event, data in FRAMES:
                if cursor and fid <= int(cursor):
                    continue
                q.put((fid, event, data))
            SUBSCRIBERS.append(q)
        try:
            while True:
                try:
                    fid, event, data = q.get(timeout=1.0)
                except queue.Empty:
                    self.wfile.write(b": ping\n\n")
                    self.wfile.flush()
                    continue
                msg = "id: %d\nevent: %s\ndata: %s\n\n" % (fid, event, json.dumps(data))
                self.wfile.write(msg.encode())
                self.wfile.flush()
                if event == "end":
                    return
        except (BrokenPipeError, ConnectionResetError):
            return
        finally:
            with LOCK:
                if q in SUBSCRIBERS:
                    SUBSCRIBERS.remove(q)

    def do_POST(self):
        if not self.authorised():
            return self.reply(401, {"error": "Unauthorized"})
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length) if length else b"{}"
        try:
            body = json.loads(raw or b"{}")
        except Exception:
            body = {}
        path = urlparse(self.path).path
        if path == "/v1/chat/completions":
            return self.reply(200, {"choices": [{"message": {"content": "local model"}}]})
        if path == "/deca/v1/threads/%s/prompt" % THREAD_ID:
            global RUN_ID, STATE, PENDING
            prompt = body.get("prompt", "")
            add_event("action", {"action": "prompt", "actor": {"user_id": USER}, "text": prompt})
            add_event("message", {"message_id": "m-user", "role": "user",
                                  "parts": [{"type": "text", "text": prompt}]})
            RUN_ID = "run-%d" % (len(RUNS) + 1)
            RUNS.append({"id": RUN_ID, "thread_id": THREAD_ID, "machine": "local-runner",
                         "model": MODEL, "state": "running", "started_at": now(), "ended_at": ""})
            STATE = "running"
            PENDING = None
            ANSWERED.clear()
            threading.Thread(target=run_cloud_turn, args=(prompt,), daemon=True).start()
            return self.reply(200, {
                "ok": True, "sent": True, "run_id": RUN_ID, "prompt_id": "p1",
                "state": STATE,
                "event": {"kind": "action", "payload": {
                    "action": "prompt", "actor": {"user_id": USER}}},
            })
        if path in ("/deca/v1/threads/%s/answer" % THREAD_ID,
                    "/deca/v1/runs/%s/answer" % RUN_ID) or path.endswith("/answer"):
            add_event("action", {"action": "answer", "actor": {"user_id": USER}})
            ANSWERED.set()
            return self.reply(200, {
                "ok": True, "delivered": True,
                "event": {"kind": "action", "payload": {
                    "action": "answer", "actor": {"user_id": USER}}},
            })
        if path.endswith("/cancel"):
            return self.reply(200, {"ok": True, "delivered": True})
        return self.reply(404, {"error": "not found"})


if __name__ == "__main__":
    init_state()
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8965
    srv = ThreadingHTTPServer(("127.0.0.1", port), Handler)
    print("local backend on http://127.0.0.1:%d" % port, flush=True)
    srv.serve_forever()
