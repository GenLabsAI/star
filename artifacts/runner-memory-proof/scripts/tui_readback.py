#!/usr/bin/env python3
"""Open the real Star TUI on the proof project and capture /memory.

Star starts with DECA_AGENT_API_BASE_URL pointing at the local proof
backend, syncs account memory at app start, then opens the /memory dialog
in a pty. Stills are saved as PNG and plain text. The model provider in
crush.json points at the local stub model; no provider is called.
"""
import fcntl
import os
import select
import struct
import sys
import termios
import time

import pyte
from PIL import Image, ImageDraw, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
PROOF = os.path.dirname(HERE)
WORK = os.environ.get("PROOF_WORK", os.path.join(PROOF, "work"))
FRAMES = os.path.join(PROOF, "frames")
STAR = os.environ.get("STAR_BIN", os.path.join(os.path.dirname(os.path.dirname(os.path.dirname(HERE))), "bin", "star"))
COLS, ROWS = 150, 40


class Screen(pyte.Screen):
    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs)


COLORS = {
    "black": (39, 40, 34), "red": (224, 108, 117), "green": (152, 195, 121),
    "brown": (229, 192, 123), "yellow": (229, 192, 123), "blue": (97, 175, 239),
    "magenta": (198, 120, 221), "cyan": (86, 182, 194), "white": (222, 220, 210),
    "default": (222, 220, 210),
}
DEFAULT_BG = (39, 40, 34)


def rgb(name, default):
    if name in COLORS:
        return COLORS[name]
    if isinstance(name, str) and len(name) == 6:
        try:
            return tuple(int(name[i:i + 2], 16) for i in (0, 2, 4))
        except ValueError:
            pass
    return default


def render(screen, png_path):
    fg_default = (222, 220, 210)
    scale = 2
    cw, ch = 8, 17
    try:
        font = ImageFont.truetype("DejaVuSansMono.ttf", 14)
    except Exception:
        font = ImageFont.load_default(size=14)
    img = Image.new("RGB", (COLS * cw * 1, ROWS * ch), DEFAULT_BG)
    draw = ImageDraw.Draw(img)
    for y in range(ROWS):
        row = screen.buffer[y]
        for x in range(COLS):
            cell = row[x]
            fg = rgb(cell.fg, fg_default)
            bg = rgb(cell.bg, DEFAULT_BG)
            if cell.reverse:
                fg, bg = bg, fg
            if bg != DEFAULT_BG:
                draw.rectangle([x * cw, y * ch, (x + 1) * cw, (y + 1) * ch], fill=bg)
            if cell.data and cell.data != " ":
                draw.text((x * cw, y * ch), cell.data, font=font, fill=fg)
    img.save(png_path)


class TUI:
    def __init__(self, argv, env, cwd):
        self.screen = Screen(COLS, ROWS)
        self.stream = pyte.ByteStream(self.screen)
        pid, fd = os.forkpty()
        if pid == 0:
            os.chdir(cwd)
            os.execvpe(argv[0], argv, env)
        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 1500, 900))
        self.pid, self.fd = pid, fd

    def pump(self, timeout=0.1):
        ready, _, _ = select.select([self.fd], [], [], timeout)
        if ready:
            try:
                data = os.read(self.fd, 1 << 16)
            except OSError:
                return False
            if not data:
                return False
            self.stream.feed(data)
        return True

    def text(self):
        return "\n".join(self.screen.display)

    def wait_for(self, needle, timeout=60, absent=False):
        end = time.time() + timeout
        while time.time() < end:
            self.pump(0.2)
            if (needle not in self.text()) if absent else (needle in self.text()):
                return True
        raise TimeoutError(f"timed out waiting for {needle!r}")

    def send(self, data):
        os.write(self.fd, data.encode())
        time.sleep(0.05)

    def close(self):
        try:
            os.kill(self.pid, 9)
            os.waitpid(self.pid, 0)
        except Exception:
            pass


def main():
    seed_path = os.path.join(WORK, "seed.json")
    import json
    seed = json.load(open(seed_path))
    base = os.environ.get("API_BASE", "http://127.0.0.1:18100")
    port = os.environ.get("MODEL_PORT", "18101")
    repo = os.environ.get("FIXTURE_REPO", os.path.join(WORK, "fixture-repo"))
    home = os.path.join(WORK, "tui-home")
    os.makedirs(home, exist_ok=True)
    os.makedirs(FRAMES, exist_ok=True)
    with open(os.path.join(repo, "crush.json"), "w") as fh:
        json.dump({
            "options": {"disable_default_providers": True, "disable_provider_auto_update": True},
            "permissions": {"allowed_tools": ["bash", "memory", "view", "grep", "glob"]},
            "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
                                   "base_url": f"http://127.0.0.1:{port}/v1", "api_key": "local",
                                   "models": [{"id": "local-stub-model", "name": "Local stub",
                                               "context_window": 200000, "default_max_tokens": 4096}]}},
            "models": {"large": {"provider": "mock", "model": "local-stub-model"},
                       "small": {"provider": "mock", "model": "local-stub-model"}},
        }, fh, indent=2)
    env = {
        "PATH": os.environ.get("PATH", "/usr/bin:/bin"), "TERM": "xterm-256color",
        "COLORTERM": "truecolor", "CLICOLOR_FORCE": "1", "LANG": "C.UTF-8",
        "HOME": home, "XDG_CONFIG_HOME": os.path.join(home, ".config"),
        "XDG_DATA_HOME": os.path.join(home, ".local", "share"),
        "XDG_STATE_HOME": os.path.join(home, ".local", "state"),
        "GIT_TERMINAL_PROMPT": "0",
        "DECA_AGENT_API_BASE_URL": base, "DECA_API_KEY": seed["api_key"],
    }
    tui = TUI([STAR], env, repo)
    try:
        hit = None
        end = time.time() + 60
        while time.time() < end:
            tui.pump(0.2)
            txt = tui.text()
            if "Would you like to initialize" in txt:
                hit = "init"
                break
            if "Ready" in txt or "Ask anything" in txt or "ctrl+p" in txt:
                hit = "ready"
                break
        if hit == "init":
            tui.send("\x1b")
            time.sleep(1.5)
        tui.wait_for("Ready", timeout=40) if False else time.sleep(2.0)
        # Open the /memory dialog.
        for ch in "/memory":
            tui.send(ch)
        time.sleep(0.8)
        tui.send("\r")
        tui.wait_for("Memory", timeout=30)
        note = os.environ.get("PROOF_NOTE", "cloud-actions-note")
        tui.wait_for(note, timeout=30)
        tui.pump(1.0)
        txt = tui.text()
        with open(os.path.join(FRAMES, "01-tui-memory-list.txt"), "w") as fh:
            fh.write(txt + "\n")
        render(tui.screen, os.path.join(FRAMES, "01-tui-memory-list.png"))
        print("captured memory list frame; note visible:", note in txt)
    finally:
        tui.close()


if __name__ == "__main__":
    main()
