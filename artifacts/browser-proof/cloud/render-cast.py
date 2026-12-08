#!/usr/bin/env python3
"""Render stills from a recorded cast, at a real terminal's colours.

The cast holds the TUI's own byte stream. This replays it through a terminal
emulator (pyte) and paints each cell with a monospace bitmap font at a fixed
cell size, so a PNG is a faithful picture of the screen a person would have
seen in a colour terminal -- truecolor included, which is what the picture in
the transcript is drawn with.

Usage:
  render-cast.py CAST --out DIR [--cell 9x20] [--font PATH] [--font-size 15]
                  [--at 12.5,40.0 | --from S --to E --every 0.5]
"""

import argparse
import json
import os

import pyte
from PIL import Image, ImageDraw, ImageFont

class Screen(pyte.Screen):
    """A screen that ignores SGR flags it does not model.

    Star's renderer emits a private SGR parameter pyte does not expect; the
    colour it carries is not needed to reproduce the frame, so it is dropped
    rather than failing the whole replay.
    """

    def select_graphic_rendition(self, *params, **kwargs):
        return super().select_graphic_rendition(*params)
# A terminal's 16 ANSI colours, roughly xterm's.
ANSI16 = [
    "#000000", "#cd0000", "#00cd00", "#cdcd00", "#0000ee", "#cd00cd", "#00cdcd", "#e5e5e5",
    "#7f7f7f", "#ff0000", "#00ff00", "#ffff00", "#5c5cff", "#ff00ff", "#00ffff", "#ffffff",
]


def load_events(path):
    with open(path) as fh:
        header = json.loads(fh.readline())
        events = [json.loads(line) for line in fh if line.strip()]
    return header, events


def color(spec):
    if spec == "default":
        return None
    spec = spec.lstrip("#")
    if len(spec) == 6:
        return "#" + spec
    return "#d0d0d0"


def render_frame(screen, font, cell, bg):
    cols, rows = screen.columns, screen.lines
    cw, ch = cell
    img = Image.new("RGB", (cols * cw, rows * ch), bg)
    draw = ImageDraw.Draw(img)
    for y in range(rows):
        for x in range(cols):
            char = screen.buffer[y][x]
            fg = color(char.fg) or "#d0d0d0"
            cell_bg = color(char.bg)
            if cell_bg:
                draw.rectangle([x * cw, y * ch, (x + 1) * cw - 1, (y + 1) * ch - 1], fill=cell_bg)
            data = char.data
            if data and data != " ":
                draw.text((x * cw, y * ch), data, font=font, fill=fg)
    return img


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cast")
    ap.add_argument("--out", required=True)
    ap.add_argument("--cell", default="9x20")
    ap.add_argument("--font", required=True)
    ap.add_argument("--font-size", type=int, default=15)
    ap.add_argument("--at", default="")
    ap.add_argument("--from", dest="start", type=float, default=None)
    ap.add_argument("--to", dest="end", type=float, default=None)
    ap.add_argument("--every", type=float, default=0.5)
    args = ap.parse_args()

    cw, ch = (int(v) for v in args.cell.split("x"))
    os.makedirs(args.out, exist_ok=True)
    header, events = load_events(args.cast)
    cols, rows = header["width"], header["height"]
    font = ImageFont.truetype(args.font, args.font_size)

    if args.at:
        targets = sorted(float(v) for v in args.at.split(",") if v.strip())
    else:
        start = args.start if args.start is not None else 0.0
        end = args.end if args.end is not None else events[-1][0]
        targets = []
        t = start
        while t <= end:
            targets.append(round(t, 3))
            t += args.every

    screen = Screen(cols, rows)
    stream = pyte.Stream(screen)
    written = []
    next_target = 0
    for t, kind, data in events:
        while next_target < len(targets) and targets[next_target] <= t:
            img = render_frame(screen, font, (cw, ch), "#000000")
            path = os.path.join(args.out, f"frame-{targets[next_target]:08.2f}.png")
            img.save(path)
            written.append((targets[next_target], path))
            next_target += 1
        if kind == "o":
            stream.feed(data)
    # Anything left (a target after the last event) is the final screen.
    while next_target < len(targets):
        img = render_frame(screen, font, (cw, ch), "#000000")
        path = os.path.join(args.out, f"frame-{targets[next_target]:08.2f}.png")
        img.save(path)
        written.append((targets[next_target], path))
        next_target += 1

    print(f"{len(written)} frames -> {args.out}")


if __name__ == "__main__":
    main()
