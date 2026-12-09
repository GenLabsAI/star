#!/usr/bin/env python3
"""Drive the real Star TUI in a pty and record it as an asciinema cast.

Same shape as artifacts/steer-proof/cast.py: the binary is the real Star
built from this worktree, the model behind it is the scripted local endpoint
in stub_model.py, and every byte the TUI writes is recorded. The pty is
170x45 (a 1700x1000 pixel window) with TERM=xterm-256color,
COLORTERM=truecolor and CLICOLOR_FORCE=1 exported, so the cast carries the
SGR colour Star actually emits.

The account side is the real recorder in the binary talking to the stand-in
threads API in serve.py, named by DECA_AGENT_API_BASE_URL. Star signs in with
DECA_SESSION_ID, and the fixture workspace has a git remote, so the session
gets a real project key.

Usage: cast.py <star-binary> <home> <workspace> <out.cast>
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

FIRST_PROMPT = "write out the build log from the last release, the whole thing"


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
            "env": {
                "SHELL": "/bin/bash",
                "TERM": "xterm-256color",
                "COLORTERM": "truecolor",
            },
            "title": "Star 256 KiB cut proof",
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


def record(rec):
    ready(rec)

    rec.type_text(FIRST_PROMPT)
    time.sleep(0.4)
    rec.send("\r")

    # The answer is a build log of about 280 KiB. Its first row on screen is
    # the proof the long text really arrived.
    rec.wait_for("0001  compile", timeout=240)
    rec.hold(1.5)
    frame(rec, "01-long-answer")

    # The cut note, on screen, under the turn it belongs to.
    rec.wait_for("shortened to fit the 256 KiB event limit", timeout=240)
    frame(rec, "02-shortened-marker")


def main():
    star, home, workspace, cast_path = sys.argv[1:5]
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
        "DECA_SESSION_ID": "proof-session",
        "DECA_AGENT_API_BASE_URL": os.environ["PROOF_THREADS_URL"],
    }
    rec = Recorder([star], env, cast_path, workspace)
    try:
        record(rec)
    finally:
        rec.close()
        print(
            f"wrote {cast_path} ({len(rec.events)} events, {len(rec.raw)} bytes)",
            flush=True,
        )


if __name__ == "__main__":
    main()
