"""Does the harness bridge send ACP image blocks? Drive it and look.

Runs a local relay, starts the real (unsealed) acp_bridge.py against it as
the cloud runner, then speaks the browser side of the relay protocol: the
same acp_init frame Star sends, initialize/session/new/session/prompt, and
the agent's frames back.

The prompt asks the agent to open a picture with its view tool and mention
it in the reply. The proof is the terminal tool_call_update frame for that
view: a canonical ACP image content block whose bytes hash to the file on
the cloud machine.

Usage: python3 bridge_image_proof.py <acp_bridge.py> <out-dir> [prompt]
Env: CLOUD_DEMO_MODEL (default deca-2.6-mini).
"""

from __future__ import annotations

import asyncio
import base64
import hashlib
import json
import os
import re
import shutil
import sys
import time

import aiohttp.web as web
import websockets

API = "https://api.genlabs.dev"
HERE = os.path.dirname(os.path.abspath(__file__))
SESSION_ID = "bridge-proof-1"
STATE = {"runner": None, "browser": None}


async def relay(request: web.Request) -> web.WebSocketResponse:
    role = request.match_info["role"]
    ws = web.WebSocketResponse(max_msg_size=64 * 1024 * 1024)
    await ws.prepare(request)
    STATE[role] = ws
    other = STATE["runner" if role == "browser" else "browser"]
    try:
        async for msg in ws:
            target = STATE["runner" if role == "browser" else "browser"]
            if target is None or target.closed:
                continue
            if msg.type == web.WSMsgType.TEXT:
                await target.send_str(msg.data)
            elif msg.type == web.WSMsgType.BINARY:
                await target.send_bytes(msg.data)
    finally:
        return ws


def enroll() -> str:
    import urllib.request

    signals = {"machine_id": "star-bridge-proof", "host_id": "star-bridge-proof",
               "hostname": "star-bridge-proof", "cpu": "star-bridge-proof", "os": "linux"}
    req = urllib.request.Request(API + "/deca/v1/opencode/enroll",
                                 data=json.dumps({"signals": signals}).encode(), method="POST")
    req.add_header("Content-Type", "application/json")
    req.add_header("User-Agent", "star-cloud-probe")
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.loads(resp.read())["api_key"]


