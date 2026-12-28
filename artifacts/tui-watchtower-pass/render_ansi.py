#!/usr/bin/env python3
"""Render a tmux `capture-pane -e` ANSI screen capture to a PNG.

Usage: render_ansi.py <capture.txt> <out.png> [cols] [rows]
"""

import os
import sys

import pyte
from PIL import Image, ImageDraw, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(os.path.join(HERE, "..", ".."))
FONT = os.path.join(REPO, "internal", "ui", "image", "paintbrush", "assets", "FiraMono-Regular.ttf")
FONT_SIZE = 17
CELL_W = 10.2
CELL_H = 22.2
BG = (39, 40, 34)
FG = (222, 220, 210)


class Screen(pyte.Screen):
    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs, **kwargs)


def paint(screen, path, font):
    width = round(screen.columns * CELL_W)
    height = round(screen.lines * CELL_H)
    image = Image.new("RGB", (width, height), BG)
    draw = ImageDraw.Draw(image)
    for y in range(screen.lines):
        for x in range(screen.columns):
            cell = screen.buffer[y][x]
            if not cell.data or cell.data == " ":
                continue
            fg = FG
            if isinstance(cell.fg, str) and len(cell.fg) == 6:
                fg = tuple(int(cell.fg[i : i + 2], 16) for i in (0, 2, 4))
            left = round(x * CELL_W)
            top = round(y * CELL_H)
            if cell.reverse:
                draw.rectangle([left, top, round((x + 1) * CELL_W), round((y + 1) * CELL_H)], fill=fg)
                draw.text((left, top - 1), cell.data, font=font, fill=BG)
            else:
                draw.text((left, top - 1), cell.data, font=font, fill=fg)
    image.save(path)


def main():
    capture, out = sys.argv[1:3]
    cols = int(sys.argv[3]) if len(sys.argv) > 3 else 120
    rows = int(sys.argv[4]) if len(sys.argv) > 4 else 36
    screen = Screen(cols, rows)
    stream = pyte.ByteStream(screen)
    with open(capture, "rb") as handle:
        data = handle.read().replace(b"\r\n", b"\n").replace(b"\n", b"\r\n")
    stream.feed(data)
    paint(screen, out, ImageFont.truetype(FONT, FONT_SIZE))
    print(f"wrote {out}")


if __name__ == "__main__":
    main()
