#!/usr/bin/env python3
"""Stand-in for the sealed harness ACP agent, for the cloud browser proof.

The cloud leg is: Star (ACP client, `internal/cloud`) -> relay -> the harness
agent (`acp_bridge.py`, in the private harness repo) -> the tools that agent
assembles for itself.

This script replaces only the middle box. It speaks the ACP wire protocol
Star sends, and it does what ACP says an agent must do with the `mcpServers`
list in `session/new`: attach every server it is handed, then call that
server's tools. Everything below the agent -- relay framing, the MCP stdio
server, agent-browser, Chrome, the page, the screenshot bytes -- is real.

Two things are not:

  * The steps are scripted. There is no model credential here, so the agent
    does not decide what to do next; the same honesty `scripted-model.py`
    records for the local proof applies to this agent's judgment.
  * It is not the harness's own bridge. Whether that bridge attaches
    forwarded MCP servers is the open question this proof cannot answer
    from this repo, and the README says so.

The element refs it acts on are not hardcoded either: it reads them out of
the snapshot the forwarded server just returned, which is the loop the tool
docs describe.
"""

from __future__ import annotations

import asyncio
import json
import os
import re
import sys

import websockets

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from mcp_client import MCPClient, content_image, content_text  # noqa: E402

MSG_DATA = 0x00
SESSION = "cloud-browser-1"
LOG_DIR = os.environ.get("ACP_PROOF_LOG", "")
DEMO_URL = os.environ.get("ACP_DEMO_URL", "http://127.0.0.1:8799/login")
# One browser per proof run, so a leftover daemon from an earlier run cannot
# hand this run a stale page.
BROWSER_SESSION = os.environ.get("ACP_BROWSER_SESSION", "star-cloud-proof")
EMAIL = "ada@example.com"
PASSWORD = "correct horse battery staple"

REF_PATTERN = re.compile(r'^\s*-\s+(\w+)\s+"([^"]*)"\s+\[[^\]]*ref=(e\d+)', re.MULTILINE)


def log(message: str) -> None:
    print(f"agent| {message}", flush=True)


def write_log(name: str, payload) -> None:
    if not LOG_DIR:
        return
    os.makedirs(LOG_DIR, exist_ok=True)
    path = os.path.join(LOG_DIR, name)
    with open(path, "w") as fh:
        if isinstance(payload, str):
            fh.write(payload)
        else:
            json.dump(payload, fh, indent=2)
        fh.write("\n")


def parse_refs(snapshot: str) -> dict[tuple[str, str], str]:
    """(role, accessible name) -> ref, from an agent-browser snapshot."""
    return {(role, name): ref for role, name, ref in REF_PATTERN.findall(snapshot)}


