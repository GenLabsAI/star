#!/usr/bin/env python3
"""Local fake of the GenLabs team routes for issue #105 terminal proof.

This is NOT the live GenLabs API. It copies the routes listed in the #105
backend comments (teams, members, projects, threads, invites, accept) plus
the thread read/event routes Star already uses. It also serves a tiny
OpenAI-compatible model so a member prompt can complete locally.

Accounts are selected by the sessionid cookie / DECA_SESSION_ID:
  sid-owner   owner of team Acme, can make invite links
  sid-member  member of team Acme, can prompt
  sid-viewer  viewer of team Acme, can only read
  sid-join    not in a team until it accepts an invite link

Usage: python3 fake_api.py <port> <log-path>
"""

import json
import os
import sys
import time
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

LOG_PATH = None
PROJECT = "github.com/genlabsai/star"


def iso(minutes_ago=0.0):
    return (datetime.now(timezone.utc) - timedelta(minutes=minutes_ago)).isoformat()


def message_event(message_id, role, parts, model="", provider=""):
    return {
        "message_id": message_id,
        "role": role,
        "model": model,
        "provider": provider,
        "parts": parts,
    }


TEAMS = {
    "team-1": {
        "id": "team-1",
        "name": "Acme",
        "owner_id": "sid-owner",
        "owner_email": "owner@acme.test",
        "members": {
            "sid-owner": "owner",
            "sid-member": "member",
            "sid-viewer": "viewer",
        },
    },
    "team-2": {
        "id": "team-2",
        "name": "Beta",
        "owner_id": "sid-member",
        "owner_email": "member@acme.test",
        "members": {"sid-member": "owner"},
    },
}

PROJECTS = {
    "team-1": [{"team_id": "team-1", "project_key": "github.com/acme/app", "name": "App"}],
    "team-2": [{"team_id": "team-2", "project_key": "github.com/acme/website", "name": "Site"}],
}

THREADS = {
    "thread-team-1": {
        "id": "thread-team-1",
        "project_key": "github.com/acme/app",
        "source": "local",
        "title": "Shared fix",
        "state": "open",
        "team_id": "team-1",
        "created_at": iso(90),
        "updated_at": iso(4),
        "last_event_at": iso(4),
    },
    "thread-team-2": {
        "id": "thread-team-2",
        "project_key": "github.com/acme/app",
        "source": "local",
        "title": "Release checklist",
        "state": "open",
        "team_id": "team-1",
        "created_at": iso(120),
        "updated_at": iso(20),
        "last_event_at": iso(20),
    },
    "thread-beta-1": {
        "id": "thread-beta-1",
        "project_key": "github.com/acme/website",
        "source": "local",
        "title": "Docs update",
        "state": "open",
        "team_id": "team-2",
        "created_at": iso(150),
        "updated_at": iso(30),
        "last_event_at": iso(30),
    },
    "own-thread": {
        "id": "own-thread",
        "project_key": PROJECT,
        "source": "cloud",
        "title": "My own turn",
        "state": "active",
        "created_at": iso(45),
        "updated_at": iso(2),
        "last_event_at": iso(2),
    },
}

EVENTS = {
    "thread-team-1": [
        message_event(
            "team-1-msg-1",
            "user",
            [{"type": "text", "text": "The login form drops the session cookie on refresh."}],
        ),
        message_event(
            "team-1-msg-2",
            "assistant",
            [{"type": "text", "text": "I traced it to the cookie path. I will fix it in app/session.go."}],
            "deca-2.6-mini",
            "deca",
        ),
    ],
    "thread-team-2": [
        message_event(
            "team-2-msg-1",
            "user",
            [{"type": "text", "text": "Add the release checklist to docs."}],
        ),
    ],
    "thread-beta-1": [],
    "own-thread": [
        message_event("own-msg-1", "user", [{"type": "text", "text": "Run the cloud check."}]),
    ],
}

RUNS = [
    {
        "id": "own-run-1",
        "thread_id": "own-thread",
        "machine": "star-laptop",
        "model": "deca-2.6-mini",
        "state": "done",
        "started_at": iso(45),
        "ended_at": iso(2),
    }
]

INVITES = {}
NEXT_ID = {"inv": 0, "team": 2, "thread": 2}


def log(event):
    event["at"] = time.strftime("%H:%M:%S")
    with open(LOG_PATH, "a") as fh:
        fh.write(json.dumps(event) + "\n")


