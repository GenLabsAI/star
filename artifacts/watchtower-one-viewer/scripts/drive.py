#!/usr/bin/env python3
"""Drive the real built Star TUI through Watchtower into the one chat viewer.

Flow against the local backend:
  1. Type a local prompt. The local model replies OK.
  2. Start a cloud run and leave it waiting on a question.
  3. Open Watchtower with /watchtower. The dashboard shows both cards.
  4. Select the local card (Down from the cloud card), press Enter, and
     capture the normal chat viewer with the local transcript.
  5. Open /watchtower again, press Enter on the cloud card, and capture the
     same normal chat viewer with the cloud transcript and inline question.
"""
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
import urllib.request

import pyte
import pyte.screens as pyte_screens

_orig_sgr = pyte_screens.Screen.select_graphic_rendition


def _sgr(self, *args, private=False, **kwargs):
    return _orig_sgr(self, *args)


pyte_screens.Screen.select_graphic_rendition = _sgr

HERE = os.path.dirname(os.path.abspath(__file__))
PROOF = os.path.dirname(HERE)
STAR_API = os.environ.get("STAR_API", "http://127.0.0.1:8977")
MODEL_API = os.environ.get("MODEL_API", "http://127.0.0.1:8978")
FRAMES = os.path.join(PROOF, "frames")
GRIDS = os.path.join(PROOF, "grids")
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
    home = os.path.join(PROOF, "home", name)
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
    def __init__(self, binary, name):
        home, config_dir, data_dir, work_dir = prepare(name)
        self.env = {
            **os.environ,
            "HOME": home,
            "TMPDIR": os.path.join(PROOF, "tmp"),
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_AGENT_API_BASE_URL": STAR_API,
            "DECA_SESSION_ID": "owner@local.test",
            "DECA_MODEL": "cloud-demo",
            "DECA_MODEL_BASE_URL": MODEL_API + "/v1",
            "DECA_MODEL_API_KEY": "model-key",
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

    def key(self, data, pause=0.6):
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
        os.makedirs(FRAMES, exist_ok=True)
        os.makedirs(GRIDS, exist_ok=True)
        self.count = 0

    def snap(self, name, session):
        session.drain(0.4)
        self.count += 1
        stem = "tui-%02d-%s" % (self.count, name)
        view = session.view()
        with open(os.path.join(FRAMES, stem + ".txt"), "w") as fh:
            fh.write(view + "\n")
        with open(os.path.join(GRIDS, stem + ".json"), "w") as fh:
            json.dump(session.grid(), fh)
        print("frame", stem, flush=True)
        return view


def start_cloud_run():
    req = urllib.request.Request(
        STAR_API + "/deca/v1/threads/thread-local-1/prompt",
        data=json.dumps({"prompt": "Cloud proof: wait for the owner."}).encode(),
        method="POST",
        headers={"Content-Type": "application/json", "Authorization": "Bearer local-proof"},
    )
    with urllib.request.urlopen(req, timeout=20) as resp:
        print("cloud prompt", resp.status, flush=True)


def main():
    binary = os.path.abspath(sys.argv[1])
    rec = Recorder()
    s = Session(binary, "owner")
    s.drain(9)
    rec.snap("startup", s)

    # 1. Local turn in the normal chat.
    s.send("Remember the proof word LOCAL-48. Reply with exactly OK.")
    s.enter(0.8)
    local_ok = s.wait_for("Remember the proof word LOCAL-48", 40, 0.5)
    # The local model replies OK in the transcript.
    ok = s.wait_for("OK", 20, 0.5)
    print("local prompt shown:", local_ok, "reply shown:", ok, flush=True)
    rec.snap("local-turn", s)

    # 2. Cloud run waiting on a question.
    start_cloud_run()
    time.sleep(1.5)

    # 3. Open Watchtower and show both cards.
    s.send("/watchtower", 0.6)
    s.enter(1.2)
    shown = s.wait_for("Watchtower", 30, 0.5)
    cloud_card = s.wait_for("Local cloud check", 40, 0.5)
    local_card = s.wait_for("Local Watchtower session", 40, 0.5)
    print("watchtower:", shown, "cloud card:", cloud_card, "local card:", local_card, flush=True)
    rec.snap("watchtower-dashboard", s)

    # 4. Default card is the waiting cloud card. Down picks the local card.
    s.key(b"j", 0.6)
    rec.snap("watchtower-local-selected", s)
    s.enter(1.5)
    local_view = s.wait_for("Remember the proof word LOCAL-48", 30, 0.5)
    left_dashboard = not s.view().lstrip().startswith("Watchtower  ")
    print("local viewer opened:", local_view, "left dashboard:", left_dashboard, flush=True)
    rec.snap("local-session-chat-viewer", s)

    # 5. Open Watchtower again; the waiting cloud card is first.
    s.send("", 0.2)
    for ch in "/watchtower":
        os.write(s.fd, ch.encode())
        time.sleep(0.02)
    s.drain(0.5)
    s.enter(1.2)
    s.wait_for("Watchtower", 30, 0.5)
    rec.snap("watchtower-second-open", s)
    s.enter(1.8)
    cloud_view = s.wait_for("Local cloud check", 30, 0.5)
    question = s.wait_for("Approve local cloud check?", 40, 0.5)
    left_again = not s.view().lstrip().startswith("Watchtower  ")
    print("cloud viewer opened:", cloud_view, "question form:", question, "left dashboard:", left_again, flush=True)
    time.sleep(1.0)
    rec.snap("cloud-session-chat-viewer", s)

    s.kill()


if __name__ == "__main__":
    main()
