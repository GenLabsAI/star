#!/usr/bin/env python3
"""Mock of the GenLabs cloud endpoints a Star cloud turn talks to.

Only enough of the production surface to run the real TUI in cloud mode
against a local machine:

  POST   /deca/v1/cloud/acp/session        -> {session_id, relay_url, reused}
  DELETE /deca/v1/terminal/session/<id>    -> {}
  WS     /relay/runner/<id>                (the agent side)
  WS     /relay/browser/<id>               (Star's side)

The relay pumps frames both ways and, unlike the production _pump, does not
treat an idle receive timeout as end-of-stream. The agent on the other end
is `acp-agent.py`, which stands in for the sealed harness bridge.

Run: python3 mock-cloud.py [port]
Env: MOCK_USER_KEY (default user-secret); ACP_PROOF_LOG (evidence dir).
"""

from __future__ import annotations

import asyncio
import json
import os
import sys
import uuid

import aiohttp.web as web

USER_KEY = os.environ.get("MOCK_USER_KEY", "user-secret")
HERE = os.path.dirname(os.path.abspath(__file__))
sessions: dict[str, dict] = {}


async def create_acp_session(request: web.Request) -> web.Response:
    auth = request.headers.get("Authorization", "")
    if auth != f"Bearer {USER_KEY}":
        return web.json_response({"error": "Not authenticated"}, status=401)
    body = await request.json() if request.can_read_body else {}
    # The chat session id is what production keys the agent's stored state
    # on; the mock only records it so the proof log shows it travelled.
    chat_id = (body or {}).get("chat_session_id", "")
    session_id = str(uuid.uuid4())
    base = f"{request.scheme}://{request.host}"
    ws_base = base.replace("http", "ws", 1)
    runner_url = f"{ws_base}/relay/runner/{session_id}"
    browser_url = f"{ws_base}/relay/browser/{session_id}"
    sessions[session_id] = {"runner": None, "browser": None}
    print(f"api| session {session_id} (chat {chat_id!r}) -> agent {runner_url}", flush=True)
    proc = await asyncio.create_subprocess_exec(
        sys.executable,
        os.path.join(HERE, "acp-agent.py"),
        runner_url,
        env=dict(os.environ),
        stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.STDOUT,
    )

    async def log_agent() -> None:
        assert proc.stdout is not None
        async for line in proc.stdout:
            print(line.decode(errors="replace").rstrip(), flush=True)

    asyncio.create_task(log_agent())
    return web.json_response({"session_id": session_id, "relay_url": browser_url, "reused": False})


async def delete_session(request: web.Request) -> web.Response:
    sessions.pop(request.match_info["session"], None)
    return web.json_response({})


async def relay_ws(request: web.Request) -> web.WebSocketResponse:
    role = request.match_info["role"]
    session_id = request.match_info["session"]
    session = sessions.setdefault(session_id, {"runner": None, "browser": None})
    ws = web.WebSocketResponse(max_msg_size=16 * 1024 * 1024)
    await ws.prepare(request)
    session[role] = ws
    print(f"relay| {role} attached to {session_id}", flush=True)
    other_role = "browser" if role == "runner" else "runner"
    try:
        async for msg in ws:
            other = session.get(other_role)
            if other is None or other.closed:
                continue
            if msg.type == web.WSMsgType.BINARY:
                await other.send_bytes(msg.data)
            elif msg.type == web.WSMsgType.TEXT:
                await other.send_str(msg.data)
    except Exception:
        pass
    finally:
        other = session.get(other_role)
        if other is not None and not other.closed:
            await other.close()
    return ws


@web.middleware
async def log_requests(request: web.Request, handler):
    # Every request is logged, including the ones rejected with 401: the
    # proof transcript should show what Star actually asked for.
    print(f"api| {request.method} {request.path}", flush=True)
    return await handler(request)


def main() -> None:
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8944
    app = web.Application(middlewares=[log_requests])
    app.router.add_post("/deca/v1/cloud/acp/session", create_acp_session)
    app.router.add_delete("/deca/v1/terminal/session/{session}", delete_session)
    app.router.add_get("/relay/{role}/{session}", relay_ws)
    print(f"api| listening on http://127.0.0.1:{port}", flush=True)
    web.run_app(app, host="127.0.0.1", port=port, print=None)


if __name__ == "__main__":
    main()
