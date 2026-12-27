#!/usr/bin/env python3
"""Render a tmux `capture-pane -p -e -N` dump to a PNG.

Used for the before/after screenshots in artifacts/tui-glitches. The dump is
fed to pyte, a terminal emulator, so colours and cursor positioning match what
a terminal would show, then each cell is painted with JetBrains Mono.
"""

import argparse
import os
import sys

import pyte
from PIL import Image, ImageDraw, ImageFont

DEFAULT_BG = "#101014"
DEFAULT_FG = "#e5e5e5"

NAMED = {
    "black": "#000000",
    "red": "#cd3131",
    "green": "#0dbc79",
    "brown": "#e5e510",
    "blue": "#2472c8",
    "magenta": "#bc3fbc",
    "cyan": "#11a8cd",
    "white": "#e5e5e5",
    "brightblack": "#666666",
    "brightred": "#f14c4c",
    "brightgreen": "#23d18b",
    "brightbrown": "#f5f543",
    "brightblue": "#3b8eea",
    "brightmagenta": "#d670d6",
    "brightcyan": "#29b8db",
    "brightwhite": "#ffffff",
}


def color(value, default):
    if not value or value == "default":
        return default
    if value in NAMED:
        return NAMED[value]
    if len(value) == 6 and all(c in "0123456789abcdefABCDEF" for c in value):
        return "#" + value
    return default


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--cols", type=int, required=True)
    ap.add_argument("--rows", type=int, required=True)
    ap.add_argument("--font", default=None)
    ap.add_argument("--font-size", type=int, default=24)
    ap.add_argument("--pad", type=int, default=10)
    ap.add_argument("--bg", default=DEFAULT_BG)
    ap.add_argument("--wallpaper", default=None, help="fill default cells with this colour")
    ap.add_argument("--out", required=True)
    ap.add_argument("raw")
    args = ap.parse_args()

    here = os.path.dirname(os.path.abspath(__file__))
    font_path = args.font
    if not font_path:
        for candidate in (
            os.path.join(here, "..", "JetBrainsMono-Regular.ttf"),
            os.path.join(here, "JetBrainsMono-Regular.ttf"),
        ):
            if os.path.isfile(candidate):
                font_path = candidate
                break
    if not font_path:
        sys.exit("JetBrainsMono-Regular.ttf not found; pass --font")

    raw = open(args.raw, "r", encoding="utf-8", errors="replace").read()
    lines = raw.splitlines()
    screen = pyte.Screen(args.cols, args.rows)
    stream = pyte.ByteStream(screen)
    for y in range(args.rows):
        line = lines[y] if y < len(lines) else ""
        stream.feed(f"\x1b[{y + 1};1H".encode() + line.encode("utf-8"))

    font = ImageFont.truetype(font_path, args.font_size)
    cell_w = max(1, round(font.getlength("M")))
    ascent, descent = font.getmetrics()
    cell_h = ascent + descent + 2
    width = args.cols * cell_w + args.pad * 2
    height = args.rows * cell_h + args.pad * 2
    bg_default = args.wallpaper or args.bg
    img = Image.new("RGB", (width, height), bg_default)
    draw = ImageDraw.Draw(img)

    for y in range(args.rows):
        row = screen.buffer[y]
        for x in range(args.cols):
            cell = row[x]
            fg = color(cell.fg, DEFAULT_FG)
            bg = color(cell.bg, bg_default)
            if cell.reverse:
                fg, bg = bg, fg
            x0 = args.pad + x * cell_w
            y0 = args.pad + y * cell_h
            if bg.lower() != bg_default.lower():
                draw.rectangle([x0, y0, x0 + cell_w - 1, y0 + cell_h - 1], fill=bg)
            ch = cell.data or " "
            if ch != " ":
                draw.text((x0, y0), ch, font=font, fill=fg)

    img.save(args.out)
    print(f"wrote {args.out} ({width}x{height})")


if __name__ == "__main__":
    main()
