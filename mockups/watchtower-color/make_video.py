#!/usr/bin/env python3
"""Build the Watchtower walkthrough video from the rendered PNG screens.

Needs Pillow and imageio-ffmpeg. Outputs walkthrough.mp4 (and .webm when the
ffmpeg build has a VP9 encoder) next to this script.
"""
import math
import os
import subprocess
import tempfile

import imageio_ffmpeg
from PIL import Image, ImageDraw, ImageFilter, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
FONTS = os.path.join(HERE, "fonts")
SHOTS = os.path.join(HERE, "screens")

W, H = 1440, 900
SHOT_H = 800
FPS = 30
XFADE = 0.30

GOLD = (245, 166, 35)
GOLD_SOFT = (255, 213, 138)
TEXT = (244, 244, 250)
MUTED = (154, 156, 174)
DIM = (109, 112, 132)
BG = (6, 6, 10)
BLUE = (92, 200, 255)
GREEN = (61, 220, 151)
RED = (255, 92, 122)
GREY = (138, 143, 163)
VIOLET = (155, 140, 255)


def font(name, size):
    return ImageFont.truetype(os.path.join(FONTS, name), size)


F_NUM = font("JetBrainsMono-Bold.ttf", 13)
F_MONO = font("JetBrainsMono-Medium.ttf", 12)
F_TITLE = font("Inter-Bold.ttf", 27)
F_SUB = font("Inter-Regular.ttf", 15)
F_INTRO_LABEL = font("JetBrainsMono-Medium.ttf", 14)
F_INTRO_TITLE = font("Inter-ExtraBold.ttf", 64)
F_INTRO_SUB = font("Inter-Regular.ttf", 20)
F_OUT_TITLE = font("Inter-ExtraBold.ttf", 58)
F_OUT_SUB = font("Inter-Regular.ttf", 19)

SCENES = [
    ("01-main-canvas", "Main Watchtower screen", "Every agent, local and cloud, on one canvas with live activity strips."),
    ("02-cloud-card-detail", "Cloud card detail", "Where it runs, what it is doing, and the keys to act on it."),
    ("03-live-thread", "Live cloud thread: streaming and replay", "Prompt, tool call, output and answer stream in with a replay bar."),
    ("04-pending-question", "Pending question with inline answer", "Pick an option, add a note, and answer the cloud agent right here."),
    ("05-queued-prompt", "Prompting while the agent is busy", "The prompt queues at position 1 and runs after the active run."),
    ("06-stopped", "Cancel and stopped state with attribution", "Who stopped the run, and whether the live runner received it."),
    ("07-empty", "Quiet empty state", "Nothing is running here or in the cloud, and that is fine."),
    ("08-narrow", "Narrow window / mobile view", "The same colour and states, stacked for a small window."),
]

INTRO_DUR = 2.6
SCENE_DUR = 3.7
OUTRO_DUR = 2.4


def ease_out(p):
    p = max(0.0, min(1.0, p))
    return 1 - (1 - p) ** 3


def ease_in_out(p):
    p = max(0.0, min(1.0, p))
    return p * p * (3 - 2 * p)


def make_background():
    img = Image.new("RGB", (W, H), BG)
    px = img.load()
    # Soft gold glow near the top and a faint blue glow at the bottom right.
    for y in range(H):
        for x in range(0, W, 2):
            dx = (x - W * 0.2) / (W * 0.55)
            dy = (y + 80) / (H * 0.55)
            gold = max(0.0, 1 - (dx * dx + dy * dy))
            dx2 = (x - W * 0.95) / (W * 0.6)
            dy2 = (y - H * 0.85) / (H * 0.5)
            blue = max(0.0, 1 - (dx2 * dx2 + dy2 * dy2))
            r = int(8 + 14 * gold + 3 * blue)
            g = int(8 + 9 * gold + 5 * blue)
            b = int(13 + 2 * gold + 10 * blue)
            c = (r, g, b)
            px[x, y] = c
            if x + 1 < W:
                px[x + 1, y] = c
    return img


BG_IMG = make_background()


