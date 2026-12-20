#!/usr/bin/env python3
"""Drive the real Star binary in a pty for the Watchtower answer proof."""
from __future__ import annotations

import fcntl
import json
import os
import pty
import select
import struct
import sys
import termios
import time

import pyte
import pyte.screens as pyte_screens

_orig_sgr = pyte_screens.Screen.select_graphic_rendition


def _sgr(self, *args, private=False, **kwargs):
    return _orig_sgr(self, *args)


pyte_screens.Screen.select_graphic_rendition = _sgr

HERE = os.path.dirname(os.path.abspath(__file__))
WORK = os.path.join(HERE, "thread-proof")
STAR_API = os.environ.get("STAR_API", "http://127.0.0.1:8000")
MODEL_API = os.environ.get("MODEL_API", "http://127.0.0.1:8970")
EVIDENCE_DIR = os.path.join(WORK, "frames")
GRID_DIR = os.path.join(WORK, "grids")


def sid(name):
    return open(os.path.join(HERE, name + ".sid")).read().strip()


COLORS = {
    "black": "#1c1c1c", "red": "#d75f5f", "green": "#87af87", "brown": "#d7af5f",
    "blue": "#5f87d7", "magenta": "#af87d7", "cyan": "#5fafaf", "white": "#d0d0d0",
    "brightblack": "#6c6c6c", "brightred": "#ff8787", "brightgreen": "#afd787",
    "brightbrown": "#ffd787", "brightblue": "#87afff", "brightmagenta": "#d7afff",
    "brightcyan": "#87d7d7", "brightwhite": "#ffffff",
}


def color(value):
    if not isinstance(value, str) or value == "default":
        return None
    if value.startswith("#"):
        return value
    if len(value) == 6:
        try:
            int(value, 16)
            return "#" + value
        except ValueError:
            pass
    return COLORS.get(value)


