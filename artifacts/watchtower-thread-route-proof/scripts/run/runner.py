#!/usr/bin/env python3
"""Local fake ACP runner for the proof.

Connects to the real local GenlabsAPI relay websocket for each dispatch
session it finds in runner_input.log. On a session/prompt frame it sends
an assistant update and a permission question in the real hub shape. When
the hub sends the answer back it logs it and finishes the prompt turn.
"""
import asyncio
import json
import os
import time

import websockets

HERE = os.path.dirname(os.path.abspath(__file__))
INPUT_LOG = os.path.join(HERE, "runner_input.log")
EVENT_LOG = os.path.join(HERE, "runner_events.log")
BASE = os.environ.get("RUNNER_WS_BASE", "ws://127.0.0.1:8000")


def log(event):
    event["at"] = time.strftime("%H:%M:%S")
    with open(EVENT_LOG, "a") as fh:
        fh.write(json.dumps(event) + "\n")


async def session(inputs, seen):
    sid = inputs["session_id"]
    token = inputs["session_token"]
    url = f"{BASE}/terminal/runner/{sid}"
    try:
        async with websockets.connect(url, additional_headers={"Authorization": f"Bearer {token}"}) as ws:
            log({"kind": "connected", "session_id": sid})
            seq = 0
            prompt_id = None
            answered = False

            def frame(payload, bump=True):
                nonlocal seq
                if bump:
                    seq += 1
                    payload["seq"] = seq
                    payload["epoch"] = "local-e1"
                return json.dumps(payload)

            await ws.send(frame({"jsonrpc": "2.0", "id": 0, "result": {"sessionId": "acp-local-1"}}))
            while True:
                try:
                    raw = await asyncio.wait_for(ws.recv(), timeout=1.0)
                except asyncio.TimeoutError:
                    continue
                try:
                    msg = json.loads(raw)
                except Exception:
                    continue
                log({"kind": "recv", "msg": msg})
                if isinstance(msg.get("id"), str) and msg.get("id") == "q-1" and "result" in msg:
                    answered = True
                    log({"kind": "answer_received", "result": msg.get("result")})
                    await ws.send(frame({
                        "jsonrpc": "2.0",
                        "method": "session/update",
                        "params": {"sessionId": "acp-local-1", "update": {
                            "sessionUpdate": "agent_message_chunk",
                            "content": {"type": "text", "text": "Thanks, I have the answer. Patching the login form and its refresh route now."},
                        }},
                    }))
                    if prompt_id is not None:
                        await ws.send(frame({"jsonrpc": "2.0", "id": prompt_id, "result": {"stopReason": "end_turn"}}))
                        prompt_id = None
                    continue
                if msg.get("method") == "session/prompt":
                    params = msg.get("params", {})
                    text = ""
                    for part in params.get("prompt", []) or []:
                        if isinstance(part, dict):
                            text += str(part.get("text", ""))
                    log({"kind": "prompt_received", "id": msg.get("id"), "text": text})
                    prompt_id = msg.get("id")
                    answered = False
                    await ws.send(frame({
                        "jsonrpc": "2.0",
                        "method": "session/update",
                        "params": {"sessionId": "acp-local-1", "update": {
                            "sessionUpdate": "agent_message_chunk",
                            "content": {"type": "text", "text": "I found the cookie path. One question before I patch it.\n\n"},
                        }},
                    }))
                    await ws.send(frame({
                        "jsonrpc": "2.0",
                        "id": "q-1",
                        "method": "session/request_permission",
                        "params": {
                            "sessionId": "acp-local-1",
                            "question": "Should the fix also cover the refresh route?",
                            "options": [
                                {"id": "yes", "label": "Yes, cover refresh too"},
                                {"id": "no", "label": "No, keep it small"},
                            ],
                        },
                    }))
    except Exception as exc:
        log({"kind": "error", "session_id": sid, "error": str(exc)})


async def main():
    seen = set()
    open(EVENT_LOG, "a").close()
    while True:
        try:
            lines = [l for l in open(INPUT_LOG).read().splitlines() if l.strip()]
        except OSError:
            lines = []
        for line in lines:
            try:
                inputs = json.loads(line)
            except Exception:
                continue
            sid = inputs.get("session_id")
            if not sid or sid in seen:
                continue
            seen.add(sid)
            asyncio.create_task(session(inputs, seen))
        await asyncio.sleep(0.3)


if __name__ == "__main__":
    asyncio.run(main())
