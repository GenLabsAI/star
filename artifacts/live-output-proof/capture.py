#!/usr/bin/env python3
"""Record the real Star TUI in a pty at 170x45 and paint one colour still.

The binary is Star built from this worktree. The model behind it is the
scripted local endpoint in stub_model.py. The bash tool, its progress
publisher, the chat item and the renderer are production code.

The still is cut while the bash call is still running: the screen must show
two or more output lines and no later line, so the output can only have
arrived before the result.

Usage: capture.py <star-binary> <workspace> <out.png> <cast-path>
"""

import fcntl
import json
import os
import re
import select
import signal
import struct
import subprocess
import sys
import termios
import time

import pyte
from PIL import Image, ImageDraw, ImageFont

COLS, ROWS = 170, 45
CELL_W, CELL_H = 10.2, 22.2
FONT_SIZE = 17
BG = (39, 40, 34)
FG = (222, 220, 210)
TARGET = (1700, 1000)
CAPTION = "A bash tool call: output appears while it is still running."
FONT_DIR = os.environ.get("PROOF_FONTS", ".devcache/fonts")
ANSI_SGR = re.compile(r"\x1b\[([0-9;]*)m")


class Screen(pyte.Screen):
    """pyte rejects the private SGR Star sends; it carries no colour."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs, **kwargs)


class Recorder:
    def __init__(self, argv, env, cwd):
        self.events = []
        self.start = time.time()
        self.raw = bytearray()
        self.screen = Screen(COLS, ROWS)
        self.stream = pyte.ByteStream(self.screen)
        pid, fd = os.forkpty()
        if pid == 0:
            os.chdir(cwd)
            os.execvpe(argv[0], argv, env)
        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 1700, 1000))
        self.pid, self.fd = pid, fd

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
        self.events.append([round(time.time() - self.start, 3), "o", data.decode("utf-8", "replace")])
        return True

    def send(self, text):
        os.write(self.fd, text.encode())

    def text(self):
        return "\n".join(self.screen.display)

    def wait_for(self, needle, timeout=120, absent=False):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.pump(0.05):
                break
            if (needle in self.text()) != absent:
                return True
        raise TimeoutError(f"timed out waiting for {needle!r}")

    def close(self):
        try:
            os.kill(self.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass


def xterm256(index):
    base = [
        (0, 0, 0), (128, 0, 0), (0, 128, 0), (128, 128, 0),
        (0, 0, 128), (128, 0, 128), (0, 128, 128), (192, 192, 192),
        (128, 128, 128), (255, 0, 0), (0, 255, 0), (255, 255, 0),
        (0, 0, 255), (255, 0, 255), (0, 255, 255), (255, 255, 255),
    ]
    if index < 16:
        return base[index]
    if index < 232:
        n = index - 16
        return tuple(0 if v == 0 else 55 + v * 40 for v in (n // 36, (n % 36) // 6, n % 6))
    v = 8 + (index - 232) * 10
    return (v, v, v)


NAMED = {
    "black": (0, 0, 0), "red": (205, 49, 49), "green": (13, 188, 121),
    "brown": (229, 229, 16), "yellow": (229, 229, 16), "blue": (36, 114, 200),
    "magenta": (188, 63, 188), "cyan": (17, 168, 205), "white": (229, 229, 229),
    "brightblack": (102, 102, 102), "brightred": (241, 76, 76),
    "brightgreen": (35, 209, 139), "brightyellow": (245, 245, 67),
    "brightblue": (59, 142, 234), "brightmagenta": (214, 112, 214),
    "brightcyan": (41, 184, 219), "brightwhite": (255, 255, 255),
}


def colour(value, default):
    if value is None or value == "default":
        return default
    if isinstance(value, int):
        return xterm256(value)
    if isinstance(value, str) and re.fullmatch(r"[0-9a-fA-F]{6}", value):
        return tuple(int(value[i : i + 2], 16) for i in (0, 2, 4))
    return NAMED.get(value, default)


def paint(screen, path):
    width, height = round(COLS * CELL_W), round(ROWS * CELL_H)
    image = Image.new("RGB", (width, height), BG)
    draw = ImageDraw.Draw(image)
    regular = ImageFont.truetype(os.path.join(FONT_DIR, "JetBrainsMono-Regular.ttf"), FONT_SIZE)
    bold = ImageFont.truetype(os.path.join(FONT_DIR, "JetBrainsMono-Bold.ttf"), FONT_SIZE)
    for y in range(ROWS):
        for x in range(COLS):
            cell = screen.buffer[y][x]
            fg, bg = colour(cell.fg, FG), colour(cell.bg, BG)
            if cell.reverse:
                fg, bg = bg, fg
            left, top = round(x * CELL_W), round(y * CELL_H)
            if bg != BG:
                draw.rectangle([left, top, round((x + 1) * CELL_W), round((y + 1) * CELL_H)], fill=bg)
            if not cell.data or cell.data == " ":
                continue
            draw.text((left, top - 1), cell.data, font=bold if cell.bold else regular, fill=fg)
    image = image.resize(TARGET, Image.LANCZOS)

    bar = 90
    canvas = Image.new("RGB", (TARGET[0], TARGET[1] + bar), (16, 16, 20))
    canvas.paste(image, (0, 0))
    caption_font = ImageFont.truetype(os.path.join(FONT_DIR, "JetBrainsMono-Regular.ttf"), 30)
    ImageDraw.Draw(canvas).text((30, TARGET[1] + 28), CAPTION, font=caption_font, fill=(242, 242, 245))
    ImageDraw.Draw(canvas).rectangle([0, 0, TARGET[0], 4], fill=(125, 92, 255))
    canvas.save(path)


def main():
    star, workspace, out_png, cast_path = sys.argv[1:5]
    home = os.path.join(os.path.dirname(cast_path), "home")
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
    }
    rec = Recorder([star], env, workspace)
    try:
        deadline = time.time() + 120
        last_report = 0.0
        confirmed = False
        while time.time() < deadline:
            rec.pump(0.05)
            text = rec.text()
            if "enter confirm" in text and not confirmed:
                rec.send("\r")
                confirmed = True
                time.sleep(1.5)
            elif "Would you like to initialize" in text:
                rec.send("\x1b")
                time.sleep(1.0)
            elif "Ready" in text:
                break
            if os.environ.get("PROOF_DEBUG") and time.time() - last_report > 5:
                last_report = time.time()
                print("WAIT:", " | ".join(line for line in text.splitlines() if line.strip())[-400:], flush=True)
        else:
            raise TimeoutError("the TUI never became ready")
        time.sleep(1.0)
        for ch in "Run the slow scan and show its output as it comes.":
            rec.send(ch)
            rec.pump(0.002)
        rec.send("\r")
        # The still must be taken mid-run: two lines are there, later ones
        # are not, so the output beat the tool result.
        rec.wait_for("tick 2", timeout=90)
        rec.wait_for("tick 5", timeout=5, absent=True)
        text = rec.text()
        if "tick 1" not in text or "tick 2" not in text:
            raise SystemExit("the screen does not show two streamed lines")
        if not any(word in text for word in ("Running", "Bash", "Working")):
            raise SystemExit("the screen does not show the running bash call")
        paint(rec.screen, out_png)
        sgr = []
        for event in rec.events:
            for params in ANSI_SGR.findall(event[2]):
                if params.startswith(("38;5", "48;5")):
                    sgr.append("256")
                elif params.startswith(("38;2", "48;2")):
                    sgr.append("truecolor")
        if not sgr:
            raise SystemExit("refusing to claim colour: the pty carried no SGR colour")
        with open(cast_path, "w") as f:
            f.write(
                json.dumps(
                    {
                        "version": 2,
                        "width": COLS,
                        "height": ROWS,
                        "timestamp": int(rec.start),
                        "env": {"TERM": "xterm-256color"},
                        "title": "Star live output proof",
                    }
                )
                + "\n"
            )
            for event in rec.events:
                f.write(json.dumps(event) + "\n")
        print(f"wrote {out_png} from {len(rec.raw)} bytes, {len(sgr)} SGR colour sequences")
    except Exception:
        print("--- final screen ---")
        print(rec.text())
        print("--- raw tail ---")
        print(rec.raw[-3000:].decode("utf-8", "replace"))
        raise
    finally:
        rec.close()


if __name__ == "__main__":
    main()
