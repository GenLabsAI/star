#!/usr/bin/env python3
"""Render the issue #105 display proof captures to PNG.

Usage: python3 artifacts/teams-105-display-fixes/scripts/render_proof_png.py
"""

import os

from PIL import Image, ImageDraw, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
ARTIFACTS = os.path.abspath(os.path.join(HERE, "..", ".."))
OUT_DIR = os.path.abspath(os.path.join(HERE, ".."))
import sys

sys.path.insert(0, ARTIFACTS)
from tui_font import resolve_font  # noqa: E402

FONT_SIZE = 16
PAD = 18
FG = "#e5e5e5"
BG = "#101014"
TITLE_FG = "#9ecbff"


def render(lines, out_path, title=None):
    font_path = resolve_font(script_dir=ARTIFACTS)
    font = ImageFont.truetype(font_path, FONT_SIZE)
    cell_w = font.getlength("M")
    line_h = int(FONT_SIZE * 1.45)
    lines = list(lines)
    if title:
        lines = [title, ""] + lines
    cols = max((len(line) for line in lines), default=1)
    img = Image.new(
        "RGB",
        (int(cols * cell_w) + PAD * 2, len(lines) * line_h + PAD * 2),
        BG,
    )
    draw = ImageDraw.Draw(img)
    for row, line in enumerate(lines):
        color = TITLE_FG if title and row == 0 else FG
        draw.text((PAD, PAD + row * line_h), line, font=font, fill=color)
    img.save(out_path)
    print("wrote", out_path)


def section(path, marker):
    text = open(path).read()
    if marker not in text:
        return text.splitlines()
    part = text.split(marker, 1)[1]
    for stop in ("--- terminal width",):
        if stop in part:
            part = part.split(stop, 1)[0]
    lines = part.splitlines()
    while lines and not lines[0].strip():
        lines.pop(0)
    while lines and not lines[-1].strip():
        lines.pop()
    return lines


def main():
    render(
        section(
            os.path.join(OUT_DIR, "teams-dialog-full-roles.txt"),
            "--- terminal width 44 ---",
        ),
        os.path.join(OUT_DIR, "teams-dialog-44cols.png"),
        title="Star terminal /teams dialog at 44 columns (actual Teams.Draw)",
    )
    probe = open(os.path.join(OUT_DIR, "desktop-team-tag-probe.txt")).read().splitlines()
    while probe and not probe[-1].strip():
        probe.pop()
    render(
        probe,
        os.path.join(OUT_DIR, "desktop-team-tag-probe.png"),
    )


if __name__ == "__main__":
    main()
