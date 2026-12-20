#!/usr/bin/env python3
"""Seed the local real GenlabsAPI with team data for the #105 proof."""
import json
import os
import sys
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
WORK = os.path.dirname(HERE)
API = "http://127.0.0.1:8000"
PROJECT = "github.com/genlabsai/star"
OUT = os.path.join(HERE, "seed.json")


def sid(name):
    return open(os.path.join(WORK, name + ".sid")).read().strip()


def call(method, path, session, body=None, expect=(200, 201)):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(API + path, data=data, method=method)
    req.add_header("Cookie", "sessionid=" + session)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=20) as resp:
            raw = resp.read()
            if resp.status not in expect:
                raise RuntimeError(f"{method} {path} -> {resp.status} {raw[:300]!r}")
            return json.loads(raw or b"{}")
    except urllib.error.HTTPError as exc:
        raw = exc.read()
        raise RuntimeError(f"{method} {path} -> {exc.code} {raw[:400]!r}")


def main():
    owner, member, other, direct = sid("owner"), sid("member"), sid("other"), sid("direct")
    # Team
    teams = call("GET", "/deca/v1/teams", owner).get("teams", [])
    team = next((t for t in teams if t.get("name") == "Acme"), None)
    if team is None:
        team = call("POST", "/deca/v1/teams", owner, {"name": "Acme"})["team"]
    team_id = team["id"]
    # Project link
    call("POST", f"/deca/v1/teams/{team_id}/projects", owner, {"project_key": PROJECT})
    # Invite member@local.test (one email)
    inv = call("POST", f"/deca/v1/teams/{team_id}/invites", owner,
               {"email": "member@local.test", "role": "member"})
    token = inv["token"]
    # Threads
    pub = call("POST", "/deca/v1/threads", owner,
               {"project_key": PROJECT, "source": "cloud", "title": "Shared login fix",
                "visibility": "public"})["thread"]
    priv = call("POST", "/deca/v1/threads", owner,
                {"project_key": PROJECT, "source": "cloud", "title": "Private notes",
                 "visibility": "private"})["thread"]
    # Seed one exchange in the public thread as the owner.
    now = int(time.time())
    call("POST", f"/deca/v1/threads/{pub['id']}/events", owner, {"events": [
        {"kind": "message", "sequence": 1, "payload": {
            "message_id": "seed-owner-1", "role": "user", "created_at": now - 60,
            "parts": [{"type": "text", "text": "The login form drops the session cookie on refresh."}]}},
        {"kind": "message", "sequence": 2, "payload": {
            "message_id": "seed-owner-2", "role": "assistant", "model": "deca-local", "provider": "local",
            "created_at": now - 50,
            "parts": [{"type": "text", "text": "I traced it to the cookie path in app/session.go. Ready for a fix."}]}},
    ]})
    # Directly add direct@local.test to the private thread only.
    call("PUT", f"/deca/v1/threads/{priv['id']}/members", owner,
         {"email": "direct@local.test", "role": "prompt"})
    data = {
        "team_id": team_id, "team_name": "Acme",
        "project_key": PROJECT,
        "invite_token": token,
        "invite_url": f"{API}/deca/v1/teams/invites/{token}/accept",
        "public_thread": pub["id"],
        "private_thread": priv["id"],
        "emails": ["owner@local.test", "member@local.test", "other@local.test", "direct@local.test"],
    }
    json.dump(data, open(OUT, "w"), indent=1)
    print(json.dumps(data, indent=1))


if __name__ == "__main__":
    main()
