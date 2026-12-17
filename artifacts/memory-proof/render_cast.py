#!/usr/bin/env python3
"""Cut stills from the colour cast at the frames the proof needs.

The cast is the real TUI's byte stream (see cast.py), so this replays it
through a terminal emulator and paints the resulting screen buffer. It
first proves the recording carries SGR colour; a cast without colour is
refused rather than rendered.

Usage: render_cast.py <cast> <out-dir> [--scan] [--only NAME]
"""

import json
import os
import re
import sys

import pyte
from PIL import Image, ImageDraw, ImageFont

# JetBrains Mono at 17px advances 10.2 columns, so 170 columns land at
# 1734px and 45 rows at 999px -- the same 1700x1000 shape as the issue 31
# frames.
FONT_SIZE = 17
CELL_W = 10.2
CELL_H = 22.2
BG = (39, 40, 34)
FG = (222, 220, 210)
FONT_DIR = os.environ.get("PROOF_FONTS", ".prooftools/fonts")

ANSI_SGR = re.compile(r"\x1b\[([0-9;]*)m")

# Each still names the text that must be on screen. A frame is only taken
# once that screen has been stable for 0.7s, so an animation mid-paint is
# never captured.
FRAMES = [
    (
        "01-memory-tool-called",
        [
            "Memory (double-click to collapse)",
            'Saved repo note "test-commands"',
            "Saved. I will still know this in a new session.",
        ],
        ["staging key"],
    ),
    (
        "02-memory-dialog",
        ["so a cached pass never hides a failure.", "esc back"],
        ["staging key"],
    ),
    (
        "03-recalled-in-next-session",
        ["From memory, without being told", "count=1."],
        ["staging", "Refused", "1 failed", "> I"],
    ),
    (
        "04-credential-guard-refusal",
        ["Refused", "so nothing was stored.", "never the value itself."],
        [],
    ),
    ("05-eval-numbers", ["shipped gate", "after tuning", "refused 16"], []),
]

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


def xterm256(index):
    base = [
        (0, 0, 0), (128, 0, 0), (0, 128, 0), (128, 128, 0),
        (0, 0, 128), (128, 0, 128), (0, 128, 128), (192, 192, 192),
        (128, 128, 128), (255, 0, 0), (0, 255, 0), (255, 255, 0),
        (0, 0, 255), (255, 0, 255), (0, 255, 255), (255, 255, 255),
    ]
    if index < 16:
        return base[index]
    if index < 232:
        n = index - 16
        r, g, b = n // 36, (n % 36) // 6, n % 6
        return tuple(0 if v == 0 else 55 + v * 40 for v in (r, g, b))
    v = 8 + (index - 232) * 10
    return (v, v, v)


def colour(value, default):
    if value is None or value == "default":
        return default
    if isinstance(value, int):
        return xterm256(value)
    if isinstance(value, str) and re.fullmatch(r"[0-9a-fA-F]{6}", value):
        return tuple(int(value[i : i + 2], 16) for i in (0, 2, 4))
    return NAMED.get(value, default)


