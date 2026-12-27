#!/usr/bin/env python3
"""Drive the real built Star core app through a fresh Watchtower open.

Captures:
  tui-watchtower-polish-01-fresh-open: first-ever look, old finished sessions
    are listed and none say "unread".
  tui-watchtower-polish-02-single-canvas: the same one canvas panned, with
    many cards and no "canvas page/pages" numbers in the footer.
  tui-watchtower-polish-03-new-unread: one new finished run after the first
    look is unread while the old sessions stay read.
"""
from __future__ import annotations

import fcntl
import json
import os
import pty
import select
import struct
import subprocess
import sys
import termios
import time
import urllib.request

import pyte
import pyte.screens as pyte_screens

_orig_sgr = pyte_screens.Screen.select_graphic_rendition


def _sgr(self, *args, private=False, **kwargs):
    return _orig_sgr(self, *args)


pyte_screens.Screen.select_graphic_rendition = _sgr

HERE = os.path.dirname(os.path.abspath(__file__))
PROOF = os.path.dirname(HERE)
FRAMES = os.path.join(PROOF, "frames")
GRIDS = os.path.join(PROOF, "grids")
LOGS = os.path.join(PROOF, "logs")
PORT = int(os.environ.get("WT_PORT", "8990"))
API = "http://127.0.0.1:%d" % PORT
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


def prepare_home():
    home = os.path.join(PROOF, "home")
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    work_dir = os.path.join(home, "work")
    for d in (config_dir, data_dir, work_dir):
        os.makedirs(d, exist_ok=True)
    # Start from an empty data folder, so this really is a first-ever look.
    for name in os.listdir(data_dir):
        path = os.path.join(data_dir, name)
        if os.path.isfile(path):
            os.remove(path)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "local": {
                "name": "Local Stub",
                "type": "openai-compat",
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
    if not os.path.isdir(os.path.join(work_dir, ".git")):
        os.system("git -C %s init -q" % work_dir)
    return home, config_dir, data_dir, work_dir


class Session:
    def __init__(self, binary):
        home, config_dir, data_dir, work_dir = prepare_home()
        self.data_dir = data_dir
        self.work_dir = work_dir
        self.env = {
            **os.environ,
            "HOME": home,
            "TMPDIR": os.path.join(PROOF, "tmp"),
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_AGENT_API_BASE_URL": API,
            "DECA_SESSION_ID": "owner@local.test",
        }
        for key in ("DECA_API_KEY", "DECA_AGENT_WORKER_TOKEN", "OPENCODE_API_KEY",
                    "OPENCODE_DEVICE_PEPPER", "SEAL_KEY", "TEST_SESSION_ID",
                    "DBPASS", "DBUSER", "DB_HOST", "DB_NAME", "DB_PORT",
                    "HF_TOKEN", "GITHUB_TOKEN"):
            self.env.pop(key, None)
        os.makedirs(self.env["TMPDIR"], exist_ok=True)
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

    def send(self, text, pause=0.6):
        for ch in text:
            os.write(self.fd, ch.encode())
            time.sleep(0.02)
        self.drain(pause)

    def enter(self, pause=1.0):
        os.write(self.fd, b"\r")
        self.drain(pause)

    def key(self, data, pause=0.5):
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
    def __init__(self):
        for d in (FRAMES, GRIDS, LOGS):
            os.makedirs(d, exist_ok=True)
        self.count = 0

    def snap(self, name, session):
        session.drain(0.5)
        self.count += 1
        stem = "tui-watchtower-polish-%02d-%s" % (self.count, name)
        view = session.view()
        with open(os.path.join(FRAMES, stem + ".txt"), "w") as fh:
            fh.write(view + "\n")
        with open(os.path.join(GRIDS, stem + ".json"), "w") as fh:
            json.dump(session.grid(), fh)
        print("frame", stem, flush=True)
        return view


def main():
    binary = os.path.abspath(sys.argv[1])
    rec = Recorder()
    log = open(os.path.join(LOGS, "fake-account.log"), "w")
    server = subprocess.Popen(
        [sys.executable, os.path.join(HERE, "fake_account.py"), str(PORT)],
        stdout=log, stderr=log,
    )
    time.sleep(0.6)
    s = Session(binary)
    try:
        s.drain(10)
        s.send("/watchtower", 0.6)
        s.enter(1.0)
        ok = s.wait_for("Watchtower", 30, 0.5)
        cards = s.wait_for("Cloud proof", 40, 0.5)
        s.drain(3)

        fresh = rec.snap("fresh-open", s)
        result = {"watchtower": ok, "cards": cards}
        result["fresh_unread_count"] = fresh.count("unread")
        result["fresh_has_page_numbers"] = "canvas " in fresh
        seen_path = os.path.join(s.work_dir, ".crush", "watchtower-seen.json")
        if not os.path.exists(seen_path):
            seen_path = os.path.join(s.data_dir, "watchtower-seen.json")
        result["seen_file_exists"] = os.path.exists(seen_path)
        result["seen_entries"] = 0
        if result["seen_file_exists"]:
            with open(seen_path) as fh:
                result["seen_entries"] = len(json.load(fh))
            with open(os.path.join(LOGS, "watchtower-seen-after-first-look.json"), "w") as fh:
                fh.write(open(seen_path).read())

        # Pan the one big canvas with the existing L/J keys.
        for _ in range(6):
            s.key(b"L", 0.15)
            s.key(b"J", 0.15)
        s.drain(0.8)
        panned = rec.snap("single-canvas", s)
        result["panned_has_canvas_label"] = "canvas " in panned
        result["panned_rows"] = len(panned.splitlines())

        # One new finished run after the first look must be unread.
        req = urllib.request.Request(
            API + "/control/new-finished",
            data=b"{}",
            method="POST",
            headers={"Content-Type": "application/json", "Authorization": "Bearer local-proof"},
        )
        with urllib.request.urlopen(req, timeout=10) as resp:
            result["new_run_status"] = resp.status
        s.drain(5)
        newer = rec.snap("new-unread", s)
        result["after_new_unread_count"] = newer.count("unread")
        result["old_cloud_proof_visible"] = "Cloud proof" in newer
        result["fresh_title_visible"] = "Fresh cloud proof" in newer
        print(json.dumps(result, indent=2), flush=True)
        with open(os.path.join(LOGS, "result.json"), "w") as fh:
            json.dump(result, fh, indent=2)
    finally:
        s.kill()
        server.terminate()
        try:
            server.wait(timeout=5)
        except subprocess.TimeoutExpired:
            server.kill()
        log.close()


if __name__ == "__main__":
    main()
