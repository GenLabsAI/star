#!/usr/bin/env python3
"""Drive the real Star binary in a pty against the local fake team API.

Usage: python3 drive.py <star-core> <out-dir> [flow]
flow: all (default) or one of owner, member, viewer, join, watch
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

import pyte
import pyte.screens as pyte_screens

_orig_sgr = pyte_screens.Screen.select_graphic_rendition


def _sgr(self, *args, private=False, **kwargs):
    return _orig_sgr(self, *args)


pyte_screens.Screen.select_graphic_rendition = _sgr

API = os.environ.get("TEAMS_FAKE_BASE", "http://127.0.0.1:8961")
HOME_ROOT = os.environ.get("TEAMS_DRIVE_HOME", "/tmp/star-teams-home")
EVIDENCE_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "frames")
GRID_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "grids")
FAKE_LOG = os.environ.get("TEAMS_FAKE_LOG", "/tmp/teams-fake-api.log")

# pyte colour names -> hex for render_tui.py.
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
    if not isinstance(value, str) or value == "default":
        return None
    if value.startswith("#"):
        return value
    # pyte stores 256-colour and 24-bit cells as six hex digits.
    if len(value) == 6:
        try:
            int(value, 16)
            return "#" + value
        except ValueError:
            pass
    return COLORS.get(value)


def prepare(name):
    home = os.path.join(HOME_ROOT, name)
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    work_dir = os.path.join(home, "work")
    for d in (config_dir, data_dir, work_dir):
        os.makedirs(d, exist_ok=True)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "local": {
                "name": "Local Mock",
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
        os.system("git -C %s remote add origin https://github.com/genlabsai/star.git" % work_dir)
    return home, config_dir, data_dir, work_dir


class Session:
    def __init__(self, binary, sid, name):
        home, config_dir, data_dir, work_dir = prepare(name)
        self.env = {
            **os.environ,
            "HOME": home,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_AGENT_API_BASE_URL": API,
            "DECA_SESSION_ID": sid,
            "DECA_MODEL": "cloud-demo",
            "DECA_MODEL_BASE_URL": API + "/v1",
            "DECA_MODEL_API_KEY": "model-key",
        }
        self.env.pop("DECA_API_KEY", None)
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

    def send(self, text, pause=1.0):
        for ch in text:
            os.write(self.fd, ch.encode())
            time.sleep(0.04)
        self.drain(pause)

    def enter(self, pause=1.2):
        os.write(self.fd, b"\r")
        self.drain(pause)

    def click(self, text, pause=1.0, after=1.2):
        self.send(text, pause)
        self.enter(after)

    def key(self, data, pause=1.0):
        os.write(self.fd, data)
        self.drain(pause)

    def repaint(self, pause=0.8):
        # A same-size resize makes Star repaint the full frame, so a
        # captured screen never keeps half of a previous paint.
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", 45, 140, 0, 0))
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


class Recorder:
    def __init__(self, out_dir, prefix):
        self.out_dir = out_dir
        self.prefix = prefix
        self.frames = []
        os.makedirs(EVIDENCE_DIR, exist_ok=True)
        os.makedirs(GRID_DIR, exist_ok=True)
        os.makedirs(out_dir, exist_ok=True)

    def snap(self, name, session):
        session.repaint()
        view = session.view()
        grid = session.grid()
        self.frames.append((name, view, grid))
        idx = len(self.frames)
        stem = "tui-teams-%s-%02d-%s" % (self.prefix, idx, name)
        with open(os.path.join(GRID_DIR, stem + ".json"), "w") as fh:
            json.dump(grid, fh)
        with open(os.path.join(EVIDENCE_DIR, stem + ".txt"), "w") as fh:
            fh.write(view + "\n")
        print("frame %02d: %s" % (idx, name), flush=True)

    def write(self):
        path = os.path.join(self.out_dir, self.prefix + ".txt")
        with open(path, "w") as fh:
            for name, view, _ in self.frames:
                fh.write("\n=== %s ===\n%s\n" % (name, view))
        print("wrote", path, "(%d frames)" % len(self.frames), flush=True)


def flow_owner(binary, rec, out_dir):
    s = Session(binary, "sid-owner", "owner")
    s.drain(9)
    s.click("/teams", 0.6, 2.5)
    rec.snap("teams-list", s)
    # first row is the Acme header; the first selectable row is its project.
    s.enter(2.0)
    rec.snap("team-threads", s)
    s.enter(3.0)
    rec.snap("team-thread-open", s)
    # back out and make an invite link from the teams dialog.
    s.click("/teams", 0.6, 2.5)
    s.key(b"i", 2.5)
    rec.snap("invite-link", s)
    # escape closes the invite dialog and leaves the chat usable.
    s.key(b"\x1b", 1.0)
    rec.snap("invite-closed", s)
    s.kill()


def flow_member(binary, rec, out_dir):
    s = Session(binary, "sid-member", "member")
    s.drain(9)
    s.click("/teams", 0.6, 2.5)
    rec.snap("member-teams-list", s)
    # Fake returns Acme (member) first, then Beta (owner).
    s.enter(2.0)
    rec.snap("member-team-threads", s)
    s.enter(3.0)
    rec.snap("member-thread-open", s)
    s.send("Please add a regression test for the cookie path.", 0.5)
    s.enter(6.0)
    rec.snap("member-prompt-sent", s)
    s.kill()


def flow_viewer(binary, rec, out_dir):
    s = Session(binary, "sid-viewer", "viewer")
    s.drain(9)
    s.click("/teams", 0.6, 2.5)
    rec.snap("viewer-teams-list", s)
    s.enter(2.0)
    rec.snap("viewer-team-threads", s)
    s.enter(3.0)
    rec.snap("viewer-thread-open", s)
    s.send("Can I send a prompt here?", 0.5)
    s.enter(2.0)
    rec.snap("viewer-refusal", s)
    s.kill()


def flow_join(binary, rec, out_dir, token):
    s = Session(binary, "sid-join", "join")
    s.drain(9)
    # Open the command palette, pick Accept Team Invite, paste the link.
    s.send("/", 1.2)
    s.send("accept", 0.8)
    rec.snap("accept-invite-palette", s)
    s.enter(1.2)
    rec.snap("accept-invite-dialog", s)
    link = API + "/teams/invite/accept?token=" + token
    s.send(link, 0.5)
    s.enter(3.0)
    rec.snap("invite-accepted", s)
    s.click("/teams", 0.5, 2.5)
    rec.snap("joined-teams-list", s)
    s.kill()


def flow_watch(binary, rec, out_dir):
    s = Session(binary, "sid-member", "watch")
    s.drain(9)
    s.click("/cloud work", 0.6, 2.5)
    rec.snap("watchtower-team-session", s)
    # Own row is newest, the Acme team row is second.
    s.key(b"\x1b[B", 0.8)
    s.enter(3.0)
    rec.snap("watchtower-opened-team", s)
    s.kill()


def latest_invite_token():
    token = ""
    try:
        with open(FAKE_LOG) as fh:
            for line in fh:
                try:
                    event = json.loads(line)
                except ValueError:
                    continue
                if event.get("kind") == "create_invite":
                    token = event.get("token", token)
    except OSError:
        pass
    return token or "tok-inv-1"


def main():
    binary = os.path.abspath(sys.argv[1])
    out_dir = os.path.abspath(sys.argv[2])
    which = sys.argv[3] if len(sys.argv) > 3 else "all"
    os.makedirs(out_dir, exist_ok=True)
    if which in ("all", "owner"):
        rec = Recorder(out_dir, "owner")
        flow_owner(binary, rec, out_dir)
        rec.write()
    if which in ("all", "member"):
        rec = Recorder(out_dir, "member")
        flow_member(binary, rec, out_dir)
        rec.write()
    if which in ("all", "viewer"):
        rec = Recorder(out_dir, "viewer")
        flow_viewer(binary, rec, out_dir)
        rec.write()
    if which in ("all", "join"):
        rec = Recorder(out_dir, "join")
        flow_join(binary, rec, out_dir, latest_invite_token())
        rec.write()
    if which in ("all", "watch"):
        rec = Recorder(out_dir, "watch")
        flow_watch(binary, rec, out_dir)
        rec.write()


if __name__ == "__main__":
    main()