def star_mask(size):
    img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    cx = cy = size / 2
    pts = []
    for i in range(8):
        ang = -math.pi / 2 + i * math.pi / 4
        r = size * 0.48 if i % 2 == 0 else size * 0.12
        pts.append((cx + math.cos(ang) * r, cy + math.sin(ang) * r))
    d.polygon(pts, fill=(245, 166, 35, 255))
    return img


STAR = star_mask(180)
STAR_BLUR = STAR.resize((300, 300), Image.LANCZOS).filter(ImageFilter.GaussianBlur(26))


def draw_star(frame, cx, cy, scale=1.0, glow=1.0, alpha=255):
    s = STAR.resize((int(180 * scale), int(180 * scale)), Image.LANCZOS)
    if alpha < 255:
        s = s.copy()
        s.putalpha(s.getchannel("A").point(lambda v: int(v * alpha / 255)))
    gl = STAR_BLUR.resize((int(300 * scale), int(300 * scale)), Image.LANCZOS)
    gl = gl.copy()
    gl.putalpha(gl.getchannel("A").point(lambda v: int(v * 0.55 * glow)))
    frame.paste(gl, (int(cx - gl.width / 2), int(cy - gl.height / 2)), gl)
    frame.paste(s, (int(cx - s.width / 2), int(cy - s.height / 2)), s)


def spaced_text(draw, x, y, text, fnt, fill, spacing=2.0, anchor="la"):
    # Simple letter-spaced text for the mono labels.
    widths = [draw.textlength(ch, font=fnt) for ch in text]
    total = sum(widths) + spacing * (len(text) - 1)
    if anchor == "ma":
        x -= total / 2
    for ch, w in zip(text, widths):
        draw.text((x, y), ch, font=fnt, fill=fill)
        x += w + spacing
    return total


def swatch_row(frame, cx, y, alpha=255, gap=16, r=7):
    colors = [GOLD, BLUE, GOLD, GREEN, RED, GREY]
    w = 16
    total = len(colors) * w + (len(colors) - 1) * gap
    x = cx - total / 2
    layer = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    for c in colors:
        d.rounded_rectangle([x, y, x + w, y + w], radius=4, fill=c + (alpha,))
        x += w + gap
    frame.paste(layer, (0, 0), layer)


def render_intro(t):
    frame = BG_IMG.copy()
    p = t / INTRO_DUR
    # Slow zoom star with glow.
    glow = 0.85 + 0.15 * math.sin(t * 2.2)
    draw_star(frame, W / 2, 250 - 8 * ease_out(t / 0.8), 0.95 + 0.04 * ease_out(t / 1.2), glow, 255)
    layer = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    a1 = int(255 * ease_out((t - 0.25) / 0.5))
    spaced_text(d, W / 2, 372 + 10 * (1 - ease_out((t - 0.25) / 0.5)), "STAR  ·  WATCHTOWER  ·  ISSUE #48", F_INTRO_LABEL, GOLD_SOFT + (a1,), 3.4, "ma")
    a2 = int(255 * ease_out((t - 0.4) / 0.55))
    y2 = 420 + 18 * (1 - ease_out((t - 0.4) / 0.55))
    d.text((W / 2, y2), "Every agent, local and cloud,", font=F_INTRO_TITLE, fill=TEXT + (a2,), anchor="ma")
    d.text((W / 2, y2 + 78), "in full colour.", font=F_INTRO_TITLE, fill=GOLD + (a2,), anchor="ma")
    a3 = int(255 * ease_out((t - 0.7) / 0.55))
    d.text((W / 2, y2 + 186), "Full-colour, high-fidelity mockups of the whole Watchtower experience", font=F_INTRO_SUB, fill=MUTED + (a3,), anchor="ma")
    layer2 = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    d2 = ImageDraw.Draw(layer2)
    d2.text((W / 2, y2 + 222), "8 screens  ·  walkthrough video  ·  dark theme with star gold", font=F_MONO, fill=DIM + (a3,), anchor="ma")
    frame.paste(layer, (0, 0), layer)
    frame.paste(layer2, (0, 0), layer2)
    swatch_row(frame, W / 2, 772, a3)
    return frame