def team_role(team_id, sid):
    return TEAMS.get(team_id, {}).get("members", {}).get(sid, "")


def team_threads(team_id):
    return [t for t in THREADS.values() if t.get("team_id") == team_id]


def public_thread(thread):
    out = dict(thread)
    # The live API can include the caller's role on list rows; keep it.
    return out


def thread_role_for(thread_id, sid):
    thread = THREADS.get(thread_id)
    if not thread:
        return "", 404
    team_id = thread.get("team_id", "")
    if team_id:
        role = team_role(team_id, sid)
        if not role:
            return "", 403
        return role, 200
    if sid in ("sid-owner", "sid-member", "sid-viewer"):
        if thread_id == "own-thread" and sid != "sid-owner":
            # Make the own thread visible as the account's own work to all
            # signed-in test accounts, so Watchtower has a plain row too.
            return "", 200
        return "", 200
    return "", 403


def permissions_for(role):
    if role == "viewer":
        return ["read"]
    return ["read", "prompt", "answer", "cancel"]


def snapshot(thread_id, sid):
    thread = THREADS[thread_id]
    role, status = thread_role_for(thread_id, sid)
    if status == 403:
        return None, 403
    events = []
    for i, payload in enumerate(EVENTS.get(thread_id, [])):
        events.append(
            {
                "id": i + 1,
                "thread_id": thread_id,
                "sequence": i + 1,
                "kind": "message",
                "payload": payload,
                "created_at": thread.get("last_event_at", iso()),
            }
        )
    runs = [r for r in RUNS if r["thread_id"] == thread_id]
    body = {
        "thread": public_thread(thread),
        "runs": runs,
        "events": events,
        "last_sequence": len(events),
    }
    team_id = thread.get("team_id", "")
    if team_id:
        body["role"] = role
        body["permissions"] = permissions_for(role)
        body["team_id"] = team_id
        body["team_name"] = TEAMS[team_id]["name"]
    return body, 200


