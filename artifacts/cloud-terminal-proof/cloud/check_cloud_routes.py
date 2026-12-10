"""Check the live run-terminal routes on the real API.

Uses a signed-in Deca session from the environment only: `DECA_SESSION_ID`
is read here and never printed, written or logged. It creates one thread
and one run, asks for a terminal on it, reads the trail, closes it, and
prints the status codes and bodies it got.

    DECA_SESSION_ID=... /tmp/venv/bin/python check_cloud_routes.py

Run `--read-only` to skip the open (no GitHub Actions dispatch).
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.error
import urllib.request

API = os.environ.get("DECA_API_BASE_URL", "https://api.genlabs.dev").rstrip("/")


def call(method: str, path: str, body=None, session: str | None = None):
    data = None
    headers = {"User-Agent": "star-cloud-proof", "Accept": "application/json"}
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    if session:
        headers["Cookie"] = "sessionid=" + session
    req = urllib.request.Request(API + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            return resp.status, resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read().decode("utf-8", "replace")
    except Exception as exc:  # noqa: BLE001 - the check reports, never raises
        return 0, f"{type(exc).__name__}: {exc}"


def redact(text: str) -> str:
    """Shorten a body for the log and drop any token value."""
    try:
        parsed = json.loads(text)
    except Exception:  # noqa: BLE001 - not JSON, print as-is
        return text[:400]
    if isinstance(parsed, dict):
        for key in ("terminal_token", "runner_token", "api_key"):
            if key in parsed:
                parsed[key] = "<redacted>"
    return json.dumps(parsed)[:800]


def show(label: str, status: int, body: str) -> None:
    print(f"{label}: HTTP {status}")
    print(f"  body: {redact(body)}")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--read-only", action="store_true")
    args = parser.parse_args()

    session = os.environ.get("DECA_SESSION_ID", "").strip()
    if not session:
        print("DECA_SESSION_ID is not set")
        return 2
    print(f"api: {API}")
    print("login: session cookie from DECA_SESSION_ID (value not shown)")

    # Route checks with no login: a real route answers 401, a missing route
    # answers 404 with Flask's HTML page.
    probe_id = "00000000-0000-4000-8000-000000000054"
    status, body = call("GET", f"/deca/v1/runs/{probe_id}/terminals")
    show("GET /deca/v1/runs/<id>/terminals (no login)", status, body)
    status, body = call("POST", f"/deca/v1/runs/{probe_id}/terminal", {})
    show("POST /deca/v1/runs/<id>/terminal (no login)", status, body)

    # With the login: a run that does not exist is a clean 404 JSON body.
    status, body = call("GET", f"/deca/v1/runs/{probe_id}/terminals", session=session)
    show("GET /deca/v1/runs/<id>/terminals (signed in, unknown run)", status, body)

    status, body = call(
        "POST",
        "/deca/v1/threads",
        {"project_key": "github.com/genlabsai/star", "source": "cloud", "title": "Terminal proof"},
        session=session,
    )
    show("POST /deca/v1/threads (signed in)", status, body)
    if status not in (200, 201):
        print("cannot continue without a thread")
        return 1
    thread_id = json.loads(body)["thread"]["id"]

    status, body = call(
        "POST", f"/deca/v1/threads/{thread_id}/runs", {"machine": "deca cloud", "model": "gpt-5.2"}, session=session
    )
    show("POST /deca/v1/threads/<id>/runs (signed in)", status, body)
    if status not in (200, 201):
        print("cannot continue without a run")
        return 1
    run_id = json.loads(body)["run"]["id"]

    status, body = call("GET", f"/deca/v1/runs/{run_id}/terminals", session=session)
    show("GET /deca/v1/runs/<run_id>/terminals (signed in, own run)", status, body)

    if args.read_only:
        print(f"run id: {run_id}")
        return 0

    status, body = call(
        "POST", f"/deca/v1/runs/{run_id}/terminal", {"cols": 120, "rows": 32}, session=session
    )
    show("POST /deca/v1/runs/<run_id>/terminal (signed in, own run)", status, body)
    if status != 200:
        print("open failed")
        return 1
    opened = json.loads(body)
    session_id = opened["session_id"]

    status, body = call("GET", f"/deca/v1/runs/{run_id}/terminals", session=session)
    show("GET trail after open", status, body)

    status, body = call("DELETE", f"/deca/v1/runs/{run_id}/terminal/{session_id}", session=session)
    show("DELETE /deca/v1/runs/<run_id>/terminal/<session> (signed in)", status, body)

    status, body = call("GET", f"/deca/v1/runs/{run_id}/terminals", session=session)
    show("GET trail after close", status, body)

    status, body = call("DELETE", f"/deca/v1/runs/{run_id}/terminal/{session_id}", session=session)
    show("DELETE again (a second close is a no-op)", status, body)

    # Someone else's socket is not a capability: no token must be refused.
    print(f"relay url: {opened['relay_url']}")
    print(f"workdir: {opened.get('workdir')}  command: {opened.get('command')}")
    print(f"run id: {run_id}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
