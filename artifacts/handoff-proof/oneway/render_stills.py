#!/usr/bin/env python3
"""Render the recorded screens to PNG stills at about 1700x1000.

Each frame JSON from record_oneway.py is a grid of cells with the exact
foreground and background pyte saw, so these images are the recorded
terminal, not a re-creation of it.

Usage:
  python3 render_stills.py --frames /tmp/oneway/run/frames \
    --out artifacts/handoff-proof/oneway/stills \
    --font /tmp/oneway/dejavu-fonts-ttf-2.37/ttf/DejaVuSansMono.ttf
"""

from __future__ import annotations

import argparse
import glob
import json
import os

from PIL import Image, ImageDraw, ImageFont

CELL_W = 8
CELL_H = 20
FONT_SIZE = 13
HEADER_H = 44
DEFAULT_BG = (15, 15, 19)
DEFAULT_FG = (230, 230, 235)

NAMED = {
    "black": (0, 0, 0),
    "red": (205, 49, 49),
    "green": (13, 188, 121),
    "brown": (229, 229, 16),
    "yellow": (229, 229, 16),
    "blue": (36, 114, 200),
    "magenta": (188, 63, 188),
    "cyan": (17, 168, 205),
    "white": (229, 229, 229),
    "brightblack": (102, 102, 102),
    "brightred": (241, 76, 76),
    "brightgreen": (35, 209, 139),
    "brightyellow": (245, 245, 67),
    "brightblue": (59, 142, 234),
    "brightmagenta": (214, 112, 214),
    "brightcyan": (41, 184, 219),
    "brightwhite": (255, 255, 255),
}


def color(value, fallback):
    if not value or value == "default":
        return fallback
    if isinstance(value, (list, tuple)):
        return tuple(value[:3])
    s = str(value)
    if s.startswith("#") and len(s) == 7:
        return tuple(int(s[i : i + 2], 16) for i in (1, 3, 5))
    if len(s) == 6:
        try:
            return tuple(int(s[i : i + 2], 16) for i in (0, 2, 4))
        except ValueError:
            pass
    if s in NAMED:
        return NAMED[s]
    if s.isdigit():
        n = int(s)
        if n < 16:
            base = [
                NAMED["black"],
                NAMED["red"],
                NAMED["green"],
                NAMED["brown"],
                NAMED["blue"],
                NAMED["magenta"],
                NAMED["cyan"],
                NAMED["white"],
            ]
            rgb = base[n % 8]
            if n >= 8:
                rgb = tuple(min(255, c + 60) for c in rgb)
            return rgb
        if 16 <= n <= 231:
            n -= 16
            levels = [0, 95, 135, 175, 215, 255]
            return (levels[n // 36], levels[(n // 6) % 6], levels[n % 6])
        if n >= 232:
            v = 8 + (n - 232) * 10
            return (v, v, v)
    return fallback


def render(path, out_path, font, bold_font):
    doc = json.load(open(path))
    width = doc["width"] * CELL_W
    body_h = doc["height"] * CELL_H
    img = Image.new("RGB", (width, body_h + HEADER_H), DEFAULT_BG)
    draw = ImageDraw.Draw(img)
    # One caption on every still: the frame's own label, the note that says
    # what happened, and the recording time.
    draw.rectangle([0, 0, width, HEADER_H - 1], fill=(22, 22, 28))
    title = ImageFont.truetype(font.path, 15)
    small = ImageFont.truetype(font.path, 12)
    draw.text((14, 6), "STAR  " + doc["label"], font=title, fill=(240, 240, 245))
    draw.text((14, 25), doc["note"], font=small, fill=(160, 160, 170))
    stamp = f"t={doc['t']:.1f}s"
    draw.text(
        (width - 14 - draw.textlength(stamp, font=small), 14),
        stamp,
        font=small,
        fill=(160, 160, 170),
    )
    for y, row in enumerate(doc["cells"]):
        x = 0
        for cell in row:
            ch, fg, bg, bold, reverse, underscore, italics = cell
            fgc = color(fg, DEFAULT_FG)
            bgc = color(bg, DEFAULT_BG)
            if reverse:
                fgc, bgc = bgc, fgc
            px, py = x * CELL_W, HEADER_H + y * CELL_H
            if bgc != DEFAULT_BG:
                draw.rectangle([px, py, px + CELL_W - 1, py + CELL_H - 1], fill=bgc)
            if ch and ch != " ":
                f = bold_font if bold else font
                draw.text((px, py + 1), ch, font=f, fill=fgc)
            if underscore:
                draw.line([px, py + CELL_H - 3, px + CELL_W - 1, py + CELL_H - 3], fill=fgc)
            x += 1
    img.save(out_path)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--frames", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--font", required=True)
    args = ap.parse_args()
    os.makedirs(args.out, exist_ok=True)
    font = ImageFont.truetype(args.font, FONT_SIZE)
    bold_path = args.font.replace("DejaVuSansMono.ttf", "DejaVuSansMono-Bold.ttf")
    bold_font = ImageFont.truetype(
        bold_path if os.path.isfile(bold_path) else args.font, FONT_SIZE
    )
    names = sorted(glob.glob(os.path.join(args.frames, "*.json")))
    for path in names:
        base = os.path.splitext(os.path.basename(path))[0]
        out_path = os.path.join(args.out, base + ".png")
        render(path, out_path, font, bold_font)
        print(out_path)


if __name__ == "__main__":
    main()
