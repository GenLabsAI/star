"""Local stand-in for the GenlabsAPI run-terminal relay (star#54).

This is NOT the cloud. It speaks the same websocket protocol the real
relay uses so the Star client and the TUI viewer can be exercised against
a real PTY without a GitHub Actions runner:

    byte 0      0x00  PTY data
    byte 0      0x01  resize  -> !HH cols, rows
    byte 0      0x02  exit    -> one exit-code byte
    byte 0      0x03  ping

Routes:

    POST   /deca/v1/runs/<run_id>/terminal
    DELETE /deca/v1/runs/<run_id>/terminal/<session_id>
    GET    /deca/v1/runs/<run_id>/terminals
    WS     /terminal/browser/<session_id>?token=<terminal_token>
    WS     /terminal/runner/<session_id>

The API side is deliberately small: one seeded run owned by one user, a
short-lived token bound to exactly one session, and a bounded scrollback
that is replayed to a browser that reconnects. The runner is never closed
because the browser left, which is the disconnect-survival rule in the
issue.

Run:
    /tmp/venv/bin/python local_run_terminal_relay.py [--port 8944]
"""

from __future__ import annotations

import argparse
import asyncio
import hmac
import json
import os
import secrets
import subprocess
import sys
import time
import uuid
from datetime import datetime, timezone

from aiohttp import WSMsgType, web

MSG_DATA = 0x00
MSG_RESIZE = 0x01
MSG_EXIT = 0x02
MSG_PING = 0x03

# The one account and run this proof knows. The workdir is created by the
# driver; the runner starts the shell there.
RUN_ID = "run-local-54"
OWNER = "proof@example.com"
SESSION_COOKIE = "test-session-id"
USER_KEY = "user-secret"

SCROLLBACK_LIMIT = 256 * 1024

# The local equivalent of the API dispatching a runner workflow: start the
# real PTY runner as soon as a terminal session is created. The TUI proof
# turns this on; the transport check starts its own runner instead.
AUTO_RUNNER = False
RUNNER_SCRIPT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "local_pty_runner.py")

# session_id -> state
sessions: dict[str, dict] = {}
# run_id -> {"owner", "workdir", "machine", "model"}
runs: dict[str, dict] = {
    RUN_ID: {
        "owner": OWNER,
        "workdir": os.environ.get("PROOF_WORKDIR", "/tmp/star-cloud-54/workspace"),
        "machine": "local-pty-runner",
        "model": "cloud-demo",
    }
}
trail: list[dict] = []
# thread_id -> thread row
threads: dict[str, dict] = {}
lock = asyncio.Lock()


def _authenticated(request: web.Request) -> bool:
    """Mirror the real API: sessionid cookie or Bearer API key."""
    if request.cookies.get("sessionid") == SESSION_COOKIE:
        return True
    auth = request.headers.get("Authorization", "")
    return auth == f"Bearer {USER_KEY}"


def _unauthorized() -> web.Response:
    return web.json_response({"error": "Not authenticated"}, status=401)


def _run_for_user(run_id: str) -> dict | None:
    run = runs.get(run_id)
    if run is None or run["owner"] != OWNER:
        return None
    return run


def _now_iso() -> str:
    return datetime.now(timezone.utc).isoformat()


async def _json_body(request: web.Request) -> dict:
    try:
        body = await request.json()
    except Exception:
        return {}
    return body if isinstance(body, dict) else {}


async def create_thread(request: web.Request) -> web.Response:
    """Thread record, so the Star client can create a run before a terminal."""
    if not _authenticated(request):
        return _unauthorized()
    body = await _json_body(request)
    project_key = str(body.get("project_key") or "").strip()
    if not project_key:
        # A local proof tree has no GitHub remote; keep the record valid.
        project_key = "github.com/local/proof"
    thread_id = str(uuid.uuid4())
    thread = {
        "id": thread_id,
        "owner_id": OWNER,
        "project_key": project_key,
        "source": body.get("source") or "cloud",
        "title": body.get("title") or "",
        "state": "active",
        "created_at": _now_iso(),
        "updated_at": _now_iso(),
        "last_event_at": _now_iso(),
    }
    async with lock:
        threads[thread_id] = thread
    return web.json_response({"thread": thread}, status=201)


