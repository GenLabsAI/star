#!/usr/bin/env python3
"""Drive the real Star TUI in colour and record the whole preview flow.

This is the end-to-end recorder: a real pty at 170x45 with
TERM=xterm-256color and COLORTERM=truecolor, running the same Bubble Tea
program users run, against the real agent API and a real cloud machine.

    user asks for a page  ->  agent writes and serves it  ->  the
    environment publishes it  ->  the assistant says the URL in the chat
    ->  the URL is opened  ->  the session ends  ->  the URL is dead

Every terminal frame is captured from the live screen with pyte, which
keeps the colours the TUI emitted, so the video is the real render.
Nothing prints a credential: the edge token and session id reach the
machine inside the prompt text, and the transcript is only kept here.
"""

from __future__ import annotations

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
import urllib.request

import pyte

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from frames import Renderer  # noqa: E402

ROWS, COLS = 45, 170
SAMPLE = 0.35  # seconds between recorded frames
FRAME_DIR = "/tmp/e2e-frames"
TUNNEL_TARGET = "/tmp/preview-proof-tunnel"
STOP_FILE = "/tmp/e2e-stop"
ANNOUNCED_FILE = "/tmp/e2e-announced"
URL_RE = re.compile(r"https://[a-z0-9-]+\.trycloudflare\.com/p/[A-Za-z0-9_-]+/")


class Screen(pyte.Screen):
    """pyte chokes on private SGR sequences the TUI emits; ignore them."""

    def select_graphic_rendition(self, *args, **kwargs):
        try:
            return super().select_graphic_rendition(*args)
        except Exception:  # noqa: BLE001 - cosmetic sequence
            return None


