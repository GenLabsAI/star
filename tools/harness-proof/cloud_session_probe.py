"""Drive one real cloud ACP turn as the browser side of the relay.

Creates a cloud session on the live API (or joins one by id), then speaks
ACP over the relay: acp_init, initialize, session/new, session/prompt, and
prints every update. Used to prove that a normal cloud turn still runs on
the sealed bridge after a backend change.

Usage:
  python3 tools/harness-proof/cloud_session_probe.py --prompt "Say OK"
  python3 tools/harness-proof/cloud_session_probe.py --session <id> --prompt ...
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import time

import requests
from websockets.sync.client import connect

BASE = os.environ.get("DECA_AGENT_API_BASE_URL", "https://api.genlabs.dev")
KEY = os.environ.get("DECA_API_KEY", "")


def create_session(harness: str = "", chat: str = "") -> dict:
    body = {}
    if chat:
        body["chat_session_id"] = chat
    if harness:
        body["harness"] = harness
    resp = requests.post(
        BASE + "/deca/v1/cloud/acp/session",
        headers={"Authorization": f"Bearer {KEY}"},
        json=body,
        timeout=60,
    )
    print(f"create: HTTP {resp.status_code} {resp.text[:300]}", flush=True)
    resp.raise_for_status()
    return resp.json()


def delete_session(session_id: str) -> None:
    resp = requests.delete(
        BASE + f"/deca/v1/terminal/session/{session_id}",
        headers={"Authorization": f"Bearer {KEY}"},
        timeout=60,
    )
    print(f"delete: HTTP {resp.status_code}", flush=True)


def turn(relay_url: str, prompt: str, timeout: float, acp_harness: str = "") -> int:
    ws = connect(relay_url, max_size=32 << 20)
    print("relay: connected", flush=True)
    pending = []

    def next_msg(limit: float):
        end = time.time() + limit
        while time.time() < end:
            if pending:
                return pending.pop(0)
            try:
                raw = ws.recv(timeout=max(0.1, end - time.time()))
            except Exception:
                return None
            try:
                if isinstance(raw, (bytes, bytearray)):
                    raw = bytes(raw)
                    # Relay frames carry a type byte: 0x00 data, 0x02 exit.
                    if raw and raw[0] <= 0x03:
                        raw = raw[1:]
                    raw = raw.decode("utf-8", "replace")
                pending.append(json.loads(raw))
            except Exception:
                continue
        return None

    def call(name: str, params: dict, limit: float, end_frame=None):
        ws.send(json.dumps({"jsonrpc": "2.0", "id": name, "method": name, "params": params}))
        end = time.time() + limit
        while time.time() < end:
            msg = next_msg(max(0.1, end - time.time()))
            if msg is None:
                continue
            if msg.get("method") == "session/update":
                update = msg["params"].get("update", {})
                kind = update.get("sessionUpdate")
                if kind == "agent_message_chunk":
                    sys.stdout.write(str(update.get("content", {}).get("text", "")))
                    sys.stdout.flush()
                elif kind in ("tool_call", "tool_call_update"):
                    print(f"\n[{kind}] {update.get('title', '')} {update.get('status', '')}", flush=True)
                continue
            if msg.get("method") == "session/request_permission":
                options = msg["params"].get("options", [])
                pick = options[0]["optionId"] if options else "allow"
                ws.send(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": {
                    "outcome": {"outcome": "selected", "optionId": pick}}}))
                continue
            if msg.get("id") == name and ("result" in msg or "error" in msg):
                return msg
        return None

    # The runner needs a moment to attach; acp_init is retried until the
    # bridge answers the initialize call.
    init = {
        "type": "acp_init",
        "model": os.environ.get("PROBE_MODEL", "deca-2.6-pro"),
        "base_url": os.environ.get("PROBE_BASE_URL", BASE + "/deca/v1"),
        "api_key": KEY,
        "git_token": "",
        "repo_url": "",
        "repo_branch": "",
        "repo_commit": "",
    }
    if acp_harness:
        init["harness"] = acp_harness

    end = time.time() + timeout
    initialized = None
    while time.time() < end:
        ws.send(json.dumps(init))
        initialized = call("initialize", {"protocolVersion": 1}, 25)
        if initialized and "result" in initialized:
            break
        print("relay: waiting for the runner", flush=True)
        time.sleep(3)
    if not initialized or "result" not in initialized:
        print("\ninitialize failed:", json.dumps(initialized)[:300], flush=True)
        return 1
    print("\ninitialize: ok", flush=True)
    new = call("session/new", {"cwd": "/tmp", "mcpServers": []}, 60)
    session_id = (new or {}).get("result", {}).get("sessionId", "")
    print("session:", session_id, flush=True)
    if not session_id:
        return 1
    result = call(
        "session/prompt",
        {"sessionId": session_id, "prompt": [{"type": "text", "text": prompt}]},
        timeout,
    )
    print("\nprompt result:", json.dumps(result)[:300], flush=True)
    return 0 if result and "result" in result else 1


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--prompt", default="Say OK and nothing else.")
    ap.add_argument("--session", default="")
    ap.add_argument("--harness", default="", help="harness on the session-create call")
    ap.add_argument("--acp-harness", default="", help="harness field in acp_init")
    ap.add_argument("--timeout", type=float, default=300)
    args = ap.parse_args()

    session = None
    if args.session:
        relay_url = f"wss://api.genlabs.dev/terminal/browser/{args.session}"
        session_id = args.session
    else:
        session = create_session(args.harness)
        relay_url = session["relay_url"]
        session_id = session["session_id"]
    try:
        return turn(relay_url, args.prompt, args.timeout, args.acp_harness)
    finally:
        if session is not None:
            delete_session(session_id)


if __name__ == "__main__":
    sys.exit(main())
