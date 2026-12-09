#!/usr/bin/env python3
"""Paint stills from a colour cast at the screens the proof needs.

The cast is the real TUI's byte stream (see cast.py), so this replays it
through a terminal emulator and paints the resulting screen buffer with
JetBrains Mono on a 170x45 grid, then scales the bitmap to exactly 1700x1000
so the still matches the issue's size. A cast without SGR colour is refused
rather than rendered.

Usage: render_cast.py <cast> <frames.json> <out-dir>
"""

import json
import os
import re
import sys

import pyte
from PIL import Image, ImageDraw, ImageFont

FONT_SIZE = 17
CELL_W = 10.2
CELL_H = 22.2
BG = (39, 40, 34)
FG = (222, 220, 210)
FONT_DIR = os.environ.get("PROOF_FONTS", ".prooftools/fonts")

ANSI_SGR = re.compile(r"\x1b\[([0-9;]*)m")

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
    target = (1700, 1000)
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
    if (width, height) != target:
        # The font grid is 1734x999 at 17px; the issue asks for exactly
        # 1700x1000, so scale the whole bitmap rather than stretch cells.
        image = image.resize(target, Image.LANCZOS)
    image.save(path)


def main():
    cast_path, frames_path, out_dir = sys.argv[1:4]
    header, events = load_cast(cast_path)
    kinds = colour_report(events)
    print(
        f"cast {header['width']}x{header['height']}  {len(events)} events  "
        f"colour: {len(kinds)} SGR colour sequences "
        f"({kinds.count('truecolor')} truecolor, {kinds.count('256')} 256)"
    )
    if not kinds:
        sys.exit("refusing to render: the cast carries no SGR colour")

    spec = json.load(open(frames_path))
    os.makedirs(out_dir, exist_ok=True)
    _, samples = replay(header, events, collect=True)
    for entry in spec:
        name, required = entry["name"], entry["required"]
        forbidden = entry.get("forbidden", [])
        index = choose(samples, required, forbidden)
        if index is None:
            print(f"{name}: MISSING {required}")
            continue
        screen, _ = replay(header, events, stop_index=samples[index][2])
        path = os.path.join(out_dir, name + ".png")
        paint(screen, path)
        print(f"{name}: t={samples[index][0]:.1f}s -> {path}")


if __name__ == "__main__":
    main()
