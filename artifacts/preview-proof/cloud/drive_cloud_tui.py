#!/usr/bin/env python3
"""Drive the real Star TUI in a pty against the real agent API.

This is the recording rig for the cloud preview proof: it starts the
same Bubble Tea program users run, turns cloud mode on with `/cloud`,
sends one ordinary message so the session and its cloud environment
exist, asks that environment to start a listener through the preview
edge, and keeps the screen available so the preview URL can be read off
the UI, opened in a browser and then killed.

It writes a byte-exact transcript, ANSI-stripped screen snapshots (via
pyte, so the layout is the TUI's real render), and the session id it
used, so the run is reproducible. It never prints a credential.
"""

from __future__ import annotations

import base64
import fcntl
import json
import os
import pty
import re
import select
import shutil
import struct
import subprocess
import sys
import termios
import time

ANSI_RE = re.compile(rb"\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07|\x1b[()][A-Z0-9]")
ROWS, COLS = 45, 140


def strip_ansi(data: bytes) -> str:
    return ANSI_RE.sub(b"", data).decode("utf-8", errors="replace")


class Rig:
    def __init__(self, binary: str, outdir: str, budget: float, script: str):
        self.binary = os.path.abspath(binary)
        self.outdir = outdir
        self.budget = budget
        self.script = script
        # Outside the repository on purpose: a project crush.json in an
        # ancestor directory outranks the global config, and running this
        # rig inside the Star checkout picked up the repo's own config.
        self.home = "/tmp/preview-proof-home"
        self.chunks: list[bytes] = []
        self.frames = 0
        self.session_id = ""
        self.stop_file = "/tmp/preview-proof-stop"
        self.setup_home()

    def setup_home(self) -> None:
        shutil.rmtree(self.home, ignore_errors=True)
        config_dir = os.path.join(self.home, ".config", "crush")
        data_dir = os.path.join(self.home, ".local", "share", "crush")
        work = "/tmp/preview-proof-work"
        shutil.rmtree(work, ignore_errors=True)
        for d in (config_dir, data_dir, work):
            os.makedirs(d, exist_ok=True)
        # crushrc is bash: the loader expands $DECA_API_KEY in memory, so
        # the key never lands in a file while the provider still has it.
        crushrc = """provider add deca --name Deca --type openai \\
    --api-key "$DECA_API_KEY" --base-url "https://api.genlabs.dev/deca/v1"
model add deca/deca-2.6-mini --name "Deca 2.6 Mini" --context-window 200000
model large deca/deca-2.6-mini
model small deca/deca-2.6-mini
"""
        for path in (
            os.path.join(config_dir, "crushrc"),
            os.path.join(data_dir, "crushrc"),
        ):
            with open(path, "w", encoding="utf-8") as fh:
                fh.write(crushrc)
        self.work = work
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
            "DECA_PREVIEW_API_BASE_URL": "http://127.0.0.1:18100",
        }

    # ── pty plumbing ────────────────────────────────────────────────
    def start(self) -> None:
        pid, fd = pty.fork()
        if pid == 0:
            os.chdir(self.work)
            os.execve(self.binary, [self.binary, "--debug"], self.env)
            os._exit(127)
        self.pid, self.fd = pid, fd
        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))

    def drain(self, seconds: float) -> bool:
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
            self.chunks.append(data)
        return True

    def send(self, text: str, pause: float = 1.5) -> None:
        payload = text.encode()
        for i in range(0, len(payload), 128):
            os.write(self.fd, payload[i : i + 128])
            time.sleep(0.02)
        time.sleep(pause)
        self.drain(0.4)

    def send_line(self, text: str, pause: float = 1.5) -> None:
        self.send(text + "\r", pause)

    def paste(self, text: str) -> None:
        """Insert text through bracketed paste.

        Typed keystrokes are the wrong channel here: a "/" is a key the
        composer consumes to open its command palette, so a shell command
        with any path in it cannot be typed. Bubble Tea inserts a paste
        verbatim, which is also what a person pasting a command gets.
        """
        os.write(self.fd, b"\x1b[200~" + text.encode() + b"\x1b[201~")
        time.sleep(0.9)
        self.drain(0.5)

    def submit(self, text: str, settle: float = 1.2) -> None:
        self.paste(text)
        time.sleep(settle)
        self.drain(0.4)
        os.write(self.fd, b"\r")
        self.drain(1.5)

    def wait_screen(self, needle: str, timeout: float) -> bool:
        end = time.time() + timeout
        while time.time() < end:
            if needle in self.screen_text():
                return True
            if not self.drain(0.5):
                return False
        return needle in self.screen_text()

    def text(self) -> str:
        return strip_ansi(b"".join(self.chunks))

    # ── observations ────────────────────────────────────────────────
    def wait_text(self, needle: str, timeout: float) -> bool:
        end = time.time() + timeout
        while time.time() < end:
            if needle in self.text():
                return True
            if not self.drain(0.5):
                return False
        return needle in self.text()

    def screen_text(self) -> str:
        try:
            import pyte
        except ImportError:
            return ""
        # Feed the raw stream: the terminal escapes are what position the
        # cursor, so a stripped transcript renders every frame stacked.
        # Bubble Tea emits private SGR sequences (\x1b[>4;2m) that pyte's
        # screen rejects, so ignore those instead of dying on them.
        class Screen(pyte.Screen):
            def select_graphic_rendition(self, *args, **kwargs):
                try:
                    return super().select_graphic_rendition(*args)
                except Exception:  # noqa: BLE001 - cosmetic sequence
                    return None

        screen = Screen(COLS, ROWS)
        stream = pyte.Stream(screen)
        stream.feed(b"".join(self.chunks).decode("utf-8", errors="replace"))
        return "\n".join(line.rstrip() for line in screen.display)

    def snapshot(self, tag: str) -> str:
        lines = self.screen_text().split("\n")
        while lines and not lines[-1]:
            lines.pop()
        self.frames += 1
        path = os.path.join(self.outdir, f"screen-{self.frames:02d}-{tag}.txt")
        with open(path, "w", encoding="utf-8") as fh:
            fh.write("\n".join(lines) + "\n")
        with open(os.path.join(self.outdir, "screen.txt"), "w", encoding="utf-8") as fh:
            fh.write("\n".join(lines) + "\n")
        return path

    def write(self, name: str, body: str) -> None:
        with open(os.path.join(self.outdir, name), "w", encoding="utf-8") as fh:
            fh.write(body)

    # ── session id ──────────────────────────────────────────────────
    def latest_session(self) -> str:
        try:
            out = subprocess.run(
                [self.binary, "session", "list", "--json"],
                env=self.env,
                cwd=self.work,
                capture_output=True,
                text=True,
                timeout=60,
            )
            rows = json.loads(out.stdout or "[]")
        except Exception as exc:  # noqa: BLE001
            print(f"session list failed: {exc}", file=sys.stderr)
            return ""
        if not isinstance(rows, list) or not rows:
            return ""
        rows.sort(key=lambda r: r.get("modified") or "", reverse=True)
        best = rows[0]
        return best.get("uuid") or best.get("UUID") or ""

    # ── the run ─────────────────────────────────────────────────────
    def run(self) -> None:
        os.makedirs(self.outdir, exist_ok=True)
        if os.path.exists(self.stop_file):
            os.remove(self.stop_file)
        self.start()
        self.drain(12)
        self.snapshot("boot")

        # The picker decides what the cloud runner calls, so pick the one
        # model this run is allowed to use rather than relying on the
        # seeded config being accepted.
        if "choose a provider and model" in self.screen_text():
            self.send("deca", 1.2)
            self.snapshot("picker-search")
            self.send_line("", 1.5)
            self.snapshot("picker-model")
            self.send_line("", 2.0)
            self.snapshot("picker-done")
        else:
            print("no picker at boot", file=sys.stderr)
        if os.environ.get("PREVIEW_DRIVER_DRY"):
            self.write("transcript.txt", self.text())
            os.kill(self.pid, 2)
            return

        self.submit("/cloud", 1.8)
        if not self.wait_screen("CLOUD", 12):
            print("cloud mode did not turn on; retrying", file=sys.stderr)
            self.submit("/cloud", 1.8)
        self.snapshot("cloud-mode")

        self.submit("hello", 1.0)
        ok = self.wait_screen("hello", 20)
        print(f"first cloud turn submitted: {ok}", file=sys.stderr)
        self.snapshot("turn-started")

        # The bridge serves one prompt at a time on a connection, so let
        # the first turn finish (the composer shows its idle placeholder
        # again) before queueing the setup command.
        time.sleep(4)  # let the running state replace the idle placeholder
        idle = self.wait_screen("Ready", 240)
        print(f"first turn finished: {idle}", file=sys.stderr)
        self.snapshot("first-turn-done")

        # Wait for the session to exist, then hand the environment its
        # script with the real chat session id baked in.
        for _ in range(40):
            sid = self.latest_session()
            if sid:
                self.session_id = sid
                break
            time.sleep(1)
        print(f"chat session: {'found' if self.session_id else 'missing'}", file=sys.stderr)
        self.write("session-id.txt", self.session_id + "\n")

        edge_token = os.environ.get("PREVIEW_EDGE_TOKEN", "")
        # One short line: the TUI's composer chokes on a multi-kilobyte
        # paste, and this is the command a person would type anyway. The
        # script it runs is the versioned one from the branch.
        command = (
            "Run exactly this in bash, then paste its printed output: "
            "git clone --depth 1 -b feat/cloud-previews "
            "https://github.com/GenLabsAI/star.git star-repo && cd star-repo && "
            f"setsid nohup env SESSION_ID={self.session_id} EDGE_TOKEN={edge_token} "
            "bash artifacts/preview-proof/cloud/orb-preview.sh "
            "> /tmp/orb-preview.log 2>&1 & sleep 100 && cat /tmp/orb-preview.log"
        )
        self.submit(command, 2.0)
        self.snapshot("setup-sent")

        deadline = time.time() + self.budget
        minted = False
        setup_at = time.time()
        retried = False
        while time.time() < deadline:
            if not minted and not retried and time.time() - setup_at > 200:
                # The first tool call can return before the script has
                # finished its build and tunnel. Ask once more, cheaply.
                retried = True
                print("no url yet; re-reading the log", file=sys.stderr)
                self.submit("cat /tmp/orb-preview.log", 1.0)
            if os.path.exists(self.stop_file):
                print("stop file seen", file=sys.stderr)
                break
            if not self.drain(2.0):
                print("tui exited", file=sys.stderr)
                break
            if not minted and re.search(r"https://[a-z0-9-]+\.trycloudflare\.com", self.text()):
                minted = True
                self.snapshot("tunnel-up")
                print("tunnel url seen", file=sys.stderr)
            if minted and "PREVIEW port=" in self.text() and not os.path.exists(
                os.path.join(self.outdir, "preview-seen")
            ):
                self.snapshot("preview-minted")
                self.write("preview-seen", "1\n")
                print("preview minted", file=sys.stderr)

        self.snapshot("final")
        self.write("transcript.txt", self.text())
        try:
            os.kill(self.pid, 2)
            self.drain(2)
        except OSError:
            pass


def main() -> None:
    binary = sys.argv[1]
    outdir = sys.argv[2]
    budget = float(sys.argv[3]) if len(sys.argv) > 3 else 900.0
    script_path = os.environ.get(
        "PREVIEW_ORB_SCRIPT",
        os.path.join(os.path.dirname(os.path.abspath(__file__)), "orb-preview.sh"),
    )
    with open(script_path, encoding="utf-8") as fh:
        script = fh.read()
    Rig(binary, outdir, budget, script).run()


if __name__ == "__main__":
    main()
