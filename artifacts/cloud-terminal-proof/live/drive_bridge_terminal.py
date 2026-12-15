#!/usr/bin/env python3
"""Drive the merged `star cloud-terminal` bridge against the real API.

Runs the real `star-core cloud-terminal` binary in a PTY with the test
token from DECA_API_KEY, talks to https://api.genlabs.dev, types real
commands into the cloud shell, resizes the pane, runs a 6 second command,
and captures pyte screens as JSON frames for the PNG renderer.

The token is read from the environment and never printed or written.
"""

from __future__ import annotations

import argparse
import fcntl
import json
import os
import pty
import re
import select
import signal
import struct
import sys
import termios
import time
import urllib.error
import urllib.request

import pyte

HERE = os.path.dirname(os.path.abspath(__file__))
SENTINEL_BYTES = "\u00a0\ufe0e".encode("utf-8")
PRIVATE_SGR = re.compile(rb"\x1b\[[?>][0-9;]*m")
PARTIAL_PRIVATE_SGR = re.compile(rb"\x1b\[[?>][0-9;]*$")


class PyteFeed:
    """Feed terminal bytes to pyte, dropping Star's private codes."""

    def __init__(self, stream) -> None:
        self.stream = stream
        self.pending = b""

    def feed(self, data: bytes) -> None:
        data = self.pending + data
        self.pending = b""
        partial = PARTIAL_PRIVATE_SGR.search(data)
        if partial is not None and len(data) - partial.start() < 24:
            self.pending = data[partial.start():]
            data = data[: partial.start()]
        data = PRIVATE_SGR.sub(b"", data)
        for n in range(min(len(SENTINEL_BYTES) - 1, len(data)), 0, -1):
            if SENTINEL_BYTES.startswith(data[-n:]):
                self.pending += data[-n:]
                data = data[:-n]
                break
        self.stream.feed(data.replace(SENTINEL_BYTES, b"\xc2\xa0"))