async def main() -> int:
    bridge, out_dir = sys.argv[1], sys.argv[2]
    work = os.path.join(out_dir, "cloud-machine")
    os.makedirs(work, exist_ok=True)
    hero = os.path.join(HERE, "hero", "hero.png")
    # A fresh name per run: nothing else can have created or replaced it.
    shot = os.path.join(work, "cloud-shot-%d.png" % int(time.time()))

    if os.environ.get("PROOF_PROMPT") == "prose":
        # The agent's usual habit: it never opens the file, it just links
        # the path on its own disk.
        prompt = (f"Output exactly this line and nothing else: "
                  f"Here's an image: [Here's an image]({shot})")
    elif len(sys.argv) > 3:
        prompt = sys.argv[3]
    else:
        prompt = (f"Open the picture {shot} with the view tool, then reply with one line about it "
                  f"and include ![My work]({shot}).")

    app = web.Application()
    app.router.add_get("/relay/{role}/{session}", relay)
    runner = web.AppRunner(app)
    await runner.setup()
    site = web.TCPSite(runner, "127.0.0.1", 8955)
    await site.start()
    print("relay: listening on 8955", flush=True)

    model = os.environ.get("CLOUD_DEMO_MODEL", "deca-2.6-mini")
    api_key = enroll()
    bridge_env = {
        **os.environ,
        "ACP_CWD": work,
        "ACP_STATE_DIR": os.path.join(out_dir, "state"),
        "ACP_IDLE_S": "60",
        "ACP_IDLE_KEEPALIVE_S": "5",
    }
    proc = await asyncio.create_subprocess_exec(
        sys.executable, bridge, f"ws://127.0.0.1:8955/relay/runner/{SESSION_ID}",
        env=bridge_env, stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.STDOUT,
    )
    lines: list[str] = []

    async def log_bridge():
        assert proc.stdout is not None
        async for line in proc.stdout:
            text = line.decode(errors="replace").rstrip()
            lines.append(text)
            print("bridge| " + text[:200], flush=True)

    log_task = asyncio.create_task(log_bridge())
    await asyncio.sleep(1.5)
    # Place the picture only once the runner is up, so a state restore
    # cannot shadow it.
    shutil.copyfile(hero, shot)

    frames: list[dict] = []
    async with websockets.connect(f"ws://127.0.0.1:8955/relay/browser/{SESSION_ID}",
                                  max_size=64 * 1024 * 1024) as ws:
        async def send(obj):
            await ws.send(json.dumps(obj))

        async def wait_result(want_id: int, timeout: float = 180) -> dict:
            end = time.time() + timeout
            while time.time() < end:
                raw = await asyncio.wait_for(ws.recv(), timeout=max(1, end - time.time()))
                data = raw.encode() if isinstance(raw, str) else bytes(raw)
                if data and data[0] <= 0x03:
                    data = data[1:]
                if not data:
                    continue
                msg = json.loads(data)
                if msg.get("method") == "session/update":
                    frames.append(msg)
                    continue
                if str(msg.get("id")) == str(want_id):
                    return msg
            return {}

        await send({"type": "acp_init", "model": model, "base_url": API + "/deca/v1",
                    "api_key": api_key, "resume_key": "bridge-proof"})
        await send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": 1}})
        print("init:", await wait_result(1), flush=True)
        await send({"jsonrpc": "2.0", "id": 2, "method": "session/new",
                    "params": {"cwd": work, "mcpServers": []}})
        print("session/new:", await wait_result(2), flush=True)
        started = time.time()
        await send({"jsonrpc": "2.0", "id": 3, "method": "session/prompt",
                    "params": {"sessionId": "cloud-1",
                               "prompt": [{"type": "text", "text": prompt}]}})
        result = await wait_result(3, timeout=300)
        elapsed = time.time() - started
        print("prompt:", result.get("result"), f"({elapsed:.1f}s)", flush=True)

    image_blocks = []
    texts = []
    for frame in frames:
        update = frame.get("params", {}).get("update", {})
        if update.get("sessionUpdate") == "agent_message_chunk":
            content = update.get("content") or {}
            if content.get("type") == "text":
                texts.append(content.get("text", ""))
            elif content.get("type") == "image":
                image_blocks.append(content)
        content_field = update.get("content")
        if isinstance(content_field, list):
            for item in content_field:
                if not isinstance(item, dict):
                    continue
                content = item.get("content") or {}
                if content.get("type") == "image":
                    image_blocks.append(content)

    source_sha = hashlib.sha256(open(shot, "rb").read()).hexdigest()
    sent_shas = []
    for block in image_blocks:
        try:
            sent_shas.append(hashlib.sha256(base64.b64decode(block.get("data", ""))).hexdigest())
        except Exception:
            sent_shas.append("undecodable")

    reply = "".join(texts)
    checks = [
        ("bridge sent at least one ACP image content block", bool(image_blocks)),
        ("image block carries a MIME type", any(b.get("mimeType") for b in image_blocks)),
        ("image block carries the file URI", any(b.get("uri") for b in image_blocks)),
        ("image bytes match the picture on the cloud machine", source_sha in sent_shas),
        ("view result is a short description, not the file's bytes",
         all(len(t) < 4000 for t in texts)),
        ("agent pointed at the picture with a Markdown link",
         re.search(r"!?\[[^\]]*\]\([^)]*" + re.escape(os.path.basename(shot)) + r"\)", reply) is not None),
    ]

    proof = "\n".join([
        "=== BRIDGE SIDE: does a picture travel as an ACP image block? ===",
        f"bridge: {bridge}",
        f"model: {model}",
        f"picture: {shot} (sha256 {source_sha[:16]}...)",
        f"image blocks received: {len(image_blocks)}",
        f"prompt took: {elapsed:.1f}s",
        "",
        "=== agent reply text ===",
        reply.strip(),
        "",
        "=== checks ===",
        *[f"[{'PASS' if ok else 'FAIL'}] {name}" for name, ok in checks],
        "",
    ])
    with open(os.path.join(out_dir, "bridge-image-proof.txt"), "w") as fh:
        fh.write(proof)
    with open(os.path.join(out_dir, "bridge-frames.json"), "w") as fh:
        json.dump(frames, fh, indent=1)
    print(proof)

    proc.terminate()
    await asyncio.sleep(0.5)
    log_task.cancel()
    await runner.cleanup()
    return 0 if all(ok for _, ok in checks) else 1


if __name__ == "__main__":
    sys.exit(asyncio.run(main()))
