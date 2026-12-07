#!/usr/bin/env python3
"""Render captured terminal frames as a slideshow GIF.

Each input is a `tmux capture-pane -p` snapshot (plain text, ANSI already
gone). This is a *replay*, not a screen recording: the sandbox has no screen
recorder and no browser, so the captured text is the authority and the GIF is
a readable presentation of it.

Usage:
    python3 render_frames.py handoff.gif 01-laptop.txt 02-palette.txt ...
"""

import argparse
import os
import sys

from PIL import Image, ImageDraw, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.dirname(os.path.dirname(HERE)))
from tui_font import resolve_font  # noqa: E402

FG = (232, 232, 238)
MUTED = (150, 150, 162)
ACCENT = (140, 110, 255)
OK = (90, 205, 145)
BG = (14, 14, 18)
BAR = (30, 30, 38)


def color_for(line):
    s = line.rstrip()
    if "OKAY!" in s or "Working tree published" in s:
        return OK
    if s.startswith("LAPTOP") or s.startswith("CLOUD") or s.startswith("REMOTE"):
        return ACCENT
    if "Hand Off to Cloud" in s:
        return ACCENT
    if s.lstrip().startswith("$ ") or s.lstrip().startswith(">"):
        return MUTED
    return FG


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("out")
    ap.add_argument("frames", nargs="+")
    ap.add_argument("--titles", nargs="*", default=[])
    ap.add_argument("--width", type=int, default=1180)
    ap.add_argument("--font-size", type=int, default=13)
    ap.add_argument("--hold-ms", type=int, default=2400)
    args = ap.parse_args()

    font = ImageFont.truetype(resolve_font(None), args.font_size)
    title_font = ImageFont.truetype(resolve_font(None), args.font_size)
    line_h = int(args.font_size * 1.28)
    pad, bar_h = 16, 28

    cols = max(len(line) for f in args.frames
               for line in open(f, encoding="utf-8").read().split("\n"))
    rows = max(len(open(f, encoding="utf-8").read().split("\n")) for f in args.frames)
    width = args.width
    height = bar_h + pad * 2 + line_h * rows

    images = []
    for i, path in enumerate(args.frames):
        title = args.titles[i] if i < len(args.titles) else os.path.basename(path)
        lines = open(path, encoding="utf-8").read().split("\n")
        while lines and not lines[-1].strip():
            lines.pop()
        img = Image.new("RGB", (width, height), BG)
        d = ImageDraw.Draw(img)
        d.rectangle([0, 0, width, bar_h], fill=BAR)
        d.text((pad, bar_h // 2 - args.font_size // 2), title, font=title_font, fill=MUTED)
        y = bar_h + pad
        for line in lines:
            d.text((pad, y), line[:cols], font=font, fill=color_for(line))
            y += line_h
        images.append(img.convert("P", palette=Image.ADAPTIVE, colors=64))

    durations = [args.hold_ms] * len(images)
    durations[-1] = 4200
    images[0].save(args.out, save_all=True, append_images=images[1:],
                   duration=durations, loop=0, optimize=True)
    print(f"wrote {args.out}: {len(images)} frames, "
          f"{os.path.getsize(args.out) / 1024:.0f} KiB, {cols}x{rows} chars")


if __name__ == "__main__":
    main()
