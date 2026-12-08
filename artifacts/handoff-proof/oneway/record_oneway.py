#!/usr/bin/env python3
"""Drive one real one-way handoff through the Star TUI and record it.

The real `star-core` process, a real pty at 212x50 (the stills render to
1696x1000), real key bytes, and every byte the program emitted. The trip is:

  laptop mid-edit (modified NOTES.md + untracked laptop-note.txt)
    -> Hand Off to Cloud (one palette action)
    -> the workspace now runs in the cloud (toast + CLOUD badge)
    -> a real deca-2.6-mini cloud turn edits the tree
    -> the user keeps typing in the same transcript

There is no return leg: this run never asks for one, because the product
no longer has one.

Outputs under --out:

  capture.cast             asciicast v2 of the raw pty stream (the authority)
  timeline.json            every key sent and every frame, with times
  meta.json                size, binary, env names (never secret values)
  frames/<n>-<label>.txt   the screen text at each labelled frame
  frames/<n>-<label>.json  every cell with its colour, for render_stills.py

Usage:
  python3 record_oneway.py \
    --binary /tmp/oneway/bin/star-core \
    --workdir /tmp/oneway/laptop \
    --out /tmp/oneway/run
"""

from __future__ import annotations

import argparse
import fcntl
import json
import os
import pty
import select
import shutil
import signal
import struct
import sys
import termios
import time
import unicodedata

import pyte
from wcwidth import wcwidth as _wcwidth

# pyte stops drawing a run at a zero-width character that is not a
# combining mark. Lipgloss puts U+FE0E around inline code, which a real
# terminal ignores; so does this screen.
_orig_draw = pyte.Screen.draw


def _tolerant_draw(self, data):
    data = "".join(
        ch for ch in data if not (_wcwidth(ch) == 0 and not unicodedata.combining(ch))
    )
    return _orig_draw(self, data)


pyte.Screen.draw = _tolerant_draw

_orig_sgr = pyte.Screen.select_graphic_rendition


def _tolerant_sgr(self, *args, **kwargs):
    kwargs.pop("private", None)
    return _orig_sgr(self, *args, **kwargs)


pyte.Screen.select_graphic_rendition = _tolerant_sgr

CLOUD_PROMPT = (
    "Work in the git checkout this session uses: the `star/` directory here "
    "if it exists, otherwise the current directory. In that checkout: append "
    "the line `cloud edit: this line was written on the cloud machine after "
    "the one-way handoff.` to NOTES.md, create cloud-note.txt containing "
    "`written on the cloud machine after the one-way handoff`, then run "
    "`tail -2 NOTES.md && cat cloud-note.txt`. In your reply, quote that "
    "command's exact output, then write DONE on its own line. Do not commit, "
    "do not push, do not change anything else."
)

FOLLOWUP = (
    "Add one more line to NOTES.md that says 'the laptop kept typing after "
    "the handoff'. Reply exactly DONE2 when it is written."
)


