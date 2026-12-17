#!/usr/bin/env python3
"""Drive the real Star TUI in a pty and record it as an asciinema cast.

The binary is the real Star built from the worktree (or from the base commit
for a before run); the model behind it is the scripted local endpoint in
stub_model.py (this machine has no provider credentials). Every byte the TUI writes is recorded at 170x45 with
TERM=xterm-256color, COLORTERM=truecolor and CLICOLOR_FORCE=1, so the cast
carries the SGR colour Star emits. render_cast.py replays it and paints the
stills.

Stages:
  line      - the monitor status line just after the watch starts.
  question  - a question typed and answered while the monitor runs.
  wake      - a question is asked and the watched command ends while Star is
              busy answering it; the agent must wake on its own with the exit
              result.

Usage: cast.py <star-binary> <workspace> <out.cast> <stage> [repo-root]
"""

import fcntl
import json
import os
import select
import signal
import struct
import subprocess
import sys
import termios
import time

import pyte

COLS, ROWS = 170, 45

MARKER = "monitor45devserver"


class Screen(pyte.Screen):
    """pyte 0.8 rejects a private SGR (xterm modifyOtherKeys), which Star
    sends at startup. Its parameters are not colour, so drop them."""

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

    def close(self):
        header = {
            "version": 2,
            "width": COLS,
            "height": ROWS,
            "timestamp": int(self.start),
            "env": {"SHELL": "/bin/bash", "TERM": "xterm-256color"},
            "title": "Star monitor proof",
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


WORKING = ("Working!", "Working...", "Brrrrr...", "Prrrrrrrr...", "Processing...", "Thinking...")
READY = ("Ready!", "Ready...", "Ready?", "Ready for instructions")


def settle(rec, seconds=2, timeout=120):
    end = time.time() + seconds
    while time.time() < end:
        rec.pump(0.05)
    deadline = time.time() + timeout
    while time.time() < deadline:
        rec.pump(0.05)
        text = rec.text()
        if any(word in text for word in READY) and not any(word in text for word in WORKING):
            return
    raise TimeoutError("turn status never cleared")


def frame(rec, label):
    rec.stable(0.6)
    end = time.time() + 1.3
    while time.time() < end:
        rec.pump(0.05)
    print(f"{label} at {time.strftime('%H:%M:%S')}", flush=True)


def landing(rec):
    hit = rec.wait_any(["Would you like to initialize", "Ready"], timeout=120)
    if hit == "Would you like to initialize":
        rec.send("\x1b")
        time.sleep(2)
    rec.wait_for("Ready", timeout=30)
    time.sleep(1.5)
    if "Would you like to initialize" in rec.text():
        rec.send("\x1b")
        time.sleep(2)


def kill_dev_server():
    subprocess.run(["/usr/bin/pkill", "-f", MARKER], check=False)


def start_watch(rec):
    """Ask for the watch and wait for the monitor line or toast."""
    landing(rec)
    rec.type_text(
        "Start the dev server in the background and watch it. Tell me if it "
        "exits, and why."
    )
    time.sleep(0.5)
    rec.send("\r")
    rec.wait_for("Watching job", timeout=120)
    settle(rec)
    # Park the pointer top-left so no hover button lands in the still.
    rec.send("\x1b[<35;1;1M")
    rec.wait_for("Star is monitoring a command", timeout=30)
    time.sleep(0.5)


def ask_question(rec):
    """Type a question while the monitor runs and wait for the answer."""
    rec.type_text("Which port is it on?")
    time.sleep(0.4)
    rec.send("\r")
    rec.wait_for("It listens on :3000", timeout=120)
    settle(rec)


def drive_line(rec, repo):
    """The monitor status line just after the watch starts."""
    start_watch(rec)
    frame(rec, "line")


def drive_question(rec, repo):
    """A question typed and answered while the monitor still runs."""
    start_watch(rec)
    ask_question(rec)
    frame(rec, "question")


def drive_wake(rec, repo):
    """Ask a question, end the command while Star is busy answering it, and
    wait for the agent to wake on its own with the exit result."""
    start_watch(rec)
    rec.type_text("Which port is it on?")
    time.sleep(0.4)
    rec.send("\r")
    # Wait until Star is busy with the question, then end the watched command.
    rec.wait_any(WORKING, timeout=30)
    time.sleep(0.3)
    kill_dev_server()
    rec.wait_for("It listens on :3000", timeout=120)
    settle(rec)
    woke = True
    try:
        rec.wait_for("The dev server exited", timeout=20)
        settle(rec)
    except TimeoutError:
        woke = False
        print("NO WAKE: the command ended while Star was busy and the agent never came back", flush=True)
    rec.send("\x1b[<35;1;1M")
    time.sleep(0.4)
    frame(rec, "wake")
    print(f"wake={woke}", flush=True)


def main():
    star, workspace, cast_path, stage = sys.argv[1:5]
    repo = sys.argv[5] if len(sys.argv) > 5 else workspace
    home = os.environ.get("PROOF_HOME", workspace + "/home")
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
        "STAR_PROOF_REPO": repo,
        "STAR_PROOF_MARKER": MARKER,
    }
    for passthrough in ("GOCACHE", "GOPATH", "GOMODCACHE", "TMPDIR", "GOFLAGS",
                        "GOEXPERIMENT", "CGO_ENABLED"):
        if passthrough in os.environ:
            env[passthrough] = os.environ[passthrough]
    rec = Recorder([star], env, cast_path, workspace)
    try:
        if stage == "line":
            drive_line(rec, repo)
        elif stage == "question":
            drive_question(rec, repo)
        elif stage == "wake":
            drive_wake(rec, repo)
        else:
            raise SystemExit(f"unknown stage {stage!r}")
    finally:
        kill_dev_server()
        rec.close()
        print(f"wrote {cast_path} ({len(rec.events)} events, {len(rec.raw)} bytes)")


if __name__ == "__main__":
    main()
