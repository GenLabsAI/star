#!/usr/bin/env python3
"""Draw the tall screenshot the proof uses.

The image is a fake dashboard, 1280x4000 pixels: a tall page that used to
swallow half a terminal when the transcript drew it inline. Only the pixels
matter here; Star reads this file with its own `view` tool.
"""

import sys

from PIL import Image, ImageDraw, ImageFont

WIDTH, HEIGHT = 1280, 4000

PALETTE = [
    ("#0d1b2a", "#e0e1dd"),
    ("#1b263b", "#e0e1dd"),
    ("#415a77", "#e0e1dd"),
    ("#778da9", "#0d1b2a"),
]


def font(size):
    try:
        return ImageFont.truetype("DejaVuSansMono.ttf", size)
    except OSError:
        return ImageFont.load_default()


def main(path):
    img = Image.new("RGB", (WIDTH, HEIGHT), "#0d1b2a")
    draw = ImageDraw.Draw(img)
    big, small = font(46), font(22)

    # A header band, a left rail, and a long stack of rows: enough
    # structure that a thumbnail still reads as a web page.
    draw.rectangle([0, 0, WIDTH, 180], fill="#1b263b")
    draw.rectangle([0, 0, 320, HEIGHT], fill="#141f33")
    draw.text((48, 56), "Deployments", font=big, fill="#e0e1dd")
    draw.text((WIDTH - 470, 70), "last 30 days  ·  prod", font=small, fill="#9fb3c8")

    rows_y = 260
    for i, (bg, fg) in enumerate(PALETTE * 8):
        top = rows_y + i * 220
        if top + 200 > HEIGHT:
            break
        draw.rectangle([360, top, WIDTH - 48, top + 190], fill=bg)
        draw.text((392, top + 26), f"service-{i + 1:02d}", font=big, fill=fg)
        draw.text(
            (392, top + 96),
            "healthy   ·   12 replicas   ·   99.98%    ·   p95 120ms",
            font=small,
            fill=fg,
        )
        # A small sparkline so the picture has colour, not just text.
        for x in range(0, 760, 8):
            h = 40 + (x * 7 + i * 31) % 60
            draw.line(
                [WIDTH - 840 + x, top + 160, WIDTH - 840 + x, top + 160 - h],
                fill="#f4a261" if i % 2 else "#2a9d8f",
                width=6,
            )

    img.save(path)
    print(f"wrote {path} ({WIDTH}x{HEIGHT})")


if __name__ == "__main__":
    main(sys.argv[1] if len(sys.argv) > 1 else "screenshots/tall-screenshot.png")
