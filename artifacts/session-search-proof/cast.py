#!/usr/bin/env python3
"""Record the real Star search: in the terminal, and in the TUI dialog.

The binary is the real Star built from this worktree, reading a database seeded
through Star's own message and search services (see ../../tools/searchproof).
The model behind the TUI is a scripted local endpoint; nothing in the search
path touches it. Every byte Star writes is recorded at 130x40 (TUI) or 100x18
(command) with TERM=xterm-256color, COLORTERM=truecolor and CLICOLOR_FORCE=1,
so the cast carries the SGR colour Star emits. render.py replays it and paints
the stills and the typing GIF.

Usage:
  cast.py tui <star> <project-dir> <home> <out.cast>
  cast.py cli <star> <project-dir> <home> <data-dir> <query> <out.cast>
"""

import fcntl
import json
import os
import select
import signal
import struct
import sys
import termios
import time

import pyte

# The dialog is wide: one row shows the part, the snippet and the session.
# STAR_PROOF_COLS and STAR_PROOF_ROWS resize it, so a row can be checked at
# a narrow terminal, a normal one and the wide one the owner uses.
COLS, ROWS = int(os.environ.get("STAR_PROOF_COLS", 130)), int(os.environ.get("STAR_PROOF_ROWS", 40))
CLI_COLS, CLI_ROWS = 100, 12

SETTLE = 0.9


class Screen(pyte.Screen):
    """pyte 0.8 rejects a private SGR (xterm modifyOtherKeys), which Star
    sends at startup. Its parameters are not colour, so drop them."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs, **kwargs)


class Recorder:
    def __init__(self, argv, env, cwd, cast_path, cols=COLS, rows=ROWS):
        self.cast_path = cast_path
        self.events = []
        self.start = time.time()
        self.cols, self.rows = cols, rows
        self.screen = Screen(cols, rows)
        self.stream = pyte.ByteStream(self.screen)
        self.pid, self.fd = self._spawn(argv, env, cwd)

    def _spawn(self, argv, env, cwd):
        pid, fd = os.forkpty()
        if pid == 0:
            os.chdir(cwd)
            os.execvpe(argv[0], argv, env)
        winsize = struct.pack("HHHH", self.rows, self.cols, 1300, 800)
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
        self.stream.feed(data)
        stamp = round(time.time() - self.start, 3)
        self.events.append([stamp, "o", data.decode("utf-8", "replace")])
        return True

    def send(self, text):
        os.write(self.fd, text.encode())

    def type_text(self, text, delay=0.055):
        """Type like a person: one key, one screen update, a short pause.

        The pause is what makes the recorded narrowing readable; it is also
        long enough for the dialog's 150ms debounce to fire per word, which is
        the behaviour the GIF is about.
        """
        for ch in text:
            self.send(ch)
            self.pump(0.01)
            time.sleep(delay)

    def text(self):
        return "\n".join(self.screen.display)

    def wait_for(self, needle, timeout=60, absent=False):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.pump(0.05):
                break
            if (needle in self.text()) != absent:
                return True
        raise TimeoutError(f"timed out waiting for {needle!r}")

    def wait_any(self, needles, timeout=60):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.pump(0.05):
                break
            if any(needle in self.text() for needle in needles):
                return True
        raise TimeoutError(f"timed out waiting for any of {needles!r}")

    def hold(self, seconds=SETTLE):
        end = time.time() + seconds
        while time.time() < end:
            self.pump(0.05)

    def close(self):
        header = {
            "version": 2,
            "width": self.cols,
            "height": self.rows,
            "timestamp": int(self.start),
            "env": {"SHELL": "/bin/bash", "TERM": "xterm-256color"},
            "title": "Star session search proof",
        }
        with open(self.cast_path, "w") as f:
            f.write(json.dumps(header) + "\n")
            for event in self.events:
                f.write(json.dumps(event) + "\n")
        try:
            os.kill(self.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass


def tui_env(home):
    env = {
        "HOME": home,
        "PATH": os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CLICOLOR_FORCE": "1",
        "XDG_CONFIG_HOME": home + "/.config",
        "XDG_DATA_HOME": home + "/.local/share",
        "CRUSH_GLOBAL_CONFIG": home + "/.config/crush",
        "CRUSH_GLOBAL_DATA": home + "/.local/share/crush",
        "CRUSH_DISABLE_METRICS": "1",
        "CRUSH_DISABLE_PROVIDER_AUTO_UPDATE": "1",
    }
    return env


def clear_query(rec, length):
    """Empty the search box, so the next shot starts from a clean query."""
    rec.send("\x7f" * (length + 2))
    rec.hold(0.5)


def record_tui(star, project, home, cast_path):
    rec = Recorder([star], tui_env(home), project, cast_path, COLS, ROWS)
    try:
        # The first run of a fresh project asks to initialize it; the search
        # proof does not need that, so decline.
        if not _wait_or_none(rec, "Would you like to initialize", 40):
            pass
        rec.send("\x1b")
        rec.wait_for("Ready", timeout=40)
        rec.hold()

        # The command palette is the reliable way in from a pty; the dialog
        # itself is opened by "Search" exactly as ctrl+shift+f opens it.
        rec.send("\x10")
        rec.wait_for("Commands", timeout=15)
        rec.type_text("search", delay=0.06)
        rec.send("\r")
        rec.wait_for("Search every session: your messages", timeout=15)
        rec.hold(1.2)

        # 1. Empty query.
        rec.hold(1.0)

        # 2. A few strong hits, then the same search narrowed word by word.
        rec.type_text("migration")
        rec.wait_for("your message", timeout=25)
        rec.hold()
        rec.type_text(" happy path", delay=0.045)
        rec.wait_for("happy path", timeout=25)
        rec.hold(1.4)

        # 3. Nothing that matches.
        clear_query(rec, len("migration happy path"))
        rec.type_text("kubernetes helm chart")
        rec.wait_for("No session matches", timeout=20)
        rec.hold(1.2)

        # 4. One more strong query, for the before/after table.
        clear_query(rec, len("kubernetes helm chart"))
        rec.type_text("deploy")
        rec.wait_for("Deploy checklist", timeout=25)
        rec.hold(1.2)
    finally:
        rec.close()
        print(f"wrote {cast_path} ({len(rec.events)} events)")


def _wait_or_none(rec, needle, timeout):
    try:
        rec.wait_for(needle, timeout=timeout)
        return True
    except TimeoutError:
        return False


def record_cli(star, project, home, data_dir, query, cast_path):
    env = tui_env(home)
    env["CRUSH_DATA_DIR"] = data_dir
    args = [star, "session", "search"] + ([query] if query else [])
    rec = Recorder(args, env, project, cast_path, CLI_COLS, CLI_ROWS)
    try:
        # A command's output is its screen; wait for the process to finish.
        deadline = time.time() + 60
        while time.time() < deadline:
            if not rec.pump(0.1):
                break
        rec.hold(0.2)
    finally:
        rec.close()
        print(f"wrote {cast_path} ({len(rec.events)} events)")


def main():
    if len(sys.argv) < 6:
        raise SystemExit(__doc__)
    mode = sys.argv[1]
    if mode == "tui":
        _, _, star, project, home, cast_path = sys.argv
        record_tui(star, project, home, cast_path)
    elif mode == "cli":
        _, _, star, project, home, data_dir, query, cast_path = sys.argv
        record_cli(star, project, home, data_dir, query, cast_path)
    else:
        raise SystemExit(f"unknown mode {mode!r}")


if __name__ == "__main__":
    main()
