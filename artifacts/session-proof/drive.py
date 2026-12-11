#!/usr/bin/env python3
"""Drive the real Star TUI in a pty and record what it shows.

Every byte Star writes is recorded to a .cast file; the screen is also
rendered as plain text frames so the proof can be read without a player.

Usage:
  drive.py --star BIN --cwd DIR --frame OUT.txt --cast OUT.cast \
           [--session ID] [--prompt TEXT] [--expect TEXT] \
           [--sessions-dialog] [--expect-dialog TEXT]
"""

import argparse
import fcntl
import json
import os
import pyte
import select
import signal
import struct
import sys
import termios
import time

COLS, ROWS = 150, 42
READY = ("Ready!", "Ready...", "Ready?", "Ready for instructions")
WORKING = ("Working!", "Working...", "Brrrrr...", "Prrrrrrrr...", "Processing...", "Thinking...")


class Screen(pyte.Screen):
    """pyte 0.8 rejects a private SGR Star sends at startup."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs)


class Recorder:
    def __init__(self, argv, env, cwd, cast_path):
        self.cast_path = cast_path
        self.events = []
        self.start = time.time()
        self.raw = bytearray()
        self.screen = Screen(COLS, ROWS)
        self.stream = pyte.ByteStream(self.screen)
        self.pid, self.fd = self._spawn(argv, env, cwd)

    def _spawn(self, argv, env, cwd):
        pid, fd = os.forkpty()
        if pid == 0:
            os.chdir(cwd)
            os.execvpe(argv[0], argv, env)
        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 1500, 800))
        return pid, fd

    def pump(self, timeout=0.05):
        ready, _, _ = select.select([self.fd], [], [], timeout)
        if not ready:
            return True
        try:
            data = os.read(self.fd, 1 << 16)
        except OSError:
            return False
        if not data:
            return False
        self.raw += data
        self.stream.feed(data)
        self.events.append([round(time.time() - self.start, 3), "o", data.decode("utf-8", "replace")])
        return True

    def send(self, text):
        os.write(self.fd, text.encode())

    def type_text(self, text, delay=0.004):
        for ch in text:
            self.send(ch)
            self.pump(0.002)
            time.sleep(delay)

    def text(self):
        return "\n".join(self.screen.display)

    def wait_for(self, needle, timeout=60):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.pump(0.05):
                break
            if needle in self.text():
                return True
        raise TimeoutError(f"timed out waiting for {needle!r}")

    def settle(self, seconds=0.8, timeout=90):
        deadline = time.time() + timeout
        last = self.text()
        unchanged = time.time()
        while time.time() < deadline:
            self.pump(0.05)
            current = self.text()
            if current != last:
                last = current
                unchanged = time.time()
            elif time.time() - unchanged >= seconds:
                return
        raise TimeoutError("screen never settled")

    def idle(self):
        """Wait for a turn to end: Ready shown, nothing working."""
        deadline = time.time() + 180
        while time.time() < deadline:
            self.pump(0.05)
            text = self.text()
            if any(w in text for w in READY) and not any(w in text for w in WORKING):
                return
        raise TimeoutError("turn never ended")

    def frame(self, path):
        self.settle()
        with open(path, "w") as f:
            f.write(self.text().rstrip() + "\n")

    def close(self):
        with open(self.cast_path, "w") as f:
            f.write(json.dumps({
                "version": 2, "width": COLS, "height": ROWS,
                "timestamp": int(self.start),
                "env": {"SHELL": "/bin/bash", "TERM": "xterm-256color"},
                "title": "Star thread proof",
            }) + "\n")
            for event in self.events:
                f.write(json.dumps(event) + "\n")
        try:
            os.kill(self.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass


# The editor placeholder that means the TUI is up and taking input.
PROMPT_HINTS = ("Go crazy", "Ready", "Ask anything", "Message")


def landing(rec):
    deadline = time.time() + 120
    while time.time() < deadline:
        rec.pump(0.05)
        text = rec.text()
        if "Would you like to initialize" in text:
            rec.send("\x1b")
            time.sleep(1.5)
            continue
        if any(h in text for h in PROMPT_HINTS) and not any(w in text for w in WORKING):
            rec.settle(1.0)
            return
    raise TimeoutError("the TUI never took input")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--star", required=True)
    ap.add_argument("--cwd", required=True, help="where the pty starts")
    ap.add_argument("--star-cwd", default="", help="passed to star as --cwd")
    ap.add_argument("--data-dir", default="", help="passed to star as --data-dir")
    ap.add_argument("--frame", required=True)
    ap.add_argument("--cast", required=True)
    ap.add_argument("--session", default="")
    ap.add_argument("--ready-text", default="")
    ap.add_argument("--prompt", default="")
    ap.add_argument("--expect", default="")
    ap.add_argument("--open-from-list", action="store_true")
    ap.add_argument("--dialog-frame", default="")
    ap.add_argument("--dialog-expect", default="")
    args = ap.parse_args()

    argv = [args.star]
    if args.session:
        argv += ["--session", args.session]
    if args.star_cwd:
        argv += ["--cwd", args.star_cwd]
    if args.data_dir:
        argv += ["--data-dir", args.data_dir]
    argv += ["--yolo"]

    home = os.environ.get("PROOF_HOME") or os.environ["HOME"]
    env = dict(
        os.environ,
        HOME=home,
        PATH=os.environ.get("PROOF_PATH", "/usr/local/bin:/usr/bin:/bin"),
        TERM="xterm-256color",
        COLORTERM="truecolor",
        CLICOLOR_FORCE="1",
        XDG_CONFIG_HOME=home + "/.config",
        XDG_DATA_HOME=home + "/.local/share",
        CRUSH_GLOBAL_CONFIG=home + "/.config/crush",
        CRUSH_GLOBAL_DATA=home + "/.local/share/crush",
    )

    rec = Recorder(argv, env, args.cwd, args.cast)
    wrote_frame = False
    try:
        landing(rec)
        # Open the thread the way a user does: the sessions list, then enter.
        if args.open_from_list:
            rec.send("\x13")  # ctrl+s
            rec.wait_for("Sessions", timeout=60)
            rec.settle(0.8)
            if args.dialog_expect:
                rec.wait_for(args.dialog_expect, timeout=30)
            if args.dialog_frame:
                rec.frame(args.dialog_frame)
            rec.send("\r")
            time.sleep(1.0)
        # A resumed thread keeps loading after the editor appears; a prompt
        # typed before the transcript is up starts a new session instead.
        if args.ready_text:
            rec.wait_for(args.ready_text, timeout=120)
        rec.settle(1.0)
        if args.prompt:
            rec.type_text(args.prompt)
            time.sleep(0.4)
            rec.send("\r")
            if args.expect:
                rec.wait_for(args.expect, timeout=180)
                # Save the screen at the moment the expected text is up: a
                # refusal is a notice that fades.
                with open(args.frame, "w") as f:
                    f.write(rec.text().rstrip() + "\n")
                wrote_frame = True
            rec.settle(1.5)
        if not wrote_frame:
            rec.frame(args.frame)
        print(f"frame: {args.frame}")
    finally:
        rec.close()


if __name__ == "__main__":
    main()