class Recorder:
    def __init__(self, binary, workdir, home, out_dir, width, height):
        self.binary = os.path.abspath(binary)
        self.workdir = os.path.abspath(workdir)
        self.home = os.path.abspath(home)
        self.out_dir = os.path.abspath(out_dir)
        self.width = width
        self.height = height
        self.start = time.time()
        self.events = []
        self.frame_no = 0
        self.raw = bytearray()
        self.screen = pyte.Screen(width, height)
        self.stream = pyte.ByteStream(self.screen)
        self.fd = None
        self.pid = None
        self.castfh = None

    # ------------------------------------------------------------ setup
    def prepare(self):
        os.makedirs(self.out_dir, exist_ok=True)
        os.makedirs(os.path.join(self.out_dir, "frames"), exist_ok=True)
        config_dir = os.path.join(self.home, ".config", "crush")
        data_dir = os.path.join(self.home, ".local", "share", "crush")
        for d in (config_dir, data_dir):
            os.makedirs(d, exist_ok=True)
        cfg = {
            "options": {
                "disable_default_providers": True,
                "disable_notifications": True,
                "auto_lsp": False,
            },
            "providers": {
                "deca": {
                    "name": "Deca",
                    "type": "openai",
                    "base_url": "https://api.genlabs.dev/deca/v1",
                    "api_key": "$DECA_API_KEY",
                    "models": [
                        {
                            "id": "deca-2.6-mini",
                            "name": "Deca 2.6 mini",
                            "context_window": 200000,
                        }
                    ],
                }
            },
            "models": {
                "large": {"provider": "deca", "model": "deca-2.6-mini"},
                "small": {"provider": "deca", "model": "deca-2.6-mini"},
            },
        }
        with open(os.path.join(config_dir, "crush.json"), "w") as fh:
            json.dump(cfg, fh, indent=2)
        self.env = {
            **os.environ,
            "HOME": self.home,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_MODEL": "deca-2.6-mini",
            "DECA_MODEL_BASE_URL": "https://api.genlabs.dev/deca/v1",
            "DECA_MODEL_API_KEY": os.environ.get("DECA_API_KEY", ""),
        }
        self.env.pop("STAR_LAUNCHER_ALT_SCREEN", None)
        self.castfh = open(os.path.join(self.out_dir, "capture.cast"), "w")
        self.castfh.write(
            json.dumps(
                {
                    "version": 2,
                    "width": self.width,
                    "height": self.height,
                    "timestamp": int(self.start),
                    "env": {"TERM": "xterm-256color", "SHELL": "/bin/bash"},
                    "title": "star one-way handoff (real deca-2.6-mini turn)",
                }
            )
            + "\n"
        )
        self.castfh.flush()

    # ------------------------------------------------------------ pty
    def spawn(self):
        pid, fd = pty.fork()
        if pid == 0:
            try:
                os.chdir(self.workdir)
                # -y: skip permission prompts, still block dangerous ones.
                os.execve(self.binary, [self.binary, "-y", "--debug"], self.env)
            finally:
                os._exit(127)
        self.pid, self.fd = pid, fd
        self.setsize(self.width, self.height)

    def setsize(self, cols, rows):
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
        self.screen.resize(lines=rows, columns=cols)
        self.write_cast("r", f"{cols}x{rows}")
        self.width, self.height = cols, rows

    def alive(self):
        try:
            pid, _ = os.waitpid(self.pid, os.WNOHANG)
        except ChildProcessError:
            return False
        return pid == 0

    # ------------------------------------------------------------ io
    def now(self):
        return time.time() - self.start

    def write_cast(self, kind, data):
        if kind == "o":
            self.raw.extend(data)
            text = data.decode("utf-8", "replace")
        else:
            text = data
        event = [round(self.now(), 4), kind, text]
        if self.castfh is not None:
            self.castfh.write(json.dumps(event) + "\n")
            self.castfh.flush()
        self.events.append(event)

    def drain(self, seconds):
        end = time.time() + seconds
        while time.time() < end:
            try:
                r, _, _ = select.select([self.fd], [], [], 0.05)
            except (OSError, ValueError):
                return False
            if not r:
                continue
            try:
                data = os.read(self.fd, 65536)
            except OSError:
                return False
            if not data:
                return False
            self.write_cast("o", data)
            self.stream.feed(data)
        return True

    def send(self, text, pause=0.35):
        data = text.encode() if isinstance(text, str) else text
        os.write(self.fd, data)
        self.events.append(
            [
                round(self.now(), 4),
                "i",
                data.decode("utf-8", "replace")
                .replace("\x10", "<C-p>")
                .replace("\r", "<Enter>")
                .replace("\x1b", "<Esc>")
                .replace("\x03", "<C-c>"),
            ]
        )
        self.drain(pause)

    def type_text(self, text, per_key=0.03):
        self.events.append([round(self.now(), 4), "i", text])
        for ch in text:
            os.write(self.fd, ch.encode())
            self.drain(per_key)

    def view(self):
        return "\n".join(self.screen.display)

    def last_line(self):
        lines = [ln for ln in self.screen.display if ln.strip()]
        return lines[-1] if lines else ""

    def frame(self, label, note=""):
        self.frame_no += 1
        base = f"{self.frame_no:02d}-{label}"
        text = self.view()
        with open(os.path.join(self.out_dir, "frames", base + ".txt"), "w") as fh:
            fh.write(
                f"{'=' * 78}\nframe {base}  {self.width}x{self.height}  "
                f"t={self.now():.2f}s  {note}\n{'=' * 78}\n{text}\n"
            )
        cells = []
        for y in range(self.screen.lines):
            row = []
            for x in range(self.screen.columns):
                c = self.screen.buffer[y][x]
                row.append(
                    [
                        c.data,
                        c.fg,
                        c.bg,
                        bool(c.bold),
                        bool(c.reverse),
                        bool(c.underscore),
                        bool(c.italics),
                    ]
                )
            cells.append(row)
        with open(os.path.join(self.out_dir, "frames", base + ".json"), "w") as fh:
            json.dump(
                {
                    "label": label,
                    "note": note,
                    "t": round(self.now(), 4),
                    "width": self.width,
                    "height": self.height,
                    "cells": cells,
                },
                fh,
            )
        self.events.append(
            {
                "t": round(self.now(), 4),
                "kind": "frame",
                "label": label,
                "file": f"frames/{base}.json",
                "size": f"{self.width}x{self.height}",
                "note": note,
                "last_line": self.last_line(),
            }
        )
        self.write_timeline()
        return text

    def wait_for(self, needle, timeout, poll=0.2):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.drain(poll):
                return None
            if needle in self.view():
                return self.view()
        return None

    def wait_any(self, needles, timeout, poll=0.2):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.drain(poll):
                return None
            view = self.view()
            if any(needle in view for needle in needles):
                return view
        return None

    def has_below(self, anchor, needle):
        """True when needle appears after the first line holding anchor.

        The user's prompt is echoed in the transcript and quotes the word
        the model is asked to answer with, so a plain whole-screen match
        would fire before the cloud agent has said anything.
        """
        lines = self.screen.display
        start = next((i for i, ln in enumerate(lines) if anchor in ln), None)
        if start is None:
            return False
        return any(needle in ln for ln in lines[start + 1 :])

    # ------------------------------------------------------------ teardown
    def close(self):
        if self.pid is None:
            return
        try:
            os.kill(self.pid, signal.SIGTERM)
            time.sleep(0.2)
        except ProcessLookupError:
            pass
        self.drain(0.2)
        try:
            os.kill(self.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(self.pid, 0)
        except ChildProcessError:
            pass

    def write_outputs(self):
        if self.castfh is not None:
            self.castfh.close()
            self.castfh = None
        meta = {
            "binary": self.binary,
            "workdir": self.workdir,
            "started_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(self.start)),
            "duration_s": round(self.now(), 2),
            "cast_bytes": len(self.raw),
            "frames": self.frame_no,
            "env_keys_used": [
                "DECA_API_KEY",
                "DECA_MODEL",
                "DECA_MODEL_BASE_URL",
                "DECA_MODEL_API_KEY",
                "GITHUB_TOKEN",
            ],
        }
        with open(os.path.join(self.out_dir, "meta.json"), "w") as fh:
            json.dump(meta, fh, indent=2)
        self.write_timeline()

    def write_timeline(self):
        with open(os.path.join(self.out_dir, "timeline.json"), "w") as fh:
            json.dump(self.events, fh, indent=2)


def repaint(rec, pause=1.2):
    """Force one full repaint by resizing a column and back.

    Bubble Tea redraws every cell on SIGWINCH. pyte keeps a little stale
    text when a dialog rebuilds its list in place; a real terminal does
    not, and the repaint makes the recorded screen match what a terminal
    shows.
    """
    w, h = rec.width, rec.height
    rec.setsize(w - 1, h)
    rec.drain(0.4)
    rec.setsize(w, h)
    rec.drain(pause)


def capture(rec, label, note):
    repaint(rec)
    return rec.frame(label, note)


def open_palette(rec):
    rec.send("\x10", 0.8)  # ctrl+p
    capture(rec, "palette-open", "Ctrl+P opened the command palette")


def run(rec):
    # The shell snippet run in the TUI's bang mode: the dirty laptop tree as
    # the session sees it, before anything moves.
    # -y puts the editor in YOLO mode, so the ready placeholder reads
    # "Go crazy" instead of "Ready?". Accept either.
    if not rec.wait_any(["Ready?", "Go crazy"], 60):
        rec.frame("startup-timeout", "the TUI did not reach its ready screen")
        return
    rec.drain(1)
    capture(
        rec,
        "laptop-mid-edit",
        "a local session on the laptop, mid-edit, with unsaved work",
    )

    # Show the tree the handoff will carry, from inside the same TUI.
    rec.type_text("!git status --porcelain=v1 --untracked-files=all", 0.02)
    rec.send("\r", 2.5)
    capture(
        rec,
        "laptop-tree",
        "the unsaved NOTES.md edit and the untracked laptop-note.txt, shown in the TUI",
    )

    open_palette(rec)
    rec.type_text("hand", 0.03)
    capture(
        rec,
        "palette-handoff",
        "one cloud action in the palette: Hand Off to Cloud (no Cloud Mode toggle)",
    )
    rec.send("\r", 1.0)
    ok = rec.wait_for("now runs in the cloud", 240)
    repaint(rec, 0.8)
    rec.frame(
        "sent-up" if ok else "send-timeout",
        "the arrival toast: the workspace now runs in the cloud, nothing needs to stay on the laptop",
    )
    if not ok:
        return
    rec.drain(5)
    capture(rec, "cloud-badge", "the session's own CLOUD badge once the toast clears")

    rec.type_text(CLOUD_PROMPT, 0.01)
    rec.send("\r", 1.5)
    capture(rec, "cloud-turn-starts", "the next prompt starts on the cloud machine")

    worked = False
    deadline = time.time() + 300
    i = 0
    while time.time() < deadline:
        rec.drain(8)
        i += 1
        if rec.has_below("Then reply exactly", "DONE") or (
            "Cloud work is ready on the cloud machine" in rec.view()
        ):
            worked = True
            capture(
                rec,
                "cloud-edited",
                "the cloud machine edited NOTES.md and wrote cloud-note.txt",
            )
            break
        if i in (2, 6, 12):
            capture(
                rec,
                "cloud-working",
                "a cold orb boots, clones, and applies the handoff before it answers",
            )
    if not worked:
        capture(rec, "cloud-turn-timeout", "the cloud turn did not report its edit in time")
        return
    rec.drain(4)

    # Keep typing, in the same transcript. Frame the sent message before the
    # second turn has a chance to finish; that is the user continuing.
    rec.type_text(FOLLOWUP, 0.012)
    rec.send("\r", 3.0)
    capture(
        rec,
        "user-continues",
        "the user keeps typing in the same transcript; the workspace is still CLOUD",
    )
    rec.drain(3)

    rec.send("\x03", 0.8)
    rec.send("\x03", 1.0)
    rec.drain(1)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--binary", default="/tmp/oneway/bin/star-core")
    ap.add_argument("--workdir", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--width", type=int, default=212)
    ap.add_argument("--height", type=int, default=48)
    args = ap.parse_args()

    if not os.environ.get("DECA_API_KEY"):
        print("DECA_API_KEY is not set", file=sys.stderr)
        return 2
    if not os.environ.get("GITHUB_TOKEN"):
        print("GITHUB_TOKEN is not set", file=sys.stderr)
        return 2

    home = os.path.join(args.out, "home")
    if os.path.isdir(home):
        shutil.rmtree(home)
    os.makedirs(home, exist_ok=True)

    rec = Recorder(args.binary, args.workdir, home, args.out, args.width, args.height)
    rec.prepare()
    rec.spawn()
    try:
        run(rec)
    finally:
        rec.close()
        rec.write_outputs()
        # Keep the home directory: its logs/ and database are how a failed
        # proof run is diagnosed. It is under --out and never committed.
    print(f"oneway: {rec.frame_no} frames, {len(rec.raw)} bytes, {rec.now():.1f}s")
    print(os.path.join(args.out, "capture.cast"))
    return 0


if __name__ == "__main__":
    sys.exit(main())
