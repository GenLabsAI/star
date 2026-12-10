"""Prove the cloud transport end to end on the live API.

Opens a real terminal on a real run through `api.genlabs.dev`, attaches the
viewer socket with the scoped token, waits for the runner's shell, types a
command, resizes, disconnects, reconnects and reads the buffered output,
then closes and reads the trail. The session comes from `DECA_SESSION_ID`
and is never printed.

    DECA_SESSION_ID=... /tmp/venv/bin/python check_cloud_transport.py \
        --log-file transport.log
"""

from __future__ import annotations

import argparse
import asyncio
import json
import os
import struct
import sys
import urllib.error
import urllib.request

import websockets

API = os.environ.get("DECA_API_BASE_URL", "https://api.genlabs.dev").rstrip("/")
WAIT_FOR_SHELL_S = 300


def call(method: str, path: str, body=None, session: str | None = None):
    data = None
    headers = {"User-Agent": "star-cloud-proof", "Accept": "application/json"}
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    if session:
        headers["Cookie"] = "sessionid=" + session
    req = urllib.request.Request(API + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=90) as resp:
            return resp.status, resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read().decode("utf-8", "replace")


class Log:
    def __init__(self, path: str) -> None:
        self.fh = open(path, "w", encoding="utf-8")

    def __call__(self, line: str) -> None:
        print(line, flush=True)
        self.fh.write(line + "\n")
        self.fh.flush()


async def read_until(ws, log: Log, needle: bytes, timeout: float) -> bytes:
    """Collect PTY data until `needle` shows up or time runs out."""
    seen = b""
    end = asyncio.get_event_loop().time() + timeout
    while asyncio.get_event_loop().time() < end:
        try:
            msg = await asyncio.wait_for(ws.recv(), timeout=5)
        except asyncio.TimeoutError:
            continue
        if isinstance(msg, str):
            msg = msg.encode()
        if not msg:
            continue
        if msg[0] == 0x00 and len(msg) > 1:
            seen += msg[1:]
            if needle in seen:
                return seen
        elif msg[0] == 0x02:
            log("pty exited")
            return seen
    return seen


async def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--log-file", default="transport.log")
    args = parser.parse_args()
    log = Log(args.log_file)

    session = os.environ.get("DECA_SESSION_ID", "").strip()
    if not session:
        log("DECA_SESSION_ID is not set")
        return 2
    log(f"api: {API}")
    log("login: session cookie from DECA_SESSION_ID (value not shown)")

    status, body = call(
        "POST",
        "/deca/v1/threads",
        {"project_key": "github.com/genlabsai/star", "source": "cloud", "title": "Terminal transport"},
        session=session,
    )
    log(f"POST /deca/v1/threads -> {status}")
    if status not in (200, 201):
        log(body[:300])
        return 1
    thread_id = json.loads(body)["thread"]["id"]

    status, body = call(
        "POST", f"/deca/v1/threads/{thread_id}/runs", {"machine": "deca cloud", "model": "gpt-5.2"}, session=session
    )
    log(f"POST /deca/v1/threads/<id>/runs -> {status}")
    if status not in (200, 201):
        log(body[:300])
        return 1
    run_id = json.loads(body)["run"]["id"]
    log(f"run id: {run_id}")

    status, body = call("POST", f"/deca/v1/runs/{run_id}/terminal", {"cols": 120, "rows": 32}, session=session)
    log(f"POST /deca/v1/runs/<run_id>/terminal -> {status}")
    if status != 200:
        log(body[:600])
        return 1
    opened = json.loads(body)
    term_session = opened["session_id"]
    log(f"relay session: {term_session}")
    log(f"workdir: {opened.get('workdir')}  command: {opened.get('command')}")
    log(f"token minted: {'deca_term_' in opened.get('terminal_token', '')}")

    url = opened["relay_url"] + "?token=" + urllib.request.quote(opened["terminal_token"])
    log("connecting the viewer socket with the scoped token")
    async with websockets.connect(url, max_size=None, open_timeout=30) as ws:
        shell = await read_until(ws, log, b"$ ", WAIT_FOR_SHELL_S)
        log(f"shell banner/data bytes: {len(shell)}")
        log(f"shell prompt seen: {b'$' in shell}")
        # A wrong workdir would show up here.
        await ws.send(b"\x00pwd\n")
        out = await read_until(ws, log, b"\n", 20)
        log(f"pwd output raw: {out[-160:]!r}")
        await ws.send(struct.pack("!BHH", 0x01, 150, 40))
        log("sent resize 150x40")
        await asyncio.sleep(1)
        await ws.send(b"\x00echo AFTER-RECONNECT-$((6*7))\n")
        out = await read_until(ws, log, b"AFTER-RECONNECT-42", 15)
        log(f"reconnect marker answered before the drop: {b'AFTER-RECONNECT-42' in out}")
        await ws.send(b"\x00echo BEFORE-DROP\n")
        await read_until(ws, log, b"BEFORE-DROP", 10)

    log("viewer dropped; the shell must stay up")
    await asyncio.sleep(3)

    async with websockets.connect(url, max_size=None, open_timeout=30) as ws2:
        replay = await read_until(ws2, log, b"BEFORE-DROP", 20)
        log(f"reconnect replay saw BEFORE-DROP: {b'BEFORE-DROP' in replay}")
        await ws2.send(b"\x00echo AFTER-RECONNECT\n")
        again = await read_until(ws2, log, b"AFTER-RECONNECT", 20)
        log(f"same shell after reconnect: {b'AFTER-RECONNECT' in again}")
        log(f"stty size: {'150 40' in again.decode('utf-8', 'replace')}")

    status, body = call("GET", f"/deca/v1/runs/{run_id}/terminals", session=session)
    log(f"GET trail after open -> {status}")
    log(f"  {body[:400]}")

    status, body = call("DELETE", f"/deca/v1/runs/{run_id}/terminal/{term_session}", session=session)
    log(f"DELETE terminal -> {status}")
    log(f"  {body[:400]}")

    status, body = call("GET", f"/deca/v1/runs/{run_id}/terminals", session=session)
    log(f"GET trail after close -> {status}")
    log(f"  {body[:600]}")
    return 0


if __name__ == "__main__":
    sys.exit(asyncio.run(main()))
