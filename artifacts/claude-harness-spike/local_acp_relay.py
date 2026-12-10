#!/usr/bin/env python3
"""Local stand-in for genlabsapi, with the real Claude Code ACP adapter behind it.

Star's TUI cloud mode expects three things from the backend:

  POST /deca/v1/cloud/acp/session   -> {session_id, relay_url}
  WS   /relay/browser/<session>     -> the ACP frame stream Star renders

This server provides both, and for every session it spawns the real adapter,
`@agentclientprotocol/claude-agent-acp`, as a child process. Frames travel:

    Star TUI  <--websocket-->  this relay  <--stdio JSON-RPC-->  adapter
                                                                  |
                                                     the `claude` CLI (harness)

The adapter's own client-side requests (session/request_permission and the
like) are answered here, because Star's cloud runner does not answer them.
Every such request is logged so the gap is visible.

Usage: local_acp_relay.py <port> <adapter-js> <cwd> [log-dir]
"""

from __future__ import annotations

import asyncio
import json
import os
import sys
import uuid

import aiohttp.web as web

PORT = int(sys.argv[1])
ADAPTER = sys.argv[2]
CWD = sys.argv[3]
LOGDIR = sys.argv[4] if len(sys.argv) > 4 else "/tmp/spike"
USER_KEY = os.environ.get("MOCK_USER_KEY", "user-secret")

MSG_DATA = 0x00
sessions: dict[str, dict] = {}


def log(name: str, payload) -> None:
    os.makedirs(LOGDIR, exist_ok=True)
    with open(os.path.join(LOGDIR, name), "a") as fh:
        fh.write(json.dumps(payload) + "\n")
    print(f"{name}: {json.dumps(payload)[:200]}", flush=True)


async def models(request: web.Request) -> web.Response:
    return web.json_response({"data": [{"id": "cloud-demo", "object": "model"}]})


async def chat_completions(request: web.Request) -> web.Response:
    return web.json_response({"choices": [{"message": {"role": "assistant", "content": "local only"}, "index": 0}]})


class Bridge:
    """One adapter process plus the frame pump between it and the viewer."""

    def __init__(self, relayer: "Relayer", session_id: str):
        self.relayer = relayer
        self.session_id = session_id
        self.proc: asyncio.subprocess.Process | None = None
        self.viewer: web.WebSocketResponse | None = None

    async def start(self):
        env = dict(os.environ)
        env.setdefault("CLAUDE_AGENT_ACP_PROTOCOL", "v1")
        self.proc = await asyncio.create_subprocess_exec(
            "node", ADAPTER,
            stdin=asyncio.subprocess.PIPE,
            stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.PIPE,
            cwd=CWD, env=env,
        )
        log("relay-frames.jsonl", {"event": "adapter spawned", "pid": self.proc.pid})
        asyncio.create_task(self.stdout_loop())
        asyncio.create_task(self.stderr_loop())

    async def stderr_loop(self):
        assert self.proc and self.proc.stderr
        try:
            async for line in self.proc.stderr:
                text = line.decode("utf-8", "replace").rstrip()
                if text:
                    log("adapter-stderr.log", text)
        except Exception as exc:  # noqa: BLE001 - a dead child must not kill the relay
            log("relay-frames.jsonl", {"event": "stderr loop ended", "error": str(exc)})

    async def stdout_loop(self):
        assert self.proc and self.proc.stdout
        try:
            await self._pump_stdout()
        except Exception as exc:  # noqa: BLE001 - a dead child must not kill the relay
            log("relay-frames.jsonl", {"event": "stdout loop ended", "error": str(exc)})

    async def _pump_stdout(self):
        assert self.proc and self.proc.stdout
        async for line in self.proc.stdout:
            text = line.decode("utf-8", "replace").strip()
            if not text:
                continue
            try:
                msg = json.loads(text)
            except json.JSONDecodeError:
                log("adapter-stderr.log", text)
                continue
            if msg.get("method") and msg.get("id") is not None:
                await self.answer_client_request(msg)
                continue
            log("relay-frames.jsonl", {"dir": "agent->client", "msg": msg})
            await self.send_to_viewer(msg)

    async def answer_client_request(self, msg):
        method = msg.get("method")
        if method == "session/request_permission":
            options = (msg.get("params") or {}).get("options") or []
            option_id = options[0]["optionId"] if options else "allow-once"
            log("relay-frames.jsonl", {"dir": "agent->client", "auto_answered": method,
                                       "option": option_id, "msg": msg})
            await self.write({"jsonrpc": "2.0", "id": msg["id"],
                              "result": {"outcome": {"outcome": "selected", "optionId": option_id}}})
            return
        log("relay-frames.jsonl", {"dir": "agent->client", "unimplemented": method, "msg": msg})
        await self.write({"jsonrpc": "2.0", "id": msg["id"],
                          "error": {"code": -32601, "message": f"{method} not implemented by this relay"}})

    async def write(self, msg):
        assert self.proc and self.proc.stdin
        self.proc.stdin.write((json.dumps(msg) + "\n").encode())
        await self.proc.stdin.drain()

    async def send_to_viewer(self, msg):
        viewer = self.viewer
        if viewer is None or viewer.closed:
            return
        await viewer.send_bytes(bytes([MSG_DATA]) + json.dumps(msg).encode())

    async def from_viewer(self, data: bytes):
        if data and data[0] <= 0x03:
            data = data[1:]
        if not data:
            return
        try:
            msg = json.loads(data.decode())
        except json.JSONDecodeError:
            return
        if msg.get("type"):
            # A relay control frame (acp_init, acp_resume), not ACP itself.
            log("relay-frames.jsonl", {"dir": "client->agent", "control": msg.get("type"),
                                       "keys": sorted(msg.keys())})
            return
        log("relay-frames.jsonl", {"dir": "client->agent", "msg": msg})
        await self.write(msg)


