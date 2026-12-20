#!/usr/bin/env python3
"""Start the real ACP bridge for each local dispatch and configure it.

The bridge is GenLabsAI/opencode-action-harness acp_bridge.py (the real
plain-text runner from branch cloud-acp), launched through the real
acp_launch.py and acp_questions.py hooks from harness main. It connects
to the real local GenlabsAPI relay WebSocket as the runner.

This launcher only reads the dispatch inputs the local GenlabsAPI wrote
to runner_input.log, starts that real process, and connects a browser
socket to the same relay to send the acp_init config frame and the
initialize/session/new handshake that a Star client sends. It does not
speak ACP as the runner.
"""
import asyncio
import json
import os
import subprocess
import sys
import time

import websockets

HERE = os.path.dirname(os.path.abspath(__file__))
WORK = os.environ.get("PROOF_WORK", os.path.join(HERE, "work"))
HARNESS = os.environ.get("HARNESS_DIR", os.path.join(HERE, "harness"))
INPUT = os.path.join(WORK, "runner_input.log")
RUNNER_LOG = os.path.join(WORK, "runner.log")
CONFIG_LOG = os.path.join(WORK, "config_client.log")
MODEL_BASE = os.environ.get("LOCAL_MODEL_BASE", "http://127.0.0.1:8970/deca/v1")


def log(path, entry):
    entry["at"] = time.strftime("%H:%M:%S")
    with open(path, "a") as fh:
        fh.write(json.dumps(entry) + "\n")


async def configure(relay_url, session_id):
    browser_url = relay_url.replace("/terminal/runner/", "/terminal/browser/")
    await asyncio.sleep(0.5)
    async with websockets.connect(browser_url, max_size=4 * 1024 * 1024) as ws:
        async def send(obj):
            log(CONFIG_LOG, {"send": obj})
            await ws.send(json.dumps(obj))
        await send({
            "type": "acp_init",
            "model": "cloud-demo",
            "base_url": MODEL_BASE,
            "api_key": "local-model-key",
            "resume_key": "desktop-question-proof",
        })
        await send({"jsonrpc": "2.0", "id": 1, "method": "initialize",
                    "params": {"protocolVersion": 1}})
        await send({"jsonrpc": "2.0", "id": 2, "method": "session/new",
                    "params": {"cwd": "/tmp", "mcpServers": []}})
        done = False
        while not done:
            try:
                raw = await asyncio.wait_for(ws.recv(), timeout=60)
            except Exception as exc:
                log(CONFIG_LOG, {"error": str(exc)})
                break
            try:
                msg = json.loads(raw)
            except Exception:
                continue
            log(CONFIG_LOG, {"recv": msg})
            if str(msg.get("id")) == "2":
                done = True
        # Keep watching the stream so the local relay has a configured viewer.
        try:
            while True:
                raw = await asyncio.wait_for(ws.recv(), timeout=120)
                try:
                    msg = json.loads(raw)
                except Exception:
                    continue
                log(CONFIG_LOG, {"recv": msg})
                if isinstance(msg, dict) and msg.get("id") == 3:
                    break
        except Exception:
            pass


def main():
    open(RUNNER_LOG, "a").close()
    open(CONFIG_LOG, "a").close()
    seen = set()
    procs = {}
    while True:
        try:
            lines = [l for l in open(INPUT).read().splitlines() if l.strip()]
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
            relay_url = inputs.get("relay_url") or f"ws://127.0.0.1:8000/terminal/runner/{sid}"
            env = {**os.environ}
            env["ACP_STATE_DIR"] = os.path.join(WORK, "runner-state")
            env["ACP_ATTACHMENTS_DIR"] = os.path.join(WORK, "attachments")
            os.makedirs(env["ACP_STATE_DIR"], exist_ok=True)
            os.makedirs(env["ACP_ATTACHMENTS_DIR"], exist_ok=True)
            cmd = [sys.executable, os.path.join(HARNESS, "acp_launch.py"),
                   os.path.join(HARNESS, "acp_bridge.py"), relay_url]
            logf = open(RUNNER_LOG, "a")
            proc = subprocess.Popen(cmd, cwd=HARNESS, env=env, stdout=logf, stderr=subprocess.STDOUT)
            procs[sid] = proc
            log(RUNNER_LOG, {"launched_real_bridge": os.path.join(HARNESS, "acp_bridge.py"),
                             "session_id": sid, "pid": proc.pid})
            asyncio.run(configure(relay_url, sid))
        time.sleep(0.3)


if __name__ == "__main__":
    main()
