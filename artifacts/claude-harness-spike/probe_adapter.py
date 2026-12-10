#!/usr/bin/env python3
"""Speak ACP to the real adapter over stdio and print every frame.

This is a thin ACP client: it spawns `@agentclientprotocol/claude-agent-acp`,
runs initialize / session/new / session/prompt, answers the permission
requests the adapter sends, and logs every JSON-RPC frame it sees.

Usage: probe_adapter.py <adapter-js> <cwd> <prompt>
"""

import json
import os
import subprocess
import sys
import threading
import time

ADAPTER = sys.argv[1]
CWD = sys.argv[2]
PROMPT = sys.argv[3]

frames = []
lock = threading.Lock()


def record(direction, msg):
    with lock:
        frames.append((time.time(), direction, msg))
    print(f"{direction} {json.dumps(msg)[:400]}", flush=True)


class Adapter:
    def __init__(self):
        env = dict(os.environ)
        env.setdefault("CLAUDE_AGENT_ACP_PROTOCOL", "v1")
        self.proc = subprocess.Popen(
            ["node", ADAPTER],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
            cwd=CWD, env=env, bufsize=0,
        )
        threading.Thread(target=self.read_loop, daemon=True).start()
        self.next_id = 1

    def read_loop(self):
        for line in self.proc.stdout:
            text = line.decode("utf-8", "replace").strip()
            if not text:
                continue
            try:
                msg = json.loads(text)
            except json.JSONDecodeError:
                print(f"stderr| {text[:400]}", flush=True)
                continue
            record("<-", msg)
            if msg.get("method") == "session/request_permission":
                rid = msg.get("id")
                self.write({
                    "jsonrpc": "2.0", "id": rid,
                    "result": {"outcome": {"outcome": "selected",
                                           "optionId": msg["params"]["options"][0]["optionId"]}},
                })
            elif msg.get("method") and msg.get("id") is not None:
                # A client-side request we do not implement: answer so the
                # adapter does not wait forever.
                self.write({"jsonrpc": "2.0", "id": msg["id"],
                            "error": {"code": -32601, "message": "client method not implemented in this probe"}})

    def write(self, msg):
        record("->", msg)
        self.proc.stdin.write((json.dumps(msg) + "\n").encode())
        self.proc.stdin.flush()

    def request(self, method, params, timeout=180):
        rid = self.next_id
        self.next_id += 1
        self.write({"jsonrpc": "2.0", "id": rid, "method": method, "params": params})
        return self.wait(rid, timeout)

    def wait(self, rid, timeout=180):
        deadline = time.time() + timeout
        while time.time() < deadline:
            with lock:
                for _, direction, msg in frames:
                    if direction == "<-" and msg.get("id") == rid and "method" not in msg:
                        return msg
            time.sleep(0.05)
        raise TimeoutError(f"no response to id {rid}")


adapter = Adapter()
init = adapter.request("initialize", {
    "protocolVersion": 1,
    "clientCapabilities": {"fs": {"readTextFile": False, "writeTextFile": False}, "terminal": False},
})
print("initialize:", json.dumps(init.get("result"))[:600], flush=True)

new = adapter.request("session/new", {"cwd": CWD, "mcpServers": []})
print("session/new:", json.dumps(new.get("result"))[:600], flush=True)
session_id = new["result"]["sessionId"]

adapter.request("session/prompt", {
    "sessionId": session_id,
    "prompt": [{"type": "text", "text": PROMPT}],
}, timeout=300)

print("=== session/update kinds seen ===", flush=True)
kinds = {}
for _, direction, msg in frames:
    if direction == "<-" and msg.get("method") == "session/update":
        kind = msg["params"]["update"].get("sessionUpdate")
        kinds[kind] = kinds.get(kind, 0) + 1
for kind, count in sorted(kinds.items()):
    print(f"  {kind}: {count}", flush=True)

with open(os.path.join(CWD, "adapter-frames.jsonl"), "w") as fh:
    for stamp, direction, msg in frames:
        fh.write(json.dumps({"t": stamp, "dir": direction, "msg": msg}) + "\n")

adapter.proc.terminate()
