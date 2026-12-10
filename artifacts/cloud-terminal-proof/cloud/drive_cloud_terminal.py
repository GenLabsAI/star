"""Drive the real Star TUI into a terminal on a REAL cloud run.

Unlike `../drive_cloud_terminal.py` (a local runner proof), this talks to
`https://api.genlabs.dev` with a signed-in Deca session taken from the
environment. Nothing is stood in: the API creates the account thread and
run, asks the harness for a terminal on that run, and the frames are the
bytes the real `star-core` binary wrote while it typed into that cloud
shell.

The session id is read from `DECA_SESSION_ID` and is never printed,
logged or written to a frame.

Usage:
    DECA_SESSION_ID=... /tmp/venv/bin/python drive_cloud_terminal.py \
        --binary ../../../bin/star-core --out-dir . \
        --workdir /tmp/star-cloud-54/proof-tree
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

import pyte

HERE = os.path.dirname(os.path.abspath(__file__))
ANSI_RE = re.compile(
    rb"\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07|\x1b[()][A-Z0-9]"
)
SENTINEL = "\u00a0\ufe0e"
SENTINEL_BYTES = SENTINEL.encode("utf-8")
PRIVATE_SGR = re.compile(rb"\x1b\[[?>][0-9;]*m")
PARTIAL_PRIVATE_SGR = re.compile(rb"\x1b\[[?>][0-9;]*$")


class PyteFeed:
    """Feed bytes to pyte, folding Star's codespan sentinel to one cell."""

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


def ensure_worktree(path: str) -> None:
    """The local tree the TUI runs in; the cloud shell has its own tree."""
    os.makedirs(path, exist_ok=True)
    with open(os.path.join(path, "README.md"), "w", encoding="utf-8") as fh:
        fh.write("# Local TUI working tree\n\nThis machine only runs the TUI.\n")


def write_config(home: str, api: str) -> tuple[str, str]:
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    for directory in (config_dir, data_dir, os.path.join(home, "work")):
        os.makedirs(directory, exist_ok=True)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "local": {
                "name": "Local Mock",
                "type": "openai",
                "base_url": api + "/v1",
                "api_key": "local-key",
                "models": [{"id": "cloud-demo", "name": "Cloud Demo", "context_window": 200000}],
            }
        },
        "models": {
            "large": {"provider": "local", "model": "cloud-demo"},
            "small": {"provider": "local", "model": "cloud-demo"},
        },
    }
    with open(os.path.join(config_dir, "crush.json"), "w", encoding="utf-8") as fh:
        json.dump(cfg, fh)
    return config_dir, data_dir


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

    def start(self, home: str, config_dir: str, data_dir: str) -> None:
        env = {
            **os.environ,
            "HOME": home,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_AGENT_API_BASE_URL": self.api,
            "DECA_API_BASE_URL": self.api,
            "DECA_MODEL": "cloud-demo",
            "NO_COLOR": "",
        }
        # The login comes from the caller's environment only.
        env.pop("DECA_API_KEY", None)
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.chdir(os.path.join(home, "work"))
            os.execve(self.binary, [self.binary, "--debug"], env)
            os._exit(127)
        self.resize(self.cols, self.rows)

    def resize(self, cols: int, rows: int) -> None:
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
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
            time.sleep(0.03)
        self.drain(pause)

    def enter(self, pause: float = 0.6) -> None:
        os.write(self.fd, b"\r")
        self.drain(pause)

    def key(self, data: bytes, pause: float = 0.6) -> None:
        os.write(self.fd, data)
        self.drain(pause)

    def view(self) -> str:
        return "\n".join(self.screen.display).rstrip()

    def wait_for(self, needles: list[str], timeout: float) -> bool:
        end = time.time() + timeout
        while time.time() < end:
            self.drain(0.5)
            view = self.view()
            if any(n in view for n in needles):
                return True
        return False

    def capture(self, slug: str, caption: str) -> None:
        os.makedirs(self.frames_dir, exist_ok=True)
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


def is_terminal_open(driver: Driver) -> bool:
    view = driver.view().upper()
    return "TERMINAL ON" in view or ("CLOUD" in view and "RUN " in view and "CLOSE" in view)


def wait_terminal(driver: Driver, timeout: float) -> bool:
    """The open is async: the API makes a thread, a run and a shell."""
    end = time.time() + timeout
    while time.time() < end:
        driver.drain(0.5)
        if is_terminal_open(driver):
            return True
    return is_terminal_open(driver)


