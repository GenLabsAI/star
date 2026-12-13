#!/usr/bin/env python3
"""Drive the real Star TUI in a pty and record the fork story as a cast.

Same shape as artifacts/steer-proof/cast.py: the binary is the real Star
built from this worktree, the model behind it is the scripted local
endpoint in stub_model.py, and every byte the TUI writes is recorded. The
pty is 170x45 (a 1700x1000 pixel window) with TERM=xterm-256color,
COLORTERM=truecolor and CLICOLOR_FORCE=1 exported, so the cast carries the
SGR colour Star actually emits.

The recording:

  original   ask which retry approach to take, and be answered with A
  fork       open the command palette, pick "Fork From...", fork the
             newest message, and land in "Fork of ..." with the same turns
  fork-B     ask the fork for approach B, and get a different answer
  sessions   open the session list and show both conversations
  original2  go back to the original, ask one more test, and be answered
             on approach A again: the original still works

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

QUESTION = "which retry approach should we take for the checkout flow"
FORK_PROMPT = "switch to approach b: use idempotency keys on the charge"
ORIGINAL_PROMPT = "add one more test to this approach"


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
            "title": "Star fork proof",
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


def ask(rec, prompt, answer, timeout=120):
    rec.type_text(prompt)
    time.sleep(0.4)
    rec.send("\r")
    rec.wait_for(answer, timeout=timeout)
    rec.stable(0.6)


def record_fork(rec):
    ready(rec)

    # 1. The original conversation.
    ask(rec, QUESTION, "Approach A")
    # The title is set by the title request the stub answers.
    rec.wait_for("Checkout retries", timeout=60)
    frame(rec, "01-original-approach-a")

    # 2. Fork from the newest message through the command palette.
    rec.send("\x10")  # ctrl+p: commands
    rec.wait_for("Commands", timeout=30)
    rec.type_text("fork")
    time.sleep(0.5)
    rec.send("\r")
    # The Fork From dialog lists the messages newest first, newest selected.
    rec.wait_for("Fork From", timeout=30)
    rec.stable(0.4)
    rec.send("\r")

    # 3. The fork opens with the same turns and its own title.
    rec.wait_for("Fork of Checkout retries", timeout=90)
    rec.wait_for("Approach A", timeout=30)
    rec.wait_for("Forked conversation", timeout=30, absent=True)
    frame(rec, "02-fork-with-the-same-context")

    # 4. A different direction in the fork: approach B.
    ask(rec, FORK_PROMPT, "Approach B")
    frame(rec, "03-fork-approach-b")

    # 5. Both conversations are listed side by side.
    rec.send("\x13")  # ctrl+s: sessions
    rec.wait_for("Sessions", timeout=30)
    rec.stable(0.4)
    frame(rec, "04-both-sessions-listed")

    # The fork is the newest, so the original is the next row down.
    rec.send("\x1b[B")
    time.sleep(0.4)
    rec.send("\r")
    rec.wait_for("Approach A", timeout=60)
    rec.wait_for("Fork of Checkout retries", timeout=30, absent=True)
    rec.stable(0.6)

    # 6. The original still works, and still answers on approach A.
    ask(rec, ORIGINAL_PROMPT, "Approach A still")
    rec.wait_for("Approach B", timeout=30, absent=True)
    frame(rec, "05-original-still-works")


def record_cloud(rec):
    """A cloud conversation forks into a cloud one.

    /cloud on marks this conversation as a cloud one; the fork must keep
    that. No cloud turn is run here: this machine has no cloud
    credentials, and the point of the frame is where the fork would run.
    """
    ready(rec)
    ask(rec, QUESTION, "Approach A")
    rec.wait_for("Checkout retries", timeout=60)

    # Turn cloud mode on from the command palette so the editor stays clean.
    rec.send("\x10")  # ctrl+p: commands
    rec.wait_for("Commands", timeout=30)
    rec.type_text("cloud mode")
    time.sleep(0.5)
    rec.send("\r")
    rec.wait_for("Cloud mode on", timeout=60)
    rec.wait_for("CLOUD", timeout=30)
    # The palette stays open after the toggle, so close it first.
    rec.send("\x1b")
    time.sleep(0.6)

    rec.send("\x10")  # ctrl+p: commands
    rec.wait_for("Commands", timeout=30)
    rec.type_text("fork")
    time.sleep(0.5)
    rec.send("\r")
    rec.wait_for("Fork From", timeout=30)
    rec.stable(0.4)
    rec.send("\r")

    rec.wait_for("Fork of Checkout retries", timeout=90)
    rec.wait_for("cloud like the original", timeout=30)
    frame(rec, "06-cloud-fork-says-cloud")

    # Once the fork has loaded it keeps the cloud badge and the copied turn.
    rec.wait_for("CLOUD", timeout=30)
    rec.wait_for("Approach A", timeout=30)
    rec.stable(0.6)
    frame(rec, "07-cloud-fork-keeps-the-badge")


def main():
    star, home, workspace, cast_path = sys.argv[1:5]
    mode = sys.argv[5] if len(sys.argv) > 5 else "fork"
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
        if mode == "cloud":
            record_cloud(rec)
        else:
            record_fork(rec)
    finally:
        rec.close()
        print(
            f"wrote {cast_path} ({len(rec.events)} events, {len(rec.raw)} bytes)",
            flush=True,
        )


if __name__ == "__main__":
    main()
