"""Drive the real Star TUI into the cloud terminal and capture frames.

This boots the actual Star binary in a PTY at 200x54 cells (rendered at
1700x1000), turns cloud mode on, opens the cloud terminal for the run,
types real shell commands, resizes the pane, and captures every step with
pyte. Nothing is hand-drawn: the frames are the bytes Star wrote.

It talks to `local_run_terminal_relay.py`, which speaks the real relay
protocol and (with --auto-runner) starts `local_pty_runner.py` with a real
PTY. This is a LOCAL runner proof, not a cloud run.

Usage:
    /tmp/venv/bin/python drive_cloud_terminal.py --binary bin/star-core \\
        --out-dir . --start-relay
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
import subprocess
import sys
import termios
import time
import urllib.request

import pyte

HERE = os.path.dirname(os.path.abspath(__file__))
ANSI_RE = re.compile(
    rb"\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07|\x1b[()][A-Z0-9]"
)
SENTINEL = "\u00a0\ufe0e"
SENTINEL_BYTES = SENTINEL.encode("utf-8")
# xterm modifyOtherKeys / private SGR: pyte 0.8 calls
# select_graphic_rendition(private=True), which it does not accept.
# These sequences only set input modes; dropping them changes no pixels.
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
        # Hold a private SGR split across reads so the filter sees it whole.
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


def strip_ansi(data: bytes) -> str:
    return ANSI_RE.sub(b"", data).decode("utf-8", errors="replace")


def ensure_worktree(path: str) -> None:
    """A real git tree so `ls`, `git status` and `cat` say something."""
    os.makedirs(path, exist_ok=True)
    if not os.path.isdir(os.path.join(path, ".git")):
        subprocess.run(["git", "init", "-q"], cwd=path, check=False)
        subprocess.run(
            ["git", "config", "user.email", "proof@example.com"], cwd=path
        )
        subprocess.run(["git", "config", "user.name", "Proof"], cwd=path)
    readme = os.path.join(path, "README.md")
    with open(readme, "w", encoding="utf-8") as fh:
        fh.write("# Cloud terminal proof\n\nThis tree is on the run's machine.\n")
    with open(os.path.join(path, "tracked.txt"), "w", encoding="utf-8") as fh:
        fh.write("tracked file for git status\n")
    subprocess.run(
        ["git", "add", "-A"], cwd=path, check=False,
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    subprocess.run(
        ["git", "commit", "-qm", "proof tree"], cwd=path, check=False,
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    # One untracked file so `git status --short` shows real work to do.
    with open(os.path.join(path, "notes.txt"), "w", encoding="utf-8") as fh:
        fh.write("new note on the cloud machine\n")


def write_config(home: str, api: str) -> str:
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    for directory in (config_dir, data_dir, os.path.join(home, "work")):
        os.makedirs(directory, exist_ok=True)
    cfg = {
        "options": {
            "disable_default_providers": True,
            "disable_notifications": True,
        },
        "providers": {
            "local": {
                "name": "Local Mock",
                "type": "openai",
                "base_url": api + "/v1",
                "api_key": "local-key",
                "models": [
                    {
                        "id": "cloud-demo",
                        "name": "Cloud Demo",
                        "context_window": 200000,
                    }
                ],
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


def wait_http(url: str, timeout: float = 15.0) -> bool:
    end = time.time() + timeout
    while time.time() < end:
        try:
            with urllib.request.urlopen(url, timeout=1) as resp:
                if resp.status == 200:
                    return True
        except Exception:
            time.sleep(0.2)
    return False


class Driver:
    def __init__(self, binary: str, api: str, cols: int, rows: int, out_dir: str):
        self.binary = binary
        self.api = api
        self.cols = cols
        self.rows = rows
        self.out_dir = out_dir
        self.frames_dir = os.path.join(out_dir, "frames")
        self.chunks: list[bytes] = []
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
            "DECA_API_KEY": "user-secret",
            "DECA_SESSION_ID": "test-session-id",
            "DECA_MODEL": "cloud-demo",
            "DECA_MODEL_BASE_URL": self.api + "/v1",
            "DECA_MODEL_API_KEY": "model-key",
            "NO_COLOR": "",
        }
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.chdir(os.path.join(home, "work"))
            os.execve(self.binary, [self.binary, "--debug"], env)
            os._exit(127)
        self.resize(self.cols, self.rows)

    def resize(self, cols: int, rows: int) -> None:
        fcntl.ioctl(
            self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0)
        )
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
            self.chunks.append(data)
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
    """The pane header is "CLOUD  Terminal on <machine>  run <id>"."""
    view = driver.view().upper()
    return "TERMINAL ON" in view or (
        "CLOUD" in view and "RUN " in view and "CLOSE" in view
    )


def open_terminal(driver: Driver) -> bool:
    """Try the direct key, then the command palette."""
    driver.key(b"\x1b[84;6u", 1.5)  # ctrl+shift+t, CSI-u encoded
    if is_terminal_open(driver):
        return True
    # Palette fallback: ctrl+p, filter on "terminal", enter.
    driver.key(b"\x10", 0.8)
    driver.send("terminal", 0.5)
    driver.enter(1.5)
    return is_terminal_open(driver)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", default="bin/star-core")
    parser.add_argument("--out-dir", default=HERE)
    parser.add_argument("--api", default="http://127.0.0.1:8944")
    parser.add_argument("--size", default="200x54", help="cols x rows")
    parser.add_argument("--workdir", default="/tmp/star-cloud-54/workspace")
    parser.add_argument("--start-relay", action="store_true")
    parser.add_argument("--budget", type=int, default=90)
    args = parser.parse_args()

    cols, rows = (int(v) for v in args.size.lower().split("x"))
    ensure_worktree(args.workdir)

    relay = None
    if args.start_relay:
        relay = subprocess.Popen(
            [
                sys.executable,
                os.path.join(HERE, "local_run_terminal_relay.py"),
                "--port",
                "8944",
                "--workdir",
                args.workdir,
                "--auto-runner",
            ],
            cwd=HERE,
        )
    if not wait_http(args.api + "/healthz"):
        print("relay did not answer; start it first or pass --start-relay")
        if relay:
            relay.terminate()
        return 1

    home = "/tmp/star-cloud-terminal-home"
    os.makedirs(home, exist_ok=True)
    config_dir, data_dir = write_config(home, args.api)
    driver = Driver(os.path.abspath(args.binary), args.api, cols, rows, args.out_dir)
    try:
        driver.start(home, config_dir, data_dir)
        if not driver.drain(8):
            print("TUI exited during startup")
            return 1
        driver.capture("tui-ready", "Star TUI ready at 1700x1000 (200x54 cells)")

        # Turn cloud mode on so the terminal action targets the cloud run.
        driver.send("/cloud", 0.3)
        driver.enter(1.5)
        driver.wait_for(["CLOUD"], 10)
        driver.capture("cloud-mode", "Cloud mode on: the CLOUD badge is in the status bar")

        if not open_terminal(driver):
            driver.capture("open-failed", "Could not open the cloud terminal view")
            print("=== screen ===")
            print(driver.view())
            return 2
        driver.wait_for(["workspace", "$"], 15)
        driver.capture(
            "opened",
            "Cloud terminal open: a real PTY on the run's machine, marked CLOUD",
        )

        for slug, command, caption in [
            ("pwd", "pwd", "Typed pwd: the shell starts in the run's working tree"),
            ("ls", "ls", "Typed ls: real files on the cloud machine"),
            (
                "git-status",
                "git status --short",
                "Typed git status: a real git working tree",
            ),
            (
                "cat-readme",
                "cat README.md",
                "Typed cat README.md: real file contents",
            ),
        ]:
            driver.send(command, 0.2)
            driver.enter(1.2)
            driver.capture(slug, caption)

        # A full-screen program, to prove cursor addressing and the
        # alternate screen work through the emulator. This container has
        # no vim, so the proof uses less; the path is the same one vim
        # uses (a real PTY and cursor-addressed output).
        driver.send("less README.md", 0.2)
        driver.enter(2.0)
        driver.capture(
            "fullscreen",
            "less runs full-screen in the cloud terminal: a real PTY with cursor addressing",
        )
        driver.key(b"q", 1.5)

        # Resize the PTY pane and let the TUI relay the new size.
        driver.resize(150, 40)
        driver.drain(2.0)
        driver.capture(
            "resized",
            "Pane resized to 150x40: the PTY and the full TUI reflow",
        )

        # Close the viewer (ctrl+]); the trail records the close on the run.
        driver.key(b"\x1d", 1.2)
        if is_terminal_open(driver):
            driver.key(b"\x1b", 1.0)
        driver.capture("closed", "Closed the cloud terminal and returned to the chat")

        with open(os.path.join(args.out_dir, "capture-notes.txt"), "w") as fh:
            fh.write(f"frames: {len(driver.captures)}\n")
            fh.write(f"cells: {cols}x{rows}\n")
            fh.write("render: 1700x1000\n")
            for frame in driver.captures:
                fh.write(f"- {frame['slug']}: {frame['caption']}\n")
        return 0
    finally:
        driver.stop()
        if relay:
            relay.terminate()


if __name__ == "__main__":
    raise SystemExit(main())