def prepare(name):
    home = os.path.join(WORK, "home", name)
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    work_dir = os.path.join(home, "work")
    for d in (config_dir, data_dir, work_dir):
        os.makedirs(d, exist_ok=True)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "local": {
                "name": "Local Stub",
                "type": "openai-compat",
                "base_url": MODEL_API + "/v1",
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
    if not os.path.isdir(os.path.join(work_dir, ".git")):
        os.system("git -C %s init -q" % work_dir)
        os.system("git -C %s remote add origin https://github.com/genlabsai/star.git" % work_dir)
    return home, config_dir, data_dir, work_dir


class Session:
    def __init__(self, binary, sid_value, name):
        home, config_dir, data_dir, work_dir = prepare(name)
        self.env = {
            **os.environ,
            "HOME": home,
            "TMPDIR": os.path.join(WORK, "tmp"),
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_AGENT_API_BASE_URL": STAR_API,
            "DECA_SESSION_ID": sid_value,
            "DECA_MODEL": "cloud-demo",
            "DECA_MODEL_BASE_URL": MODEL_API + "/v1",
            "DECA_MODEL_API_KEY": "model-key",
        }
        # Never let the live account or a production database reach this proof.
        for key in ("DECA_API_KEY", "DECA_AGENT_WORKER_TOKEN", "OPENCODE_API_KEY", "OPENCODE_DEVICE_PEPPER", "SEAL_KEY", "TEST_SESSION_ID", "DBPASS", "DBUSER", "DB_HOST", "DB_NAME", "DB_PORT", "HF_TOKEN", "GITHUB_TOKEN"):
            self.env.pop(key, None)
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.chdir(work_dir)
            os.execve(binary, [binary], self.env)
            os._exit(127)
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", 45, 140, 0, 0))
        self.screen = pyte.Screen(140, 45)
        self.stream = pyte.ByteStream(self.screen)

    def drain(self, seconds):
        end = time.time() + seconds
        while time.time() < end:
            r, _, _ = select.select([self.fd], [], [], 0.1)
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

    def send(self, text, pause=0.8):
        for ch in text:
            os.write(self.fd, ch.encode())
            time.sleep(0.03)
        self.drain(pause)

    def enter(self, pause=1.2):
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

    def wait_for(self, needle, tries=30, step=0.5):
        for _ in range(tries):
            self.drain(step)
            if needle in self.view():
                return True
        return False

    def kill(self):
        try:
            os.kill(self.pid, 9)
        except ProcessLookupError:
            pass


class Recorder:
    def __init__(self, out_dir):
        self.out_dir = out_dir
        self.frames = []
        os.makedirs(EVIDENCE_DIR, exist_ok=True)
        os.makedirs(GRID_DIR, exist_ok=True)
        os.makedirs(out_dir, exist_ok=True)

    def snap(self, name, session):
        session.drain(0.3)
        view = session.view()
        grid = session.grid()
        self.frames.append((name, view))
        idx = len(self.frames)
        stem = "tui-watchtower-thread-%02d-%s" % (idx, name)
        with open(os.path.join(GRID_DIR, stem + ".json"), "w") as fh:
            json.dump(grid, fh)
        with open(os.path.join(EVIDENCE_DIR, stem + ".txt"), "w") as fh:
            fh.write(view + "\n")
        print("frame %02d: %s" % (idx, name), flush=True)
        return view

    def write(self, prefix):
        path = os.path.join(self.out_dir, prefix + ".txt")
        with open(path, "w") as fh:
            for name, view in self.frames:
                fh.write("\n=== %s ===\n%s\n" % (name, view))
        print("wrote", path)


def main():
    binary = os.path.abspath(sys.argv[1])
    out_dir = os.path.abspath(sys.argv[2])
    mode = sys.argv[3] if len(sys.argv) > 3 else "all"
    rec = Recorder(out_dir)
    if mode in ("all", "viewer"):
        v = Session(binary, sid("viewer"), "viewer")
        v.drain(9)
        rec.snap("viewer-home", v)
        v.send("/watchtower", 0.8)
        v.enter(1.0)
        v.wait_for("read-only", tries=20, step=0.5)
        rec.snap("viewer-read-only-card", v)
        v.kill()
    if mode in ("all", "owner"):
        s = Session(binary, sid("owner"), "owner")
        s.drain(9)
        s.send("/watchtower", 0.8)
        s.enter(1.0)
        ok = s.wait_for("Should the fix also cover", tries=30, step=0.5)
        print("waiting card visible:", ok, flush=True)
        rec.snap("before-waiting-card", s)
        s.enter(1.0)
        s.wait_for("type your answer", tries=10, step=0.3)
        rec.snap("card-open-form", s)
        s.key(b"1", 1.0)
        rec.snap("form-option-picked", s)
        os.write(s.fd, b"\r")
        # Try to catch the sending frame quickly, then wait for the result.
        s.drain(0.02)
        rec.snap("right-after-send", s)
        s.wait_for("Answered", tries=30, step=0.4)
        rec.snap("after-answered", s)
        s.wait_for("Patching the login form", tries=40, step=0.5)
        rec.snap("run-carried-on", s)
        # Wait for the finished run to settle on the canvas.
        s.drain(3.0)
        rec.snap("after-run-finished", s)
        s.kill()
    if mode == "failure":
        import requests
        seed = json.load(open(os.path.join(WORK, "seed-failure.json")))
        s = Session(binary, sid("owner"), "owner")
        s.drain(9)
        s.send("/watchtower", 0.8)
        s.enter(1.0)
        ok = s.wait_for("Should the fix also cover", tries=30, step=0.5)
        print("failure card visible:", ok, flush=True)
        rec.snap("failure-before-waiting-card", s)
        s.enter(1.0)
        s.wait_for("type your answer", tries=10, step=0.3)
        rec.snap("failure-form-open", s)
        s.key(b"1", 1.0)
        # Stop the run through the real API so the pending question is gone.
        owner = open(os.path.join(HERE, "owner.sid")).read().strip()
        r = requests.post(
            "http://127.0.0.1:8000/deca/v1/threads/%s/cancel" % seed["thread_id"],
            cookies={"sessionid": owner}, json={}, timeout=20,
        )
        print("cancel status:", r.status_code, flush=True)
        os.write(s.fd, b"\r")
        s.drain(0.8)
        s.wait_for("Could not send the answer", tries=30, step=0.4)
        rec.snap("failure-plain-reason", s)
        s.kill()
    rec.write("watchtower-thread-answer")


if __name__ == "__main__":
    main()
