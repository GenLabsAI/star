"""A minimal MCP stdio client, enough for the proof agent.

The cloud ACP agent is the side of the link that *attaches* forwarded MCP
servers, so the proof harness needs a client that speaks the same protocol a
real agent does: newline-delimited JSON-RPC over the server's stdin/stdout,
`initialize` -> `notifications/initialized` -> paginated `tools/list` ->
`tools/call`.

Nothing here is Star code. It is the part of the sealed harness bridge this
recording stands in for, written small enough to read.
"""

from __future__ import annotations

import json
import os
import subprocess
import threading


class MCPError(RuntimeError):
    pass


class MCPClient:
    """One spawned MCP stdio server."""

    def __init__(self, name: str, command: str, args: list[str], env: dict | None = None):
        self.name = name
        self.stderr_lines: list[str] = []
        full_env = {**os.environ, **(env or {})}
        self.proc = subprocess.Popen(
            [command, *args],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=full_env,
            text=True,
            bufsize=1,
        )
        self._next_id = 0
        # Drain stderr on a thread: a server that logs must not block on a
        # full pipe while a tool call is in flight.
        threading.Thread(target=self._drain, daemon=True).start()

    def _drain(self) -> None:
        assert self.proc.stderr is not None
        for line in self.proc.stderr:
            self.stderr_lines.append(line.rstrip())
            if len(self.stderr_lines) > 200:
                del self.stderr_lines[0]

    def _send(self, payload: dict) -> None:
        assert self.proc.stdin is not None
        self.proc.stdin.write(json.dumps(payload) + "\n")
        self.proc.stdin.flush()

    def _read_until(self, want_id: int) -> dict:
        assert self.proc.stdout is not None
        while True:
            line = self.proc.stdout.readline()
            if not line:
                raise MCPError(
                    f"{self.name}: server exited (stderr: {' / '.join(self.stderr_lines[-4:])})"
                )
            line = line.strip()
            if not line:
                continue
            try:
                msg = json.loads(line)
            except json.JSONDecodeError:
                continue
            if msg.get("id") == want_id:
                if "error" in msg:
                    raise MCPError(f"{self.name}: {msg['error']}")
                return msg

    def request(self, method: str, params: dict | None = None) -> dict:
        self._next_id += 1
        self._send({"jsonrpc": "2.0", "id": self._next_id, "method": method, "params": params or {}})
        return self._read_until(self._next_id)

    def notify(self, method: str, params: dict | None = None) -> None:
        self._send({"jsonrpc": "2.0", "method": method, "params": params or {}})

    def initialize(self) -> dict:
        result = self.request(
            "initialize",
            {
                "protocolVersion": "2025-11-25",
                "capabilities": {},
                "clientInfo": {"name": "star-cloud-proof", "version": "1"},
            },
        )
        self.notify("notifications/initialized")
        return result

    def list_tools(self) -> list[dict]:
        """Every tool, following the server's pagination cursor."""
        tools: list[dict] = []
        cursor = None
        while True:
            params = {"cursor": cursor} if cursor else {}
            result = self.request("tools/list", params).get("result", {})
            tools.extend(result.get("tools", []))
            cursor = result.get("nextCursor")
            if not cursor:
                return tools

    def call(self, tool: str, arguments: dict) -> dict:
        return self.request("tools/call", {"name": tool, "arguments": arguments}).get("result", {})

    def close(self) -> None:
        try:
            if self.proc.stdin:
                self.proc.stdin.close()
        except Exception:
            pass
        self.proc.terminate()
        try:
            self.proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.proc.kill()


def content_text(result: dict) -> str:
    """Concatenated text blocks of a tools/call result."""
    parts = []
    for block in result.get("content") or []:
        if block.get("type") == "text" and block.get("text"):
            parts.append(block["text"])
    return "\n".join(parts)


def content_image(result: dict) -> tuple[str, str] | None:
    """The first image block, as (base64 data, mime type)."""
    for block in result.get("content") or []:
        if block.get("type") == "image" and block.get("data"):
            return block["data"], block.get("mimeType") or "image/png"
    return None
