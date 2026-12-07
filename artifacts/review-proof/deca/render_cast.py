#!/usr/bin/env python3
"""Turn a recorded Star pty stream into a video a person can watch.

The input is the asciicast written by record_tui.py: real bytes the real
binary wrote, with their times. A pyte screen is fed those same bytes (with
the same two tolerance patches the recorder uses), and every frame is drawn
from that screen. Idle spans longer than --max-gap are shortened so a cold
cloud runner does not make a ten-minute video of a static screen; everything
else plays at real speed and the header says how much was cut.

Usage:
  python3 render_cast.py main/capture.cast main/timeline.json \
      --out handoff-tui.mp4 --title "Star handoff, real TUI"
  python3 render_cast.py ... --gif handoff-tui.gif
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import subprocess
import sys
import unicodedata

import pyte
from PIL import Image, ImageDraw, ImageFont
from wcwidth import wcwidth as _wcwidth

ARTIFACTS = os.path.dirname(
    os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
)
sys.path.insert(0, ARTIFACTS)
from tui_font import resolve_font  # noqa: E402

# The recorder's patches, repeated here so a cast can be rendered without
# importing the recorder (which owns a live pty).
_orig_draw = pyte.Screen.draw


def _tolerant_draw(self, data):
    data = "".join(
        ch for ch in data if not (_wcwidth(ch) == 0 and not unicodedata.combining(ch))
    )
    return _orig_draw(self, data)


_orig_sgr = pyte.Screen.select_graphic_rendition


def _tolerant_sgr(self, *args, **kwargs):
    kwargs.pop("private", None)
    return _orig_sgr(self, *args, **kwargs)


pyte.Screen.draw = _tolerant_draw
pyte.Screen.select_graphic_rendition = _tolerant_sgr

ANSI = {
    "black": "#1c1b22",
    "red": "#ff5f7d",
    "green": "#6cc46c",
    "brown": "#d7af5f",
    "yellow": "#e5c07b",
    "blue": "#61afef",
    "magenta": "#c678dd",
    "cyan": "#56b6c2",
    "white": "#d8d8e0",
    "default": "#d8d8e0",
    "brightblack": "#5c6370",
    "brightred": "#ff7a90",
    "brightgreen": "#8bd68b",
    "brightyellow": "#f0d08a",
    "brightblue": "#7fc4ff",
    "brightmagenta": "#d99bea",
    "brightcyan": "#7fd4de",
    "brightwhite": "#ffffff",
}

BG = "#101014"
FG = "#d8d8e0"
HEADER_BG = "#1b1b23"
HEADER_FG = "#c9c9d6"
ACCENT = "#ffb86c"


def color(value, default):
    if not value or value == "default":
        return default
    if value in ANSI:
        return ANSI[value]
    if len(value) == 6:
        try:
            int(value, 16)
            return "#" + value
        except ValueError:
            pass
    return default


def load_cast(path):
    header, events = None, []
    with open(path) as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            try:
                obj = json.loads(line)
            except json.JSONDecodeError:
                # A machine that died mid-write leaves one partial event.
                continue
            if isinstance(obj, dict):
                if header is None:
                    header = obj
                continue
            events.append((float(obj[0]), obj[1], obj[2]))
    return header or {}, events


def load_labels(path):
    if not path or not os.path.exists(path):
        return []
    with open(path) as fh:
        items = json.load(fh)
    out = []
    for item in items:
        if isinstance(item, dict) and item.get("kind") == "frame":
            out.append(
                (
                    float(item["t"]),
                    "label",
                    {
                        "label": item["label"],
                        "note": item.get("note", ""),
                        "size": item.get("size", ""),
                    },
                )
            )
    return out


def build_timeline(events, labels, max_gap):
    """Attach a video time to every event, shortening long idle spans."""
    merged = sorted(events + labels, key=lambda e: e[0])
    out = []
    last_real = 0.0
    video = 0.0
    cut_total = 0.0
    for real, kind, data in merged:
        gap = max(0.0, real - last_real)
        if gap > max_gap:
            cut_total += gap - max_gap
            gap = max_gap
        video += gap
        last_real = real
        out.append((video, kind, data, real))
    return out, video, cut_total


class Painter:
    def __init__(self, font_path, cols, rows, font_size=15):
        self.font = ImageFont.truetype(font_path, font_size)
        bbox = self.font.getbbox("M")
        self.cell_w = bbox[2] - bbox[0]
        ascent, descent = self.font.getmetrics()
        self.cell_h = ascent + descent + 2
        self.cols, self.rows = cols, rows
        self.header_h = self.cell_h + 14
        self.pad = 14
        self.width = cols * self.cell_w + self.pad * 2
        self.height = rows * self.cell_h + self.header_h + self.pad
        self.last_digest = None
        self.last_frame = None

    def frame_bytes(self, screen, label, note, real_time, cut_note):
        cells = []
        digest = hashlib.sha1(f"{screen.lines}x{screen.columns}".encode())
        for y in range(screen.lines):
            row = screen.buffer[y]
            for x in range(screen.columns):
                cell = row[x]
                digest.update(
                    (
                        cell.data
                        + "|"
                        + str(cell.fg)
                        + "|"
                        + str(cell.bg)
                        + "|"
                        + str(cell.bold)
                        + "|"
                        + str(cell.reverse)
                    ).encode("utf-8", "replace")
                )
                cells.append((x, y, cell))
        dig = digest.digest()
        if dig == self.last_digest and self.last_frame is not None:
            return self.last_frame

        img = Image.new("RGB", (self.width, self.height), BG)
        draw = ImageDraw.Draw(img)
        # Header strip: what this moment is, and how much real time it is.
        draw.rectangle([0, 0, self.width, self.header_h], fill=HEADER_BG)
        stamp = f"{int(real_time // 60):02d}:{int(real_time % 60):02d}"
        draw.text(
            (self.pad, 7),
            f"STAR  {label or 'recording'}",
            font=self.font,
            fill=ACCENT,
        )
        right = f"{stamp}  {cut_note}".strip()
        tw = draw.textlength(right, font=self.font)
        draw.text(
            (self.width - self.pad - tw, 7), right, font=self.font, fill=HEADER_FG
        )
        if note:
            draw.text(
                (self.pad, 7 + self.cell_h - 2),
                note,
                font=self.font,
                fill="#8b8b99",
            )

        top = self.header_h
        for x, y, cell in cells:
            px = self.pad + x * self.cell_w
            py = top + y * self.cell_h
            fg = color(cell.fg, FG)
            bg = color(cell.bg, BG)
            if cell.reverse:
                fg, bg = bg, fg
            if bg != BG:
                draw.rectangle(
                    [px, py, px + self.cell_w - 1, py + self.cell_h - 1], fill=bg
                )
            if cell.data and cell.data != " ":
                if cell.bold:
                    # No bold face shipped; brighten instead so emphasis shows.
                    fg = _brighten(fg)
                draw.text((px, py), cell.data, font=self.font, fill=fg)
        raw = img.tobytes()
        self.last_digest = dig
        self.last_frame = raw
        return raw


def _brighten(hexcolor):
    r = int(hexcolor[1:3], 16)
    g = int(hexcolor[3:5], 16)
    b = int(hexcolor[5:7], 16)
    r, g, b = (min(255, int(v + (255 - v) * 0.35)) for v in (r, g, b))
    return f"#{r:02x}{g:02x}{b:02x}"


def render(cast, timeline, out, title, fps, max_gap, scale):
    header, events = load_cast(cast)
    labels = load_labels(timeline)
    plan, total, cut = build_timeline(events, labels, max_gap)
    cols = int(header.get("width", 140))
    rows = int(header.get("height", 45))
    # One fixed canvas for the whole video: a resize paints the smaller
    # screen into the top-left of the largest one instead of changing the
    # encoded frame size mid-stream.
    for _, kind, data in events:
        if kind == "r":
            try:
                c, r = data.split("x")
                cols, rows = max(cols, int(c)), max(rows, int(r))
            except ValueError:
                pass
    font_path = resolve_font(None, ARTIFACTS)
    painter = Painter(font_path, cols, rows)
    screen = pyte.Screen(
        int(header.get("width", 140)), int(header.get("height", 45))
    )
    stream = pyte.ByteStream(screen)

    ff = subprocess.Popen(
        [
            "ffmpeg",
            "-y",
            "-loglevel",
            "error",
            "-f",
            "rawvideo",
            "-pix_fmt",
            "rgb24",
            "-s",
            f"{painter.width}x{painter.height}",
            "-r",
            str(fps),
            "-i",
            "-",
            "-an",
            "-c:v",
            "libx264",
            "-pix_fmt",
            "yuv420p",
            "-crf",
            "20",
            "-movflags",
            "+faststart",
            out,
        ],
        stdin=subprocess.PIPE,
    )

    idx = 0
    label, note, label_real = "start", "", 0.0
    note_expires = 0.0
    cut_note = ""
    frames = int(total * fps) + 1
    for n in range(frames):
        t = n / fps
        while idx < len(plan) and plan[idx][0] <= t:
            _, kind, data, real = plan[idx]
            idx += 1
            if kind == "o":
                stream.feed(data.encode("utf-8", "replace"))
                label_real = real
            elif kind == "r":
                try:
                    c, r = data.split("x")
                    screen.resize(lines=int(r), columns=int(c))
                except ValueError:
                    pass
            elif kind == "label":
                label = data.get("label", label)
                note = data.get("note", "")
                label_real = real
                note_expires = t + 5.0
            elif kind == "i":
                label_real = real
        raw = painter.frame_bytes(
            screen,
            label,
            note if t < note_expires else "",
            label_real,
            "" if not cut else f"cut {int(cut // 60)}:{int(cut % 60):02d} idle",
        )
        try:
            ff.stdin.write(raw)
        except BrokenPipeError:
            break
    try:
        ff.stdin.close()
    except BrokenPipeError:
        pass
    rc = ff.wait()
    if rc != 0:
        raise SystemExit(f"ffmpeg exited {rc}")
    print(f"{out}: {total:.1f}s ({frames} frames, {cut:.1f}s idle cut)")
    return out


def render_stills(cast, timeline, out_dir, settle=0.0):
    """Save one annotated PNG per label, at the moment it was captured.

    settle replays a little past the label before drawing. A glyph whose
    UTF-8 bytes straddle two pty writes decodes as U+FFFD until the cell is
    repainted; drawing immediately after the label catches that transient
    as a stray replacement glyph on the screen.
    """
    header, events = load_cast(cast)
    labels = load_labels(timeline)
    os.makedirs(out_dir, exist_ok=True)
    cols = int(header.get("width", 140))
    rows = int(header.get("height", 45))
    max_cols, max_rows = cols, rows
    for _, kind, data in events:
        if kind == "r":
            try:
                c, r = data.split("x")
                max_cols, max_rows = max(max_cols, int(c)), max(max_rows, int(r))
            except ValueError:
                pass
    font_path = resolve_font(None, ARTIFACTS)
    painter = Painter(font_path, max_cols, max_rows)
    screen = pyte.Screen(cols, rows)
    stream = pyte.ByteStream(screen)
    idx = 0
    for i, (real, _, data) in enumerate(sorted(labels, key=lambda e: e[0]), 1):
        while idx < len(events) and events[idx][0] <= real + settle + 1e-6:
            _, kind, chunk = events[idx]
            idx += 1
            if kind == "o":
                stream.feed(chunk.encode("utf-8", "replace"))
            elif kind == "r":
                try:
                    c, r = chunk.split("x")
                    screen.resize(lines=int(r), columns=int(c))
                except ValueError:
                    pass
        raw = painter.frame_bytes(
            screen,
            data.get("label", "frame"),
            data.get("note", ""),
            real,
            "",
        )
        name = f"{i:02d}-{data.get('label','frame')}.png"
        Image.frombytes("RGB", (painter.width, painter.height), raw).save(
            os.path.join(out_dir, name)
        )
    print(f"{out_dir}: {len(labels)} stills")


def make_gif(mp4, gif, width=960, gif_fps=10):
    vf = (
        f"fps={gif_fps},scale={width}:-1:flags=lanczos,split[s0][s1];"
        "[s0]palettegen=max_colors=160[p];[s1][p]paletteuse=dither=bayer"
    )
    subprocess.run(
        ["ffmpeg", "-y", "-loglevel", "error", "-i", mp4, "-vf", vf, gif],
        check=True,
    )
    print(f"{gif}: {os.path.getsize(gif) / 1e6:.1f} MB")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cast")
    ap.add_argument("timeline", nargs="?", default=None)
    ap.add_argument("--out", required=True)
    ap.add_argument("--gif", default=None)
    ap.add_argument("--title", default="Star")
    ap.add_argument("--fps", type=int, default=8)
    ap.add_argument("--max-gap", type=float, default=3.0)
    ap.add_argument("--scale", type=float, default=1.0)
    ap.add_argument("--stills", default=None, help="write one PNG per label")
    ap.add_argument("--settle", type=float, default=0.0,
                    help="seconds to replay past each label before drawing a still")
    args = ap.parse_args()
    render(
        args.cast,
        args.timeline,
        args.out,
        args.title,
        args.fps,
        args.max_gap,
        args.scale,
    )
    if args.gif:
        make_gif(args.out, args.gif)
    if args.stills:
        render_stills(args.cast, args.timeline, args.stills, args.settle)


if __name__ == "__main__":
    main()