async def list_threads(request: web.Request) -> web.Response:
    if not _authenticated(request):
        return _unauthorized()
    async with lock:
        rows = list(threads.values())
    return web.json_response({"threads": rows})


async def get_thread(request: web.Request) -> web.Response:
    if not _authenticated(request):
        return _unauthorized()
    thread_id = request.match_info["thread_id"]
    async with lock:
        thread = threads.get(thread_id)
        rows = [run for run in runs.values() if run["thread_id"] == thread_id]
    if thread is None:
        return web.json_response({"error": "not found"}, status=404)
    return web.json_response(
        {
            "thread": thread,
            "runs": [
                {k: run[k] for k in ("id", "thread_id", "machine", "model", "state", "started_at", "ended_at")}
                for run in rows
            ],
            "events": [],
            "last_sequence": 0,
        }
    )


async def create_run(request: web.Request) -> web.Response:
    """A run inside a thread, with the short-lived run token the API mints."""
    if not _authenticated(request):
        return _unauthorized()
    thread_id = request.match_info["thread_id"]
    async with lock:
        thread = threads.get(thread_id)
    if thread is None:
        return web.json_response({"error": "not found"}, status=404)
    body = await _json_body(request)
    run_id = str(uuid.uuid4())
    run = {
        "id": run_id,
        "thread_id": thread_id,
        "owner": OWNER,
        "machine": body.get("machine") or "local-pty-runner",
        "model": body.get("model") or "cloud-demo",
        "state": "created",
        "started_at": _now_iso(),
        "ended_at": None,
        "workdir": runs[RUN_ID]["workdir"],
    }
    async with lock:
        runs[run_id] = run
    return web.json_response(
        {
            "run": {
                k: run[k]
                for k in (
                    "id",
                    "thread_id",
                    "machine",
                    "model",
                    "state",
                    "started_at",
                    "ended_at",
                )
            },
            "run_token": "deca_run_local_" + secrets.token_urlsafe(16),
            "run_expires_at": _now_iso(),
        },
        status=201,
    )


async def list_runs(request: web.Request) -> web.Response:
    if not _authenticated(request):
        return _unauthorized()
    async with lock:
        rows = [
            {k: run[k] for k in ("id", "thread_id", "machine", "model", "state", "started_at", "ended_at")}
            for run in runs.values()
            if run["owner"] == OWNER
        ]
    return web.json_response({"runs": rows})


async def patch_run(request: web.Request) -> web.Response:
    if not _authenticated(request):
        return _unauthorized()
    run_id = request.match_info["run_id"]
    run = _run_for_user(run_id)
    if run is None:
        return web.json_response({"error": "not found"}, status=404)
    body = await _json_body(request)
    state = str(body.get("state") or "").strip().lower()
    if state:
        run["state"] = state
        if state in ("done", "failed", "stopped"):
            run["ended_at"] = _now_iso()
    return web.json_response(
        {
            "run": {
                k: run[k]
                for k in ("id", "thread_id", "machine", "model", "state", "started_at", "ended_at")
            }
        }
    )


async def create_terminal(request: web.Request) -> web.Response:
    """Open a terminal on one run the caller owns.

    The body may carry cols/rows; they are only a hint. The real viewer
    sends a resize frame once its pane is laid out.
    """
    if not _authenticated(request):
        return _unauthorized()
    run_id = request.match_info["run_id"]
    run = _run_for_user(run_id)
    if run is None:
        # 404 rather than 403: do not confirm that someone else's run exists.
        return web.json_response({"error": "not found"}, status=404)

    body = await _json_body(request)
    session_id = str(uuid.uuid4())
    token = "deca_term_" + secrets.token_urlsafe(24)
    origin = f"{request.scheme}://{request.host}"
    async with lock:
        sessions[session_id] = {
            "run_id": run_id,
            "owner": OWNER,
            "token": token,
            "browser": None,
            "runner": None,
            "scrollback": bytearray(),
            "opened_at": time.time(),
            "closed_at": None,
            "exit_code": None,
            "send_lock": asyncio.Lock(),
        }
        trail.append(
            {
                "session_id": session_id,
                "run_id": run_id,
                "event": "open",
                "user": OWNER,
                "at": time.time(),
                "cols": body.get("cols"),
                "rows": body.get("rows"),
            }
        )
    if AUTO_RUNNER:
        runner_url = f"{origin.replace('http', 'ws', 1)}/terminal/runner/{session_id}"
        subprocess.Popen(
            [
                sys.executable,
                RUNNER_SCRIPT,
                "--relay-url",
                runner_url,
                "--workdir",
                run["workdir"],
            ],
            cwd=os.path.dirname(RUNNER_SCRIPT),
        )
        print(f"relay: dispatched local runner for {session_id}", flush=True)

    ws_origin = origin.replace("http", "ws", 1)
    return web.json_response(
        {
            "session_id": session_id,
            "run_id": run_id,
            "relay_url": f"{ws_origin}/terminal/browser/{session_id}",
            "terminal_token": token,
            "expires_at": _now_iso(),
            "expires_unix": time.time() + 600,
            "workdir": run["workdir"],
            "command": body.get("command") or "bash -l",
            "machine": run["machine"],
            "model": run["model"],
        }
    )


