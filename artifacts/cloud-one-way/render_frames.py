#!/usr/bin/env python3
"""Render the proof's captured screens to PNG.

Each frame-*.txt is the 140x45 pyte screen exactly as the terminal showed
it. The font comes from artifacts/tui_font.py so these match the other
Star proof renders.

Usage: python3 artifacts/cloud-one-way/render_frames.py <run-dir>
"""

import glob
import os
import sys

from PIL import Image, ImageDraw, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.dirname(HERE))
from tui_font import resolve_font  # noqa: E402

FONT_SIZE = 15
PAD = 14
FG = "#e5e5e5"
BG = "#101014"


def main() -> None:
    run_dir = os.path.abspath(sys.argv[1])
    font_path = resolve_font(script_dir=os.path.dirname(HERE))
    font = ImageFont.truetype(font_path, FONT_SIZE)

    cell_w = font.getlength("M")
    line_h = int(FONT_SIZE * 1.45)

    for path in sorted(glob.glob(os.path.join(run_dir, "frame-*.txt"))):
        lines = open(path).read().splitlines() or [""]
        cols = max(len(line) for line in lines)
        img = Image.new(
            "RGB", (int(cols * cell_w) + PAD * 2, len(lines) * line_h + PAD * 2), BG
        )
        draw = ImageDraw.Draw(img)
        for row, line in enumerate(lines):
            draw.text((PAD, PAD + row * line_h), line, font=font, fill=FG)
        out = path[:-4] + ".png"
        img.save(out)
        print("wrote", out)


if __name__ == "__main__":
    main()
