#!/usr/bin/env python3
"""Live proof for thread share links (star#44) against api.genlabs.dev.

Creates a thread with the account key, appends a message that contains a
fake token and api_key, shares it, reads the public view as JSON and HTML,
exercises the comment and prompt roles, revokes the link, and proves the
old link is then 404. Prints a short summary and writes live.json.
"""

import json
import os
import sys
import urllib.error
import urllib.request

BASE = os.environ.get("DECA_BASE_URL", "https://api.genlabs.dev").rstrip("/")
KEY = os.environ.get("DECA_API_KEY", "").strip()
HERE = os.path.dirname(os.path.abspath(__file__))
PROJECT = "github.com/genlabsai/star"
FIXTURE_TOKEN = "ghp_1234567890abcdefghijklmnopqrstuvwx"
FIXTURE_KEY = "pk_live_fakefakefakefakefake"
FIXTURE_ENV = "sk-fakefakefakefakefakefakefake"


def request(method, path, body=None, auth=True, headers=None):
    data = json.dumps(body).encode("utf-8") if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if body is not None:
        req.add_header("Content-Type", "application/json")
    if auth and KEY:
        req.add_header("Authorization", "Bearer " + KEY)
    for name, value in (headers or {}).items():
        req.add_header(name, value)
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            raw = resp.read().decode("utf-8")
            return resp.status, raw, dict(resp.headers)
    except urllib.error.HTTPError as err:
        raw = err.read().decode("utf-8")
        return err.code, raw, dict(err.headers)


def as_json(raw):
    try:
        return json.loads(raw)
    except Exception:
        return None


def main():
    if not KEY:
        print("DECA_API_KEY is not set", file=sys.stderr)
        return 2

    status, raw, _ = request("POST", "/deca/v1/threads", {
        "project_key": PROJECT,
        "source": "local",
        "title": "Share link live proof (star#44)",
    })
    if status != 201:
        print("create thread failed", status, raw[:300])
        return 1
    thread = as_json(raw)["thread"]
    thread_id = thread["id"]

    status, raw, _ = request("POST", f"/deca/v1/threads/{thread_id}/events", {
        "events": [{
            "sequence": 1,
            "kind": "message",
            "payload": {
                "message_id": "share-proof-1",
                "role": "user",
                "api_key": FIXTURE_KEY,
                "env": {"DECA_API_KEY": FIXTURE_ENV},
                "parts": [{
                    "type": "text",
                    "text": "Please share this thread. token=" + FIXTURE_TOKEN,
                }],
            },
        }],
    })
    if status != 200:
        print("append failed", status, raw[:300])
        return 1

    status, raw, _ = request("PUT", f"/deca/v1/threads/{thread_id}/share", {"role": "view"})
    if status != 200:
        print("share failed", status, raw[:300])
        return 1
    share = as_json(raw)["share"]

    status, public_raw, _ = request("GET", f"/deca/v1/shared/threads/{share['token']}", auth=False)
    if status != 200:
        print("public read failed", status, public_raw[:300])
        return 1
    public_json = as_json(public_raw)
    public_text = json.dumps(public_json)
    with open(os.path.join(HERE, "live-public.json"), "w", encoding="utf-8") as fh:
        json.dump(public_json, fh, indent=2)
        fh.write("\n")
    for leak in (FIXTURE_TOKEN, FIXTURE_KEY, FIXTURE_ENV):
        if leak in public_text:
            print("secret leaked in public JSON:", leak[:8])
            return 1

    status, html_raw, html_headers = request(
        "GET", f"/deca/v1/shared/threads/{share['token']}",
        auth=False, headers={"Accept": "text/html"},
    )
    if status != 200 or "text/html" not in html_headers.get("Content-Type", ""):
        print("public html failed", status, html_headers)
        return 1
    if FIXTURE_TOKEN in html_raw:
        print("secret leaked in public HTML")
        return 1
    with open(os.path.join(HERE, "live.html"), "w", encoding="utf-8") as fh:
        fh.write(html_raw)

    status, raw, _ = request("PUT", f"/deca/v1/threads/{thread_id}/share", {"role": "comment"})
    comment_share = as_json(raw)["share"]
    status, raw, _ = request("POST", f"/deca/v1/shared/threads/{share['token']}/comments", {
        "text": "Looks good from the link.", "author": "Sam",
    }, auth=False)
    if status != 201:
        print("comment failed", status, raw[:300])
        return 1
    comment_event = as_json(raw)["event"]

    status, raw, _ = request("PUT", f"/deca/v1/threads/{thread_id}/share", {"role": "prompt"})
    prompt_share = as_json(raw)["share"]
    status, raw, _ = request("POST", f"/deca/v1/shared/threads/{share['token']}/prompts", {
        "text": "Please run the share tests next.", "author": "Alex",
    }, auth=False)
    if status != 201:
        print("prompt failed", status, raw[:300])
        return 1
    prompt_event = as_json(raw)["event"]

    status, raw, _ = request("GET", f"/deca/v1/shared/threads/{share['token']}", auth=False)
    after_writes = as_json(raw)
    seqs = [e["sequence"] for e in after_writes["events"]]
    if seqs != [1, 2, 3]:
        print("unexpected sequences", seqs)
        return 1

    status, raw, _ = request("DELETE", f"/deca/v1/threads/{thread_id}/share")
    revoked = as_json(raw).get("revoked")
    status_after, _, _ = request("GET", f"/deca/v1/shared/threads/{share['token']}", auth=False)
    if status_after != 404:
        print("old link still works after revoke:", status_after)
        return 1

    summary = {
        "thread_id": thread_id,
        "thread_title": thread["title"],
        "share_url": share["url"],
        "share_token": share["token"],
        "same_token_across_roles": share["token"] == comment_share["token"] == prompt_share["token"],
        "public_json_status": 200,
        "public_html_status": 200,
        "secrets_redacted": {
            "token": FIXTURE_TOKEN not in public_text,
            "api_key": FIXTURE_KEY not in public_text,
            "env": FIXTURE_ENV not in public_text,
        },
        "public_payload": public_json["events"][0]["payload"],
        "comment_event": {"sequence": comment_event["sequence"], "kind": comment_event["kind"],
                          "payload": comment_event["payload"]},
        "prompt_event": {"sequence": prompt_event["sequence"], "kind": prompt_event["kind"],
                         "payload": prompt_event["payload"]},
        "sequences_after_writes": seqs,
        "revoked": revoked,
        "old_link_after_revoke": status_after,
        "html_head": html_raw[:300],
    }
    with open(os.path.join(HERE, "live.json"), "w", encoding="utf-8") as fh:
        json.dump(summary, fh, indent=2)
        fh.write("\n")
    print(json.dumps(summary, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
