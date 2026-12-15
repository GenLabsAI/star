"""Render captured terminal cells to captioned PNG frames.

Every frame comes from the real TUI's byte stream, emulated by pyte in
`drive_cloud_terminal.py`. This script only paints the resulting cells:
it never invents text. Each frame is 1700x1000 with a caption bar at the
top and the full TUI below it.

Usage:
    /tmp/venv/bin/python render_frames.py [--frames-dir frames]
        [--out-dir .] [--width 1700] [--height 1000]
"""

from __future__ import annotations

import argparse
import fnmatch
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.abspath(os.path.join(HERE, "..")))

from tui_font import resolve_font  # noqa: E402

DEFAULT_FG = "#d8d8d8"
DEFAULT_BG = "#101014"
CAPTION_BG = "#1b1b22"
CAPTION_FG = "#d7a657"
CAPTION_H = 56

# Standard ANSI names pyte uses, in the Charmtone-ish dark palette.
ANSI = {
    "black": "#1c1c22",
    "red": "#e05c5c",
    "green": "#7fbf6a",
    "brown": "#d7a657",
    "blue": "#6aa6d8",
    "magenta": "#c17fd0",
    "cyan": "#5fc8c0",
    "white": "#d8d8d8",
    "brightblack": "#5a5a66",
    "brightred": "#ff7a7a",
    "brightgreen": "#9ee07f",
    "brightbrown": "#ffd47a",
    "brightblue": "#8cc2ff",
    "brightmagenta": "#e3a0ff",
    "brightcyan": "#8fe8e0",
    "brightwhite": "#ffffff",
}


def color(value: str, fallback: str) -> str:
    """Turn a pyte color into a Pillow color."""
    if not value or value == "default":
        return fallback
    if value in ANSI:
        return ANSI[value]
    if value.startswith("#"):
        return value
    if len(value) in (3, 6) and all(c in "0123456789abcdefABCDEF" for c in value):
        return "#" + value
    return fallback


def draw_frame(
    frame: dict,
    out_png: str,
    width: int,
    height: int,
    font_path: str,
    badge: str = " CLOUD MACHINE ",
    label: str = "LOCAL RUNNER PROOF - NOT A CLOUD RUN",
) -> None:
    from PIL import Image, ImageDraw, ImageFont

    cols = int(frame["cols"])
    rows = int(frame["rows"])
    cells = frame["cells"]
    term_h = height - CAPTION_H
    cell_w = width / cols
    cell_h = term_h / rows
    font_size = max(7, int(cell_h * 0.80))
    font = ImageFont.truetype(font_path, font_size)
    bold = font
    try:
        bold = ImageFont.truetype(
            font_path.replace("-Regular", "-Bold"), font_size
        )
    except OSError:
        bold = font
    caption_font = ImageFont.truetype(font_path, 20)
    small_font = ImageFont.truetype(font_path, 13)

    img = Image.new("RGB", (width, height), DEFAULT_BG)
    draw = ImageDraw.Draw(img)

    # Caption bar: the visible "this is the cloud machine" label.
    draw.rectangle([0, 0, width, CAPTION_H], fill=CAPTION_BG)
    draw.rectangle([0, CAPTION_H - 2, width, CAPTION_H], fill=CAPTION_FG)
    bw = draw.textlength(badge, font=small_font)
    draw.rectangle([16, 14, 16 + bw + 8, 42], fill=CAPTION_FG)
    draw.text((20, 17), badge, font=small_font, fill="#101014")
    draw.text(
        (16 + bw + 24, 16),
        frame.get("caption", ""),
        font=caption_font,
        fill="#f0f0f0",
    )
    draw.text(
        (width - draw.textlength(label, font=small_font) - 20, 20),
        label,
        font=small_font,
        fill=CAPTION_FG,
    )

    y_off = CAPTION_H + (cell_h - font_size) / 2 - 1
    for y in range(rows):
        row = cells[y] if y < len(cells) else []
        for x in range(cols):
            cell = row[x] if x < len(row) else None
            if not cell:
                continue
            ch = cell.get("ch") or " "
            fg = color(cell.get("fg", "default"), DEFAULT_FG)
            bg = color(cell.get("bg", "default"), DEFAULT_BG)
            if cell.get("reverse"):
                fg, bg = bg, fg
            x0 = x * cell_w
            y0 = CAPTION_H + y * cell_h
            if bg != DEFAULT_BG:
                draw.rectangle(
                    [x0, y0, x0 + cell_w + 0.5, y0 + cell_h + 0.5], fill=bg
                )
            if ch.strip():
                draw.text(
                    (x0, y_off + y * cell_h),
                    ch,
                    font=bold if cell.get("bold") else font,
                    fill=fg,
                )
    img.save(out_png)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--frames-dir", default=os.path.join(HERE, "frames")
    )
    parser.add_argument("--out-dir", default=HERE)
    parser.add_argument("--width", type=int, default=1700)
    parser.add_argument("--height", type=int, default=1000)
    parser.add_argument("--pattern", default="*.json")
    parser.add_argument("--font", default=None)
    parser.add_argument("--badge", default=" CLOUD MACHINE ")
    parser.add_argument(
        "--label",
        default="LOCAL RUNNER PROOF - NOT A CLOUD RUN",
        help="the note in the top-right corner of every frame",
    )
    args = parser.parse_args()

    font_path = resolve_font(args.font, os.path.abspath(os.path.join(HERE, "..")))
    names = sorted(
        n
        for n in os.listdir(args.frames_dir)
        if fnmatch.fnmatch(n, args.pattern)
    )
    if not names:
        sys.exit(f"no frames matching {args.pattern!r} in {args.frames_dir}")
    os.makedirs(args.out_dir, exist_ok=True)
    for name in names:
        with open(os.path.join(args.frames_dir, name), encoding="utf-8") as fh:
            frame = json.load(fh)
        stem = name[: -len(".json")]
        png = os.path.join(args.out_dir, stem + ".png")
        draw_frame(frame, png, args.width, args.height, font_path, args.badge, args.label)
        # A plain-text twin makes the frame greppable without reading pixels.
        txt = os.path.join(args.out_dir, stem + ".txt")
        with open(txt, "w", encoding="utf-8") as fh:
            fh.write(f"caption: {frame.get('caption','')}\n")
            fh.write(
                "size: %sx%s cells\n\n" % (frame.get("cols"), frame.get("rows"))
            )
            for row in frame.get("cells", []):
                fh.write("".join(c.get("ch") or " " for c in row).rstrip() + "\n")
        print(f"wrote {os.path.basename(png)} ({args.width}x{args.height})")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
