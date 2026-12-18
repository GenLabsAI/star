#!/usr/bin/env python3
"""Live TUI proof for /share from the real Star binary (star#44).

Starts the real binary in a 140x45 PTY with a real Deca model, runs one
local turn, then types /share comment, reads the public link without a
credential, turns the link off with /share off, and confirms the old link
is 404. Writes the log and frames next to this script.
"""

from __future__ import annotations

import fcntl
import glob
import json
import os
import pty
import re
import select
import struct
import sys
import termios
import time
import urllib.error
import urllib.request

import pyte
import pyte.screens as pyte_screens

_orig_sgr = pyte_screens.Screen.select_graphic_rendition


def _sgr(self, *args, private=False, **kwargs):
    return _orig_sgr(self, *args)


pyte_screens.Screen.select_graphic_rendition = _sgr

BASE = "https://api.genlabs.dev"
MODEL_BASE = BASE + "/deca/v1"
MODEL = "deca-2.6-mini"
PROMPT = "Reply with the single word READY and nothing else."
OUT = os.path.dirname(os.path.abspath(__file__))
HOME = os.environ.get("DRIVE_HOME", "/tmp/star-share-proof-home")


def enroll():
    signals = {
        "machine_id": "star-share-proof",
        "host_id": "star-share-proof",
        "hostname": "star-share-proof",
        "cpu": "star-share-proof",
        "os": "linux",
    }
    req = urllib.request.Request(
        BASE + "/deca/v1/opencode/enroll",
        data=json.dumps({"signals": signals}).encode(),
        method="POST",
    )
    req.add_header("Content-Type", "application/json")
    req.add_header("User-Agent", "star-share-probe")
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.loads(resp.read())["api_key"]


class Session:
    def __init__(self, binary, config_dir, data_dir, work_dir, model_key):
        env = {
            **os.environ,
            "HOME": HOME,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
        }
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

    def send(self, text, pause=1.0, per_char=0.03):
        for ch in text:
            os.write(self.fd, ch.encode())
            time.sleep(per_char)
        self.drain(pause)

    def enter(self, pause=1.5):
        os.write(self.fd, b"\r")
        self.drain(pause)

    def view(self):
        return "\n".join(self.screen.display).rstrip()

    def grid(self):
        rows = []
        for y in range(self.screen.lines):
            row = []
            for x in range(self.screen.columns):
                cell = self.screen.buffer[y][x]
                row.append({"ch": cell.data or " ", "fg": cell.fg, "bg": cell.bg})
            rows.append(row)
        return rows

    def kill(self):
        try:
            os.kill(self.pid, 9)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(self.pid, 0)
        except ChildProcessError:
            pass


def prepare(model_key):
    config_dir = os.path.join(HOME, ".config", "crush")
    data_dir = os.path.join(HOME, ".local", "share", "crush")
    work_dir = os.path.join(HOME, "work")
    for d in (config_dir, data_dir, work_dir):
        os.makedirs(d, exist_ok=True)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "deca": {
                "name": "Deca",
                "type": "openai-compat",
                "base_url": MODEL_BASE,
                "api_key": model_key,
                "models": [{"id": MODEL, "name": "Deca 2.6 Mini", "context_window": 200000}],
            },
        },
        "models": {
            "large": {"provider": "deca", "model": MODEL},
            "small": {"provider": "deca", "model": MODEL},
        },
    }
    with open(os.path.join(config_dir, "crush.json"), "w") as fh:
        json.dump(cfg, fh)
    if not os.path.isdir(os.path.join(work_dir, ".git")):
        os.system("git -C %s init -q" % work_dir)
        os.system("git -C %s remote add origin https://github.com/GenLabsAI/star.git" % work_dir)
    return config_dir, data_dir, work_dir


def account_get(path):
    req = urllib.request.Request(BASE + path)
    req.add_header("Authorization", "Bearer " + os.environ["DECA_API_KEY"])
    req.add_header("User-Agent", "star-share-probe")
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            return resp.status, json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as err:
        return err.code, {}


def fetch(url):
    req = urllib.request.Request(url)
    req.add_header("Accept", "application/json")
    req.add_header("User-Agent", "star-share-probe")
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            return resp.status, resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as err:
        return err.code, err.read().decode("utf-8", "replace")