def fit_shot(idx, zoom):
    name = SCENES[idx][0]
    src = Image.open(os.path.join(SHOTS, name + ".png")).convert("RGB")
    sw, sh = src.size
    z = 1.0 + 0.018 * zoom
    cw, ch = sw / z, sh / z
    box = ((sw - cw) / 2, (sh - ch) / 2, (sw + cw) / 2, (sh + ch) / 2)
    src = src.crop(tuple(int(v) for v in box))
    if sw == 480:
        target = (int(round(480 * SHOT_H / 900)), SHOT_H)
    else:
        target = (int(round(1440 * SHOT_H / 900)), SHOT_H)
    return src.resize(target, Image.LANCZOS)


def draw_caption(frame, idx, local_t, duration, total_scenes):
    layer = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    # Caption bar.
    d.rectangle([0, SHOT_H, W, H], fill=(8, 8, 13, 255))
    d.rectangle([0, SHOT_H, W, SHOT_H + 1], fill=(38, 38, 52, 255))
    d.rectangle([0, SHOT_H, 360, SHOT_H + 1], fill=GOLD + (200,))
    title, sub = SCENES[idx][1], SCENES[idx][2]
    p = ease_out(local_t / 0.42)
    dy = int(14 * (1 - p))
    a = int(255 * min(1.0, local_t / 0.28))
    num = "%02d" % (idx + 1)
    # number chip
    d.rounded_rectangle([40, 838 + dy, 86, 868 + dy], radius=7, fill=(245, 166, 35, 24), outline=GOLD + (130,), width=1)
    d.text((63, 853 + dy), num, font=F_NUM, fill=GOLD + (a,), anchor="mm")
    d.text((104, 830 + dy), title, font=F_TITLE, fill=TEXT + (a,), anchor="la")
    d.text((104, 862 + dy), sub, font=F_SUB, fill=MUTED + (a,), anchor="la")
    # dots + progress bar
    dx = W - 52
    for i in range(total_scenes - 1, -1, -1):
        col = GOLD if i == idx else (46, 46, 61)
        d.ellipse([dx - 7, 842, dx, 849], fill=col + (255,))
        dx -= 15
    bar_w = 210
    bx = W - 42 - bar_w
    d.rounded_rectangle([bx, 862, bx + bar_w, 867], radius=3, fill=(34, 34, 46, 255))
    prog = max(0.0, min(1.0, local_t / duration))
    if prog > 0:
        d.rounded_rectangle([bx, 862, bx + int(bar_w * prog), 867], radius=3, fill=GOLD + (240,))
    # scene counter right
    d.text((W - 42, 880), "screen %d of %d" % (idx + 1, total_scenes), font=F_MONO, fill=DIM + (a,), anchor="ra")
    frame.paste(layer, (0, 0), layer)


def render_scene(idx, t):
    frame = BG_IMG.copy()
    p = max(0.0, min(1.0, t / SCENE_DUR))
    zoom = ease_in_out(p)
    shot = fit_shot(idx, zoom)
    x = (W - shot.width) // 2
    if idx == len(SCENES) - 1:
        # Narrow window: add a gentle gold halo and frame.
        halo = Image.new("RGBA", (W, SHOT_H), (0, 0, 0, 0))
        hd = ImageDraw.Draw(halo)
        hd.rectangle([x - 26, 0, x + shot.width + 26, SHOT_H], fill=(245, 166, 35, 26))
        halo = halo.filter(ImageFilter.GaussianBlur(26))
        frame.paste(halo, (0, 0), halo)
    frame.paste(shot, (x, 0))
    d = ImageDraw.Draw(frame)
    d.rectangle([x, 0, x + shot.width - 1, SHOT_H - 1], outline=(30, 30, 42))
    draw_caption(frame, idx, t, SCENE_DUR, len(SCENES))
    return frame


