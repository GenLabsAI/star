#!/usr/bin/env python3
"""Compose the cloud preview proof into a GIF.

Every frame is either a screen snapshot of the TUI captured from the real
pty run (rendered here as text over the frame's own width) or a real
browser screenshot taken from the cloud browser. Nothing is redrawn by
hand: the captions only say what the frame is.

Usage: python3 build-gif.py [run-dir] [out.gif]
"""

from __future__ import annotations

import os
import sys

from PIL import Image, ImageDraw, ImageFont

# Any monospace TTF; the cloud image has no fonts installed, so the
# proof fetches one into /tmp first and this falls back to it.
FONT_CANDIDATES = [
    "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
    "/tmp/fonts/mono.ttf",
]
WIDTH = 1400
PAD = 24
BG = (11, 13, 18)
FG = (214, 219, 230)
DIM = (138, 146, 165)
ACCENT = (61, 220, 132)
CAPTION_BG = (17, 20, 26)


def font(size: int) -> ImageFont.FreeTypeFont:
    for path in FONT_CANDIDATES:
        if os.path.exists(path):
            return ImageFont.truetype(path, size)
    return ImageFont.load_default(size=size)


def text_frame(text: str, caption: str, size: int = 15) -> Image.Image:
    body = font(size)
    cap = font(19)
    lines = text.replace("\t", "    ").split("\n")
    line_h = body.getbbox("Ag")[3] + 4
    height = PAD * 3 + 34 + line_h * len(lines)
    img = Image.new("RGB", (WIDTH, min(height, 1600)), BG)
    draw = ImageDraw.Draw(img)
    draw.rectangle([0, 0, WIDTH, 46], fill=CAPTION_BG)
    draw.text((PAD, 12), caption, font=cap, fill=ACCENT)
    y = 46 + PAD
    for line in lines:
        draw.text((PAD, y), line[:150], font=body, fill=FG if line.strip() else DIM)
        y += line_h
    return img


def image_frame(path: str, caption: str, target_h: int = 760) -> Image.Image:
    shot = Image.open(path).convert("RGB")
    scale = min(1.0, target_h / shot.height)
    shot = shot.resize((int(shot.width * scale), int(shot.height * scale)))
    height = shot.height + 46 + PAD
    img = Image.new("RGB", (WIDTH, height), BG)
    draw = ImageDraw.Draw(img)
    draw.rectangle([0, 0, WIDTH, 46], fill=CAPTION_BG)
    draw.text((PAD, 12), caption, font=font(19), fill=ACCENT)
    img.paste(shot, ((WIDTH - shot.width) // 2, 46 + PAD // 2))
    return img


def read(path: str) -> str:
    with open(path, encoding="utf-8", errors="replace") as fh:
        return fh.read()


def tidy(screen: str, rows: int = 30) -> str:
    # The pty capture is the full width, sidebar included; keep the chat
    # column so the two do not read as one run-on line.
    lines = [line[:100].rstrip() for line in screen.split("\n")]
    while lines and not lines[-1].strip():
        lines.pop()
    return "\n".join(lines[-rows:])


def main() -> None:
    run = sys.argv[1] if len(sys.argv) > 1 else "run7"
    out = sys.argv[2] if len(sys.argv) > 2 else "preview-proof-cloud.gif"
    frames = [
        text_frame(
            tidy(read(os.path.join(run, "screen-01-boot.txt"))),
            "Star TUI on a real cloud session: model deca-2.6-mini via Deca",
        ),
        text_frame(
            tidy(read(os.path.join(run, "screen-05-setup-sent.txt")), 26),
            "/cloud is on; the agent is asked to start a listener in the machine",
        ),
        text_frame(
            tidy(read(os.path.join(run, "screen-07-preview-minted.txt")), 26),
            "The machine minted a URL for the listener it just started",
        ),
        text_frame(
            tidy(read(os.path.join(run, "screen-08-final.txt")), 26),
            "TUI status: preview counted beside the CLOUD badge",
        ),
        image_frame(
            os.path.join(run, "browser-live.png"),
            "That URL in a browser: the app from the cloud machine",
        ),
        text_frame(
            read(os.path.join(run, "teardown.txt")),
            "Environment disposed; the same URL polled from outside",
        ),
        image_frame(
            os.path.join(run, "browser-dead.png"),
            "Same URL after disposal: the tunnel behind it is gone",
        ),
    ]
    frames = [f.resize((WIDTH, f.height)) for f in frames]
    frames[0].save(
        out,
        save_all=True,
        append_images=frames[1:],
        duration=[2600, 2600, 3200, 2600, 3000, 2600, 3000],
        loop=0,
        optimize=True,
    )
    print(f"wrote {out} ({os.path.getsize(out)} bytes, {len(frames)} frames)")


if __name__ == "__main__":
    main()