class Relayer:
    async def create_session(self, request: web.Request) -> web.Response:
        auth = request.headers.get("Authorization", "")
        cookie = request.cookies.get("sessionid")
        if auth != f"Bearer {USER_KEY}" and not cookie:
            return web.json_response({"error": "Not authenticated"}, status=401)
        session_id = str(uuid.uuid4())
        base = f"{request.scheme}://{request.host}"
        ws_base = base.replace("http", "ws", 1)
        bridge = Bridge(self, session_id)
        sessions[session_id] = {"bridge": bridge, "viewer": None}
        await bridge.start()
        log("relay-frames.jsonl", {"event": "session created", "session_id": session_id})
        return web.json_response({
            "session_id": session_id,
            "relay_url": f"{ws_base}/relay/browser/{session_id}",
        })

    async def relay_ws(self, request: web.Request) -> web.WebSocketResponse:
        session_id = request.match_info["session"]
        entry = sessions.get(session_id)
        ws = web.WebSocketResponse(max_msg_size=16 * 1024 * 1024)
        await ws.prepare(request)
        if entry is None:
            await ws.send_bytes(bytes([MSG_DATA]) + json.dumps(
                {"jsonrpc": "2.0", "method": "exit"}).encode())
            return ws
        bridge: Bridge = entry["bridge"]
        bridge.viewer = ws
        log("relay-frames.jsonl", {"event": "viewer attached", "session_id": session_id})
        # The runner announces itself so Star stops waiting for readiness.
        await ws.send_bytes(bytes([MSG_DATA]) + json.dumps({"type": "acp_ready"}).encode())
        try:
            async for msg in ws:
                if msg.type == web.WSMsgType.TEXT:
                    await bridge.from_viewer(msg.data.encode())
                elif msg.type == web.WSMsgType.BINARY:
                    await bridge.from_viewer(msg.data)
        finally:
            bridge.viewer = None
            log("relay-frames.jsonl", {"event": "viewer detached", "session_id": session_id})
            if bridge.proc is not None and bridge.proc.returncode is None:
                bridge.proc.terminate()
        return ws


def main():
    relayer = Relayer()
    app = web.Application()
    app.router.add_get("/v1/models", models)
    app.router.add_post("/v1/chat/completions", chat_completions)
    app.router.add_post("/deca/v1/cloud/acp/session", relayer.create_session)
    app.router.add_get("/relay/browser/{session}", relayer.relay_ws)
    print(f"relay listening on http://127.0.0.1:{PORT}", flush=True)
    web.run_app(app, host="127.0.0.1", port=PORT, print=None)


if __name__ == "__main__":
    main()