def decide_model(request):
    messages = request.get("messages", [])
    users = []
    for m in messages:
        if m.get("role") == "user":
            content = m.get("content")
            if isinstance(content, list):
                content = " ".join(p.get("text", "") for p in content if isinstance(p, dict))
            users.append(content or "")
    system = " ".join(
        m.get("content") if isinstance(m.get("content"), str) else ""
        for m in messages
        if m.get("role") == "system"
    )
    if "generate a short title" in system.lower():
        return "Shared fix"
    last = users[-1] if users else ""
    return "Member prompt received in the shared thread: " + last[:120]


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        pass

    def sid(self):
        cookie = self.headers.get("Cookie", "")
        for part in cookie.split(";"):
            part = part.strip()
            if part.startswith("sessionid="):
                return part.split("=", 1)[1]
        auth = self.headers.get("Authorization", "")
        if auth.startswith("Bearer "):
            return auth.split(" ", 1)[1]
        return ""

    def reply(self, status, payload):
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def read_body(self):
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length) if length else b"{}"
        try:
            return json.loads(raw or b"{}")
        except ValueError:
            return {}

    def do_GET(self):
        sid = self.sid()
        url = urlparse(self.path)
        path = url.path
        if path == "/v1/models":
            return self.reply(200, {"data": [{"id": "cloud-demo"}]})
        if not sid:
            return self.reply(401, {"error": "Unauthorized"})

        if path == "/deca/v1/teams":
            teams = []
            for team in TEAMS.values():
                role = team["members"].get(sid)
                if not role:
                    continue
                teams.append(
                    {
                        "id": team["id"],
                        "name": team["name"],
                        "role": role,
                        "owner_id": team["owner_id"],
                        "owner_email": team["owner_email"],
                        "member_count": len(team["members"]),
                    }
                )
            return self.reply(200, {"teams": teams})

        parts = path.strip("/").split("/")
        # /deca/v1/teams/<id>/projects
        if len(parts) == 5 and parts[:3] == ["deca", "v1", "teams"] and parts[4] == "projects":
            team_id = parts[3]
            if not team_role(team_id, sid):
                return self.reply(403, {"error": "Forbidden"})
            return self.reply(200, {"projects": PROJECTS.get(team_id, [])})

        # /deca/v1/teams/<id>/threads
        if len(parts) == 5 and parts[:3] == ["deca", "v1", "teams"] and parts[4] == "threads":
            team_id = parts[3]
            role = team_role(team_id, sid)
            if not role:
                return self.reply(403, {"error": "Forbidden"})
            items = []
            for thread in team_threads(team_id):
                item = public_thread(thread)
                item["role"] = role
                items.append(item)
            return self.reply(200, {"threads": items})

        if path == "/deca/v1/teams/team-1/members":
            if not team_role("team-1", sid):
                return self.reply(403, {"error": "Forbidden"})
            members = [
                {"account_id": k, "role": v}
                for k, v in TEAMS["team-1"]["members"].items()
            ]
            return self.reply(200, {"members": members})

        if path == "/deca/v1/threads":
            project = parse_qs(url.query).get("project_key", [""])[0]
            threads = []
            for t in THREADS.values():
                if t.get("team_id"):
                    continue
                if sid not in ("sid-owner", "sid-member", "sid-viewer"):
                    continue
                if project and t["project_key"] != project:
                    continue
                threads.append(public_thread(t))
            return self.reply(200, {"threads": threads})

        if path == "/deca/v1/runs":
            return self.reply(200, {"runs": RUNS})

        if len(parts) == 4 and parts[:3] == ["deca", "v1", "threads"]:
            thread_id = parts[3]
            body, status = snapshot(thread_id, sid)
            if status != 200:
                return self.reply(status, {"error": "Forbidden"})
            log({"kind": "read_thread", "sid": sid, "thread": thread_id, "role": body.get("role", "")})
            return self.reply(200, body)

        return self.reply(404, {"error": "not found"})

    def do_POST(self):
        sid = self.sid()
        url = urlparse(self.path)
        path = url.path
        body = self.read_body()

        if path.startswith("/v1/") or "chat/completions" in path or "responses" in path:
            text = decide_model(body)
            log({"kind": "model", "sid": sid, "path": path, "prompt": json.dumps(body.get("messages", []))[-300:]})
            delta = {"role": "assistant", "content": text}
            first = json.dumps({"choices": [{"delta": delta}]})
            last = json.dumps({"choices": [{"delta": {}, "finish_reason": "stop"}]})
            data = "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n" % (first, last)
            raw = data.encode()
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)
            return

        if not sid:
            return self.reply(401, {"error": "Unauthorized"})

        if path == "/deca/v1/teams":
            name = str(body.get("name", "")).strip()
            if not name:
                return self.reply(400, {"error": "name required"})
            NEXT_ID["team"] += 1
            team_id = "team-%d" % NEXT_ID["team"]
            TEAMS[team_id] = {
                "id": team_id,
                "name": name,
                "owner_id": sid,
                "owner_email": "owner@acme.test",
                "members": {sid: "owner"},
            }
            PROJECTS[team_id] = []
            log({"kind": "create_team", "sid": sid, "name": name})
            return self.reply(201, {"team": {"id": team_id, "name": name, "role": "owner"}})

        parts = path.strip("/").split("/")
        # POST /deca/v1/teams/<id>/invites
        if len(parts) == 5 and parts[:3] == ["deca", "v1", "teams"] and parts[4] == "invites":
            team_id = parts[3]
            role = str(body.get("role", "member")).lower()
            caller = team_role(team_id, sid)
            if caller not in ("owner", "admin"):
                return self.reply(403, {"error": "Forbidden"})
            if role not in ("member", "admin"):
                return self.reply(400, {"error": "bad role"})
            if role == "admin" and caller != "owner":
                return self.reply(403, {"error": "Forbidden"})
            NEXT_ID["inv"] += 1
            invite_id = "inv-%d" % NEXT_ID["inv"]
            token = "tok-%s" % invite_id
            INVITES[token] = {"id": invite_id, "team_id": team_id, "role": role, "used": False}
            log({"kind": "create_invite", "sid": sid, "team": team_id, "role": role, "token": token})
            return self.reply(
                201,
                {
                    "id": invite_id,
                    "team_id": team_id,
                    "role": role,
                    "token": token,
                    "accept_path": "/teams/invite/accept?token=" + token,
                },
            )

        # POST /deca/v1/teams/invites/<token>/accept
        if (
            len(parts) == 6
            and parts[:4] == ["deca", "v1", "teams", "invites"]
            and parts[5] == "accept"
        ):
            token = parts[4]
            invite = INVITES.get(token)
            if not invite or invite["used"] or invite["team_id"] not in TEAMS:
                return self.reply(403, {"error": "invite not valid"})
            team = TEAMS[invite["team_id"]]
            if sid in team["members"]:
                return self.reply(
                    200,
                    {"team": {"id": team["id"], "name": team["name"]}, "role": team["members"][sid]},
                )
            team["members"][sid] = invite["role"]
            invite["used"] = True
            log({"kind": "accept_invite", "sid": sid, "token": token, "team": team["id"], "role": invite["role"]})
            return self.reply(
                200, {"team": {"id": team["id"], "name": team["name"]}, "role": invite["role"]}
            )

        # POST /deca/v1/threads/<id>/events
        if len(parts) == 5 and parts[:3] == ["deca", "v1", "threads"] and parts[4] == "events":
            thread_id = parts[3]
            role, status = thread_role_for(thread_id, sid)
            if status == 403 or (role == "viewer") or thread_id == "thread-team-1" and sid == "sid-viewer":
                return self.reply(403, {"error": "Forbidden"})
            events = body.get("events", [])
            stored = EVENTS.setdefault(thread_id, [])
            for event in events:
                stored.append(event.get("payload", {}))
            log({"kind": "append_events", "sid": sid, "thread": thread_id, "events": len(events)})
            return self.reply(200, {"appended": len(events), "last_sequence": len(stored)})

        # POST /deca/v1/threads/<id>/runs
        if len(parts) == 5 and parts[:3] == ["deca", "v1", "threads"] and parts[4] == "runs":
            thread_id = parts[3]
            NEXT_ID["thread"] += 1
            run_id = "run-%d" % NEXT_ID["thread"]
            run = {
                "id": run_id,
                "thread_id": thread_id,
                "machine": "star-laptop",
                "model": body.get("model", "cloud-demo"),
                "state": "created",
                "started_at": iso(),
                "ended_at": "",
            }
            RUNS.append(run)
            log({"kind": "create_run", "sid": sid, "thread": thread_id, "run": run_id})
            return self.reply(201, {"run": run, "run_token": "deca_run_fake", "run_expires_at": iso(-10)})

        # POST /deca/v1/threads
        if path == "/deca/v1/threads":
            NEXT_ID["thread"] += 1
            thread_id = "thread-%d" % NEXT_ID["thread"]
            thread = {
                "id": thread_id,
                "project_key": body.get("project_key", PROJECT),
                "source": body.get("source", "local"),
                "title": body.get("title", ""),
                "state": "open",
                "created_at": iso(),
                "updated_at": iso(),
                "last_event_at": iso(),
            }
            THREADS[thread_id] = thread
            return self.reply(201, {"thread": thread})

        return self.reply(404, {"error": "not found"})

    def do_PATCH(self):
        sid = self.sid()
        path = urlparse(self.path).path
        body = self.read_body()
        parts = path.strip("/").split("/")
        if len(parts) == 4 and parts[:3] == ["deca", "v1", "runs"]:
            run_id = parts[3]
            for run in RUNS:
                if run["id"] == run_id:
                    run.update({k: v for k, v in body.items() if k in ("state",)})
                    log({"kind": "patch_run", "sid": sid, "run": run_id, "state": run["state"]})
                    return self.reply(200, {"run": run})
            return self.reply(404, {"error": "not found"})
        return self.reply(404, {"error": "not found"})

    def do_DELETE(self):
        sid = self.sid()
        path = urlparse(self.path).path
        parts = path.strip("/").split("/")
        if len(parts) == 6 and parts[:3] == ["deca", "v1", "teams"] and parts[4] == "invites":
            team_id = parts[3]
            invite_id = parts[5]
            if team_role(team_id, sid) not in ("owner", "admin"):
                return self.reply(403, {"error": "Forbidden"})
            for token, invite in list(INVITES.items()):
                if invite["id"] == invite_id:
                    invite["used"] = True
            return self.reply(200, {"ok": True})
        return self.reply(404, {"error": "not found"})


def main():
    global LOG_PATH
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8961
    LOG_PATH = sys.argv[2] if len(sys.argv) > 2 else "/tmp/teams-fake-api.log"
    open(LOG_PATH, "w").close()
    server = ThreadingHTTPServer(("127.0.0.1", port), Handler)
    print("fake team API on http://127.0.0.1:%d" % port, flush=True)
    server.serve_forever()


if __name__ == "__main__":
    main()
