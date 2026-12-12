#!/usr/bin/env python3
"""Drive the real Star TUI in a pty and record it as an asciinema cast.

The binary is the real Star built from this worktree; the model behind it is
the scripted local endpoint in stub_model.py (this machine has no provider
credentials). Every byte the TUI writes is recorded at 170x45 with
TERM=xterm-256color, COLORTERM=truecolor and CLICOLOR_FORCE=1, so the cast
carries the SGR colour Star emits. render_cast.py replays it and paints the
stills.

Two stages:
  failure     - the monitor regression test, run by the agent as a bash tool
                call, on the tree without the fix. It fails.
  dialog      - the monitor toast just after the tool starts.
  question    - a question typed and answered while the monitor runs.
  exit        - the watched process is killed and Star wakes the agent with
                the result in a hidden message.
  transcript  - the whole exchange with the toast dismissed.

Usage: cast.py <star-binary> <workspace> <out.cast> <stage> [repo-root]
"""

import fcntl
import json
import os
import signal
import struct
import subprocess
import select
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

    def find(self, needle):
        for y, line in enumerate(self.screen.display):
            x = line.find(needle)
            if x >= 0:
                return x, y
        return None

    def click(self, x, y, times=2, gap=0.09):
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
    if rec.find("Would you like to initialize"):
        rec.send("\x1b")
        time.sleep(2)


def drive_failure(rec, repo):
    landing(rec)
    rec.type_text(
        "Run the monitor regression test and show me the result: go test "
        "./internal/agent -run TestCoderAgentCanMonitorBackgroundProcesses -count=1"
    )
    time.sleep(0.5)
    rec.send("\r")
    rec.wait_for("Ran 1 command", timeout=240)
    settle(rec)
    rec.double_click_text("Ran 1 command")
    rec.wait_for("double-click to collapse", timeout=20)
    rec.wait_for("not in its effective set", timeout=30)
    settle(rec)
    frame(rec, "01-failing-test-before-fix")


def kill_dev_server():
    subprocess.run(["/usr/bin/pkill", "-f", MARKER], check=False)


def start_watch(rec):
    """Ask for the watch and wait for the monitor toast."""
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


def drive_dialog(rec, repo):
    """The monitor toast just after the tool starts."""
    start_watch(rec)
    frame(rec, "02-monitor-dialog")


def drive_question(rec, repo):
    """A question typed and answered while the monitor still runs."""
    start_watch(rec)
    ask_question(rec)
    frame(rec, "03-question-while-monitoring")


def drive_exit(rec, repo):
    """The watched process is killed; Star wakes the agent with the result."""
    start_watch(rec)
    kill_dev_server()
    rec.wait_for("The dev server exited", timeout=120)
    settle(rec)
    rec.send("\x1b[<35;1;1M")
    time.sleep(0.4)
    frame(rec, "04-exit-wake")


def drive_transcript(rec, repo):
    """The whole exchange, toast dismissed: no XML, no fake user message."""
    start_watch(rec)
    ask_question(rec)
    kill_dev_server()
    rec.wait_for("The dev server exited", timeout=120)
    settle(rec)
    # Hide the toast so the transcript is unobstructed.
    rec.send("\x1b")
    time.sleep(0.8)
    rec.wait_for("Star is monitoring a command", timeout=5, absent=True)
    rec.send("\x1b[<35;1;1M")
    time.sleep(0.4)
    frame(rec, "05-clean-transcript")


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
        if stage == "failure":
            drive_failure(rec, repo)
        elif stage == "dialog":
            drive_dialog(rec, repo)
        elif stage == "question":
            drive_question(rec, repo)
        elif stage == "exit":
            drive_exit(rec, repo)
        elif stage == "transcript":
            drive_transcript(rec, repo)
        else:
            raise SystemExit(f"unknown stage {stage!r}")
    finally:
        kill_dev_server()
        rec.close()
        print(f"wrote {cast_path} ({len(rec.events)} events, {len(rec.raw)} bytes)")


if __name__ == "__main__":
    main()
