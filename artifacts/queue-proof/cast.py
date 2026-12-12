#!/usr/bin/env python3
"""Drive the real Star TUI in a pty and record issue 64's queue proof.

Same shape as artifacts/steer-proof/cast.py: the binary is the real Star
built from this worktree, the model behind it is the scripted local
endpoint in stub_model.py, and every byte the TUI writes is recorded. The
pty is 170x45 with TERM=xterm-256color, COLORTERM=truecolor and
CLICOLOR_FORCE=1, so the cast carries the SGR colour Star really emits.

One recording, ``queue-edit``:

  a turn starts, three messages are queued behind it with alt+enter, the
  expanded queue list is opened, one row is removed, the next is moved
  back into the editor for editing, and the message that was left queued
  runs once the turn ends.

Usage: cast.py <star-binary> <home> <workspace> <out.cast> queue-edit
"""

import fcntl
import json
import os
import re
import select
import signal
import struct
import sys
import termios
import time

import pyte

COLS, ROWS = 170, 45

ANSI = re.compile(r"\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07]*\x07|\x1b[()][A-Z0-9]")

FIRST_PROMPT = "find why login fails for user 42 and fix it"
QUEUED_A = "after this turn, also update the changelog"
QUEUED_B = "and bump the version to 2.0"
QUEUED_C = "then write the release notes for it"


class Screen(pyte.Screen):
    """pyte 0.8 rejects a private SGR (xterm modifyOtherKeys). Star sends
    one at startup; its parameters say nothing about colour, so drop both
    the private flag and the parameters and keep the rest of the stream."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs)


class Recorder:
    def __init__(self, argv, env, cast_path, cwd):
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
        winsize = struct.pack("HHHH", ROWS, COLS, 1700, 1000)
        fcntl.ioctl(fd, termios.TIOCSWINSZ, winsize)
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
        stamp = round(time.time() - self.start, 3)
        self.events.append([stamp, "o", data.decode("utf-8", "replace")])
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

    def wait_any(self, needles, timeout=30):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.pump(0.05):
                break
            text = self.text()
            for needle in needles:
                if needle in text:
                    return needle
        raise TimeoutError(f"timed out waiting for any of {needles!r}")

    def wait_for(self, needle, timeout=30, absent=False):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.pump(0.05):
                break
            if (needle in self.text()) != absent:
                return True
        raise TimeoutError(f"timed out waiting for {needle!r}")

    def stable(self, seconds=0.6, timeout=15):
        """Pump until the screen has not changed for `seconds`."""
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

    def hold(self, seconds):
        end = time.time() + seconds
        while time.time() < end:
            self.pump(0.05)

    def find(self, needle):
        for y, line in enumerate(self.screen.display):
            x = line.find(needle)
            if x >= 0:
                return x, y
        return None

    def close(self):
        header = {
            "version": 2,
            "width": COLS,
            "height": ROWS,
            "timestamp": int(self.start),
            "env": {"SHELL": "/bin/bash", "TERM": "xterm-256color"},
            "title": "Star queue proof",
        }
        with open(self.cast_path, "w") as f:
            f.write(json.dumps(header) + "\n")
            for event in self.events:
                f.write(json.dumps(event) + "\n")
        with open(self.cast_path.replace(".cast", ".raw"), "wb") as f:
            f.write(bytes(self.raw))
        try:
            os.kill(self.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(self.pid, 0)
        except ChildProcessError:
            pass


def frame(rec, label):
    # Let the screen finish drawing, then hold it so the still is cut from
    # a frame that was really on screen for a moment.
    rec.stable(0.6)
    rec.hold(1.3)
    print(f"{label} at {time.strftime('%H:%M:%S')}", flush=True)


def ready(rec):
    """Get past the landing screen and the project-init question."""
    hit = rec.wait_any(["Would you like to initialize", "Ready"], timeout=180)
    if hit == "Would you like to initialize":
        rec.send("\x1b")  # "Nope": the fixture must not get an AGENTS.md.
        time.sleep(2)
    rec.wait_for("Ready", timeout=60)
    time.sleep(1.5)
    if rec.find("Would you like to initialize"):
        rec.send("\x1b")
        time.sleep(2)


def start_turn(rec):
    """Send the first prompt and wait until its slow tool is running."""
    rec.type_text(FIRST_PROMPT)
    time.sleep(0.4)
    rec.send("\r")
    # The tool call row is the visual proof the turn is live. The stub's
    # command sleeps 14 seconds, so there is room to queue and edit.
    rec.wait_for("Search the login path", timeout=90)
    rec.hold(0.8)


def record_queue_edit(rec):
    ready(rec)
    start_turn(rec)

    # Three messages typed while the turn runs, each held with alt+enter.
    for prompt in (QUEUED_A, QUEUED_B, QUEUED_C):
        rec.type_text(prompt)
        time.sleep(0.3)
        rec.send("\x1b\r")
    rec.wait_for("3 Queued", timeout=20)
    frame(rec, "01-three-queued-mid-turn")

    # Leave the editor and open the queue list. The panel auto-expands on
    # a tall terminal, so only press ctrl+t when the rows are not there.
    rec.send("\t")
    time.sleep(0.4)
    if QUEUED_C not in rec.text():
        rec.send("\x14")
        time.sleep(0.6)
    rec.wait_for(QUEUED_C, timeout=20)
    rec.send("\x1b[B")  # select the second row
    time.sleep(0.3)
    frame(rec, "02-queue-list-selected")

    # Remove the selected message before it runs.
    rec.send("x")
    rec.wait_for("2 Queued", timeout=20)
    frame(rec, "03-queued-removed")

    # Edit the next one: its text comes back to the editor.
    rec.send("e")
    rec.wait_for(QUEUED_C, timeout=20)
    rec.wait_for("1 Queued", timeout=20)
    frame(rec, "04-queued-edit-back-in-editor")

    # The prompt left in the queue runs once the first turn ends.
    rec.wait_for("Queued message ran as its own turn", timeout=180)
    frame(rec, "05-queued-runs-after")


def main():
    star, home, workspace, cast_path, mode = sys.argv[1:6]
    env = {
        "HOME": home,
        "PATH": os.environ.get("PROOF_PATH", "/usr/local/bin:/usr/bin:/bin"),
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CLICOLOR_FORCE": "1",
        "XDG_CONFIG_HOME": home + "/.config",
        "XDG_DATA_HOME": home + "/.local/share",
        "CRUSH_GLOBAL_CONFIG": home + "/.config/crush",
        "CRUSH_GLOBAL_DATA": home + "/.local/share/crush",
    }
    rec = Recorder([star], env, cast_path, workspace)
    try:
        if mode == "queue-edit":
            record_queue_edit(rec)
        else:
            raise SystemExit(f"unknown mode {mode!r}")
    finally:
        rec.close()
        print(
            f"wrote {cast_path} ({len(rec.events)} events, {len(rec.raw)} bytes)",
            flush=True,
        )


if __name__ == "__main__":
    main()
