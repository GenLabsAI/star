"""Render captured tmux panes to PNG.

record.sh saves each frame twice: the raw ANSI (`*.ansi`, kept as evidence)
and tmux's plain rendering of the screen (`*.txt`). This draws the plain
frames with a monospace font, so the picture is exactly the terminal's
layout with no re-wrapping or terminal emulation in the middle. Color is
the one thing the plain capture drops; the ANSI files are kept next to the
PNGs for anyone who wants to replay them with their own emulator.

Usage: python3 render_frames.py [frames_dir]
"""

import glob
import os
import sys

from PIL import Image, ImageDraw, ImageFont

FONT_SIZE = 15
LINE_HEIGHT = 19
PAD = 16
FG = "#dcdcdc"
BG = "#101014"

# Reuse the project's font helper so this renderer matches the other TUI
# artifacts: it finds a TTF next to the scripts, falls back to one already
# on the machine, and downloads JetBrains Mono only as a last resort.
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from tui_font import resolve_font  # noqa: E402


def render(text_path, out_path, font):
    with open(text_path, errors="replace") as f:
        lines = f.read().expandtabs(4).splitlines()
    if len(lines) > 34:
        lines = lines[:34]
    width = max((len(line) for line in lines), default=1) + 2
    char_w = font.getlength("M")
    canvas = Image.new(
        "RGB",
        (int(PAD * 2 + char_w * width), PAD * 2 + LINE_HEIGHT * len(lines)),
        BG,
    )
    draw = ImageDraw.Draw(canvas)
    for i, line in enumerate(lines):
        # Fonts disagree on box-drawing alignment; drawing whole lines keeps
        # columns aligned with the terminal instead of per-cell rounding.
        draw.text((PAD, PAD + i * LINE_HEIGHT), line, font=font, fill=FG)
    canvas.save(out_path)
    print("wrote", out_path)


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    frames = sys.argv[1] if len(sys.argv) > 1 else os.path.join(here, "frames")
    font_path = resolve_font()
    print("font", font_path)
    font = ImageFont.truetype(font_path, FONT_SIZE)
    for path in sorted(glob.glob(os.path.join(frames, "*.txt"))):
        out = os.path.join(frames, os.path.basename(path).replace(".txt", ".png"))
        render(path, out, font)


if __name__ == "__main__":
    main()
