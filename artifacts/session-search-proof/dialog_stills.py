#!/usr/bin/env python3
"""Paint one search dialog state from a cast, cropped to the dialog.

The cast is the real binary's byte stream (see cast.py). This replays it, picks
the moment the words you ask for are on screen, finds the dialog frame in the
screen buffer and paints only that, so a row can be looked at closely at any
terminal width.

Usage:
  dialog_stills.py <cast> <out.png> [--query Q] [--require a,b] [--scale S]
"""

import argparse
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

from render import has_query, paint  # noqa: E402
from render_cast import load_cast, replay  # noqa: E402


def dialog_bounds(screen):
    """Return the dialog frame's cell rectangle, or the whole screen."""
    top = left = right = None
    bottom = None
    for y in range(screen.lines):
        line = screen.display[y]
        if top is None and "╭" in line:
            left = line.index("╭")
            top = y
            end = line.rfind("╮")
            right = end + 1 if end > left else len(line.rstrip())
        if top is not None and y > top and "╰" in line:
            end = line.rfind("╯")
            bottom = y + 1
            if end > left:
                right = max(right, end + 1)
    if top is None or bottom is None:
        return (0, 0, screen.columns, screen.lines)
    return (left, top, right, bottom)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cast")
    parser.add_argument("out")
    parser.add_argument("--query", default="")
    parser.add_argument("--require", default="")
    parser.add_argument("--scale", type=float, default=1.0)
    args = parser.parse_args()

    header, events = load_cast(args.cast)
    _, samples = replay(header, events, collect=True)

    required = [item for item in args.require.split(",") if item]
    picked = None
    for index in range(len(samples) - 1, -1, -1):
        text = samples[index][1]
        if not all(item in text for item in required):
            continue
        if args.query and not has_query(text, args.query):
            continue
        picked = index
        break
    if picked is None:
        raise SystemExit(f"no frame matches {required} / {args.query!r}")

    screen, _ = replay(header, events, stop_index=samples[picked][2])
    crop = dialog_bounds(screen)
    print(f"{header['width']}x{header['height']}  t={samples[picked][0]:.1f}s  crop={crop}")
    paint(screen, crop=crop, scale=args.scale).save(args.out)


if __name__ == "__main__":
    main()
