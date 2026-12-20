#!/usr/bin/env python3
"""Drive the real Star binary in a pty against the local real GenlabsAPI.

Usage: python3 drive.py <star-core> <out-dir> [flow]
flow: all (default) or one of owner, join, member, private, direct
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

HERE = os.path.dirname(os.path.abspath(__file__))
WORK = os.path.dirname(HERE)
STAR_API = os.environ.get("TEAMS_STAR_API", "http://127.0.0.1:8000")
MODEL_API = os.environ.get("TEAMS_MODEL_API", "http://127.0.0.1:8970")
HOME_ROOT = os.path.join(WORK, "home")
EVIDENCE_DIR = os.environ.get("TEAMS_EVIDENCE_DIR", os.path.join(HERE, "frames"))
GRID_DIR = os.environ.get("TEAMS_GRID_DIR", os.path.join(HERE, "grids"))
SEED = json.load(open(os.path.join(HERE, "seed.json")))
TOKENS = os.path.join(HERE, "tokens.json")


def sid(name):
    return open(os.path.join(WORK, name + ".sid")).read().strip()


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

    def send(self, text, pause=0.8):
        for ch in text:
            os.write(self.fd, ch.encode())
            time.sleep(0.03)
        self.drain(pause)

    def enter(self, pause=1.2):
        os.write(self.fd, b"\r")
        self.drain(pause)

    def click(self, text, pause=0.5, after=1.2):
        self.send(text, pause)
        self.enter(after)

    def key(self, data, pause=1.0):
        os.write(self.fd, data)
        self.drain(pause)

    def repaint(self, pause=0.8):
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", 45, 140, 0, 0))
        self.drain(0.6)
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
        session.drain(0.4)
        view = session.view()
        grid = session.grid()
        self.frames.append((name, view, grid))
        idx = len(self.frames)
        stem = "tui-teams-real-%s-%02d-%s" % (self.prefix, idx, name)
        with open(os.path.join(GRID_DIR, stem + ".json"), "w") as fh:
            json.dump(grid, fh)
        with open(os.path.join(EVIDENCE_DIR, stem + ".txt"), "w") as fh:
            fh.write(view + "\n")
        print("frame %02d: %s" % (idx, name), flush=True)
        return view

    def write(self):
        path = os.path.join(self.out_dir, self.prefix + ".txt")
        with open(path, "w") as fh:
            for name, view, _ in self.frames:
                fh.write("\n=== %s ===\n%s\n" % (name, view))
        print("wrote", path, "(%d frames)" % len(self.frames), flush=True)


def load_tokens():
    try:
        return json.load(open(TOKENS))
    except Exception:
        return {}


def save_tokens(tokens):
    json.dump(tokens, open(TOKENS, "w"), indent=1)


def extract_invite_token(view):
    import re
    compact = re.sub(r"[\s│]+", "", view)
    m = re.search(r"/deca/v1/teams/invites/([A-Za-z0-9_-]+)/accept", compact)
    if m:
        return m.group(1)
    m = re.search(r"/teams/invite/accept\?token=([A-Za-z0-9_-]+)", compact)
    return m.group(1) if m else ""


def flow_owner(binary, rec, out_dir):
    s = Session(binary, sid("owner"), "owner")
    s.drain(9)
    # Teams list with member list.
    s.click("/teams", 0.5, 2.5)
    rec.snap("owner-teams-and-members", s)
    # First selectable row is the Acme header; i opens Invite by email.
    s.key(b"i", 1.5)
    rec.snap("owner-invite-by-email-dialog", s)
    s.send("member@local.test", 0.5)
    # second field is role; leave default member and confirm on last field.
    s.enter(0.4)
    s.enter(3.0)
    s.drain(1.0)
    view = rec.snap("owner-invite-link-for-member-email", s)
    token = extract_invite_token(view)
    tokens = load_tokens()
    tokens["member_invite"] = token
    save_tokens(tokens)
    s.key(b"\x1b", 0.8)
    s.kill()


def flow_join(binary, rec, out_dir):
    tokens = load_tokens()
    link = STAR_API + "/deca/v1/teams/invites/" + tokens.get("member_invite", "") + "/accept"
    def accept(sess, prefix):
        sess.send("/", 1.0)
        sess.send("accept", 0.8)
        sess.enter(1.2)
        rec.snap(prefix + "-accept-invite-dialog", sess)
        sess.send(link, 0.5)
        sess.enter(3.0)
        sess.drain(1.0)
        rec.snap(prefix + "-join-result", sess)

    # Different account tries the link first.
    s = Session(binary, sid("other"), "other")
    s.drain(9)
    accept(s, "other-account")
    s.kill()
    # Matching verified email accepts.
    s = Session(binary, sid("member"), "member")
    s.drain(9)
    accept(s, "member-email")
    s.click("/teams", 0.5, 2.5)
    rec.snap("member-teams-and-full-member-list", s)
    s.kill()


def flow_member(binary, rec, out_dir):
    s = Session(binary, sid("member"), "member")
    s.drain(9)
    s.click("/teams", 0.5, 2.5)
    rec.snap("member-teams-members", s)
    # First selectable row is the Acme header; enter lists all visible team threads.
    s.enter(2.0)
    rec.snap("member-team-threads-public-marker", s)
    s.enter(4.0)
    rec.snap("member-public-thread-open-read", s)
    s.send("Please add a regression test for the cookie path.", 0.5)
    s.enter(1.0)
    # Wait for runner dispatch through the local GitHub stub and hub question.
    for _ in range(20):
        s.drain(0.5)
        v = s.view()
        if "refresh route" in v or "Yes, cover refresh" in v:
            break
    rec.snap("member-public-thread-prompt-and-question", s)
    # Answer the single choice question with the first option.
    s.key(b"1", 1.0)
    rec.snap("member-public-thread-question-picked", s)
    s.enter(1.0)
    for _ in range(40):
        s.drain(0.5)
        v = s.view()
        if "Patching the login form" in v and "Cloud run finished" in v:
            break
    s.drain(0.5)
    rec.snap("member-public-thread-question-answered", s)
    s.kill()


def flow_private(binary, rec, out_dir):
    priv = SEED["private_thread"]
    # Team member not directly on the private thread cannot open it.
    s = Session(binary, sid("member"), "member")
    s.drain(9)
    s.send("/", 1.0)
    s.send("open team thread", 0.8)
    s.enter(1.2)
    rec.snap("member-open-thread-dialog", s)
    s.send(priv, 0.5)
    s.enter(3.0)
    s.drain(1.0)
    rec.snap("member-private-thread-refused", s)
    s.kill()


def flow_direct(binary, rec, out_dir):
    priv = SEED["private_thread"]
    s = Session(binary, sid("direct"), "direct")
    s.drain(9)
    s.click("/teams", 0.5, 2.5)
    rec.snap("direct-member-teams-and-members", s)
    s.enter(2.0)
    rec.snap("direct-team-threads-public-and-private", s)
    # The private thread is the second row; open it from the list.
    s.key(b"\x1b[B", 0.8)
    s.enter(4.0)
    s.drain(1.0)
    rec.snap("direct-private-thread-open", s)
    s.kill()


def main():
    binary = os.path.abspath(sys.argv[1])
    out_dir = os.path.abspath(sys.argv[2])
    which = sys.argv[3] if len(sys.argv) > 3 else "all"
    os.makedirs(out_dir, exist_ok=True)
    flows = [
        ("owner", flow_owner),
        ("join", flow_join),
        ("member", flow_member),
        ("private", flow_private),
        ("direct", flow_direct),
    ]
    if which != "all":
        flows = [f for f in flows if f[0] == which]
    for name, fn in flows:
        rec = Recorder(out_dir, name)
        fn(binary, rec, out_dir)
        rec.write()


if __name__ == "__main__":
    main()
