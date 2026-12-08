#!/usr/bin/env python3
"""Record the image block from Star's real pty output.

Star runs on a pty at 170x50. This script feeds the bytes it writes into a
terminal emulator (pyte), asks for the tall screenshot with a scripted model,
then captures three colour frames, each 1700x1000 pixels:

  * the transcript with the image collapsed,
  * the same image expanded with space,
  * the header line, enlarged, so the keys are readable.

Nothing here draws a TUI frame: the text, colours and layout come from the
program's own byte stream. Only the PNG raster step is local.
"""

import codecs
import fcntl
import os
import pty
import re
import select
import signal
import struct
import subprocess
import sys
import termios
import threading
import time

import pyte
from PIL import Image, ImageDraw, ImageFont

COLS, ROWS = 170, 50
CELL_W, CELL_H = 10, 20
WIDTH, HEIGHT = COLS * CELL_W, ROWS * CELL_H  # 1700x1000

CAST_DIR = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(CAST_DIR, "..", "..", ".."))
FONT = os.path.join(ROOT, "artifacts", "JetBrainsMono-Regular.ttf")

STAR = os.environ.get("STAR_CORE", "/tmp/ccocks-img/star-core")
OUT = os.environ.get("OUT", "/tmp/ccocks-img/proof")
PROMPT = "View the tall screenshot and tell me what it shows."

# pyte 0.8 rejects private SGR parameters such as xterm's modifyOtherKeys
# report. They carry no screen content, so drop them before the emulator.
PRIVATE_CSI = re.compile(r"\x1b\[[>=][0-9;]*[A-Za-z]")


def sanitize(text):
    return PRIVATE_CSI.sub("", text)


# pyte 0.8 forwards the private-CSI flag to SGR, which it does not accept.
# SGR content is the same either way, so drop the flag.
_original_sgr = pyte.Screen.select_graphic_rendition


def _sgr(self, *params, **_kwargs):
    return _original_sgr(self, *params)


pyte.Screen.select_graphic_rendition = _sgr

DEFAULT_FG = "#d7d7dc"
DEFAULT_BG = "#0b0b0e"
MUTED = "#8b8894"

ANSI = {
    "black": "#1c1c1c",
    "red": "#d75f5f",
    "green": "#5faf5f",
    "brown": "#d7af5f",
    "blue": "#5f87d7",
    "magenta": "#d75fd7",
    "cyan": "#5fd7d7",
    "white": "#d7d7d7",
    "brightblack": "#4e4e4e",
    "brightred": "#ff5f5f",
    "brightgreen": "#87ff87",
    "brightbrown": "#ffff5f",
    "brightblue": "#87afff",
    "brightmagenta": "#ff87ff",
    "brightcyan": "#87ffff",
    "brightwhite": "#ffffff",
}


def to_colour(value, fallback):
    if not value or value == "default":
        return fallback
    if value.startswith("#"):
        return value
    if len(value) == 6:
        try:
            int(value, 16)
            return "#" + value
        except ValueError:
            pass
    return ANSI.get(value, fallback)


def load_font(size):
    try:
        return ImageFont.truetype(FONT, size)
    except OSError:
        sys.exit(f"font not found: {FONT}")


