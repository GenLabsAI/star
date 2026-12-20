#!/usr/bin/env python3
"""Local stand-in for the cloud bridge, for the memory proof only.

The real cloud runner is GenLabsAI/opencode-action-harness acp_bridge.py.
Its memory tool lives in a sealed payload that needs SEAL_KEY, and the
plaintext bridge has no tools, so this script takes its place on the real
local relay: it connects as the runner on the session the local GenlabsAPI
dispatched, reads the acp_init frame Star sent (model endpoint and the
short-lived memory token), runs one model turn against the local stub
model, executes the `memory` tool call by PUTting the note to the local
memory route with that memory token, and streams the ACP result back.

Everything stays on 127.0.0.1. Logs redact tokens.
"""
import asyncio
import json
import os
import sys
import time

import requests
import websockets

HERE = os.path.dirname(os.path.abspath(__file__))
PROOF = os.path.dirname(HERE)
WORK = os.environ.get("PROOF_WORK", os.path.join(PROOF, "work"))
INPUT_LOG = os.path.join(WORK, "runner_input.log")
OUT_LOG = os.path.join(WORK, "cloud_runner.log")
READY_FILE = os.path.join(WORK, "cloud_runner_ready")
EPOCH = "local-e1"


def log(event, **fields):
    rec = {"ts": time.time(), "event": event, **fields}
    with open(OUT_LOG, "a") as fh:
        fh.write(json.dumps(rec) + "\n")
    print(json.dumps(rec), flush=True)


class Runner:
    def __init__(self):
        self.seq = 0
        self.init = None
        self.session_id = "cloud-local-1"

    def next_frame(self, v):
        self.seq += 1
        v = dict(v)
        v["seq"] = self.seq
        v["epoch"] = EPOCH
        return json.dumps(v)

    async def send(self, ws, v):
        await ws.send(self.next_frame(v))

    async def update_chunk(self, ws, text):
        await self.send(ws, {
            "jsonrpc": "2.0", "method": "session/update",
            "params": {"sessionId": self.session_id, "update": {
                "sessionUpdate": "agent_message_chunk",
                "content": {"type": "text", "text": text}}},
        })

    def call_memory(self, args):
        name = args["name"]
        scope = args.get("scope", "repo")
        base = self.init["memory_api_base"].rstrip("/")
        url = f"{base}/deca/v1/memory/{name}"
        payload = {"scope": scope, "mode": "create", "body": args["body"]}
        if scope == "repo":
            payload["project_key"] = self.init["memory_project_key"]
        headers = {"Authorization": f"Bearer {self.init['memory_token']}"}
        resp = requests.put(url, json=payload, headers=headers, timeout=15)
        log("memory_tool_put", url=url, scope=scope,
            project_key=payload.get("project_key"),
            token_prefix=self.init["memory_token"][:12] + "...",
            status=resp.status_code, response=resp.json())
        return {"ok": resp.ok, "status": resp.status_code, "body": resp.json()}

    def call_model(self, messages):
        base = self.init["base_url"].rstrip("/")
        url = base + "/chat/completions"
        tools = [{
            "type": "function",
            "function": {
                "name": "memory",
                "description": "Save, replace or read an account memory note.",
                "parameters": {
                    "type": "object",
                    "properties": {
                        "action": {"type": "string"},
                        "scope": {"type": "string"},
                        "name": {"type": "string"},
                        "body": {"type": "string"},
                    },
                    "required": ["action", "name"],
                },
            },
        }]
        resp = requests.post(url, json={"model": self.init["model"], "messages": messages, "tools": tools},
                             headers={"Authorization": f"Bearer {self.init['api_key']}"}, timeout=30)
        resp.raise_for_status()
        data = resp.json()
        log("model_call", url=url, status=resp.status_code,
            finish_reason=data["choices"][0]["finish_reason"],
            content=data["choices"][0]["message"].get("content"))
        return data["choices"][0]["message"]

    async def handle_prompt(self, ws, frame):
        blocks = (frame.get("params") or {}).get("prompt") or []
        user_text = "\n".join(b.get("text", "") for b in blocks if isinstance(b, dict) and b.get("type") == "text")
        messages = [
            {"role": "system", "content": "You are a coding agent running in the cloud (local proof stand-in)."},
            {"role": "user", "content": user_text},
        ]
        for _ in range(4):
            msg = self.call_model(messages)
            calls = msg.get("tool_calls") or []
            if not calls:
                text = msg.get("content") or ""
                await self.update_chunk(ws, text)
                break
            messages.append(msg)
            for call in calls:
                fn = call["function"]
                args = json.loads(fn.get("arguments") or "{}")
                if fn["name"] == "memory":
                    result = self.call_memory(args)
                else:
                    result = {"error": "unknown tool"}
                messages.append({"role": "tool", "tool_call_id": call["id"],
                                 "content": json.dumps(result)})
        await self.send(ws, {"jsonrpc": "2.0", "id": 3, "result": {"stopReason": "end_turn"}})
        log("prompt_done", session_id=self.session_id)

    async def run(self, relay_url):
        async with websockets.connect(relay_url, max_size=16 * 1024 * 1024) as ws:
            log("runner_connected", relay_url=relay_url)
            ping_stop = False

            async def pinger():
                while not ping_stop:
                    await asyncio.sleep(0.4)
                    try:
                        await ws.send(b"\x03")
                    except Exception:
                        return

            ping_task = asyncio.create_task(pinger())
            try:
                async for raw in ws:
                    if isinstance(raw, (bytes, bytearray)):
                        continue
                    try:
                        frame = json.loads(raw)
                    except Exception:
                        continue
                    ftype = frame.get("type")
                    method = frame.get("method")
                    if ftype == "acp_init":
                        self.init = frame
                        log("acp_init_received",
                            model=frame.get("model"), base_url=frame.get("base_url"),
                            api_key_present=bool(frame.get("api_key")),
                            memory_token_prefix=(frame.get("memory_token") or "")[:12] + "...",
                            memory_project_key=frame.get("memory_project_key"),
                            memory_api_base=frame.get("memory_api_base"),
                            repo_url=frame.get("repo_url"))
                        await self.send(ws, {"type": "acp_ready"})
                    elif method == "initialize":
                        await self.send(ws, {"jsonrpc": "2.0", "id": frame.get("id"),
                                             "result": {"protocolVersion": 1,
                                                        "agentCapabilities": {"loadSession": False}}})
                    elif method == "session/new":
                        await self.send(ws, {"jsonrpc": "2.0", "id": frame.get("id"),
                                             "result": {"sessionId": self.session_id}})
                    elif method == "session/prompt":
                        if self.init is None:
                            await self.send(ws, {"jsonrpc": "2.0", "id": frame.get("id"),
                                                 "error": {"code": -32000, "message": "no acp_init before prompt"}})
                            continue
                        await self.handle_prompt(ws, frame)
                    elif method in ("session/cancel", "session/pause"):
                        log("control", method=method)
                    else:
                        log("frame_ignored", frame=frame)
            finally:
                ping_stop = True
                ping_task.cancel()


def main():
    open(OUT_LOG, "a").close()
    open(READY_FILE, "w").close()
    deadline = time.time() + 60
    while not os.path.exists(INPUT_LOG) or os.path.getsize(INPUT_LOG) == 0:
        if time.time() > deadline:
            print("no dispatch recorded", file=sys.stderr)
            sys.exit(1)
        time.sleep(0.2)
    last = open(INPUT_LOG).read().strip().splitlines()[-1]
    entry = json.loads(last)
    asyncio.run(Runner().run(entry["relay_url"]))


if __name__ == "__main__":
    main()