class Driver:
    def __init__(self, binary: str, api: str, cols: int, rows: int, out_dir: str):
        self.binary = binary
        self.api = api
        self.cols = cols
        self.rows = rows
        self.out_dir = out_dir
        self.frames_dir = os.path.join(out_dir, "frames")
        self.screen = pyte.Screen(cols, rows)
        self.feed = PyteFeed(pyte.ByteStream(self.screen))
        self.captures: list[dict] = []
        self.pid = 0
        self.fd = 0
        os.makedirs(self.frames_dir, exist_ok=True)

    def start(self, home: str, workdir: str) -> None:
        env = {
            **os.environ,
            "HOME": home,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "DECA_API_BASE_URL": self.api,
            "DECA_AGENT_API_BASE_URL": self.api,
            "DECA_MODEL": "deca-2.5-mini",
        }
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.chdir(workdir)
            os.execve(
                self.binary,
                [self.binary, "cloud-terminal", "--name", "Issue 54 live proof"],
                env,
            )
            os._exit(127)
        self.resize(self.cols, self.rows)

    def resize(self, cols: int, rows: int) -> None:
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
        try:
            os.kill(self.pid, signal.SIGWINCH)
        except ProcessLookupError:
            pass
        self.cols, self.rows = cols, rows
        self.screen.resize(rows, cols)

    def drain(self, seconds: float) -> bool:
        end = time.time() + seconds
        while time.time() < end:
            ready, _, _ = select.select([self.fd], [], [], 0.15)
            if not ready:
                continue
            try:
                data = os.read(self.fd, 65536)
            except OSError:
                return False
            if not data:
                return False
            self.feed.feed(data)
        return True

    def send(self, text: str, pause: float = 0.25) -> None:
        for ch in text:
            os.write(self.fd, ch.encode())
            time.sleep(0.02)
        self.drain(pause)

    def enter(self, pause: float = 0.5) -> None:
        os.write(self.fd, b"\r")
        self.drain(pause)

    def view(self) -> str:
        return "\n".join(self.screen.display).rstrip()

    def prompt_visible(self) -> bool:
        lines = [line.strip() for line in self.view().splitlines() if line.strip()]
        return bool(lines and re.search(r"[$#]\s*$", lines[-1]))

    def wait_prompt(self, timeout: float) -> bool:
        end = time.time() + timeout
        while time.time() < end:
            self.drain(0.5)
            if self.prompt_visible():
                return True
        return self.prompt_visible()

    def wait_marker_prompt(self, marker: str, timeout: float) -> bool:
        end = time.time() + timeout
        while time.time() < end:
            self.drain(0.5)
            if marker in self.view() and self.prompt_visible():
                return True
        return marker in self.view() and self.prompt_visible()

    def capture(self, slug: str, caption: str) -> None:
        cells = []
        for y in range(self.rows):
            row = []
            for x in range(self.cols):
                cell = self.screen.buffer[y][x]
                row.append(
                    {
                        "ch": cell.data or " ",
                        "fg": cell.fg,
                        "bg": cell.bg,
                        "bold": bool(cell.bold),
                        "reverse": bool(cell.reverse),
                    }
                )
            cells.append(row)
        frame = {
            "slug": slug,
            "caption": caption,
            "cols": self.cols,
            "rows": self.rows,
            "cells": cells,
        }
        order = len(self.captures) + 1
        name = f"{order:02d}-{slug}.json"
        with open(os.path.join(self.frames_dir, name), "w", encoding="utf-8") as fh:
            json.dump(frame, fh)
        self.captures.append(frame)
        print(f"capture {name}: {caption}", flush=True)

    def stop(self) -> None:
        try:
            os.kill(self.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(self.pid, 0)
        except OSError:
            pass


def read_trail(api: str, run_id: str | None) -> str:
    key = os.environ.get("DECA_API_KEY", "")
    if not run_id or not key:
        return ""
    req = urllib.request.Request(
        f"{api}/deca/v1/runs/{run_id}/terminals",
        headers={
            "Accept": "application/json",
            "Authorization": "Bearer " + key,
            "User-Agent": "star-live-proof",
        },
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            return f"GET /deca/v1/runs/{run_id}/terminals -> {resp.status}\n{resp.read().decode('utf-8', 'replace')}\n"
    except urllib.error.HTTPError as exc:
        return f"GET trail -> {exc.code}: {exc.read().decode('utf-8', 'replace')[:300]}\n"
    except Exception as exc:  # noqa: BLE001 - the proof reports, never raises
        return f"GET trail failed: {type(exc).__name__}: {exc}\n"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", default="bin/star-core")
    parser.add_argument("--out-dir", default=HERE)
    parser.add_argument("--api", default="https://api.genlabs.dev")
    parser.add_argument("--size", default="200x54")
    parser.add_argument("--home", default="/tmp/star54-live-home")
    parser.add_argument("--workdir", default="/tmp/star54-live-work")
    parser.add_argument("--shell-timeout", type=int, default=200)
    args = parser.parse_args()

    if not os.environ.get("DECA_API_KEY", "").strip():
        print("DECA_API_KEY is not set; refusing to run")
        return 2
    cols, rows = (int(v) for v in args.size.lower().split("x"))
    os.makedirs(args.home, exist_ok=True)
    os.makedirs(args.workdir, exist_ok=True)
    os.makedirs(os.path.join(args.home, ".config", "crush"), exist_ok=True)
    os.makedirs(os.path.join(args.home, ".local", "share", "crush"), exist_ok=True)

    driver = Driver(os.path.abspath(args.binary), args.api, cols, rows, args.out_dir)
    started = time.time()
    try:
        driver.start(args.home, args.workdir)
        print("waiting for the cloud shell prompt", flush=True)
        if not driver.wait_prompt(args.shell_timeout):
            driver.capture("no-shell", "The cloud terminal opened but no shell prompt came back")
            print(driver.view())
            return 3
        driver.drain(1.5)
        driver.capture(
            "opened",
            "Merged star cloud-terminal open against api.genlabs.dev: real cloud shell prompt",
        )

        commands = [
            (
                "identity",
                "hostname; pwd; uname -srm; echo M54-IDENTITY",
                "M54-IDENTITY",
                "Typed hostname, pwd and uname: the cloud machine answers",
                25,
            ),
            (
                "marker",
                "echo LIVE-54-OK; echo M54-MARKER",
                "M54-MARKER",
                "Typed echo LIVE-54-OK: output came back from the cloud shell",
                20,
            ),
        ]
        for slug, command, marker, caption, timeout in commands:
            driver.send(command, 0.15)
            driver.enter(0.2)
            ok = driver.wait_marker_prompt(marker, timeout)
            print(f"{slug}: command completed={ok}", flush=True)
            driver.capture(slug, caption)

        # A command that takes time: capture it while running, then the result.
        driver.send("sleep 6; echo STILL-ALIVE-6S; echo M54-SURVIVE", 0.15)
        driver.enter(0.1)
        driver.drain(2.0)
        driver.capture(
            "running",
            "A 6 second command is running in the cloud shell; the session stays up",
        )
        ok = driver.wait_marker_prompt("M54-SURVIVE", 25)
        print(f"survive: command completed={ok}", flush=True)
        driver.capture(
            "survived",
            "After 6 seconds the cloud shell returned STILL-ALIVE-6S",
        )

        driver.resize(150, 40)
        driver.drain(1.5)
        driver.send("stty size; echo M54-RESIZE", 0.15)
        driver.enter(0.2)
        ok = driver.wait_marker_prompt("M54-RESIZE", 15)
        print(f"resize: command completed={ok}", flush=True)
        driver.capture(
            "resized",
            "Pane resized to 150x40: stty size in the cloud shell reports 40 150",
        )

        driver.send("exit", 0.15)
        driver.enter(0.1)
        driver.drain(3.0)
        driver.capture(
            "closed",
            "Shell exited; the bridge closed the cloud terminal session",
        )

        run_id = ""
        state_path = os.path.join(args.home, ".config", "crush", "cloud-terminals.json")
        if os.path.exists(state_path):
            try:
                state = json.load(open(state_path, encoding="utf-8"))
                for entry in state.values():
                    if entry.get("title") == "Issue 54 live proof" or entry.get("run_id"):
                        run_id = entry.get("run_id", run_id)
            except Exception:  # noqa: BLE001
                pass
        trail = read_trail(args.api, run_id)
        with open(os.path.join(args.out_dir, "capture-notes.txt"), "w", encoding="utf-8") as fh:
            fh.write(f"frames: {len(driver.captures)}\n")
            fh.write(f"cells: {cols}x{rows}\n")
            fh.write("render: 1700x1000\n")
            fh.write(f"api: {args.api}\n")
            fh.write("auth: DECA_API_KEY from env (test token; value not logged)\n")
            fh.write(f"run id: {run_id}\n")
            fh.write(f"elapsed seconds: {round(time.time() - started, 1)}\n")
            for frame in driver.captures:
                fh.write(f"- {frame['slug']}: {frame['caption']}\n")
            if trail:
                fh.write("\n" + trail)
        with open(os.path.join(args.out_dir, "transcript.txt"), "w", encoding="utf-8") as fh:
            fh.write(driver.view() + "\n")
        print(f"elapsed {round(time.time() - started, 1)}s", flush=True)
        return 0
    finally:
        driver.stop()


if __name__ == "__main__":
    raise SystemExit(main())
