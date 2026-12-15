#!/usr/bin/env python3
"""Prove the real cloud terminal transport on api.genlabs.dev.

Opens a real run terminal with the test token in DECA_API_KEY, attaches
the viewer socket with the scoped token, waits for the shell, types a
command, resizes, disconnects while a 5 second command runs, reconnects,
reads the output, closes, and prints the open/close trail.

The token is read from the environment and never printed or written.
"""

from __future__ import annotations

import argparse
import asyncio
import json
import os
import struct
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

import websockets

API = "https://api.genlabs.dev"
WAIT_FOR_SHELL_S = 240


class Log:
    def __init__(self, path: str) -> None:
        self.fh = open(path, "w", encoding="utf-8")
        self.t0 = time.time()

    def __call__(self, line: str) -> None:
        stamp = f"[{time.time() - self.t0:5.1f}s] "
        print(stamp + line, flush=True)
        self.fh.write(stamp + line + "\n")
        self.fh.flush()


def call(method: str, path: str, body=None):
    key = os.environ["DECA_API_KEY"]
    headers = {
        "User-Agent": "star-live-proof",
        "Accept": "application/json",
        "Authorization": "Bearer " + key,
    }
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(API + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=120) as resp:
            return resp.status, resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read().decode("utf-8", "replace")


def redact(text: str) -> str:
    try:
        parsed = json.loads(text)
    except Exception:  # noqa: BLE001
        return text[:500]
    if isinstance(parsed, dict):
        for key in ("terminal_token", "runner_token", "run_token", "api_key"):
            if key in parsed:
                parsed[key] = "<redacted>"
    return json.dumps(parsed)[:900]


async def read_until(ws, buf: bytearray, needle: bytes, timeout: float) -> bool:
    end = time.time() + timeout
    while time.time() < end:
        try:
            msg = await asyncio.wait_for(ws.recv(), timeout=5)
        except asyncio.TimeoutError:
            continue
        if isinstance(msg, str):
            msg = msg.encode()
        if not msg:
            continue
        if msg[0] == 0x00:
            buf.extend(msg[1:])
            if needle in bytes(buf):
                return True
        elif msg[0] == 0x02:
            return False
    return needle in bytes(buf)


async def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--log-file", default=os.path.join(os.path.dirname(__file__), "transport.log"))
    args = parser.parse_args()
    log = Log(args.log_file)
    if not os.environ.get("DECA_API_KEY", "").strip():
        log("DECA_API_KEY is not set")
        return 2
    log(f"api: {API}")
    log("auth: DECA_API_KEY test token from env (value not shown)")

    status, body = call("POST", "/deca/v1/threads", {
        "project_key": "github.com/genlabsai/star",
        "source": "cloud",
        "title": "Issue 54 live transport proof",
    })
    log(f"POST /deca/v1/threads -> {status}")
    if status not in (200, 201):
        log(body[:300])
        return 1
    thread_id = json.loads(body)["thread"]["id"]

    status, body = call("POST", f"/deca/v1/threads/{thread_id}/runs", {
        "machine": "deca cloud",
        "model": "deca-2.5-mini",
    })
    log(f"POST /deca/v1/threads/<id>/runs -> {status}")
    if status not in (200, 201):
        log(body[:300])
        return 1
    run_id = json.loads(body)["run"]["id"]
    log(f"run id: {run_id}")

    status, body = call("POST", f"/deca/v1/runs/{run_id}/terminal", {"cols": 120, "rows": 32})
    log(f"POST /deca/v1/runs/<run_id>/terminal -> {status}")
    if status != 200:
        log(body[:600])
        return 1
    opened = json.loads(body)
    term_session = opened["session_id"]
    relay_host = urllib.parse.urlparse(opened["relay_url"]).netloc
    log(f"relay host: {relay_host}  session: {term_session}")
    log(f"workdir: {opened.get('workdir')}  command: {opened.get('command')}")
    log(f"expires: {opened.get('terminal_expires_at')}  token prefix: {opened.get('terminal_token', '')[:10]}")

    url = opened["relay_url"] + "?token=" + urllib.parse.quote(opened["terminal_token"])
    async with websockets.connect(url, max_size=None, open_timeout=30) as ws:
        buf = bytearray()
        ok = await read_until(ws, buf, b"$ ", WAIT_FOR_SHELL_S)
        log(f"shell prompt seen: {ok} bytes={len(buf)}")
        if not ok:
            log(bytes(buf).decode("utf-8", "replace")[-400:])
            return 1
        await ws.send(b"\x00hostname; pwd; uname -srm; echo LIVE-$((6*7))\n")
        ok = await read_until(ws, buf, b"LIVE-42", 30)
        log(f"command output marker LIVE-42 seen: {ok}")
        log("command output: " + bytes(buf).decode("utf-8", "replace")[-500:].replace("\r", "\\r").replace("\n", "\\n"))
        await ws.send(struct.pack("!BHH", 0x01, 150, 40))
        await asyncio.sleep(1)
        await ws.send(b"\x00stty size\n")
        ok = await read_until(ws, buf, b"40 150", 15)
        log(f"resize to 150x40 reported by stty size: {ok}")
        await ws.send(b"\x00sleep 5; echo AFTER-DROP-5S\n")
        await asyncio.sleep(1)
    log("viewer dropped while sleep 5 is running")

    await asyncio.sleep(5)
    async with websockets.connect(url, max_size=None, open_timeout=30) as ws2:
        replay = bytearray()
        ok = await read_until(ws2, replay, b"AFTER-DROP-5S", 25)
        log(f"reconnect replay saw AFTER-DROP-5S: {ok} bytes={len(replay)}")
        await ws2.send(b"\x00echo RECONNECT-$((6*7))\n")
        ok2 = await read_until(ws2, replay, b"RECONNECT-42", 20)
        log(f"same shell after reconnect answered RECONNECT-42: {ok2}")
        log("reconnect output: " + bytes(replay).decode("utf-8", "replace")[-500:].replace("\r", "\\r").replace("\n", "\\n"))

    status, body = call("GET", f"/deca/v1/runs/{run_id}/terminals")
    log(f"GET trail after reconnect -> {status} {redact(body)[:400]}")
    status, body = call("DELETE", f"/deca/v1/runs/{run_id}/terminal/{term_session}")
    log(f"DELETE terminal -> {status} {redact(body)[:300]}")
    status, body = call("GET", f"/deca/v1/runs/{run_id}/terminals")
    log(f"GET trail after close -> {status} {redact(body)[:500]}")
    return 0


if __name__ == "__main__":
    sys.exit(asyncio.run(main()))
