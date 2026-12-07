#!/usr/bin/env python3
"""Render a pyte screen to a colour PNG frame.

The recording's terminal frames come from here: pyte keeps the real
attributes the TUI emitted (256-colour and truecolor alike), so a frame
is the actual screen, not a redraw of a text capture.

Colour specs arriving from pyte are one of: "default", a colour name
("red", "brightcyan"), a hex string ("ff8800"), or a 256-colour index.
"""

from __future__ import annotations

import os
import subprocess

from PIL import Image, ImageDraw, ImageFont

FONT_CANDIDATES = [
    "/tmp/fonts/mono.ttf",
    "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
]
FONT_URL = "https://github.com/JetBrains/JetBrainsMono/raw/master/fonts/ttf/JetBrainsMono-Regular.ttf"

# The TUI's own default pair; used for SGR "default" cells.
DEFAULT_FG = (214, 219, 230)
DEFAULT_BG = (11, 13, 18)

_BASE16 = [
    (0, 0, 0), (128, 0, 0), (0, 128, 0), (128, 128, 0),
    (0, 0, 128), (128, 0, 128), (0, 128, 128), (192, 192, 192),
    (128, 128, 128), (255, 0, 0), (0, 255, 0), (255, 255, 0),
    (0, 0, 255), (255, 0, 255), (0, 255, 255), (255, 255, 255),
]


def _palette() -> list[tuple[int, int, int]]:
    out = list(_BASE16)
    levels = (0, 95, 135, 175, 215, 255)
    for r in levels:
        for g in levels:
            for b in levels:
                out.append((r, g, b))
    for i in range(24):
        v = 8 + i * 10
        out.append((v, v, v))
    return out


PALETTE = _palette()
NAMED = {
    "black": 0, "red": 1, "green": 2, "brown": 3, "yellow": 3, "blue": 4,
    "magenta": 5, "cyan": 6, "white": 7,
    "brightblack": 8, "brightred": 9, "brightgreen": 10, "brightbrown": 11,
    "brightyellow": 11, "brightblue": 12, "brightmagenta": 13,
    "brightcyan": 14, "brightwhite": 15,
}


def color(spec: object, default: tuple[int, int, int]) -> tuple[int, int, int]:
    if spec is None:
        return default
    if isinstance(spec, int):
        return PALETTE[spec % 256] if 0 <= spec < 256 else default
    text = str(spec).strip().lower()
    if text in ("", "default"):
        return default
    if text in NAMED:
        return PALETTE[NAMED[text]]
    if text.isdigit():
        return PALETTE[int(text) % 256]
    if len(text) == 6:
        try:
            return (int(text[0:2], 16), int(text[2:4], 16), int(text[4:6], 16))
        except ValueError:
            return default
    return default


def ensure_font() -> str:
    for path in FONT_CANDIDATES:
        if os.path.exists(path):
            return path
    dest = FONT_CANDIDATES[0]
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    subprocess.run(["curl", "-fsSL", "-o", dest, FONT_URL], check=True)
    return dest


class Renderer:
    """Turns a pyte screen into a PNG at a chosen scale."""

    def __init__(self, cols: int, rows: int, scale: int = 1) -> None:
        self.cols, self.rows, self.scale = cols, rows, scale
        self.size = 12 * scale
        self.font = ImageFont.truetype(ensure_font(), self.size)
        self.cw = max(1, int(round(self.font.getlength("M"))))
        self.ch = max(1, int(round(self.size * 1.42)))

    def image(self, screen) -> Image.Image:
        img = Image.new("RGB", (self.cols * self.cw, self.rows * self.ch), DEFAULT_BG)
        draw = ImageDraw.Draw(img)
        buffer = screen.buffer
        for y in range(self.rows):
            row = buffer[y]
            x = 0
            while x < self.cols:
                cell = row[x]
                fg, bg = color(cell.fg, DEFAULT_FG), color(cell.bg, DEFAULT_BG)
                if cell.reverse:
                    fg, bg = bg, fg
                # A run of cells sharing a style draws as one text call.
                run = [x]
                x += 1
                while x < self.cols:
                    nxt = row[x]
                    nfg, nbg = color(nxt.fg, DEFAULT_FG), color(nxt.bg, DEFAULT_BG)
                    if nxt.reverse:
                        nfg, nbg = nbg, nfg
                    if (nfg, nbg) != (fg, bg):
                        break
                    run.append(x)
                    x += 1
                text = "".join(row[i].data for i in run)
                px, py = run[0] * self.cw, y * self.ch
                if bg != DEFAULT_BG:
                    draw.rectangle(
                        [px, py, px + len(run) * self.cw, py + self.ch], fill=bg
                    )
                if text.strip():
                    draw.text((px, py), text, font=self.font, fill=fg)
        return img
