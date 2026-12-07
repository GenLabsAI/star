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
        self.home = os.path.join(outdir, "home")
        self.chunks: list[bytes] = []
        self.frames = 0
        self.session_id = ""
        self.stop_file = "/tmp/preview-proof-stop"
        self.setup_home()

    def setup_home(self) -> None:
        config_dir = os.path.join(self.home, ".config", "crush")
        data_dir = os.path.join(self.home, ".local", "share", "crush")
        work = os.path.join(self.home, "work")
        for d in (config_dir, data_dir, work):
            os.makedirs(d, exist_ok=True)
        cfg = {
            "options": {
                "disable_default_providers": True,
                "disable_notifications": True,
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
                            "name": "Deca 2.6 Mini",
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
        with open(os.path.join(config_dir, "crush.json"), "w", encoding="utf-8") as fh:
            json.dump(cfg, fh)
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

    def snapshot(self, tag: str) -> str:
        try:
            import pyte
        except ImportError:
            return ""
        screen = pyte.Screen(COLS, ROWS)
        stream = pyte.Stream(screen)
        stream.feed(self.text())
        lines = [line.rstrip() for line in screen.display]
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

        self.send_line("/cloud", 2.0)
        self.snapshot("cloud-mode")

        self.send_line("hello", 2.0)
        ok = self.wait_text("hello", 30)
        print(f"first cloud turn sent: {ok}", file=sys.stderr)
        self.snapshot("turn-started")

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
        script_b64 = base64.b64encode(self.script.encode()).decode()
        command = (
            "Set up the preview on this machine. Run exactly this command and then "
            "paste its complete output verbatim:\n"
            f"printf %s '{script_b64}' | base64 -d > /tmp/preview-setup.sh && "
            f"SESSION_ID={self.session_id} EDGE_TOKEN={edge_token} "
            "bash /tmp/preview-setup.sh"
        )
        self.send_line(command, 3.0)
        self.snapshot("setup-sent")

        deadline = time.time() + self.budget
        minted = False
        while time.time() < deadline:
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
        shutil.rmtree(os.path.join(self.outdir, "home", "work"), ignore_errors=True)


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
