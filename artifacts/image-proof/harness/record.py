#!/usr/bin/env python3
"""Record the two-choice image block from Star's real pty output.

Star runs on a pty at 170x50. This script feeds the bytes it writes into a
terminal emulator (pyte), asks for the tall screenshot with a scripted model,
then captures colour frames, each 1700x1000 pixels:

  * the transcript with the image as a thumbnail,
  * the same image after a real double click opened it in the browser,
  * the same block after space and "o", unchanged, so neither key reaches a
    full-size terminal view or opens the file.

Nothing here draws a TUI frame: the text, colours and layout come from the
program's own byte stream. Only the PNG raster step is local. The double
click is a real SGR mouse press and release pair on the image's header row.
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

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, "..", "..", ".."))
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
    if os.path.isfile(FONT):
        try:
            return ImageFont.truetype(FONT, size)
        except OSError:
            pass
    # Pillow's bundled font scales from Pillow 10.1, so a machine without
    # JetBrains Mono can still rasterise the cells.
    try:
        return ImageFont.load_default(size=size)
    except TypeError:
        return ImageFont.load_default()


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

    def click(x, y):
        # SGR mouse: "M" is the press, "m" the release. Coordinates are 1-based.
        press = f"\x1b[<0;{x + 1};{y + 1}M".encode()
        release = f"\x1b[<0;{x + 1};{y + 1}m".encode()
        send(press)
        send(release)

    def block():
        """Return the image header row and its lines, or (-1, [])."""
        with lock:
            lines = [
                "".join(screen.buffer[y][x].data for x in range(COLS)).rstrip()
                for y in range(ROWS)
            ]
        start = next(
            (
                y
                for y, line in enumerate(lines)
                if "image " in line and "double-click to open" in line
            ),
            -1,
        )
        if start < 0:
            return -1, []
        end = start + 1
        while end < ROWS and end < start + 10 and lines[end].strip():
            end += 1
        return start, lines[start:end]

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
        if not seen("double click opens", 180):
            sys.exit("timed out waiting for the scripted turn")
        time.sleep(5)

        row, before = block()
        if row < 0:
            sys.exit("the image block is not on screen")
        thumbnail = snapshot("thumbnail", screen, lock)
        write_header(header_line(before[0]))
        print(f"thumbnail: {thumbnail}", file=sys.stderr)
        print(f"block rows before any input: {len(before)}", file=sys.stderr)

        # Focus the transcript, then double click the image's header row.
        send(b"\t")
        time.sleep(1.2)
        row, _ = block()
        if row < 0:
            sys.exit("the image block left the screen after focusing")
        click(20, row)
        time.sleep(0.08)
        click(20, row)

        if not seen("opened in your browser", 20):
            # A machine without a browser prints the path instead; accept it,
            # but say so so the frame is not read as a visible browser.
            if seen("no browser to open", 5):
                print("warning: no browser handler on this machine", file=sys.stderr)
            else:
                sys.exit("the double click did not open the image")
        time.sleep(2.5)

        row, opened = block()
        opened_frame = snapshot("opened", screen, lock)
        print(f"opened: {opened_frame}", file=sys.stderr)
        print(f"block after double click: {len(opened)} rows", file=sys.stderr)

        # No full-size view is left: space must not change the block, and "o"
        # must not open a second copy.
        send(b" ")
        time.sleep(2)
        row, after_space = block()
        send(b"o")
        time.sleep(2)
        row, after_o = block()

        if after_space != opened:
            print("warning: space changed the image block", file=sys.stderr)
            return 1
        if after_o != after_space:
            print("warning: o changed the image block", file=sys.stderr)
            return 1
        if any("space to" in line or "o to open" in line for line in after_o):
            print("warning: the old expand/open hint is still on screen", file=sys.stderr)
            return 1

        unchanged = snapshot("after-space-and-o", screen, lock)
        print(f"unchanged after space and o: {unchanged}", file=sys.stderr)

        # Copy the browser's own rendering into the frame folder when the
        # opener saved one (see open-in-browser.js).
        browser_shot = os.environ.get("BROWSER_SHOT", "")
        for _ in range(150):
            if not browser_shot or os.path.isfile(browser_shot):
                break
            time.sleep(0.2)
        if browser_shot and os.path.isfile(browser_shot):
            dst = os.path.join(OUT, "image-opened-in-browser.png")
            Image.open(browser_shot).save(dst)
            print(f"browser: {dst}", file=sys.stderr)

        flow = flow_gif(
            [
                ("image-thumbnail-1700x1000.png", "thumbnail only"),
                ("image-opened-1700x1000.png", "double click opened the browser"),
                ("image-after-space-and-o-1700x1000.png", "space and o do nothing"),
            ]
        )
        print(f"flow: {flow}", file=sys.stderr)
        return 0
    finally:
        done.set()
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
        except ProcessLookupError:
            pass
        os.close(master)
        thread.join(timeout=2)


def header_line(line):
    cut = line.find("double-click to open")
    if cut < 0:
        return line.strip()
    return line[: cut + len("double-click to open")].strip()


def snapshot(name, screen, lock):
    path = os.path.join(OUT, f"image-{name}-1700x1000.png")
    font = load_font(15)
    img = Image.new("RGB", (WIDTH, HEIGHT), DEFAULT_BG)
    draw = ImageDraw.Draw(img)
    with lock:
        rows = [[screen.buffer[y][x] for x in range(COLS)] for y in range(ROWS)]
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


def write_header(line):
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


def flow_gif(frames):
    """Make a short GIF from named frames, with a caption bar on each."""
    path = os.path.join(OUT, "image-two-choices.gif")
    images = []
    for name, caption in frames:
        frame = Image.open(os.path.join(OUT, name)).convert("RGB")
        bar = Image.new("RGB", (frame.width, 70), "#17171c")
        draw = ImageDraw.Draw(bar)
        font = load_font(30)
        draw.text((40, 20), caption, font=font, fill="#e8e6ef")
        composed = Image.new("RGB", (frame.width, frame.height + 70))
        composed.paste(frame, (0, 0))
        composed.paste(bar, (0, frame.height))
        images.append(composed)
    images[0].save(
        path,
        save_all=True,
        append_images=images[1:],
        duration=[2600, 2600, 2600],
        loop=0,
        optimize=True,
    )
    return path


if __name__ == "__main__":
    sys.exit(main())
