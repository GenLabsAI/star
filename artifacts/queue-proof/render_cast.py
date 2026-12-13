#!/usr/bin/env python3
"""Cut stills from the issue 64 queue-edit colour cast.

Copied from artifacts/memory-proof/render_cast.py, which is the same
renderer: replay the recorded terminal stream through a terminal
emulator, refuse a cast that carries no SGR colour, and paint the chosen
screens with JetBrains Mono at 1734x999 (170 columns, 45 rows), the same
1700x1000 shape as the issue 31 frames.

Only FRAMES differs: each still names the text that must be on screen.

Usage: render_cast.py <cast> <out-dir> [--scan] [--only NAME]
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

# (name, must be on screen, must not be, take the first match?)
#
# 01 and 02 are cut at their FIRST match on purpose: the point of the
# frame is the state while the turn is still running, and the same text is
# still on screen after it ends.
FRAMES = [
    (
        "01-three-queued-mid-turn",
        # The pill reads "3 Queued"; the turn is still running because the
        # tool it is waiting on is the one the harness typed into.
        ["3 Queued"],
        [],
        True,
    ),
    (
        "02-queue-list-selected",
        # The expanded list shows all three prompts and the selected row.
        ["after this turn, also update the changelog", "and bump the version to 2.0", "then write the release notes for it"],
        [],
        False,
    ),
    (
        "03-queued-removed",
        ["2 Queued", "then write the release notes for it"],
        [],
        False,
    ),
    (
        "04-queued-edit-back-in-editor",
        ["then write the release notes for it", "1 Queued"],
        [],
        False,
    ),
    (
        "05-queued-runs-after",
        ["Queued message ran as its own turn"],
        [],
        False,
    ),
]

# Which still belongs to which recording: the pill in the steer cast can
# mention the queue too, so the two are rendered from their own cast only.
SETS = {
    "queue-edit": [
        "01-three-queued-mid-turn",
        "02-queue-list-selected",
        "03-queued-removed",
        "04-queued-edit-back-in-editor",
        "05-queued-runs-after",
    ],
}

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
    wanted = None
    if "--set" in sys.argv:
        wanted = SETS[sys.argv[sys.argv.index("--set") + 1]]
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
        if wanted is not None and name not in wanted:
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
        print(f"{name}: t={stamp:.1f}s -> {path}")
    if missing:
        print(f"missing frames: {', '.join(missing)}")


if __name__ == "__main__":
    main()
