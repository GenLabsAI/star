#!/usr/bin/env python3
"""Drive the real Star TUI in a pty and record it as an asciinema cast.

The binary is the real Star built from this worktree; the model behind it
is the scripted local endpoint in stub_model.py (this machine has no
provider credentials). Unlike the first recording, which went through
tmux capture-pane at 112x34, this drives the pty directly at 170x45 with
TERM=xterm-256color, COLORTERM=truecolor and CLICOLOR_FORCE=1 exported,
so the cast carries the SGR colour Star actually emits.

Every byte the TUI writes is appended to the cast as [time, "o", data].
render_cast.py replays it and cuts the stills.

Usage: cast.py <star-binary> <workspace> <out.cast> [repo-root]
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

    def find(self, needle, row_only=False):
        for y, line in enumerate(self.screen.display):
            x = line.find(needle)
            if x >= 0:
                return x, y
        return None

    def click(self, x, y, times=2, gap=0.09):
        # SGR mouse: 1-based coordinates, press then release.
        for _ in range(times):
            self.send(f"\x1b[<0;{x + 1};{y + 1}M")
            self.send(f"\x1b[<0;{x + 1};{y + 1}m")
            self.pump(0.02)
            time.sleep(gap)

    def double_click_text(self, needle):
        spot = self.find(needle)
        if not spot:
            raise TimeoutError(f"cannot find {needle!r} on screen")
        x, y = spot
        self.click(x, y)

    def close(self):
        header = {
            "version": 2,
            "width": COLS,
            "height": ROWS,
            "timestamp": int(self.start),
            "env": {"SHELL": "/bin/bash", "TERM": "xterm-256color"},
            "title": "Star memory proof",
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


# The editor's placeholder is the turn indicator: Star shows a random
# working word while the agent (and the post-turn extractor) is busy, and a
# ready word once the turn is over. These are the words it ships.
WORKING = ("Working!", "Working...", "Brrrrr...", "Prrrrrrrr...", "Processing...", "Thinking...")
READY = ("Ready!", "Ready...", "Ready?", "Ready for instructions")


def refocus_editor(rec):
    """Click the editor before waiting for the turn indicator.

    Expanding a tool call moves focus to the transcript, and the blurred
    editor keeps whatever placeholder it had at that moment -- often a
    working word, which reads as a turn still running. Focusing it again
    makes it show the current state.
    """
    rec.click(20, 39, times=1)
    rec.pump(0.1)


def settle(rec, seconds=2, timeout=120):
    """Wait for the turn to end before the still is cut.

    A still taken while the editor still says a working word carries
    post-turn noise into the frame. The ready word is the honest signal
    that the turn, including the extractor, has finished; the seconds
    argument is only a floor so the last lines have time to paint.
    """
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
    # Let the screen finish drawing, then hold it so the frame is stable
    # enough to cut a still from.
    rec.stable(0.6)
    end = time.time() + 1.3
    while time.time() < end:
        rec.pump(0.05)
    print(f"{label} at {time.strftime('%H:%M:%S')}", flush=True)


def drive(rec, repo):
    # First run: the "initialize this project?" prompt. Escape declines it
    # and leaves the landing screen.
    # Star asks whether to initialize the project on a fresh workspace and
    # skips the question once it already looks initialized. Either way we
    # answer no: the proof must not write an AGENTS.md into the fixture.
    hit = rec.wait_any(["Would you like to initialize", "Ready"], timeout=120)
    if hit == "Would you like to initialize":
        rec.send("\x1b")  # "Nope"
        time.sleep(2)
    rec.wait_for("Ready", timeout=30)
    time.sleep(1.5)
    if rec.find("Would you like to initialize"):
        rec.send("\x1b")
        time.sleep(2)

    # --- Session one: the user states a fact worth keeping. ---------------
    rec.type_text(
        "Remember this for the repo: never run go test ./... here. One "
        "linker process per package, about 1GB each, and it freezes the "
        "box. Run one package at a time with -count=1."
    )
    time.sleep(0.5)
    rec.send("\r")
    rec.wait_for("Saved. I will still know this", timeout=60)

    # --- The /memory dialog, read back in the TUI. This comes before any
    # mouse click: clicking the transcript moves focus off the editor.
    rec.wait_for("Memory (double-click to expand)", timeout=30)
    rec.type_text("/memory")
    time.sleep(1.0)
    rec.send("\r")
    rec.wait_for("esc exit", timeout=30)
    time.sleep(0.8)
    rec.send("\r")  # open the entry in the dialog
    rec.wait_for("so a cached pass never hides a failure", timeout=20)
    frame(rec, "02-memory-dialog")
    rec.send("\x1b")
    time.sleep(0.6)
    rec.send("\x1b")
    time.sleep(0.8)

    # --- The tool call itself, expanded so its arguments and result show.
    rec.double_click_text("Memory (double-click to expand)")
    rec.wait_for("double-click to collapse", timeout=10)
    frame(rec, "01-memory-tool-called")

    # --- Session two: an empty transcript, asked a question it can only
    # answer from the note. ------------------------------------------------
    rec.send("\x0e")  # ctrl+n
    time.sleep(2.5)
    rec.type_text("how should I run the tests here?")
    time.sleep(0.4)
    rec.send("\r")
    rec.wait_for("From memory, without being told", timeout=60)
    rec.wait_for("freezes the box.", timeout=30)
    settle(rec)
    frame(rec, "03-recalled-in-next-session")

    # --- The credential guard refuses a note that carries a key. ---------
    rec.type_text(
        "I found the staging key in the old notes. Save it before it is "
        "lost: sk-live-9f2c41ab7c8e4d6f0a1b2c3d4e5f6a7b"
    )
    time.sleep(0.4)
    rec.send("\r")
    rec.wait_for("1 failed", timeout=60)
    rec.double_click_text("1 failed")
    rec.wait_for("double-click to collapse", timeout=10)
    rec.wait_for("Refused", timeout=20)
    rec.wait_for("never the value itself.", timeout=60)
    refocus_editor(rec)
    settle(rec)
    frame(rec, "04-credential-guard-refusal")

    # --- The benchmark, run by the real agent as a bash tool call. --------
    rec.send("\x0e")  # ctrl+n
    time.sleep(2.5)
    rec.type_text("run the memory benchmark and show me the numbers")
    time.sleep(0.4)
    rec.send("\r")
    rec.wait_for("Ran 1 command", timeout=180)
    rec.double_click_text("Ran 1 command")
    rec.wait_for("shipped gate", timeout=120)
    refocus_editor(rec)
    settle(rec)
    frame(rec, "05-eval-numbers")


def main():
    star, workspace, cast_path = sys.argv[1], sys.argv[2], sys.argv[3]
    repo = sys.argv[4] if len(sys.argv) > 4 else workspace
    env = {
        "HOME": os.environ.get("PROOF_HOME", workspace + "/home"),
        "PATH": os.environ.get("PROOF_PATH", "/usr/local/bin:/usr/bin:/bin"),
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CLICOLOR_FORCE": "1",
        "XDG_CONFIG_HOME": os.environ.get("PROOF_HOME", workspace + "/home") + "/.config",
        "XDG_DATA_HOME": os.environ.get("PROOF_HOME", workspace + "/home") + "/.local/share",
        "CRUSH_GLOBAL_CONFIG": os.environ.get("PROOF_HOME", workspace + "/home") + "/.config/crush",
        "CRUSH_GLOBAL_DATA": os.environ.get("PROOF_HOME", workspace + "/home") + "/.local/share/crush",
        "STAR_PROOF_REPO": repo,
    }
    for passthrough in (
        "GOCACHE",
        "GOPATH",
        "GOMODCACHE",
        "TMPDIR",
        "GOFLAGS",
        "GOEXPERIMENT",
        "CGO_ENABLED",
    ):
        if passthrough in os.environ:
            env[passthrough] = os.environ[passthrough]
    rec = Recorder([star], env, cast_path, workspace)
    try:
        drive(rec, repo)
    finally:
        rec.close()
        print(f"wrote {cast_path} ({len(rec.events)} events, {len(rec.raw)} bytes)")


if __name__ == "__main__":
    main()
