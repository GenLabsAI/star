#!/usr/bin/env python3
"""A stand-in for the deployed account routes (GenLabsAI/star#42 proof).

This is NOT the GenLabs API and NOT a cloud run. It serves the same thread
and run routes that are live on api.genlabs.dev (deploy report, #52,
2026-12-09) with one finished cloud turn and one running cloud turn, so the
real Star binary can be driven through the reopen flow:

  /cloud work   -> the account's cloud runs, with state and last activity
  enter         -> the finished turn, rebuilt from its event log

Auth is the same sessionid cookie the real API accepts.
"""

import json
import sys
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

SESSION = "sid-test"
PROJECT = "github.com/genlabsai/star"


def iso(minutes_ago: float) -> str:
    return (datetime.now(timezone.utc) - timedelta(minutes=minutes_ago)).isoformat()


def message_event(message_id, role, parts, model="", provider=""):
    return {
        "message_id": message_id,
        "role": role,
        "model": model,
        "provider": provider,
        "parts": parts,
    }


def build_data():
    finished_thread = {
        "id": "thread-cloud-1",
        "project_key": PROJECT,
        "source": "cloud",
        "title": "Set up the demo site",
        "state": "active",
        "created_at": iso(40),
        "updated_at": iso(2),
        "last_event_at": iso(2),
    }
    running_thread = {
        "id": "thread-cloud-2",
        "project_key": PROJECT,
        "source": "cloud",
        "title": "Run the full test suite",
        "state": "active",
        "created_at": iso(6),
        "updated_at": iso(0.4),
        "last_event_at": iso(0.4),
    }
    local_thread = {
        "id": "thread-local-1",
        "project_key": PROJECT,
        "source": "local",
        "title": "Local work on this laptop",
        "state": "active",
        "created_at": iso(90),
        "updated_at": iso(80),
        "last_event_at": iso(80),
    }
    finished_events = [
        message_event("cloud-1", "user", [{"type": "text", "text": "Set up the demo site and run the build."}]),
        message_event(
            "cloud-2",
            "assistant",
            [
                {"type": "text", "text": "I will check the tree and run the build."},
                {"type": "tool_call", "id": "call-1", "name": "bash", "input": '{"command":"go build ./..."}'},
            ],
            "deca-2.6-mini",
            "deca",
        ),
        message_event(
            "cloud-3",
            "tool",
            [
                {
                    "type": "tool_result",
                    "tool_call_id": "call-1",
                    "name": "bash",
                    "content": "ok  github.com/genlabsai/star",
                    "is_error": False,
                }
            ],
        ),
        message_event(
            "cloud-4",
            "assistant",
            [{"type": "text", "text": "The build passed on the cloud machine. No local files changed."}],
            "deca-2.6-mini",
            "deca",
        ),
    ]
    running_events = [
        message_event("cloud-5", "user", [{"type": "text", "text": "Run the full test suite on the cloud."}]),
        message_event(
            "cloud-6",
            "assistant",
            [
                {"type": "text", "text": "Running the suite now."},
                {"type": "tool_call", "id": "call-2", "name": "bash", "input": '{"command":"go test ./..."}'},
            ],
            "deca-2.6-mini",
            "deca",
        ),
    ]
    threads = [finished_thread, running_thread, local_thread]
    events = {"thread-cloud-1": finished_events, "thread-cloud-2": running_events, "thread-local-1": []}
    runs = [
        {
            "id": "run-cloud-1",
            "thread_id": "thread-cloud-1",
            "machine": "star-laptop",
            "model": "deca-2.6-mini",
            "state": "done",
            "started_at": iso(40),
            "ended_at": iso(2),
        },
        {
            "id": "run-cloud-2",
            "thread_id": "thread-cloud-2",
            "machine": "star-laptop",
            "model": "deca-2.6-mini",
            "state": "running",
            "started_at": iso(6),
            "ended_at": "",
        },
        {
            "id": "run-local-1",
            "thread_id": "thread-local-1",
            "machine": "star-laptop",
            "model": "deca-2.6-mini",
            "state": "done",
            "started_at": iso(90),
            "ended_at": iso(80),
        },
    ]
    return {"threads": threads, "events": events, "runs": runs}


DATA = build_data()


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        sys.stderr.write("standin: " + (fmt % args) + "\n")

    def authorised(self) -> bool:
        cookie = self.headers.get("Cookie", "")
        return ("sessionid=" + SESSION) in cookie

    def reply(self, status, payload):
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if not self.authorised():
            return self.reply(401, {"error": "Unauthorized"})
        url = urlparse(self.path)
        path = url.path
        if path == "/deca/v1/threads":
            project = parse_qs(url.query).get("project_key", [""])[0]
            threads = [t for t in DATA["threads"] if not project or t["project_key"] == project]
            return self.reply(200, {"threads": threads})
        if path == "/deca/v1/runs":
            state = parse_qs(url.query).get("state", [""])[0]
            runs = [r for r in DATA["runs"] if not state or r["state"] == state]
            return self.reply(200, {"runs": runs})
        if path.startswith("/deca/v1/threads/"):
            thread_id = path[len("/deca/v1/threads/") :]
            if "/" in thread_id:
                return self.reply(404, {"error": "not found"})
            thread = next((t for t in DATA["threads"] if t["id"] == thread_id), None)
            if thread is None:
                return self.reply(404, {"error": "not found"})
            events = [
                {
                    "id": i + 1,
                    "thread_id": thread_id,
                    "sequence": i + 1,
                    "kind": "message",
                    "payload": payload,
                    "created_at": thread["last_event_at"],
                }
                for i, payload in enumerate(DATA["events"].get(thread_id, []))
            ]
            runs = [r for r in DATA["runs"] if r["thread_id"] == thread_id]
            return self.reply(
                200,
                {
                    "thread": thread,
                    "runs": runs,
                    "events": events,
                    "last_sequence": len(events),
                },
            )
        return self.reply(404, {"error": "not found"})

    def do_POST(self):
        if not self.authorised():
            return self.reply(401, {"error": "Unauthorized"})
        length = int(self.headers.get("Content-Length", "0"))
        self.rfile.read(length)
        if self.path == "/v1/chat/completions":
            return self.reply(200, {"choices": [{"message": {"content": "stand-in"}}]})
        return self.reply(404, {"error": "not found"})


def main():
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8952
    server = ThreadingHTTPServer(("127.0.0.1", port), Handler)
    print("stand-in account API on http://127.0.0.1:%d" % port, flush=True)
    server.serve_forever()


if __name__ == "__main__":
    main()