def render_outro(t):
    frame = BG_IMG.copy()
    draw_star(frame, W / 2, 290, 0.82 + 0.02 * ease_out(t / 1.2), 0.9)
    layer = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    a = int(255 * ease_out(t / 0.5))
    dy = 16 * (1 - ease_out(t / 0.5))
    d.text((W / 2, 430 + dy), "Watchtower, in full colour.", font=F_OUT_TITLE, fill=TEXT + (a,), anchor="ma")
    d.text((W / 2, 520 + dy), "All 8 screens, PNGs and this video are in mockups/watchtower-color/", font=F_OUT_SUB, fill=MUTED + (a,), anchor="ma")
    d.text((W / 2, 580 + dy), "Open the link in issue #48  ·  PR #99  ·  branch feat/watchtower-color-mockups", font=F_MONO, fill=GOLD_SOFT + (a,), anchor="ma")
    frame.paste(layer, (0, 0), layer)
    swatch_row(frame, W / 2, 700, a)
    return frame


def timeline():
    # Scenes: intro, 8 screens, outro. Each entry: (render_fn, duration).
    items = [(render_intro, INTRO_DUR)]
    for i in range(len(SCENES)):
        items.append((lambda t, i=i: render_scene(i, t), SCENE_DUR))
    items.append((render_outro, OUTRO_DUR))
    starts = []
    t = 0.0
    for fn, dur in items:
        starts.append(t)
        t += dur - XFADE
    total = starts[-1] + items[-1][1]
    return items, starts, total


def frame_at(t, items, starts, total):
    idx = 0
    for i, s in enumerate(starts):
        if t >= s:
            idx = i
    fn, dur = items[idx]
    local = t - starts[idx]
    frame = fn(min(local, dur))
    if idx + 1 < len(items) and t > starts[idx] + dur - XFADE:
        a = (t - (starts[idx] + dur - XFADE)) / XFADE
        nxt_fn, nxt_dur = items[idx + 1]
        nxt = nxt_fn(min(t - starts[idx + 1], nxt_dur))
        frame = Image.blend(frame, nxt, max(0.0, min(1.0, a)))
    return frame


def main():
    items, starts, total = timeline()
    ffmpeg = imageio_ffmpeg.get_ffmpeg_exe()
    out_mp4 = os.path.join(HERE, "walkthrough.mp4")
    n_frames = int(round(total * FPS))
    print("total %.1fs, %d frames at %dfps" % (total, n_frames, FPS))
    with tempfile.NamedTemporaryFile(suffix=".mp4", delete=False) as tmp:
        tmp_path = tmp.name
    cmd = [
        ffmpeg, "-y", "-loglevel", "error", "-f", "rawvideo", "-vcodec", "rawvideo",
        "-s", "%dx%d" % (W, H), "-pix_fmt", "rgb24", "-r", str(FPS), "-i", "-",
        "-an", "-c:v", "libx264", "-preset", "medium", "-crf", "20",
        "-pix_fmt", "yuv420p", "-movflags", "+faststart", tmp_path,
    ]
    proc = subprocess.Popen(cmd, stdin=subprocess.PIPE)
    for i in range(n_frames):
        t = i / FPS
        frame = frame_at(t, items, starts, total)
        proc.stdin.write(frame.tobytes())
        if i % 150 == 0:
            print("frame %d/%d" % (i, n_frames), flush=True)
    proc.stdin.close()
    rc = proc.wait()
    if rc != 0:
        raise SystemExit("ffmpeg failed with %d" % rc)
    import shutil
    shutil.move(tmp_path, out_mp4)
    print("wrote", out_mp4, os.path.getsize(out_mp4), "bytes")

    # Optional WebM copy when the bundled ffmpeg has libvpx-vp9.
    enc = subprocess.run([ffmpeg, "-hide_banner", "-encoders"], capture_output=True, text=True).stdout
    if "libvpx" in enc:
        out_webm = os.path.join(HERE, "walkthrough.webm")
        r = subprocess.run([
            ffmpeg, "-y", "-loglevel", "error", "-i", out_mp4, "-an",
            "-c:v", "libvpx-vp9", "-b:v", "0", "-crf", "34", "-row-mt", "1", "-cpu-used", "4", out_webm,
        ])
        if r.returncode == 0:
            print("wrote", out_webm, os.path.getsize(out_webm), "bytes")
        else:
            print("skipped webm")


if __name__ == "__main__":
    main()