def main():
    binary = sys.argv[1]
    os.makedirs(HOME, exist_ok=True)
    model_key = enroll()
    config_dir, data_dir, work_dir = prepare(model_key)
    log_path = os.path.join(OUT, "tui-live.txt")
    log = open(log_path, "w")
    frames = []
    started = time.time()

    def note(line):
        log.write("t=%.1fs %s\n" % (time.time() - started, line))
        log.flush()
        print("t=%.1fs %s" % (time.time() - started, line), flush=True)

    def frame(name, session):
        frames.append((name, session.view(), session.grid()))
        log.write("\n=== screen: %s ===\n%s\n" % (name, session.view()))
        log.flush()

    session = Session(binary, config_dir, data_dir, work_dir, model_key)
    deadline = time.time() + 60
    while time.time() < deadline:
        session.drain(1)
        if "New Session" in session.view() or "master" in session.view():
            break
    note("star opened")
    frame("1. star opened", session)

    session.send(PROMPT, 0.5)
    session.enter(1.0)
    note("prompt submitted")
    reply_at = None
    deadline = time.time() + 120
    while time.time() < deadline:
        session.drain(2)
        if "READY" in session.view() and time.time() - started > 5:
            reply_at = time.time()
            break
    if reply_at is None:
        note("no reply from the local turn")
        frame("no reply", session)
        session.kill()
        log.close()
        return 1
    session.drain(4)
    note("local turn got a reply with READY")
    frame("2. local turn answered", session)

    session.send(" /share comment", 0.5)
    session.enter(0.2)
    shown = False
    deadline = time.time() + 20
    while time.time() < deadline:
        session.drain(0.3)
        if "Shared thread" in session.view():
            shown = True
            break
    if not shown:
        note("no share toast appeared")
        frame("no share link", session)
        session.kill()
        log.close()
        return 1
    frame("3. /share comment created the link", session)
    state_files = glob.glob(os.path.join(work_dir, ".crush", "threads", "*.json"))
    if not state_files:
        note("no account thread state file")
        session.kill()
        log.close()
        return 1
    thread_id = json.load(open(state_files[0]))["thread_id"]
    _, share_body = account_get("/deca/v1/threads/%s/share" % thread_id)
    share = share_body.get("share") or {}
    share_url = share.get("url") or ""
    if not share_url or share.get("role") != "comment":
        note("account share is missing or wrong role: %s" % json.dumps(share_body)[:200])
        session.kill()
        log.close()
        return 1
    note("shared thread (%s) link: %s" % (share.get("role"), share_url))

    # Read the public link with no credential: it must serve the same turn.
    status, body = fetch(share_url)
    note("public link without credential: HTTP %d, %d bytes" % (status, len(body)))
    if status != 200 or "READY" not in body:
        note("public link did not serve the transcript")
        log.close()
        session.kill()
        return 1

    session.send(" /share off", 0.5)
    session.enter(0.2)
    deadline = time.time() + 20
    revoked = False
    while time.time() < deadline:
        session.drain(0.3)
        if "Share link turned off" in session.view():
            revoked = True
            break
    frame("4. /share off turned the link off", session)
    if not revoked:
        note("no revoke message appeared")
        session.kill()
        log.close()
        return 1
    status_after, _ = fetch(share_url)
    note("old link after /share off: HTTP %d" % status_after)
    session.kill()
    log.close()

    os.makedirs(os.path.join(OUT, "frames"), exist_ok=True)
    for index, (name, _, grid) in enumerate(frames, start=1):
        with open(os.path.join(OUT, "frames", "tui-live-%02d.json" % index), "w") as fh:
            json.dump(grid, fh)
    with open(os.path.join(OUT, "tui-live.json"), "w") as fh:
        json.dump(
            {
                "share_url": share_url,
                "public_status": status,
                "revoked": revoked,
                "old_link_status_after_revoke": status_after,
            },
            fh,
            indent=2,
        )
    print("wrote %s" % log_path)
    return 0 if status_after == 404 else 1


if __name__ == "__main__":
    raise SystemExit(main())
