#!/usr/bin/env python3
"""Cut the captured frames into the end-to-end video.

Inputs: the frame manifest the driver wrote, the two browser screenshots,
and the frame index of each still. Output: an mp4 and a gif of the same
cut, 1280 wide.

The cut is the flow a user goes through: the question, the model working,
the URL announced in the chat, the URL opened, then the session ended and
the URL dead. The one infrastructure step in the recording (starting the
edge inside the machine, which ships in the harness image instead) is
replaced by a caption so the video shows the user's path, and the README
says that is what happened.
"""

from __future__ import annotations

import hashlib
import json
import os
import subprocess
import sys
import tempfile

from PIL import Image, ImageDraw, ImageFont

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from frames import ensure_font  # noqa: E402

WIDTH, HEIGHT = 1280, 800
BG = (11, 13, 18)
BAR = 44
ACCENT = (61, 220, 132)
DIM = (154, 162, 180)

SKIP_CARD = (
    "For the recording, the preview edge is started inside the machine with "
    "one command.\nIn the shipped product that step does not exist: the "
    "publisher runs in the harness image."
)


def font(size: int) -> ImageFont.FreeTypeFont:
    return ImageFont.truetype(ensure_font(), size)


def canvas(path: str, caption: str = "") -> str:
    """Letterbox one image onto the video canvas."""
    img = Image.new("RGB", (WIDTH, HEIGHT), BG)
    top = BAR if caption else 0
    shot = Image.open(path).convert("RGB")
    box = (WIDTH, HEIGHT - top)
    scale = min(box[0] / shot.width, box[1] / shot.height)
    shot = shot.resize((int(shot.width * scale), int(shot.height * scale)))
    img.paste(shot, ((WIDTH - shot.width) // 2, top + (box[1] - shot.height) // 2))
    if caption:
        draw = ImageDraw.Draw(img)
        draw.rectangle([0, 0, WIDTH, BAR], fill=(17, 20, 26))
        draw.text((18, 11), caption.split("\n")[0], font=font(19), fill=ACCENT)
    out = tempfile.mktemp(suffix=".png", dir=OUTDIR)
    img.save(out)
    return out


def card(text: str, seconds: float = 3.2) -> tuple[str, float]:
    img = Image.new("RGB", (WIDTH, HEIGHT), BG)
    draw = ImageDraw.Draw(img)
    draw.rectangle([0, 0, WIDTH, BAR], fill=(17, 20, 26))
    draw.text((18, 11), "Setup (one step, not part of the user flow)", font=font(19), fill=ACCENT)
    body = font(26)
    y = HEIGHT // 2 - len(text.split("\n")) * 22
    for line in text.split("\n"):
        draw.text((80, y), line, font=body, fill=DIM)
        y += 44
    out = tempfile.mktemp(suffix=".png", dir=OUTDIR)
    img.save(out)
    return (out, seconds)


def digest(path: str) -> str:
    with open(path, "rb") as fh:
        return hashlib.sha1(fh.read()).hexdigest()


def still_index(outdir: str, tag: str) -> int:
    path = os.path.join(outdir, "stills", f"{tag}.index")
    if not os.path.exists(path):
        return 0
    try:
        return int(open(path).read().strip())
    except ValueError:
        return 0


def main() -> None:
    global OUTDIR
    OUTDIR = os.path.abspath(sys.argv[1] if len(sys.argv) > 1 else ".")
    entries = []
    with open(os.path.join(OUTDIR, "frames.jsonl"), encoding="utf-8") as fh:
        for line in fh:
            if line.strip():
                entries.append(json.loads(line))
    if not entries:
        raise SystemExit("no frames recorded")

    announced = 0
    if os.path.exists("/tmp/e2e-announced"):
        announced = int(open("/tmp/e2e-announced").read().strip() or 0)

    announce_t = next((e["t"] for e in entries if e["i"] == announced), None)
    boot = still_index(OUTDIR, "03-bootstrap-ask")
    ask = still_index(OUTDIR, "05-page-ask")
    skip_from = boot + 2 if boot else 0
    skip_to = ask if ask else 0

    # Timestamps give each frame its duration; identical consecutive
    # frames collapse so a long model turn does not bloat the file.
    cut: list[tuple[str, float, int]] = []
    last_hash = ""
    skipped = False
    tail = 0.0
    for i, entry in enumerate(entries):
        idx = entry["i"]
        if announce_t is not None and entry["t"] > announce_t + 12:
            # After the page is shown the terminal barely changes; a long
            # static tail is dead air, so stop a few seconds past the URL.
            break
        if skip_from and skip_to and skip_from < idx < skip_to:
            if not skipped:
                card_path, card_dur = card(SKIP_CARD)
                cut.append((card_path, card_dur, 0))
                skipped = True
            continue
        t = entry["t"]
        nxt = entries[i + 1]["t"] if i + 1 < len(entries) else t + 0.8
        dur = max(0.12, min(2.5, nxt - t))
        h = digest(entry["path"])
        if h == last_hash and cut and cut[-1][0].startswith("/tmp/e2e-frames"):
            cut[-1] = (cut[-1][0], min(2.5, cut[-1][1] + dur), cut[-1][2])
            continue
        last_hash = h
        cut.append((entry["path"], dur, idx))
        if any(c[0] == "__LIVE__" for c in cut):
            # After the page is shown the terminal barely changes; keep a
            # few seconds so the teardown is not a long still frame.
            tail += dur
            if tail > 6.0:
                break
        if announced and idx == announced:
            # This is the moment the chat says the URL; hold it long
            # enough to read, then show the page it points at.
            cut[-1] = (entry["path"], 3.2, idx)
            cut.append(("__LIVE__", 4.0, idx))

    live = os.path.join(OUTDIR, "browser-live.png")
    dead = os.path.join(OUTDIR, "browser-dead.png")
    resolved: list[tuple[str, float]] = []
    live_used = False
    for path, dur, _ in cut:
        if path == "__LIVE__":
            resolved.append((canvas(live, "The URL, opened in a browser"), dur))
            live_used = True
        elif path.startswith("/tmp/e2e-frames"):
            resolved.append((canvas(path), dur))
        else:
            # Already a canvas or the skip card.
            resolved.append((path, dur))
    if not live_used and os.path.exists(live):
        resolved.append((canvas(live, "The URL, opened in a browser"), 3.6))
    if os.path.exists(dead):
        resolved.append((canvas(dead, "Same URL after the session ended"), 4.0))

    listing = os.path.join(OUTDIR, "cut.txt")
    with open(listing, "w", encoding="utf-8") as fh:
        for path, dur in resolved:
            fh.write(f"file '{path}'\nduration {dur:.2f}\n")
        fh.write(f"file '{resolved[-1][0]}'\n")

    ffmpeg = __import__("imageio_ffmpeg").get_ffmpeg_exe()
    mp4 = os.path.join(OUTDIR, "preview-e2e.mp4")
    subprocess.run(
        [ffmpeg, "-y", "-f", "concat", "-safe", "0", "-i", listing,
         "-vf", "fps=5,format=yuv420p", "-c:v", "libx264", "-crf", "24",
         "-preset", "medium", "-movflags", "+faststart", mp4],
        check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    gif = os.path.join(OUTDIR, "preview-e2e.gif")
    subprocess.run(
        [ffmpeg, "-y", "-i", mp4, "-vf",
         "fps=4,scale=960:-1:flags=lanczos,split[a][b];"
         "[a]palettegen=max_colors=160[p];[b][p]paletteuse=dither=bayer", gif],
        check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    # The letterboxed copies live next to the outputs; they are inputs to
    # ffmpeg only and would otherwise be committed with the run.
    for path, _ in resolved:
        if os.path.dirname(path) == OUTDIR:
            try:
                os.remove(path)
            except OSError:
                pass
    print(
        f"frames {len(entries)} -> {len(resolved)} cuts; "
        f"mp4 {os.path.getsize(mp4) // 1024} KiB, gif {os.path.getsize(gif) // 1024} KiB"
    )


if __name__ == "__main__":
    main()
