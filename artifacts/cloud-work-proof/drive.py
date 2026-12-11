#!/usr/bin/env python3
"""Drive the real Star binary through cloud work, close it, and reopen it.

This uses the stand-in account API in standin_api.py, not the GenLabs API
and not a cloud machine: it proves the Star side of GenLabsAI/star#42 (the
list reads the account's runs, and opening one rebuilds the finished
turn from its event log), not that a cloud turn ran.

  python3 drive.py <star-core> <out.txt>
"""

from __future__ import annotations

import fcntl
import json
import os
import pty
import re
import select
import struct
import sys
import termios
import time

import pyte
import pyte.screens as pyte_screens

# pyte 0.8.2 raises when an SGR sequence carries a private marker, which
# the Bubble Tea renderer sends. The marker does not change a colour, so
# accept and ignore it; the rest of the screen still parses.
_orig_sgr = pyte_screens.Screen.select_graphic_rendition


def _sgr(self, *args, private=False, **kwargs):
    return _orig_sgr(self, *args)


pyte_screens.Screen.select_graphic_rendition = _sgr

ANSI_RE = re.compile(rb"\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07|\x1b[()][A-Z0-9]")

API = os.environ.get("MOCK_API_BASE", "http://127.0.0.1:8952")

# pyte names to hex, so render_tui.py can paint the captured screen.
COLORS = {
    "black": "#1c1c1c",
    "red": "#d75f5f",
    "green": "#87af87",
    "brown": "#d7af5f",
    "blue": "#5f87d7",
    "magenta": "#af87d7",
    "cyan": "#5fafaf",
    "white": "#d0d0d0",
    "brightblack": "#6c6c6c",
    "brightred": "#ff8787",
    "brightgreen": "#afd787",
    "brightbrown": "#ffd787",
    "brightblue": "#87afff",
    "brightmagenta": "#d7afff",
    "brightcyan": "#87d7d7",
    "brightwhite": "#ffffff",
}


def color(value):
    if not isinstance(value, str):
        return None
    return COLORS.get(value)

HOME = os.environ.get("DRIVE_HOME", "/tmp/star-cloud-work-home")


def prepare():
    config_dir = os.path.join(HOME, ".config", "crush")
    data_dir = os.path.join(HOME, ".local", "share", "crush")
    work_dir = os.path.join(HOME, "work")
    for d in (config_dir, data_dir, work_dir):
        os.makedirs(d, exist_ok=True)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "local": {
                "name": "Local Mock",
                "type": "openai",
                "base_url": API + "/v1",
                "api_key": "local-key",
                "models": [{"id": "cloud-demo", "name": "Cloud Demo", "context_window": 200000}],
            },
        },
        "models": {
            "large": {"provider": "local", "model": "cloud-demo"},
            "small": {"provider": "local", "model": "cloud-demo"},
        },
    }
    with open(os.path.join(config_dir, "crush.json"), "w") as fh:
        json.dump(cfg, fh)
    # The recorder needs a project key, which comes from the git remote.
    if not os.path.isdir(os.path.join(work_dir, ".git")):
        os.system("git -C %s init -q" % work_dir)
        os.system("git -C %s remote add origin https://github.com/genlabsai/star.git" % work_dir)
    return config_dir, data_dir, work_dir


class Session:
    def __init__(self, binary, config_dir, data_dir, work_dir):
        env = {
            **os.environ,
            "HOME": HOME,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_AGENT_API_BASE_URL": API,
            "DECA_SESSION_ID": "sid-test",
            "DECA_MODEL": "cloud-demo",
            "DECA_MODEL_BASE_URL": API + "/v1",
            "DECA_MODEL_API_KEY": "model-key",
        }
        env.pop("DECA_API_KEY", None)
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.chdir(work_dir)
            os.execve(binary, [binary], env)
            os._exit(127)
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", 45, 140, 0, 0))
        self.screen = pyte.Screen(140, 45)
        self.stream = pyte.ByteStream(self.screen)

    def drain(self, seconds):
        end = time.time() + seconds
        while time.time() < end:
            r, _, _ = select.select([self.fd], [], [], 0.2)
            if not r:
                continue
            try:
                data = os.read(self.fd, 65536)
            except OSError:
                return False
            if not data:
                return False
            self.stream.feed(data)
        return True

    def click(self, text, pause=1.2):
        for ch in text:
            os.write(self.fd, ch.encode())
            time.sleep(0.04)
        self.drain(pause)
        os.write(self.fd, b"\r")
        self.drain(pause)

    def key(self, data, pause=1.0):
        os.write(self.fd, data)
        self.drain(pause)

    def view(self):
        return "\n".join(self.screen.display).rstrip()

    def grid(self):
        rows = []
        for y in range(self.screen.lines):
            row = []
            for x in range(self.screen.columns):
                cell = self.screen.buffer[y][x]
                row.append({"ch": cell.data or " ", "fg": color(cell.fg), "bg": color(cell.bg)})
            rows.append(row)
        return rows

    def kill(self):
        try:
            os.kill(self.pid, 9)
        except ProcessLookupError:
            pass


def main():
    binary = sys.argv[1]
    out_path = sys.argv[2]
    config_dir, data_dir, work_dir = prepare()
    frames = []

    first = Session(binary, config_dir, data_dir, work_dir)
    first.drain(9)
    frames.append(("1. star just opened", first.view(), first.grid()))

    first.click("/cloud work", 1.0)
    frames.append(("2. cloud work: one running, one finished", first.view(), first.grid()))

    first.key(b"\x1b[B", 1.0)  # newest first: the finished run is second
    first.key(b"\r", 3.5)
    frames.append(("3. opened: the finished turn, read from the account", first.view(), first.grid()))

    # Closing the app must not cancel anything: the record is the account's.
    first.kill()
    time.sleep(1.0)

    second = Session(binary, config_dir, data_dir, work_dir)
    second.drain(9)
    second.click("/cloud work", 1.0)
    frames.append(("4. reopened: the same work is still there", second.view(), second.grid()))
    second.key(b"\x1b[B", 1.0)
    second.key(b"\r", 3.5)
    frames.append(("5. reopened: the same finished turn and steps", second.view(), second.grid()))
    second.kill()

    with open(out_path, "w") as fh:
        for name, view, _ in frames:
            fh.write("\n=== %s ===\n%s\n" % (name, view))

    grid_dir = os.path.join(os.path.dirname(os.path.abspath(out_path)), "grids")
    os.makedirs(grid_dir, exist_ok=True)
    for index, (_, _, grid) in enumerate(frames, start=1):
        with open(os.path.join(grid_dir, "tui-cloud-work-%02d.json" % index), "w") as fh:
            json.dump(grid, fh)
    print("wrote %s (%d frames)" % (out_path, len(frames)))


if __name__ == "__main__":
    main()
