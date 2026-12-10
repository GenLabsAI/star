"""End-to-end check: local run-terminal relay + a real PTY runner.

Proves the transport without the TUI: open a run terminal over HTTP,
start the real PTY runner, type commands, resize, disconnect the viewer,
reconnect, and confirm the shell kept running and its output was
replayed. Also prints the open/close trail the API recorded.

Run the relay first:
    /tmp/venv/bin/python local_run_terminal_relay.py --port 8944
Then:
    /tmp/venv/bin/python check_local_transport.py
"""

from __future__ import annotations

import asyncio
import json
import os
import subprocess
import sys
import time

import aiohttp

API = "http://127.0.0.1:8944"
RUN = "run-local-54"
COOKIE = {"sessionid": "test-session-id"}
HERE = os.path.dirname(os.path.abspath(__file__))


def msg_data(data: bytes) -> bytes:
    return bytes([0x00]) + data


def msg_resize(cols: int, rows: int) -> bytes:
    return bytes([0x01]) + cols.to_bytes(2, "big") + rows.to_bytes(2, "big")


async def drain(ws, seconds: float) -> bytes:
    end = time.time() + seconds
    out = bytearray()
    while time.time() < end:
        try:
            message = await asyncio.wait_for(
                ws.receive(), timeout=max(0.05, end - time.time())
            )
        except asyncio.TimeoutError:
            break
        if message.type == aiohttp.WSMsgType.BINARY:
            if message.data and message.data[0] == 0x00:
                out.extend(message.data[1:])
        elif message.type in (aiohttp.WSMsgType.CLOSE, aiohttp.WSMsgType.ERROR):
            break
    return bytes(out)


async def main() -> int:
    async with aiohttp.ClientSession() as http:
        resp = await http.post(
            f"{API}/deca/v1/runs/{RUN}/terminal",
            cookies=COOKIE,
            json={"cols": 200, "rows": 54},
        )
        body = await resp.json()
        print("POST", resp.status, json.dumps(body, indent=2))
        if resp.status != 200:
            return 1
        session_id = body["session_id"]
        runner_url = body["relay_url"].replace(
            "/terminal/browser/", "/terminal/runner/"
        )
        browser_url = f"{body['relay_url']}?token={body['terminal_token']}"

        runner = subprocess.Popen(
            [
                sys.executable,
                os.path.join(HERE, "local_pty_runner.py"),
                "--relay-url",
                runner_url,
                "--workdir",
                body["workdir"],
            ],
            cwd=HERE,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
        )
        await asyncio.sleep(1.2)

        async with http.ws_connect(browser_url) as ws:
            await ws.send_bytes(msg_resize(200, 54))
            await asyncio.sleep(0.4)
            transcript = bytearray(await drain(ws, 1.0))
            for command in ["pwd", "ls", "git status --short", "cat README.md"]:
                await ws.send_bytes(msg_data((command + "\n").encode()))
                transcript += await drain(ws, 1.0)
            text = transcript.decode("utf-8", "replace")
            print("=== live transcript (first 2000) ===")
            print(text[:2000])
            lowered = text.lower()
            for needle in ["workspace", "readme.md", "tracked.txt", "cloud terminal proof"]:
                print(f"contains {needle!r}:", needle.lower() in lowered)

            # Disconnect survival: a command runs after the viewer leaves.
            await ws.send_bytes(msg_data(b"sleep 2; echo AFTER-RECONNECT\n"))
            await asyncio.sleep(0.3)

        await asyncio.sleep(3.0)
        async with http.ws_connect(browser_url) as ws2:
            await ws2.send_bytes(msg_resize(120, 40))
            replay = (await drain(ws2, 2.0)).decode("utf-8", "replace")
            print("reconnect saw AFTER-RECONNECT:", "AFTER-RECONNECT" in replay)
            print(replay[-500:])

        resp = await http.delete(
            f"{API}/deca/v1/runs/{RUN}/terminal/{session_id}", cookies=COOKIE
        )
        print("DELETE", resp.status, await resp.text())
        resp = await http.get(f"{API}/deca/v1/runs/{RUN}/terminals", cookies=COOKIE)
        print("TRAIL", json.dumps(await resp.json(), indent=2))

        runner.terminate()
        try:
            runner.wait(timeout=5)
        except subprocess.TimeoutExpired:
            runner.kill()
        print("=== runner log ===")
        print(runner.stdout.read() if runner.stdout else "")

    return 0


if __name__ == "__main__":
    sys.exit(asyncio.run(main()))