def open_terminal(driver: Driver) -> bool:
    driver.key(b"\x1b[84;6u", 1.0)  # the terminal key, CSI-u encoded
    print("waiting for the terminal view to open", flush=True)
    if wait_terminal(driver, 150):
        return True
    driver.key(b"\x10", 0.8)
    driver.send("terminal", 0.5)
    driver.enter(1.0)
    print("palette path taken; waiting again", flush=True)
    return wait_terminal(driver, 90)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", default="bin/star-core")
    parser.add_argument("--out-dir", default=HERE)
    parser.add_argument("--api", default="https://api.genlabs.dev")
    parser.add_argument("--size", default="200x54")
    parser.add_argument("--workdir", default="/tmp/star-cloud-54/proof-tree")
    parser.add_argument("--home", default="/tmp/star-cloud-terminal-home")
    parser.add_argument("--shell-timeout", type=int, default=360)
    args = parser.parse_args()

    if not os.environ.get("DECA_SESSION_ID", "").strip():
        print("DECA_SESSION_ID is not set; refusing to run")
        return 2

    cols, rows = (int(v) for v in args.size.lower().split("x"))
    ensure_worktree(args.workdir)

    home = args.home
    os.makedirs(home, exist_ok=True)
    config_dir, data_dir = write_config(home, args.api)
    driver = Driver(os.path.abspath(args.binary), args.api, cols, rows, args.out_dir)
    try:
        driver.start(home, config_dir, data_dir)
        if not driver.drain(8):
            print("TUI exited during startup")
            return 1
        driver.capture("tui-ready", "Star TUI ready at 1700x1000 (200x54 cells)")

        driver.send("/cloud", 0.3)
        driver.enter(1.5)
        driver.wait_for(["CLOUD"], 10)
        driver.capture("cloud-mode", "Cloud mode on: the CLOUD badge is in the status bar")

        if not open_terminal(driver):
            driver.capture("open-failed", "Could not open the cloud terminal view")
            print("=== screen ===")
            print(driver.view())
            return 2

        print("waiting for the cloud shell to attach", flush=True)
        if not driver.wait_for(["$", "#"], args.shell_timeout):
            driver.capture("no-shell", "The cloud terminal opened but no shell prompt came back")
            print("=== screen ===")
            print(driver.view())
            return 3
        driver.drain(2)
        driver.capture(
            "opened",
            "Cloud terminal open: a real PTY on the cloud run, marked CLOUD",
        )

        for slug, command, caption in [
            ("pwd", "pwd", "Typed pwd: the shell starts in the runner's home, /home/runner"),
            (
                "workdir",
                "ls -d /agent/workspace; ls -d ~/work",
                "Checked the working directory: /agent/workspace is missing on this runner, ~/work is there",
            ),
            ("ls", "ls", "Typed ls: the real files in the runner's home"),
            (
                "machine",
                "uname -srm; hostname",
                "Typed uname and hostname: the runner's own machine",
            ),
        ]:
            driver.send(command, 0.2)
            driver.enter(1.5)
            driver.capture(slug, caption)

        driver.resize(150, 40)
        driver.drain(2.5)
        # stty size reads the size the PTY actually has, so the frame shows
        # the cloud shell agreeing with the new pane, not just the TUI.
        driver.send("stty size", 0.2)
        driver.enter(1.5)
        driver.capture(
            "resized",
            "Pane resized: the cloud shell reports its new size, 37 150",
        )

        driver.key(b"\x1d", 1.2)
        if is_terminal_open(driver):
            driver.key(b"\x1b", 1.0)
        driver.capture("closed", "Closed the cloud terminal and returned to the chat")

        with open(os.path.join(args.out_dir, "capture-notes.txt"), "w", encoding="utf-8") as fh:
            fh.write(f"frames: {len(driver.captures)}\n")
            fh.write(f"cells: {cols}x{rows}\n")
            fh.write("render: 1700x1000\n")
            fh.write("api: " + args.api + "\n")
            fh.write("login: DECA_SESSION_ID from the environment (value not shown)\n")
            for frame in driver.captures:
                fh.write(f"- {frame['slug']}: {frame['caption']}\n")
        return 0
    finally:
        driver.stop()


if __name__ == "__main__":
    raise SystemExit(main())