class Agent:
    def __init__(self, ws):
        self.ws = ws
        self.tools: dict[str, MCPClient] = {}
        self.servers: list[MCPClient] = []
        self.calls: list[dict] = []

    async def send(self, payload: dict) -> None:
        # The harness runner frames PTY-style: 0x00 then the JSON body.
        await self.ws.send(bytes([MSG_DATA]) + json.dumps(payload).encode())

    async def notify(self, method: str, params: dict) -> None:
        await self.send({"jsonrpc": "2.0", "method": method, "params": params})

    async def reply(self, req_id, result: dict) -> None:
        await self.send({"jsonrpc": "2.0", "id": req_id, "result": result})

    async def update(self, update: dict) -> None:
        await self.notify("session/update", {"sessionId": SESSION, "update": update})

    async def chunk_text(self, text: str) -> None:
        await self.update({
            "sessionUpdate": "agent_message_chunk",
            "content": {"type": "text", "text": text},
        })

    # -- MCP attachment -------------------------------------------------

    async def attach(self, servers: list[dict]) -> None:
        write_log("session-new-mcp-servers.json", servers or [])
        log(f"session/new carried {len(servers)} mcp server(s): "
            + ", ".join(repr(s.get("name")) for s in servers))
        for server in servers:
            kind = server.get("type") or "stdio"
            if kind != "stdio" or not server.get("command"):
                log(f"skipping {server.get('name')!r}: only stdio servers are supported here")
                continue
            env = {item["name"]: item["value"] for item in server.get("env") or []}
            args = server.get("args") or []
            log(f"attaching {server['name']!r}: {server['command']} {' '.join(args)}")
            client = MCPClient(server["name"], server["command"], args, env)
            init = client.initialize()
            info = init.get("result", {}).get("serverInfo", {})
            log(f"{server['name']!r}: server {info}")
            for tool in client.list_tools():
                self.tools[tool["name"]] = client
            self.servers.append(client)
        log(f"attached {len(self.servers)} server(s) exposing {len(self.tools)} tool(s)")

    def tool_for(self, suffix: str) -> str:
        """The forwarded tool whose name ends in `suffix`."""
        for name in sorted(self.tools):
            if name.endswith("_" + suffix):
                return name
        raise SystemExit(f"no forwarded tool ends with {suffix!r}: {sorted(self.tools)}")

    # -- one step -------------------------------------------------------

    async def step(self, label: str, suffix: str, arguments: dict) -> dict:
        """Emit the ACP frames for one forwarded tool call and return its result."""
        name = self.tool_for(suffix)
        client = self.tools[name]
        call_id = f"cloud-browser-{len(self.calls) + 1}"
        args = {"session": BROWSER_SESSION, **arguments}
        await self.update({
            "sessionUpdate": "tool_call",
            "toolCallId": call_id,
            "title": name,
            "kind": "other",
            "status": "pending",
            "rawInput": args,
        })
        result = await asyncio.get_running_loop().run_in_executor(
            None, client.call, name, args
        )
        text = content_text(result) or json.dumps(result.get("structuredContent", {}))
        blocks = [{"type": "content", "content": {"type": "text", "text": text[:4000]}}]
        image = content_image(result)
        if image:
            data, mime = image
            blocks.append({
                "type": "content",
                "content": {"type": "image", "data": data, "mimeType": mime},
            })
        await self.update({
            "sessionUpdate": "tool_call_update",
            "toolCallId": call_id,
            "status": "failed" if result.get("isError") else "completed",
            "content": blocks,
        })
        self.calls.append({
            "step": label,
            "tool": name,
            "arguments": args,
            "is_error": bool(result.get("isError")),
            "text": text[:4000],
            "has_image": bool(image),
        })
        log(f"{label}: {name} -> {'ERROR' if result.get('isError') else 'ok'}: {text[:160]!r}")
        return {"text": text, "is_error": bool(result.get("isError"))}

    # -- the scripted turn ----------------------------------------------

    async def run_turn(self) -> None:
        if not self.tools:
            await self.chunk_text(
                "No MCP servers were forwarded, so there is no browser to drive."
            )
            return

        names = ", ".join(sorted({server.name for server in self.servers}))
        await self.chunk_text(
            f"Driving the forwarded browser MCP server ({names}) against {DEMO_URL}.\n\n"
        )

        await self.step("navigate to the login page", "open", {"url": DEMO_URL})
        snapshot = await self.step("read the page as refs", "snapshot", {})
        refs = parse_refs(snapshot["text"])
        log(f"refs from the snapshot: {refs}")

        def ref(role: str, name: str) -> str:
            try:
                return "@" + refs[(role, name)]
            except KeyError:
                raise SystemExit(f"no {role} named {name!r} in the snapshot: {refs}")

        await self.step("fill the email field", "fill",
                        {"selector": ref("textbox", "Email"), "text": EMAIL})
        await self.step("fill the password field", "fill",
                        {"selector": ref("textbox", "Password"), "text": PASSWORD})
        await self.step("submit the form", "click",
                        {"selector": ref("button", "Sign in")})
        await self.step("wait for the signed-in page", "wait_for_text",
                        {"text": "Signed in"})
        url = await self.step("read the current url", "get_url", {})
        await self.step("capture the screenshot", "screenshot", {})

        ok = not any(call["is_error"] for call in self.calls)
        if not ok:
            await self.chunk_text("Verification failed: one of the browser steps errored above.")
            write_log("tool-calls.json", self.calls)
            return

        # The picture the screenshot tool returned, referenced the way an
        # agent refers to a picture in prose. Star stores the bytes and turns
        # the reference into a clickable file link.
        await self.chunk_text("\n\n![signed-in dashboard](cloud-browser-screenshot.png)\n\n")
        await self.chunk_text(
            f"Verified end to end: signed in at {url['text']} through the browser tools the "
            "forwarded MCP server exposed. Every step above was an MCP tool call, not a tool "
            "Star registered in its own coordinator."
        )
        write_log("tool-calls.json", self.calls)

    # -- ACP ------------------------------------------------------------

    async def handle(self, msg: dict) -> None:
        method = msg.get("method")
        req_id = msg.get("id")
        params = msg.get("params") or {}

        if method == "initialize":
            await self.reply(req_id, {
                "protocolVersion": 1,
                "agentCapabilities": {"promptCapabilities": {"image": True}},
            })
        elif method == "session/new":
            await self.attach(params.get("mcpServers") or [])
            await self.reply(req_id, {"sessionId": SESSION})
        elif method == "session/prompt":
            await self.run_turn()
            await self.reply(req_id, {"stopReason": "end_turn"})
        elif method == "session/cancel":
            pass
        elif method:
            log(f"unhandled method {method}")

    def close(self) -> None:
        for client in self.servers:
            try:
                client.close()
            except Exception:
                pass


async def main(url: str) -> None:
    async with websockets.connect(url, max_size=16 * 1024 * 1024) as ws:
        log(f"paired with relay {url}")
        agent = Agent(ws)
        try:
            async for raw in ws:
                data = raw.encode() if isinstance(raw, str) else bytes(raw)
                while data and data[0] <= 0x03:
                    data = data[1:]
                if not data:
                    continue
                try:
                    msg = json.loads(data)
                except json.JSONDecodeError:
                    continue
                if "method" not in msg:
                    continue
                if msg.get("method") == "acp_init":
                    write_log("acp-init.json", {k: v for k, v in msg.items() if k != "api_key"})
                    log("received the acp_init config frame (model credentials not used here)")
                    continue
                await agent.handle(msg)
        finally:
            agent.close()


if __name__ == "__main__":
    if len(sys.argv) < 2:
        raise SystemExit("usage: acp-agent.py <runner-ws-url>")
    asyncio.run(main(sys.argv[1]))