class Rig:
    def __init__(self, binary: str, outdir: str, budget: float) -> None:
        self.binary = os.path.abspath(binary)
        self.outdir = outdir
        self.budget = budget
        self.home = "/tmp/e2e-home"
        self.work = "/tmp/e2e-work"
        self.screen = Screen(COLS, ROWS)
        self.stream = pyte.Stream(self.screen)
        self.renderer = Renderer(COLS, ROWS)
        self.still_renderer = Renderer(COLS, ROWS, scale=2)
        self.frames = 0
        self.manifest: list[dict] = []
        self.last_frame = 0.0
        self.session_id = ""
        self.url = ""
        self.setup_home()
        self.setup_frames()

    # ── environment ─────────────────────────────────────────────────
    def setup_home(self) -> None:
        shutil.rmtree(self.home, ignore_errors=True)
        config_dir = os.path.join(self.home, ".config", "crush")
        data_dir = os.path.join(self.home, ".local", "share", "crush")
        for d in (config_dir, data_dir, self.work):
            os.makedirs(d, exist_ok=True)
        # crushrc is bash, so $DECA_API_KEY expands in memory and the key
        # never lands on disk while the provider still resolves it.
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

    def setup_frames(self) -> None:
        shutil.rmtree(FRAME_DIR, ignore_errors=True)
        os.makedirs(FRAME_DIR, exist_ok=True)
        os.makedirs(os.path.join(self.outdir, "stills"), exist_ok=True)

    # ── pty ─────────────────────────────────────────────────────────
    def start(self) -> None:
        pid, fd = pty.fork()
        if pid == 0:
            os.chdir(self.work)
            os.execve(self.binary, [self.binary, "--debug"], self.env)
            os._exit(127)
        self.pid, self.fd = pid, fd
        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))

    def read_available(self, timeout: float) -> bool:
        r, _, _ = select.select([self.fd], [], [], timeout)
        if not r:
            return True
        try:
            data = os.read(self.fd, 65536)
        except OSError:
            return False
        if not data:
            return False
        self.stream.feed(data.decode("utf-8", errors="replace"))
        return True

    def pump(self, seconds: float, until=None) -> bool:
        end = time.time() + seconds
        while time.time() < end:
            if not self.read_available(0.05):
                return False
            if time.time() - self.last_frame >= SAMPLE:
                self.frame()
            if until is not None and until():
                return True
        return until() if until is not None else False

    def frame(self) -> None:
        self.last_frame = time.time()
        self.frames += 1
        path = os.path.join(FRAME_DIR, f"{self.frames:05d}.png")
        self.renderer.image(self.screen).save(path)
        self.manifest.append(
            {"i": self.frames, "t": round(time.time() - self.t0, 2), "path": path}
        )

    def still(self, tag: str) -> str:
        self.frame()
        path = os.path.join(self.outdir, "stills", f"{tag}.png")
        self.still_renderer.image(self.screen).save(path)
        # The frame index lets the video cut at this moment exactly.
        with open(os.path.join(self.outdir, "stills", f"{tag}.index"), "w") as fh:
            fh.write(f"{self.frames}\n")
        return path

    # ── input ───────────────────────────────────────────────────────
    def paste(self, text: str) -> None:
        os.write(self.fd, b"\x1b[200~" + text.encode() + b"\x1b[201~")
        self.pump(0.9)

    def submit(self, text: str, settle: float = 1.4) -> None:
        self.paste(text)
        self.pump(settle)
        os.write(self.fd, b"\r")
        self.pump(1.5)

    # ── observation ─────────────────────────────────────────────────
    def text(self) -> str:
        return "\n".join(line.rstrip() for line in self.screen.display)

    def flat(self) -> str:
        """The screen with its rows glued back together.

        A long URL wraps at the pane width, so the rows have to be joined
        before it can be matched as one string.
        """
        return "".join(line.rstrip() for line in self.screen.display)

    def wait_screen(self, needle: str, timeout: float) -> bool:
        return self.pump(timeout, until=lambda: needle in self.text())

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

    def edge_reachable(self) -> str:
        """Ask the forwarder the same question the TUI asks."""
        req = urllib.request.Request(
            "http://127.0.0.1:18100/deca/v1/preview/session"
            f"?chat_session_id={self.session_id}"
        )
        try:
            with urllib.request.urlopen(req, timeout=20) as resp:
                return f"HTTP {resp.status}"
        except Exception as exc:  # noqa: BLE001
            return f"failed: {exc}"

    # ── the run ─────────────────────────────────────────────────────
    def run(self) -> None:
        for path in (STOP_FILE, ANNOUNCED_FILE):
            if os.path.exists(path):
                os.remove(path)
        self.t0 = time.time()
        self.start()
        self.pump(14)
        self.still("01-boot")

        if "choose a provider and model" in self.text():
            self.submit("deca", 1.2)
            self.pump(1.2)
            self.submit("", 1.5)
            self.pump(2.0)
        self.write("00-config.txt", self.text())

        self.submit("/cloud", 1.8)
        self.wait_screen("CLOUD", 15)
        self.still("02-cloud-mode")

        for _ in range(30):
            sid = self.latest_session()
            if sid:
                self.session_id = sid
                break
            self.pump(1)
        print(f"session: {'found' if self.session_id else 'MISSING'}", file=sys.stderr)

        token = os.environ.get("PREVIEW_EDGE_TOKEN", "")
        bootstrap = (
            "I want to look at a web page from this cloud machine. Set the "
            "preview edge up first. Run exactly this, then poll the log until "
            "it prints EDGE= and show me the last lines: "
            "git clone --depth 1 -b feat/cloud-previews "
            "https://github.com/GenLabsAI/star.git /tmp/star && "
            f"setsid nohup env SESSION_ID={self.session_id} EDGE_TOKEN={token} "
            "ROOT=/tmp/e2e-app bash "
            "/tmp/star/artifacts/preview-proof/e2e/orb-e2e.sh "
            "> /tmp/e2e.log 2>&1 & echo started"
        )
        self.submit(bootstrap, 2.0)
        self.still("03-bootstrap-ask")
        # Not "EDGE=": the prompt above says that too, so it is already on
        # screen before the machine has done anything. Wait for the log
        # lines the script prints once the edge answers through the tunnel.
        ok = self.pump(
            480,
            until=lambda: "previewedge: built" in self.flat()
            and "edge: answering" in self.flat(),
        )
        print(f"edge up: {ok}", file=sys.stderr)
        self.still("04-edge-up")

        # The TUI cannot resolve a hostname that only exists now, so it
        # polls a loopback forwarder; point that at this tunnel.
        hosts = re.findall(r"https://([a-z0-9-]+\.trycloudflare\.com)", self.flat())
        if not hosts:
            # The turn may have ended before the log showed the tunnel;
            # ask for the line itself rather than guessing.
            self.submit("grep -E 'tunnel:|EDGE=' /tmp/e2e.log", 1.0)
            self.pump(20)
            hosts = re.findall(r"https://([a-z0-9-]+\.trycloudflare\.com)", self.flat())
        if not hosts:
            print("no tunnel host in the transcript", file=sys.stderr)
        else:
            with open(TUNNEL_TARGET, "w", encoding="utf-8") as fh:
                fh.write(hosts[-1])
            self.pump(1)
            print(f"forwarder -> {self.edge_reachable()}", file=sys.stderr)

        ask = (
            "Now build me a small page and serve it so I can look at it: write "
            "/tmp/e2e-app/index.html (a dark page that says 'Hello from my cloud "
            "machine' and shows the hostname and the time), then serve "
            "/tmp/e2e-app on port 18411 with a background process that stays up, "
            "then read /tmp/e2e.log and tell me the preview URL it published."
        )
        self.submit(ask, 2.0)
        self.still("05-page-ask")

        announced = self.pump(420, until=lambda: "Preview is open" in self.text())
        print(f"announced in chat: {announced}", file=sys.stderr)
        self.still("06-announced")

        found = URL_RE.search(self.text())
        if found:
            self.url = found.group(0)
            self.write("url.txt", self.url + "\n")
        with open(ANNOUNCED_FILE, "w", encoding="utf-8") as fh:
            fh.write(f"{self.frames}\n")

        # Keep recording while the URL is opened and the session ends, so
        # the video shows the last polls and the teardown, not a freeze.
        self.pump(360, until=lambda: os.path.exists(STOP_FILE))
        self.still("07-end")
        self.write("07-screen.txt", self.text())
        with open(os.path.join(self.outdir, "frames.jsonl"), "w", encoding="utf-8") as fh:
            for row in self.manifest:
                fh.write(json.dumps(row) + "\n")
        try:
            os.kill(self.pid, 2)
            self.pump(2)
        except OSError:
            pass

    def write(self, name: str, body: str) -> None:
        with open(os.path.join(self.outdir, name), "w", encoding="utf-8") as fh:
            fh.write(body)


def main() -> None:
    binary, outdir = sys.argv[1], sys.argv[2]
    budget = float(sys.argv[3]) if len(sys.argv) > 3 else 1800.0
    Rig(binary, outdir, budget).run()


if __name__ == "__main__":
    main()
