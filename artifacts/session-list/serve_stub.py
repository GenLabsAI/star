#!/usr/bin/env python3
"""Tiny account API stub for the team half of the session-list proof.

The live test account has no teams (GET /deca/v1/teams is empty), so this
stub serves the same routes the Go client reads: /deca/v1/threads,
/deca/v1/teams, /deca/v1/teams/{id}/threads, /deca/v1/teams/{id}/projects and
/deca/v1/threads/{id}. It returns one account cloud thread, one account local
thread (must not appear in the list), and a team with a public cloud thread, a
public local thread and an owner-private thread.

Usage: serve_stub.py [port]
"""

import json
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 8877

CLOUD = {
    "id": "stub-cloud-1",
    "project_key": "github.com/genlabsai/star",
    "source": "cloud",
    "title": "Cloud from stub",
    "state": "active",
    "created_at": "2026-12-26T09:50:00+00:00",
    "updated_at": "2026-12-26T10:00:00+00:00",
    "last_event_at": "2026-12-26T10:00:00+00:00",
    "visibility": "public",
}
ACCOUNT_LOCAL = {
    "id": "stub-account-local",
    "project_key": "github.com/genlabsai/star",
    "source": "local",
    "title": "Local on another machine",
    "state": "active",
    "created_at": "2026-12-26T08:50:00+00:00",
    "updated_at": "2026-12-26T09:00:00+00:00",
    "last_event_at": "2026-12-26T09:00:00+00:00",
    "visibility": "public",
}
TEAM_CLOUD = {
    "id": "stub-team-cloud",
    "project_key": "github.com/genlabsai/star",
    "source": "cloud",
    "title": "Team cloud plan",
    "state": "active",
    "created_at": "2026-12-26T10:50:00+00:00",
    "updated_at": "2026-12-26T11:00:00+00:00",
    "last_event_at": "2026-12-26T11:00:00+00:00",
    "visibility": "public",
    "team_id": "team-alpha",
}
TEAM_LOCAL = {
    "id": "stub-team-local",
    "project_key": "github.com/genlabsai/star",
    "source": "local",
    "title": "Team local run",
    "state": "active",
    "created_at": "2026-12-26T07:50:00+00:00",
    "updated_at": "2026-12-26T08:00:00+00:00",
    "last_event_at": "2026-12-26T08:00:00+00:00",
    "visibility": "public",
    "team_id": "team-alpha",
}
TEAM_PRIVATE = {
    "id": "stub-team-private",
    "project_key": "github.com/genlabsai/star",
    "source": "cloud",
    "title": "Private team note",
    "state": "active",
    "created_at": "2026-12-26T06:50:00+00:00",
    "updated_at": "2026-12-26T07:00:00+00:00",
    "last_event_at": "2026-12-26T07:00:00+00:00",
    "visibility": "private",
    "team_id": "team-alpha",
}

THREADS = {t["id"]: t for t in (CLOUD, ACCOUNT_LOCAL, TEAM_CLOUD, TEAM_LOCAL, TEAM_PRIVATE)}
TEAM_IDS = {"stub-team-cloud", "stub-team-local", "stub-team-private"}


def snapshot(thread_id):
    thread = THREADS[thread_id]
    team = thread_id in TEAM_IDS
    if thread_id == "stub-team-local":
        permissions = ["read"]
    elif team:
        permissions = ["read", "prompt", "answer", "cancel"]
    else:
        permissions = ["read", "prompt"]
    text = {
        "stub-cloud-1": "Cloud from stub says hello.",
        "stub-team-cloud": "Team cloud plan says hello.",
        "stub-team-local": "Team local run says hello.",
        "stub-team-private": "Private team note says hello.",
    }.get(thread_id, "Hello from the stub.")
    body = {
        "thread": thread,
        "runs": [],
        "events": [
            {
                "id": 1,
                "thread_id": thread_id,
                "sequence": 1,
                "kind": "message",
                "created_at": "2026-12-26T11:00:00+00:00",
                "payload": {
                    "message_id": "m-" + thread_id,
                    "role": "assistant",
                    "model": "deca-2.6-mini",
                    "provider": "deca",
                    "created_at": 1798290000,
                    "parts": [{"type": "text", "text": text}],
                },
            }
        ],
        "last_sequence": 1,
        "role": "member" if team else "owner",
        "permissions": permissions,
        "team_id": "team-alpha" if team else "",
        "team_name": "Alpha" if team else "",
    }
    return body


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        sys.stderr.write("stub %s\n" % (fmt % args))

    def send_json(self, payload, status=200):
        data = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        path = self.path.split("?", 1)[0]
        if path == "/deca/v1/threads":
            return self.send_json({"threads": [CLOUD, ACCOUNT_LOCAL]})
        if path == "/deca/v1/teams":
            return self.send_json({"teams": [{"id": "team-alpha", "name": "Alpha", "role": "member"}]})
        if path == "/deca/v1/teams/team-alpha/threads":
            return self.send_json({"threads": [TEAM_CLOUD, TEAM_LOCAL, TEAM_PRIVATE]})
        if path == "/deca/v1/teams/team-alpha/projects":
            return self.send_json({"projects": []})
        if path.startswith("/deca/v1/threads/") and path.count("/") == 4:
            thread_id = path.rsplit("/", 1)[1]
            if thread_id in THREADS:
                return self.send_json(snapshot(thread_id))
            return self.send_json({"error": "not found"}, status=404)
        return self.send_json({"error": "not found"}, status=404)


if __name__ == "__main__":
    print(f"stub account API on 127.0.0.1:{PORT}", flush=True)
    ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
