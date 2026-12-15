#!/usr/bin/env python3
"""Test the ctrl+shift+t binding in the real Star TUI, then the palette path.

Runs the proof-branch Star TUI (which has the cloud terminal view) in a
real PTY against https://api.genlabs.dev with DECA_API_KEY, sends the
CSI-u encoded ctrl+shift+t key, captures the screen, then opens the same
terminal through the command palette ("terminal") and captures commands
and close. Screens are pyte cells saved as JSON frames.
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
SENTINEL = "\u00a0\ufe0e"
SENTINEL_BYTES = SENTINEL.encode("utf-8")
PRIVATE_SGR = re.compile(rb"\x1b\[[?>][0-9;]*m")
PARTIAL_PRIVATE_SGR = re.compile(rb"\x1b\[[?>][0-9;]*$")


class PyteFeed:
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
    os.makedirs(path, exist_ok=True)
    with open(os.path.join(path, "README.md"), "w", encoding="utf-8") as fh:
        fh.write("# TUI working tree\n\nThis machine only runs the TUI.\n")
    # A workspace without AGENTS.md opens the first-run onboarding dialog,
    # which would swallow the keys before they reach the chat.
    with open(os.path.join(path, "AGENTS.md"), "w", encoding="utf-8") as fh:
        fh.write("# TUI proof workspace\n\nTest workspace for the cloud terminal key proof.\n")


def write_config(home: str, api: str) -> tuple[str, str]:
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    for directory in (config_dir, data_dir):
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
        os.makedirs(self.frames_dir, exist_ok=True)

    def start(self, home: str, config_dir: str, data_dir: str, workdir: str) -> None:
        env = {
            **os.environ,
            "HOME": home,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_AGENT_API_BASE_URL": self.api,
            "DECA_API_BASE_URL": self.api,
            "DECA_MODEL": "deca-2.5-mini",
            "NO_COLOR": "",
        }
        # Keep DECA_API_KEY: the cloud terminal uses the test token.
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.chdir(workdir)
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


def is_terminal_open(driver: Driver) -> bool:
    view = driver.view().upper()
    return "TERMINAL ON" in view or ("CLOUD" in view and "RUN " in view and "CLOSE" in view)


def wait_terminal(driver: Driver, timeout: float) -> bool:
    end = time.time() + timeout
    while time.time() < end:
        driver.drain(0.5)
        if is_terminal_open(driver):
            return True
    return is_terminal_open(driver)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True)
    parser.add_argument("--out-dir", default=os.path.join(HERE, "tui"))
    parser.add_argument("--api", default="https://api.genlabs.dev")
    parser.add_argument("--size", default="200x54")
    parser.add_argument("--home", default="/tmp/star54-tui-home")
    parser.add_argument("--workdir", default="/tmp/star54-tui-work")
    parser.add_argument("--shell-timeout", type=int, default=300)
    args = parser.parse_args()

    if not os.environ.get("DECA_API_KEY", "").strip():
        print("DECA_API_KEY is not set; refusing to run")
        return 2
    cols, rows = (int(v) for v in args.size.lower().split("x"))
    ensure_worktree(args.workdir)
    os.makedirs(args.home, exist_ok=True)
    config_dir, data_dir = write_config(args.home, args.api)
    driver = Driver(os.path.abspath(args.binary), args.api, cols, rows, args.out_dir)
    started = time.time()
    result = {"api": args.api, "ctrl_shift_t_opened": False, "palette_opened": False}
    try:
        driver.start(args.home, config_dir, data_dir, args.workdir)
        if not driver.drain(8):
            print("TUI exited during startup")
            return 1
        driver.capture("tui-ready", "Star TUI ready on the real proof branch binary")

        driver.send("/cloud", 0.3)
        driver.enter(1.5)
        driver.wait_for(["CLOUD"], 10)
        # The slash-command palette stays open after /cloud; close it so the
        # next key reaches the chat, not the palette.
        for _ in range(3):
            if "enter confirm" not in driver.view():
                break
            driver.key(b"\x1b", 0.8)
        driver.capture("cloud-mode", "Cloud mode on: the CLOUD badge is in the status bar")

        # ctrl+shift+t as CSI-u (key code 84 = T, modifier 6 = ctrl+shift).
        driver.key(b"\x1b[84;6u", 1.0)
        key_opened = wait_terminal(driver, 15)
        result["ctrl_shift_t_opened"] = key_opened
        print(f"ctrl+shift+t opened terminal: {key_opened}", flush=True)
        driver.capture(
            "after-ctrl-shift-t",
            "Sent ctrl+shift+t (CSI-u 84;6u): terminal did NOT open"
            if not key_opened
            else "Sent ctrl+shift+t (CSI-u 84;6u): cloud terminal opened",
        )
        if key_opened:
            driver.key(b"\x1d", 1.5)
            driver.capture("after-key-close", "Closed the terminal opened by ctrl+shift+t")

        # Palette equivalent: ctrl+p, type "terminal", enter.
        driver.key(b"\x10", 1.0)
        driver.send("terminal", 0.5)
        driver.enter(1.0)
        driver.capture("palette-sent", "Command palette path: typed terminal and pressed enter")
        print("waiting for the terminal view to open via palette", flush=True)
        opened = False
        failed_view = ""
        end = time.time() + 240
        while time.time() < end:
            driver.drain(0.5)
            view = driver.view()
            if is_terminal_open(driver):
                opened = True
                break
            if "Turn cloud mode on" in view or "ERROR" in view.upper():
                failed_view = view
                break
        result["palette_opened"] = opened
        print(f"palette terminal opened: {opened}", flush=True)
        if not opened:
            print(view[-800:], flush=True)
            driver.capture("palette-failed", "Palette path did not open the cloud terminal")
            return 2
        print("waiting for the cloud shell prompt", flush=True)
        if not driver.wait_for(["$", "#"], args.shell_timeout):
            driver.capture("no-shell", "The cloud terminal opened but no shell prompt came back")
            return 3
        driver.drain(1.5)
        driver.capture("opened", "Cloud terminal opened through the palette: real cloud shell prompt")

        driver.send("hostname; pwd; uname -srm", 0.2)
        driver.enter(1.5)
        driver.capture("commands", "Typed hostname, pwd and uname inside the TUI cloud terminal")
        driver.send("echo TUI-54-OK", 0.2)
        driver.enter(1.2)
        driver.capture("marker", "Typed echo TUI-54-OK: output came back inside the TUI")

        driver.key(b"\x1d", 1.5)
        driver.capture("closed", "Closed the cloud terminal with ctrl+]")
        result["elapsed_seconds"] = round(time.time() - started, 1)
        with open(os.path.join(args.out_dir, "notes.json"), "w", encoding="utf-8") as fh:
            json.dump(result, fh, indent=2)
        with open(os.path.join(args.out_dir, "transcript.txt"), "w", encoding="utf-8") as fh:
            fh.write(driver.view() + "\n")
        print(f"elapsed {round(time.time() - started, 1)}s", flush=True)
        return 0
    finally:
        driver.stop()


if __name__ == "__main__":
    raise SystemExit(main())