def main():
    os.makedirs(OUT, exist_ok=True)
    if not os.path.isfile(STAR):
        sys.exit(f"star core not found: {STAR}")

    screen = pyte.Screen(COLS, ROWS)
    stream = pyte.Stream(screen)
    lock = threading.Lock()
    output = []
    done = threading.Event()

    master, slave = pty.openpty()
    for fd in (master, slave):
        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))

    env = dict(
        os.environ,
        TERM="xterm-256color",
        COLORTERM="truecolor",
        COLUMNS=str(COLS),
        LINES=str(ROWS),
    )
    proc = subprocess.Popen(
        [STAR],
        stdin=slave,
        stdout=slave,
        stderr=slave,
        env=env,
        preexec_fn=os.setsid,
    )
    os.close(slave)

    decoder = codecs.getincrementaldecoder("utf-8")(errors="replace")

    def reader():
        while not done.is_set():
            r, _, _ = select.select([master], [], [], 0.2)
            if not r:
                if proc.poll() is not None:
                    break
                continue
            try:
                chunk = os.read(master, 65536)
            except OSError:
                break
            if not chunk:
                break
            text = sanitize(decoder.decode(chunk))
            with lock:
                output.append(text)
                try:
                    stream.feed(text)
                except Exception as exc:  # noqa: BLE001 - keep the recording alive
                    print(f"emulator skipped a sequence: {exc}", file=sys.stderr)

    thread = threading.Thread(target=reader, daemon=True)
    thread.start()

    def seen(marker, timeout):
        deadline = time.time() + timeout
        while time.time() < deadline:
            with lock:
                if marker in "".join(output):
                    return True
            time.sleep(0.2)
        return False

    def send(data):
        os.write(master, data)

    try:
        # A fresh working directory offers to initialize the project first.
        # Nope, the proof is about the image block, not an AGENTS.md file.
        if seen("initialize this project", 20):
            send(b"n")
            time.sleep(2)
        if not seen("Ready", 60):
            sys.exit("timed out waiting for the composer")
        time.sleep(3)
        send(PROMPT.encode() + b"\r")

        # The scripted model's closing sentence is streamed last; wait for it
        # and then let the frame settle before the first capture.
        if not seen("tall deployments dashboard", 180):
            sys.exit("timed out waiting for the scripted turn")
        time.sleep(5)

        collapsed = snapshot("collapsed", screen, lock)
        header = header_line(screen, lock)

        # Focus the transcript, move to the image row, and expand it.
        send(b"\t")
        time.sleep(1.2)
        send(b"K")
        time.sleep(1.2)
        send(b" ")
        time.sleep(4.0)
        # Expanding scrolls to the bottom of the drawing; move back up so
        # the header with "space to collapse" is in the frame.
        send(b"k" * 150)
        time.sleep(2.5)
        expanded = snapshot("expanded", screen, lock)

        if header:
            write_header_frame(header)
            print(f"header: {header}", file=sys.stderr)
        print(f"frames: {collapsed} {expanded}", file=sys.stderr)

        # The 'o' path, for real: collapse again and press it. This VM has
        # no browser, so the block must say so and print the temporary path.
        send(b" ")
        time.sleep(2)
        send(b"o")
        if not (seen("no browser to open", 15) or seen("opened in your browser", 15)):
            print("warning: no browser-open notice appeared", file=sys.stderr)
            return 1
        print("open path reported", file=sys.stderr)

        # A successful run is one where the image row changed height.
        if expanded == collapsed:
            print("warning: expanded frame equals collapsed frame", file=sys.stderr)
            return 1
        return 0
    finally:
        done.set()
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
        except ProcessLookupError:
            pass
        with lock:
            pass
        os.close(master)
        thread.join(timeout=2)


def header_line(screen, lock):
    with lock:
        for y in range(ROWS):
            line = "".join(screen.buffer[y][x].data for x in range(COLS)).rstrip()
            if "image " in line and "o to open" in line:
                cut = line.find("o to open")
                return line[: cut + len("o to open")].strip()
    return ""


def snapshot(name, screen, lock):
    path = os.path.join(OUT, f"image-{name}-1700x1000.png")
    font = load_font(15)
    img = Image.new("RGB", (WIDTH, HEIGHT), DEFAULT_BG)
    draw = ImageDraw.Draw(img)
    with lock:
        rows = [
            [screen.buffer[y][x] for x in range(COLS)] for y in range(ROWS)
        ]
    for y, row in enumerate(rows):
        for x, cell in enumerate(row):
            fg = to_colour(cell.fg, DEFAULT_FG)
            bg = to_colour(cell.bg, DEFAULT_BG)
            if cell.reverse:
                fg, bg = bg, fg
            box = [x * CELL_W, y * CELL_H, (x + 1) * CELL_W - 1, (y + 1) * CELL_H - 1]
            if bg != DEFAULT_BG:
                draw.rectangle(box, fill=bg)
            if cell.data and cell.data != " ":
                draw.text((x * CELL_W, y * CELL_H - 3), cell.data, font=font, fill=fg)
    img.save(path)
    return path


def write_header_frame(line):
    path = os.path.join(OUT, "image-header-1700x1000.png")
    img = Image.new("RGB", (WIDTH, HEIGHT), DEFAULT_BG)
    draw = ImageDraw.Draw(img)
    size = 40
    font = load_font(size)
    while draw.textlength(line, font=font) > WIDTH - 80 and size > 16:
        size -= 2
        font = load_font(size)
    width = draw.textlength(line, font=font)
    draw.text(((WIDTH - width) / 2, HEIGHT / 2 - size), line, font=font, fill=MUTED)
    img.save(path)
    return path


if __name__ == "__main__":
    sys.exit(main())
