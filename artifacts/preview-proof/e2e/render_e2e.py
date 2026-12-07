#!/usr/bin/env python3
"""Cut the recorded frames and the browser stills into the end-to-end video.

Inputs: the frame manifest the driver wrote (one entry per captured
terminal frame, with its timestamp), the announcement frame index, and
the two browser screenshots. Output: an mp4 (H.264) and a gif of the
same cut, both 1280 wide.

The cut is: the terminal frames up to the moment the chat shows the
preview URL, the URL opened in the browser, the terminal again through
the teardown, and the same URL dead.
"""

from __future__ import annotations

import hashlib
import os
import shutil
import subprocess
import sys
import tempfile

from PIL import Image, ImageDraw, ImageFont

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from frames import ensure_font  # noqa: E402

WIDTH, HEIGHT = 1280, 800
BG = (11, 13, 18)
BAR = 44


def fit(path: str, caption: str = "") -> str:
    """Letterbox one image onto the video canvas and return its path."""
    img = Image.open(path).convert("RGB")
    canvas = Image.new("RGB", (WIDTH, HEIGHT), BG)
    top = BAR if caption else 0
    box = (WIDTH, HEIGHT - top)
    scale = min(box[0] / img.width, box[1] / img.height)
    img = img.resize((int(img.width * scale), int(img.height * scale)))
    canvas.paste(img, ((WIDTH - img.width) // 2, top + (box[1] - img.height) // 2))
    if caption:
        draw = ImageDraw.Draw(canvas)
        draw.rectangle([0, 0, WIDTH, BAR], fill=(17, 20, 26))
        font = ImageFont.truetype(ensure_font(), 19)
        draw.text((18, 11), caption, font=font, fill=(61, 220, 132))
    out = tempfile.mktemp(suffix=".png", dir=OUTDIR)
    canvas.save(out)
    return out


def digest(path: str) -> str:
    with open(path, "rb") as fh:
        return hashlib.sha1(fh.read()).hexdigest()


def main() -> None:
    global OUTDIR
    outdir = sys.argv[1] if len(sys.argv) > 1 else "."
    OUTDIR = os.path.abspath(outdir)
    manifest = os.path.join(OUTDIR, "frames.jsonl")
    entries = []
    with open(manifest, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if line:
                entries.append(__import__("json").loads(line))
    if not entries:
        raise SystemExit("no frames recorded")

    announced = 0
    ann_path = "/tmp/e2e-announced"
    if os.path.exists(ann_path):
        announced = int(open(ann_path).read().strip() or 0)

    # Durations come from the timestamps; identical consecutive frames
    # collapse so a long model turn does not inflate the file.
    cut: list[tuple[str, float]] = []
    last_hash = ""
    for i, entry in enumerate(entries):
        t = entry["t"]
        nxt = entries[i + 1]["t"] if i + 1 < len(entries) else t + 0.8
        dur = max(0.12, min(2.5, nxt - t))
        h = digest(entry["path"])
        if h == last_hash and cut:
            cut[-1] = (cut[-1][0], min(2.5, cut[-1][1] + dur))
            continue
        last_hash = h
        cut.append((entry["path"], dur))
        if announced and entry["i"] == announced:
            cut.append(("__LIVE__", 3.6))

    # The browser comes after the chat line; the dead page closes the
    # video, after the terminal frames that follow the teardown.
    live = os.path.join(OUTDIR, "browser-live.png")
    dead = os.path.join(OUTDIR, "browser-dead.png")
    resolved: list[tuple[str, float]] = []
    for path, dur in cut:
        if path == "__LIVE__":
            resolved.append((fit(live, "The URL, opened in a browser"), dur))
        else:
            resolved.append((fit(path), dur))
    if announced == 0 and os.path.exists(live):
        # The announcement frame was never tagged; still show the page.
        resolved.append((fit(live, "The URL, opened in a browser"), 3.6))
    if os.path.exists(dead):
        resolved.append((fit(dead, "Same URL after the session ended"), 4.0))

    listing = os.path.join(OUTDIR, "cut.txt")
    with open(listing, "w", encoding="utf-8") as fh:
        for path, dur in resolved:
            fh.write(f"file '{path}'\nduration {dur:.2f}\n")
        fh.write(f"file '{resolved[-1][0]}'\n")

    ffmpeg = __import__("imageio_ffmpeg").get_ffmpeg_exe()
    mp4 = os.path.join(OUTDIR, "preview-e2e.mp4")
    subprocess.run(
        [
            ffmpeg, "-y", "-f", "concat", "-safe", "0", "-i", listing,
            "-vf", "fps=5,format=yuv420p", "-c:v", "libx264", "-crf", "24",
            "-preset", "medium", "-movflags", "+faststart", mp4,
        ],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    gif = os.path.join(OUTDIR, "preview-e2e.gif")
    subprocess.run(
        [
            ffmpeg, "-y", "-i", mp4, "-vf",
            "fps=4,scale=960:-1:flags=lanczos,split[a][b];"
            "[a]palettegen=max_colors=160[p];[b][p]paletteuse=dither=bayer",
            gif,
        ],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    for path, _ in resolved:
        if path.startswith(tempfile.gettempdir()):
            try:
                os.remove(path)
            except OSError:
                pass
    print(f"mp4 {os.path.getsize(mp4) // 1024} KiB, gif {os.path.getsize(gif) // 1024} KiB")


if __name__ == "__main__":
    main()