async def close_terminal(request: web.Request) -> web.Response:
    """Close one session and record the close on the run."""
    if not _authenticated(request):
        return _unauthorized()
    run_id = request.match_info["run_id"]
    session_id = request.match_info["session_id"]
    async with lock:
        sess = sessions.get(session_id)
        if sess is None or sess["run_id"] != run_id:
            return web.json_response({"error": "not found"}, status=404)
        sess["closed_at"] = time.time()
        trail.append(
            {
                "session_id": session_id,
                "run_id": run_id,
                "event": "close",
                "user": OWNER,
                "at": sess["closed_at"],
                "reason": "user_closed",
            }
        )
        for side in ("browser", "runner"):
            ws = sess.get(side)
            if ws is not None and not ws.closed:
                try:
                    await ws.close(code=1000, message=b"closed")
                except Exception:
                    pass
    return web.json_response({"status": "closed", "session_id": session_id})


async def list_terminals(request: web.Request) -> web.Response:
    """The open/close trail for one run."""
    if not _authenticated(request):
        return _unauthorized()
    run_id = request.match_info["run_id"]
    if _run_for_user(run_id) is None:
        return web.json_response({"error": "not found"}, status=404)
    async with lock:
        rows = [dict(item) for item in trail if item["run_id"] == run_id]
    return web.json_response({"run_id": run_id, "terminals": rows})


async def _send(sess: dict, ws, payload: bytes) -> None:
    if ws is None or ws.closed:
        return
    async with sess["send_lock"]:
        try:
            await ws.send_bytes(payload)
        except Exception:
            pass


async def _browser_ws(request: web.Request) -> web.WebSocketResponse:
    """Viewer side. The token must name this session; nothing else is accepted."""
    session_id = request.match_info["session_id"]
    token = request.query.get("token", "")
    async with lock:
        sess = sessions.get(session_id)
    ws = web.WebSocketResponse(max_msg_size=4 * 1024 * 1024, heartbeat=20)
    await ws.prepare(request)
    if sess is None:
        await ws.close(code=1008, message=b"Session not found")
        return ws
    if not token or not hmac.compare_digest(token, sess["token"]):
        await ws.close(code=1008, message=b"auth_failed")
        return ws
    if sess["closed_at"] is not None:
        await ws.close(code=1008, message=b"session_closed")
        return ws

    async with lock:
        sess["browser"] = ws
        replay = bytes(sess["scrollback"])
    print(f"relay: browser attached {session_id} (replay {len(replay)}b)", flush=True)
    if replay:
        await _send(sess, ws, bytes([MSG_DATA]) + replay)

    try:
        async for msg in ws:
            if msg.type in (WSMsgType.CLOSE, WSMsgType.CLOSED, WSMsgType.ERROR):
                break
            if msg.type != WSMsgType.BINARY or not msg.data:
                continue
            kind = msg.data[0]
            if kind == MSG_PING:
                await _send(sess, ws, bytes([MSG_PING]))
                continue
            if kind in (MSG_DATA, MSG_RESIZE):
                runner = sess.get("runner")
                # A resize is remembered so a runner that reconnects can be
                # told the current pane size.
                if kind == MSG_RESIZE and len(msg.data) >= 5:
                    sess["cols"] = int.from_bytes(msg.data[1:3], "big")
                    sess["rows"] = int.from_bytes(msg.data[3:5], "big")
                await _send(sess, runner, msg.data)
    except Exception as exc:
        print(f"relay: browser loop ended {session_id}: {exc!r}", flush=True)
    finally:
        async with lock:
            if sess.get("browser") is ws:
                sess["browser"] = None
        print(f"relay: browser detached {session_id}", flush=True)
        # Do NOT close the runner. That is the short-disconnect rule: the
        # command on the machine keeps running and its output is buffered.
    return ws