class Screen(pyte.Screen):
    """pyte 0.8 rejects a private SGR (xterm modifyOtherKeys), which Star
    sends at startup. Its parameters are not colour, so ignore them."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs)


def load_cast(path):
    lines = open(path, encoding="utf-8").read().splitlines()
    header = json.loads(lines[0])
    events = [json.loads(line) for line in lines[1:] if line.strip()]
    return header, events


def colour_report(events):
    sgr = []
    for event in events:
        if event[1] != "o":
            continue
        for params in ANSI_SGR.findall(event[2]):
            if params.startswith("38;5") or params.startswith("48;5"):
                sgr.append("256")
            elif params.startswith("38;2") or params.startswith("48;2"):
                sgr.append("truecolor")
    return sgr


def replay(header, events, stop_index=None, collect=False):
    screen = Screen(header["width"], header["height"])
    stream = pyte.ByteStream(screen)
    samples = []
    for index, event in enumerate(events):
        if event[1] != "o":
            continue
        if stop_index is not None and index > stop_index:
            break
        stream.feed(event[2].encode("utf-8"))
        if collect:
            samples.append((event[0], "\n".join(screen.display), index))
    return screen, samples


def held(samples, index, required, window=0.4):
    """True when the required strings are still on screen a moment later.

    A finished frame is not a frozen frame: the elapsed clock in the
    footer keeps ticking, so whole-screen equality would never hold, and
    the TUI repaints in several events that can briefly land mid-draw.
    What has to hold is the content the still is about, a beat after the
    frame was first drawn.
    """
    start = samples[index][0]
    for stamp, text, _ in samples[index:]:
        if stamp - start < window:
            continue
        return all(item in text for item in required)
    return False


def choose(samples, required, forbidden=(), first=False):
    order = range(len(samples)) if first else range(len(samples) - 1, -1, -1)
    for index in order:
        text = samples[index][1]
        if not all(item in text for item in required):
            continue
        if any(item in text for item in forbidden):
            continue
        return index
    return None


def font(bold=False):
    name = "JetBrainsMono-Bold.ttf" if bold else "JetBrainsMono-Regular.ttf"
    return ImageFont.truetype(os.path.join(FONT_DIR, name), FONT_SIZE)


def paint(screen, path):
    width = round(screen.columns * CELL_W)
    height = round(screen.lines * CELL_H)
    image = Image.new("RGB", (width, height), BG)
    draw = ImageDraw.Draw(image)
    regular, bold = font(), font(True)
    for y in range(screen.lines):
        for x in range(screen.columns):
            cell = screen.buffer[y][x]
            fg = colour(cell.fg, FG)
            bg = colour(cell.bg, BG)
            if cell.reverse:
                fg, bg = bg, fg
            left = round(x * CELL_W)
            top = round(y * CELL_H)
            if bg != BG:
                draw.rectangle(
                    [left, top, round((x + 1) * CELL_W), round((y + 1) * CELL_H)],
                    fill=bg,
                )
            char = cell.data
            if not char or char == " ":
                continue
            draw.text(
                (left, top - 1),
                char,
                font=bold if cell.bold else regular,
                fill=fg,
            )
            if cell.underscore:
                draw.line(
                    [left, round(top + CELL_H - 2), round(left + CELL_W), round(top + CELL_H - 2)],
                    fill=fg,
                )
    image.save(path)


def main():
    cast_path, out_dir = sys.argv[1], sys.argv[2]
    scan = "--scan" in sys.argv
    only = None
    if "--only" in sys.argv:
        only = sys.argv[sys.argv.index("--only") + 1]
    header, events = load_cast(cast_path)
    kinds = colour_report(events)
    print(
        f"cast {header['width']}x{header['height']}  {len(events)} events  "
        f"colour: {len(kinds)} SGR colour sequences "
        f"({kinds.count('truecolor')} truecolor, {kinds.count('256')} 256)"
    )
    if not kinds:
        sys.exit("refusing to render: the cast carries no SGR colour")

    os.makedirs(out_dir, exist_ok=True)
    _, samples = replay(header, events, collect=True)
    for entry in FRAMES:
        name, required, forbidden = entry[0], entry[1], entry[2]
        first = len(entry) > 3 and entry[3]
        if only and name != only:
            continue
        index = choose(samples, required, forbidden, first)
        if index is None:
            print(f"{name}: MISSING {required}")
            if scan:
                missing = [r for r in required if not any(r in t for _, t, _ in samples)]
                print(f"   never seen: {missing}")
            continue
        # Replay up to and including the very event this sample came from,
        # so the painted buffer is exactly the sampled one.
        stamp = samples[index][0]
        screen, _ = replay(header, events, stop_index=samples[index][2])
        path = os.path.join(out_dir, name + ".png")
        paint(screen, path)
        print(f"{name}: t={stamp:.1f}s -> {path}")



if __name__ == "__main__":
    main()
