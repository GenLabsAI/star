#!/usr/bin/env python3
"""Cut colour stills from the spike cast.

Same renderer as artifacts/steer-proof/render_cast.py: replay the recorded
terminal stream through a terminal emulator, refuse a cast that carries no
SGR colour, paint the chosen screens with JetBrains Mono, then scale the
bitmap to exactly 1700x1000 (the shape the earlier proof frames use).

Usage: render_cast.py <cast> <out-dir> [--scan] [--only NAME]
"""

import json
import os
import re
import sys

import pyte
from PIL import Image, ImageDraw, ImageFont

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from tui_font import resolve_font  # noqa: E402

FONT_SIZE = 17
CELL_W = 10.2
CELL_H = 22.2
BG = (39, 40, 34)
FG = (222, 220, 210)
TARGET = (1700, 1000)

ANSI_SGR = re.compile(r"\x1b\[([0-9;]*)m")

# (name, must be on screen, must not be, take the first match?)
FRAMES = [
    (
        "01-cloud-mode-on",
        # The CLOUD badge is in the status bar and the command palette is
        # gone; the prompt has not been typed yet.
        ["CLOUD", "Ready"],
        ["Commands", "Run a quick check"],
        True,
    ),
    (
        "02-tool-call-from-harness",
        # The adapter turned Claude Code's Bash tool_use into a tool_call
        # frame; Star drew its row. The answer is not in yet.
        ["Terminal", "Let me check the machine"],
        ["came through the real Claude Code harness"],
        True,
    ),
    (
        "03-turn-answered",
        # The finished turn: tool row, answer, and the turn footer, all
        # written by Star from the adapter's ACP frames.
        ["came through the real Claude Code harness", "via Local Mock in"],
        [],
        True,
    ),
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
        return tuple(int(value[i:i + 2], 16) for i in (0, 2, 4))
    return NAMED.get(value, default)


class Screen(pyte.Screen):
    """pyte 0.8 rejects a private SGR (xterm modifyOtherKeys), which Star
    sends at startup. Its parameters are not colour, so ignore them."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs, **kwargs)


def load_cast(path):
    lines = open(path, encoding="utf-8").read().splitlines()
    header = json.loads(lines[0])
    events = [json.loads(line) for line in lines[1:] if line.strip()]
    return header, events


def colour_report(events):
    kinds = []
    for event in events:
        if event[1] != "o":
            continue
        for params in ANSI_SGR.findall(event[2]):
            if params.startswith("38;5") or params.startswith("48;5"):
                kinds.append("256")
            elif params.startswith("38;2") or params.startswith("48;2"):
                kinds.append("truecolor")
    return kinds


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


def paint(screen, path):
    font_path = resolve_font()
    regular = ImageFont.truetype(font_path, FONT_SIZE)
    bold = ImageFont.truetype(font_path, FONT_SIZE)
    width = round(screen.columns * CELL_W)
    height = round(screen.lines * CELL_H)
    image = Image.new("RGB", (width, height), BG)
    draw = ImageDraw.Draw(image)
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
            draw.text((left, top - 1), char,
                      font=bold if cell.bold else regular, fill=fg)
            if cell.underscore:
                draw.line(
                    [left, round(top + CELL_H - 2),
                     round(left + CELL_W), round(top + CELL_H - 2)],
                    fill=fg,
                )
    image = image.resize(TARGET, Image.LANCZOS)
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
    missing = []
    for entry in FRAMES:
        name, required, forbidden = entry[0], entry[1], entry[2]
        first = len(entry) > 3 and entry[3]
        if only and name != only:
            continue
        index = choose(samples, required, forbidden, first)
        if index is None:
            print(f"{name}: MISSING {required}")
            missing.append(name)
            if scan:
                never = [r for r in required if not any(r in t for _, t, _ in samples)]
                print(f"   never seen: {never}")
            continue
        stamp = samples[index][0]
        screen, _ = replay(header, events, stop_index=samples[index][2])
        path = os.path.join(out_dir, name + ".png")
        paint(screen, path)
        with open(os.path.join(out_dir, name + ".txt"), "w") as fh:
            fh.write("\n".join(screen.display).rstrip() + "\n")
        print(f"{name}: t={stamp:.1f}s -> {path}")
    if missing:
        print(f"missing frames: {', '.join(missing)}")


if __name__ == "__main__":
    main()