async def _runner_ws(request: web.Request) -> web.WebSocketResponse:
    """Runner side. PTY bytes are buffered even with no viewer attached."""
    session_id = request.match_info["session_id"]
    async with lock:
        sess = sessions.get(session_id)
    ws = web.WebSocketResponse(max_msg_size=4 * 1024 * 1024, heartbeat=20)
    await ws.prepare(request)
    if sess is None:
        await ws.close(code=1008, message=b"Session not found")
        return ws
    async with lock:
        sess["runner"] = ws
    print(f"relay: runner attached {session_id}", flush=True)
    # Tell the runner the viewer size when one is already attached.
    if sess.get("cols") and sess.get("rows"):
        await _send(
            sess,
            ws,
            bytes([MSG_RESIZE])
            + int(sess["cols"]).to_bytes(2, "big")
            + int(sess["rows"]).to_bytes(2, "big"),
        )

    try:
        async for msg in ws:
            if msg.type in (WSMsgType.CLOSE, WSMsgType.CLOSED, WSMsgType.ERROR):
                break
            if msg.type != WSMsgType.BINARY or not msg.data:
                continue
            kind = msg.data[0]
            if kind == MSG_DATA:
                async with lock:
                    buf = sess["scrollback"]
                    buf.extend(msg.data[1:])
                    if len(buf) > SCROLLBACK_LIMIT:
                        del buf[: len(buf) - SCROLLBACK_LIMIT]
                await _send(sess, sess.get("browser"), msg.data)
            elif kind == MSG_EXIT:
                code = msg.data[1] if len(msg.data) > 1 else 0
                async with lock:
                    sess["exit_code"] = code
                await _send(sess, sess.get("browser"), msg.data)
                print(f"relay: runner exited {session_id} code={code}", flush=True)
            elif kind == MSG_PING:
                await _send(sess, ws, bytes([MSG_PING]))
    except Exception as exc:
        print(f"relay: runner loop ended {session_id}: {exc!r}", flush=True)
    finally:
        async with lock:
            if sess.get("runner") is ws:
                sess["runner"] = None
        print(f"relay: runner detached {session_id}", flush=True)
    return ws


def make_app() -> web.Application:
    app = web.Application()
    app.router.add_post("/deca/v1/threads", create_thread)
    app.router.add_get("/deca/v1/threads", list_threads)
    app.router.add_get("/deca/v1/threads/{thread_id}", get_thread)
    app.router.add_post("/deca/v1/threads/{thread_id}/runs", create_run)
    app.router.add_get("/deca/v1/runs", list_runs)
    app.router.add_patch("/deca/v1/runs/{run_id}", patch_run)
    app.router.add_post("/deca/v1/runs/{run_id}/terminal", create_terminal)
    app.router.add_delete(
        "/deca/v1/runs/{run_id}/terminal/{session_id}", close_terminal
    )
    app.router.add_get("/deca/v1/runs/{run_id}/terminals", list_terminals)
    app.router.add_get("/terminal/browser/{session_id}", _browser_ws)
    app.router.add_get("/terminal/runner/{session_id}", _runner_ws)
    app.router.add_get("/healthz", lambda _r: web.json_response({"ok": True}))
    return app


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=8944)
    parser.add_argument(
        "--workdir",
        default=os.environ.get("PROOF_WORKDIR", "/tmp/star-cloud-54/workspace"),
        help="The run's working directory reported by the API.",
    )
    parser.add_argument(
        "--auto-runner",
        action="store_true",
        help="Dispatch local_pty_runner.py when a session is created.",
    )
    args = parser.parse_args()
    global AUTO_RUNNER
    AUTO_RUNNER = args.auto_runner
    runs[RUN_ID]["workdir"] = args.workdir
    app = make_app()
    print(
        f"local run-terminal relay on http://127.0.0.1:{args.port} "
        f"(run {RUN_ID}, owner {OWNER})",
        flush=True,
    )
    web.run_app(app, host="127.0.0.1", port=args.port, print=None)


if __name__ == "__main__":
    main()
