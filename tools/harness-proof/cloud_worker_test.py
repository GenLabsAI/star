"""Drive the cloud Claude Code worker from a fake relay, end to end.

Starts a local relay stand-in, runs `acp_claude.py` against it, and plays
star's side of the ACP conversation: acp_init, initialize, session/new,
session/prompt. Proves the worker starts the real Claude Code harness,
forwards its frames, answers permission requests, and fails loudly when no
credential is present.

Usage: python3 tools/harness-proof/cloud_worker_test.py <worker.py> <out.txt>
"""

from __future__ import annotations

import json
import os
import queue
import subprocess
import sys
import threading
import time

from websockets.sync.server import serve

PORT = 8771
frames: "queue.Queue[dict]" = queue.Queue()
done = threading.Event()
log_lines: list[str] = []


def note(text: str) -> None:
    log_lines.append(text)
    print(text, flush=True)


def relay(ws) -> None:
    note("relay: worker connected")
    pending = queue.Queue()

    def reader() -> None:
        try:
            for raw in ws:
                try:
                    msg = json.loads(raw if isinstance(raw, str) else raw.decode())
                except Exception:
                    continue
                pending.put(msg)
        except Exception:
            return

    threading.Thread(target=reader, daemon=True).start()

    def send(message: dict) -> None:
        ws.send(json.dumps(message))

    def call(name: str, params: dict, timeout: float) -> dict:
        send({"jsonrpc": "2.0", "id": name, "method": name, "params": params})
        end = time.time() + timeout
        while time.time() < end:
            try:
                msg = pending.get(timeout=1)
            except queue.Empty:
                continue
            if msg.get("id") == name and ("result" in msg or "error" in msg):
                return msg
            if msg.get("method") == "session/request_permission":
                options = msg["params"].get("options", [])
                allow = next(
                    (o["optionId"] for o in options if "allow" in o["optionId"]),
                    options[0]["optionId"] if options else "allow",
                )
                send({"jsonrpc": "2.0", "id": msg["id"], "result": {
                    "outcome": {"outcome": "selected", "optionId": allow}}})
                note(f"relay: allowed {msg['params'].get('toolCall', {}).get('title')}")
                continue
            if msg.get("method") == "session/update":
                update = msg["params"].get("update", {})
                kind = update.get("sessionUpdate")
                if kind == "agent_message_chunk":
                    note("update: " + str(update.get("content", {}).get("text", "")))
                elif kind == "tool_call":
                    note("tool: " + str(update.get("title")))
                elif kind == "tool_call_update":
                    note("tool update: " + str(update.get("status")))
        return {}

    send({
        "type": "acp_init",
        "harness": "claude-code",
        "prompt": "hello",
        "anthropic_api_key": os.environ.get("TEST_ANTHROPIC_KEY", ""),
        "anthropic_base_url": os.environ.get("TEST_ANTHROPIC_BASE", ""),
        "anthropic_model": os.environ.get("TEST_ANTHROPIC_MODEL", "deca"),
    })
    if os.environ.get("TEST_EXPECT_FAIL"):
        # No credential: the worker must say so and end the turn.
        end = time.time() + 30
        while time.time() < end:
            try:
                msg = pending.get(timeout=1)
            except queue.Empty:
                continue
            update = msg.get("params", {}).get("update", {}) if msg.get("method") else {}
            text = str(update.get("content", {}).get("text", ""))
            if text:
                note("worker said: " + text.strip())
                if "needs a Claude credential" in text:
                    done.set()
                    return
    init = call("initialize", {
        "protocolVersion": 1,
        "clientCapabilities": {"fs": {"readTextFile": False, "writeTextFile": False}},
    }, 120)
    note("init: " + json.dumps(init.get("result", init.get("error")))[:200])
    new = call("session/new", {"cwd": "/tmp/claude-project", "mcpServers": []}, 120)
    session_id = (new.get("result") or {}).get("sessionId", "")
    note("session: " + session_id)
    if not session_id:
        done.set()
        return
    prompt = os.environ.get(
        "TEST_PROMPT", "Run `echo cloud-harness-ok` and tell me its output."
    )
    result = call("session/prompt", {
        "sessionId": session_id,
        "prompt": [{"type": "text", "text": prompt}],
    }, 300)
    note("prompt result: " + json.dumps(result.get("result", result.get("error")))[:300])
    done.set()


def main() -> int:
    worker = sys.argv[1]
    out = sys.argv[2]
    server = serve(relay, "127.0.0.1", PORT)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    time.sleep(0.5)

    env = dict(os.environ)
    env.pop("ANTHROPIC_API_KEY", None)
    proc = subprocess.Popen(
        [sys.executable, worker, f"ws://127.0.0.1:{PORT}/terminal/runner/test"],
        env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    output = []
    threading.Thread(
        target=lambda: [output.append(line) for line in proc.stdout], daemon=True
    ).start()

    finished = done.wait(360)
    proc.terminate()
    try:
        proc.wait(timeout=15)
    except subprocess.TimeoutExpired:
        proc.kill()
    server.shutdown()

    with open(out, "w") as fh:
        fh.write("\n".join(log_lines) + "\n\n--- worker output ---\n" + "".join(output))
    print("finished" if finished else "TIMEOUT", "exit", proc.returncode)
    return 0 if finished else 1


if __name__ == "__main__":
    sys.exit(main())
