#!/usr/bin/env python3
"""Ask the real API to re-create the ACP session for a chat that is mid-turn.

Answers one question: after the viewer is gone, is the cloud runner still
there to resume, or is the turn dead on the server too?

  TEST_SESSION_ID=... python3 resume_probe.py <chat-session-id> <since>
"""

from __future__ import annotations

import json
import os
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from real_run import api  # noqa: E402

import websocket  # noqa: E402


def main():
    chat = sys.argv[1]
    since = int(sys.argv[2]) if len(sys.argv) > 2 else 0
    status, body = api(
        "/deca/v1/cloud/acp/session",
        {"chat_session_id": chat, "project_key": "github.com/genlabsai/star"},
    )
    print("session create HTTP", status)
    print(json.dumps({k: v for k, v in body.items() if k != "memory_token"}, indent=2)[:900])
    if status != 200:
        return 1
    relay = body.get("relay_url")
    if not relay:
        print("no relay url")
        return 1

    ws = websocket.create_connection(relay, timeout=10)
    print("relay connected; sending acp_resume since", since)
    ws.send(json.dumps({"type": "acp_resume", "since": since}))
    deadline = time.time() + 90
    frames = 0
    while time.time() < deadline:
        try:
            data = ws.recv()
        except Exception as err:  # noqa: BLE001
            print("relay read ended:", err)
            break
        if isinstance(data, bytes):
            if data and data[0] <= 0x03:
                if data[0] == 0x02:
                    print("runner exited, code", data[1] if len(data) > 1 else 0)
                    break
                data = data[1:]
            if not data:
                continue
            data = data.decode("utf-8", "replace")
        frames += 1
        print("frame", frames, data[:400])
        try:
            msg = json.loads(data)
        except ValueError:
            continue
        if isinstance(msg, dict) and str(msg.get("id")) == "3":
            print("turn-end frame received")
            break
    ws.close()
    print("frames:", frames)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
