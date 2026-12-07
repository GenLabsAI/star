#!/usr/bin/env python3
"""Render a captured terminal transcript as a scrolling GIF.

This is a *replay*, not a screen recording: every character comes from the
transcript file, framed as a terminal window, scrolled at a steady rate. The
sandbox this was produced in had no screen recorder, so the proof ships the
raw transcript (the authority) and this replay of it (the visual).

Usage:
    python3 artifacts/handoff-proof/render_transcript.py \
        artifacts/handoff-proof/roundtrip-transcript.txt \
        artifacts/handoff-proof/proof.gif

Requires: Pillow. The shared tui_font helper downloads a monospace TTF on
first use.
"""

import argparse
import os
import re
import sys

from PIL import Image, ImageDraw

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.dirname(HERE))
from tui_font import resolve_font  # noqa: E402

ANSI = re.compile(r"\x1B\[[0-9;?]*[a-zA-Z]")

FG = (242, 242, 245)
MUTED = (141, 141, 153)
ACCENT = (125, 92, 255)
OK = (80, 200, 140)
BAD = (235, 100, 100)
BG = (16, 16, 20)
BAR = (32, 32, 40)


def parse_args(argv=None):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("transcript", help="Captured terminal transcript.")
    p.add_argument("out", help="Output .gif path.")
    p.add_argument("--width", type=int, default=900)
    p.add_argument("--font-size", type=int, default=13)
    p.add_argument("--visible", type=int, default=30, help="Visible lines.")
    p.add_argument("--step", type=int, default=4, help="Lines per frame.")
    p.add_argument("--colors", type=int, default=32, help="GIF palette size.")
    p.add_argument("--frame-ms", type=int, default=90)
    p.add_argument("--font", default=None)
    p.add_argument("--title", default="handoff bundle proof — replay of the captured transcript")
    return p.parse_args(argv)


def read_lines(path):
    with open(path, "r", encoding="utf-8", errors="replace") as f:
        raw = f.read()
    raw = ANSI.sub("", raw).replace("\r\n", "\n").replace("\r", "")
    return raw.split("\n")


def color_for(line):
    stripped = line.rstrip()
    if stripped.startswith("=="):
        return ACCENT
    if "ok:" in stripped or stripped.endswith("all checks passed"):
        return OK
    if stripped.startswith("FAIL") or "ERROR" in stripped or "FAIL:" in stripped:
        return BAD
    if stripped.startswith("$ "):
        return MUTED
    return FG


def main(argv=None):
    args = parse_args(argv)
    font_path = resolve_font(args.font)
    from PIL import ImageFont

    font = ImageFont.truetype(font_path, args.font_size)
    title_font = ImageFont.truetype(font_path, args.font_size - 1)
    line_h = int(args.font_size * 1.35)
    pad = 18
    bar_h = 30
    width = args.width
    height = bar_h + pad * 2 + line_h * args.visible

    lines = read_lines(args.transcript)
    # Trim trailing blank lines so the last frame ends on the result.
    while lines and not lines[-1].strip():
        lines.pop()

    starts = list(range(0, max(1, len(lines) - args.visible + 1), args.step))
    if not starts:
        starts = [0]
    if starts[-1] != max(0, len(lines) - args.visible):
        starts.append(max(0, len(lines) - args.visible))

    frames = []
    for start in starts:
        img = Image.new("RGB", (width, height), BG)
        d = ImageDraw.Draw(img)
        d.rectangle([0, 0, width, bar_h], fill=BAR)
        d.text((pad, bar_h // 2 - args.font_size // 2), args.title,
               font=title_font, fill=MUTED)
        y = bar_h + pad
        for line in lines[start:start + args.visible]:
            d.text((pad, y), line[:170], font=font, fill=color_for(line))
            y += line_h
        frames.append(img.convert("P", palette=Image.ADAPTIVE, colors=args.colors))

    # Hold on the last frame so the result is readable.
    frames.append(frames[-1])
    durations = [args.frame_ms] * len(frames)
    durations[-1] = 2200
    frames[0].save(
        args.out,
        save_all=True,
        append_images=frames[1:],
        duration=durations,
        loop=0,
        optimize=True,
    )
    size = os.path.getsize(args.out)
    print(f"wrote {args.out}: {len(frames)} frames, {size / 1024:.0f} KiB, "
          f"{len(lines)} transcript lines")


if __name__ == "__main__":
    main()
