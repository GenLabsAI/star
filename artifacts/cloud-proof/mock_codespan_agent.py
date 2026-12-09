"""Cloud ACP agent that answers with inline code, for the render proof.

Speaks the same relay framing and ACP methods as ``mock_image_agent.py``,
but the answer is the shape that exposed the capture bug: a repo link, a
nine-character commit SHA, a file path and function names, all inside
Markdown codespans.

Run: python3 mock_codespan_agent.py [port]
"""

from __future__ import annotations

import json
import sys
import uuid

import aiohttp.web as web

ANSWER = (
    "Fixed and pushed to "
    "[GenLabsAI/genlabsapi](https://github.com/GenLabsAI/genlabsapi) "
    "(main, `f6d87f58a`).\n\n"
    "Root cause (backend, `endpoints/app.py`):\n"
    "1. `api_change_password` selected `password` but updated `Password`, "
    "a column that does not exist.\n"
    "2. Verification now uses `check_password`, and hashing uses "
    "`hash_password` from `utils/security.py`.\n"
)


async def healthz(request: web.Request) -> web.Response:
    return web.json_response({"ok": True})


async def create_session(request: web.Request) -> web.Response:
    session_id = str(uuid.uuid4())
    relay_url = f"ws://{request.host}/relay/browser/{session_id}"
    print(f"api: session {session_id} -> {relay_url}", flush=True)
    return web.json_response({"session_id": session_id, "relay_url": relay_url})


def frame(payload: dict) -> bytes:
    """PTY-style framing the real bridge uses: 0x00 then JSON."""
    return b"\x00" + json.dumps(payload).encode()


def update(session_id: str, text: str) -> dict:
    return {
        "jsonrpc": "2.0",
        "method": "session/update",
        "params": {
            "sessionId": session_id,
            "update": {
                "sessionUpdate": "agent_message_chunk",
                "content": {"type": "text", "text": text},
            },
        },
    }


async def relay(request: web.Request) -> web.WebSocketResponse:
    ws = web.WebSocketResponse(max_msg_size=32 * 1024 * 1024)
    await ws.prepare(request)
    async for msg in ws:
        if msg.type != web.WSMsgType.TEXT:
            continue
        try:
            req = json.loads(msg.data)
        except json.JSONDecodeError:
            continue
        method, rid = req.get("method"), req.get("id")
        if method == "initialize":
            await ws.send_bytes(frame({
                "jsonrpc": "2.0", "id": rid,
                "result": {"protocolVersion": 1, "agentCapabilities": {},
                           "agentInfo": {"name": "mock-codespan-agent", "version": "1"}},
            }))
        elif method == "session/new":
            await ws.send_bytes(frame({
                "jsonrpc": "2.0", "id": rid, "result": {"sessionId": "cloud-1"},
            }))
        elif method == "session/prompt":
            session_id = req["params"]["sessionId"]
            # Two chunks, so the answer streams the way a real turn does.
            await ws.send_bytes(frame(update(session_id, ANSWER[: len(ANSWER) // 2])))
            await ws.send_bytes(frame(update(session_id, ANSWER[len(ANSWER) // 2 :])))
            await ws.send_bytes(frame({
                "jsonrpc": "2.0", "id": rid, "result": {"stopReason": "end_turn"},
            }))
            print("api: prompt answered", flush=True)
    return ws


def main() -> None:
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8961
    app = web.Application()
    app.router.add_get("/healthz", healthz)
    app.router.add_post("/deca/v1/cloud/acp/session", create_session)
    app.router.add_get("/relay/browser/{session}", relay)
    print(f"api: listening on http://127.0.0.1:{port}", flush=True)
    web.run_app(app, host="127.0.0.1", port=port, print=None)


if __name__ == "__main__":
    main()
