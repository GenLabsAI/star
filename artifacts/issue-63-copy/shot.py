#!/usr/bin/env python3
"""Render one captured Star frame, plus what the copy put on the clipboard.

The top part is the terminal as pyte replays it, cell by cell, with the
colours Star emitted. The bottom strip is the clipboard text decoded from the
OSC 52 write in the same capture: exactly what a remote or cloud terminal
would hand to the user's clipboard.

Usage: shot.py <capture.bin> <out.png> <title> [--cols N] [--rows N]
"""

import argparse
import os
import sys
import textwrap

import pyte
from PIL import Image, ImageDraw, ImageFont

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", ".."))
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import record  # noqa: E402

FONT_CANDIDATES = [
    "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
    "/usr/share/fonts/truetype/liberation/LiberationMono-Regular.ttf",
    "/tmp/gomod/golang.org/x/image@v0.48.0/font/gofont/ttfs/Go-Mono.ttf",
]

PALETTE = {
    "black": "#1b1b22",
    "red": "#ff5f5f",
    "green": "#5fff87",
    "brown": "#ffaf5f",
    "blue": "#5f87ff",
    "magenta": "#ff5fff",
    "cyan": "#5fffff",
    "white": "#e6e6e6",
    "default": "#d7d7d7",
}


def font_path(size):
    for path in FONT_CANDIDATES:
        if os.path.exists(path):
            return ImageFont.truetype(path, size)
    # The project helper downloads JetBrains Mono next to the scripts.
    sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))
    from tui_font import resolve_font

    return ImageFont.truetype(resolve_font(script_dir=os.path.dirname(os.path.abspath(__file__)) + "/.."), size)


class Screen(pyte.Screen):
    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs, **kwargs)


def colour(name, default):
    # pyte reports an unset colour as "default"; that is the terminal's own
    # foreground or background, not a palette entry.
    if not name or name == "default":
        return default
    if name in PALETTE:
        return PALETTE[name]
    if name.startswith("#"):
        return name
    return default


def render(capture, cols, rows, title, out):
    screen = Screen(cols, rows)
    pyte.ByteStream(screen).feed(capture)

    cw, ch = 9, 20
    pad = 18
    head = 34
    clip_lines = 12
    width = cols * cw + pad * 2
    height = head + rows * ch + pad + 24 + clip_lines * 18 + pad
    img = Image.new("RGB", (width, height), "#0e0e13")
    draw = ImageDraw.Draw(img)
    mono = font_path(18)
    small = font_path(13)
    tiny = font_path(12)

    draw.text((pad, 10), title, font=mono, fill="#ffd479")

    for y in range(rows):
        for x in range(cols):
            cell = screen.buffer[y][x]
            fg = colour(cell.fg, PALETTE["default"])
            bg = colour(cell.bg, "#0e0e13")
            if cell.reverse:
                fg, bg = bg, fg
            px = pad + x * cw
            py = head + y * ch
            draw.rectangle([px, py, px + cw - 1, py + ch - 1], fill=bg)
            if cell.data.strip():
                draw.text((px, py + 1), cell.data, font=tiny, fill=fg)

    # Clipboard strip.
    top = head + rows * ch + pad
    draw.line([pad, top - 8, width - pad, top - 8], fill="#33333d")
    writes = [
        w
        for w in record.osc52(capture)
        if "text" in w
    ]
    if writes:
        text = writes[0]["text"]
        label = (
            f"Clipboard after the copy: {len(text)} characters "
            f"from OSC 52 (the channel a remote session uses)"
        )
        body = text
    else:
        label = "Clipboard after the copy: nothing - Star wrote no clipboard data"
        body = ""
    draw.text((pad, top), label, font=small, fill="#8be9a8" if writes else "#ff8787")
    yy = top + 22
    for line in textwrap.wrap(body.replace("\n", " \\n "), 110)[: clip_lines - 1]:
        draw.text((pad + 10, yy), line, font=small, fill="#cfcfe0")
        yy += 18

    img.save(out)
    print(f"{out}: {len(writes)} clipboard write(s)")


def main():
    p = argparse.ArgumentParser()
    p.add_argument("capture")
    p.add_argument("out")
    p.add_argument("title")
    p.add_argument("--cols", type=int, default=120)
    p.add_argument("--rows", type=int, default=36)
    args = p.parse_args()
    render(open(args.capture, "rb").read(), args.cols, args.rows, args.title, args.out)


if __name__ == "__main__":
    main()
