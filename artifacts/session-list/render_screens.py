#!/usr/bin/env python3
"""Render stills from the live and stub session-list casts.

Replays each asciinema cast through pyte and paints the screen for the named
moments with the repo's Fira Mono font. Usage:
  render_screens.py <live.cast> <stub.cast> <out-dir>
"""

import json
import os
import sys

import pyte
from PIL import Image, ImageDraw, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(os.path.join(HERE, "..", ".."))
FONT = os.path.join(REPO, "internal", "ui", "image", "paintbrush", "assets", "FiraMono-Regular.ttf")
FONT_SIZE = 17
CELL_W = 10.2
CELL_H = 22.2
BG = (39, 40, 34)
FG = (222, 220, 210)

FRAMES = [
    ("live-01-merged-list", ["Enter session name", "[this device] Migrating the billing schema", "[cloud] Pass 5 star clone freq 1"], True),
    ("live-02-cloud-open", ["Pass 5 star clone freq 1", "CLOUD", "Cloud setup done."]),
    ("stub-01-merged-list", ["Enter session name", "[this device] Migrating the billing schema", "[team Alpha] Team cloud plan", "[cloud] Cloud from stub", "[team Alpha] Team local run"], True),
    ("stub-02-team-cloud-open", ["Team cloud plan says hello.", "Alpha · member · team-public"]),
    ("stub-03-team-local-open", ["Team local run says hello.", "You can only read this team thread."]),
]


class Screen(pyte.Screen):
    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs, **kwargs)


def load_cast(path):
    lines = open(path, encoding="utf-8").read().splitlines()
    return json.loads(lines[0]), [json.loads(l) for l in lines[1:] if l.strip()]


def replay(header, events, stop_index=None):
    screen = Screen(header["width"], header["height"])
    stream = pyte.ByteStream(screen)
    for index, event in enumerate(events):
        if event[1] != "o":
            continue
        if stop_index is not None and index > stop_index:
            break
        stream.feed(event[2].encode("utf-8"))
    return screen


def pick(samples, required, first=False):
    order = range(len(samples)) if first else range(len(samples) - 1, -1, -1)
    for index in order:
        text = samples[index][1]
        if all(n in text for n in required):
            return index
    return None


def paint(screen, path, font):
    width = round(screen.columns * CELL_W)
    height = round(screen.lines * CELL_H)
    image = Image.new("RGB", (width, height), BG)
    draw = ImageDraw.Draw(image)
    for y in range(screen.lines):
        for x in range(screen.columns):
            cell = screen.buffer[y][x]
            if not cell.data or cell.data == " ":
                continue
            fg = FG
            if isinstance(cell.fg, str) and len(cell.fg) == 6:
                fg = tuple(int(cell.fg[i : i + 2], 16) for i in (0, 2, 4))
            left = round(x * CELL_W)
            top = round(y * CELL_H)
            if cell.reverse:
                draw.rectangle([left, top, round((x + 1) * CELL_W), round((y + 1) * CELL_H)], fill=fg)
                draw.text((left, top - 1), cell.data, font=font, fill=BG)
            else:
                draw.text((left, top - 1), cell.data, font=font, fill=fg)
    image.save(path)


def main():
    live_path, stub_path, out_dir = sys.argv[1:4]
    os.makedirs(out_dir, exist_ok=True)
    font = ImageFont.truetype(FONT, FONT_SIZE)
    casts = {}
    for path in (live_path, stub_path):
        header, events = load_cast(path)
        screen = Screen(header["width"], header["height"])
        stream = pyte.ByteStream(screen)
        samples = []
        for index, event in enumerate(events):
            if event[1] != "o":
                continue
            stream.feed(event[2].encode("utf-8"))
            samples.append((index, "\n".join(screen.display)))
        casts[os.path.basename(path)] = (header, events, samples)

    for entry in FRAMES:
        name, required = entry[0], entry[1]
        first = len(entry) > 2 and entry[2]
        source = live_path if name.startswith("live") else stub_path
        header, events, samples = casts[os.path.basename(source)]
        index = pick(samples, required, first)
        if index is None:
            print(f"{name}: MISSING {required}")
            continue
        screen = replay(header, events, stop_index=samples[index][0])
        path = os.path.join(out_dir, name + ".png")
        paint(screen, path, font)
        print(f"wrote {os.path.basename(path)}")


if __name__ == "__main__":
    main()
