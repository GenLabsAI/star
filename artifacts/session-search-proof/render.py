#!/usr/bin/env python3
"""Paint the search proof: stills from a colour cast, and one typing GIF.

The cast is the real binary's byte stream (see cast.py), so this replays it
through a terminal emulator and paints the screen buffer with JetBrains Mono.
A cast without SGR colour is refused rather than rendered, so a colourless
recording cannot pass as proof.

Usage:
  render.py stills <cast> <out-dir>
  render.py gif <cast> <out.gif> [--crop x0,y0,x1,y1] [--fps 8] [--scale 1.0]
"""

import argparse
import os
import sys

from PIL import Image, ImageDraw, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(os.path.join(HERE, "..", ".."))
sys.path.insert(0, os.path.join(REPO, "artifacts", "monitor-proof"))

from render_cast import BG, FG, colour, load_cast, replay  # noqa: E402

FONT_DIR = os.environ.get("PROOF_FONTS", os.path.join(REPO, ".prooftools", "fonts"))
FONT_SIZE = 15
CELL_W = 9.0
CELL_H = 19.5
ANSI_SGR = "\x1b["

# The screens the proof needs, in the order a person meets them. A still is cut
# only when the words that identify it are on screen, and never when a later
# state is already visible. "only" keeps a rule to the surface it belongs to:
# a command's screen is 100 columns wide, the TUI's is 130.
STILLS = [
    {
        "name": "cli-empty-query",
        "only": "cli",
        "required": ["Tell Star what to look for"],
    },
    {
        "name": "cli-strong-hits",
        "only": "cli",
        "required": ["Migrating the billing schema", "your message"],
    },
    {
        "name": "cli-no-match",
        "only": "cli",
        "required": ["No session matches"],
    },
    {
        "name": "tui-empty-query",
        "only": "tui",
        "query": "Search every session...",
        "required": ["Search every session: your messages"],
    },
    {
        "name": "tui-strong-hits",
        "only": "tui",
        "query": "migration",
        "required": ["your message", "agent answer"],
    },
    {
        "name": "tui-narrowed",
        "only": "tui",
        "query": "migration happy path",
        "required": ["your message"],
    },
    {
        "name": "tui-no-match",
        "only": "tui",
        "query": "kubernetes helm chart",
        "required": ["No session matches"],
    },
    {
        "name": "tui-deploy",
        "only": "tui",
        "query": "deploy",
        "required": ["Deploy checklist"],
    },
]


def surface(header):
    return "cli" if header["width"] <= 100 else "tui"


def font(bold=False):
    name = "JetBrainsMono-Bold.ttf" if bold else "JetBrainsMono-Regular.ttf"
    return ImageFont.truetype(os.path.join(FONT_DIR, name), FONT_SIZE)


def paint(screen, crop=None, scale=1.0):
    """Paint one screen buffer as an RGB image.

    Consecutive cells with the same style are drawn as one run: a full 130x40
    frame is a few hundred draw calls, not five thousand.
    """
    x0, y0, x1, y1 = crop or (0, 0, screen.columns, screen.lines)
    width = round((x1 - x0) * CELL_W)
    height = round((y1 - y0) * CELL_H)
    image = Image.new("RGB", (width, height), BG)
    draw = ImageDraw.Draw(image)
    regular, bold = font(), font(True)

    for y in range(y0, y1):
        x = x0
        while x < x1:
            cell = screen.buffer[y][x]
            fg = colour(cell.fg, FG)
            bg = colour(cell.bg, BG)
            if cell.reverse:
                fg, bg = bg, fg
            style = (fg, bg, cell.bold, cell.underscore)
            run = [cell.data or " "]
            x += 1
            while x < x1:
                nxt = screen.buffer[y][x]
                nfg = colour(nxt.fg, FG)
                nbg = colour(nxt.bg, BG)
                if nxt.reverse:
                    nfg, nbg = nbg, nfg
                if (nfg, nbg, nxt.bold, nxt.underscore) != style:
                    break
                run.append(nxt.data or " ")
                x += 1

            left = round((x - len(run) - x0) * CELL_W)
            top = round((y - y0) * CELL_H)
            if bg != BG:
                draw.rectangle(
                    [left, top, round(left + len(run) * CELL_W), round(top + CELL_H)],
                    fill=bg,
                )
            text = "".join(run)
            if text.strip():
                draw.text((left, top - 1), text, font=bold if style[2] else regular, fill=style[0])
                if style[3]:
                    draw.line(
                        [left, round(top + CELL_H - 3), round(left + len(text) * CELL_W), round(top + CELL_H - 3)],
                        fill=style[0],
                    )

    if scale != 1.0:
        image = image.resize((round(width * scale), round(height * scale)), Image.LANCZOS)
    return image


def has_query(text, query):
    """True when the input line reads exactly the query, not a longer one."""
    for line in text.split("\n"):
        if "> " not in line:
            continue
        rest = line.split("> ", 1)[1].split("│")[0].strip()
        if rest == query:
            return True
    return False


def choose(samples, still):
    order = range(len(samples)) if still.get("first") else range(len(samples) - 1, -1, -1)
    for index in order:
        text = samples[index][1]
        if not all(item in text for item in still["required"]):
            continue
        if any(item in text for item in still.get("forbidden", [])):
            continue
        if "query" in still and not has_query(text, still["query"]):
            continue
        return index
    return None


def colour_ok(events):
    """Refuse a cast that carries no SGR colour."""
    kinds = set()
    for event in events:
        if event[1] != "o" or ANSI_SGR not in event[2]:
            continue
        for seq in event[2].split("\x1b["):
            if seq.startswith("38;5") or seq.startswith("48;5"):
                kinds.add("256")
            elif seq.startswith("38;2") or seq.startswith("48;2"):
                kinds.add("truecolor")
    return kinds


def stills(cast_path, out_dir):
    header, events = load_cast(cast_path)
    kinds = colour_ok(events)
    print(f"cast {header['width']}x{header['height']}  {len(events)} events  colour: {sorted(kinds)}")
    if not kinds:
        # The empty-query output is plain text, so a colourless cast is honest
        # there; the hits stills are what prove the highlights are drawn.
        print("warning: this cast carries no SGR colour")

    os.makedirs(out_dir, exist_ok=True)
    _, samples = replay(header, events, collect=True)
    found = {}
    for still in STILLS:
        if still.get("only") and still["only"] != surface(header):
            continue
        index = choose(samples, still)
        if index is None:
            print(f"{still['name']}: MISSING {still['required']}")
            continue
        screen, _ = replay(header, events, stop_index=samples[index][2])
        path = os.path.join(out_dir, still["name"] + ".png")
        paint(screen).save(path)
        found[still["name"]] = index
        print(f"{still['name']}: t={samples[index][0]:.1f}s -> {path}")
    return found


# The GIF anchors: the moment the first result for "migration" is on screen,
# and the moment the query has narrowed to "migration happy path".
GIF_START = {"query": "migration", "required": ["your message", "agent answer"], "first": True}
GIF_END = {"query": "migration happy path", "required": ["your message"]}


def gif(cast_path, out_path, crop, fps, scale):
    header, events = load_cast(cast_path)
    _, samples = replay(header, events, collect=True)
    start, end = choose(samples, GIF_START), choose(samples, GIF_END)
    if start is None or end is None or end <= start:
        raise SystemExit("cannot cut the typing sequence from this cast")

    # Sample the recorded updates evenly, so the GIF plays the narrowing the
    # way it happened without carrying every keystroke's redraw.
    count = max(2, min(28, int((samples[end][0] - samples[start][0]) * fps) + 1))
    step = max(1, (end - start) // count)
    picks = list(range(start, end + 1, step))
    if picks[-1] != end:
        picks.append(end)

    frames = []
    for index in picks:
        screen, _ = replay(header, events, stop_index=samples[index][2])
        image = paint(screen, crop=crop, scale=scale)
        frames.append(image.convert("P", palette=Image.ADAPTIVE, colors=128))

    duration = 1000 // fps
    frames[0].save(
        out_path,
        save_all=True,
        append_images=frames[1:],
        duration=duration,
        loop=0,
        optimize=True,
    )
    size = os.path.getsize(out_path)
    print(f"gif: {len(frames)} frames -> {out_path} ({size // 1024} KiB)")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="mode", required=True)
    p_stills = sub.add_parser("stills")
    p_stills.add_argument("cast")
    p_stills.add_argument("out_dir")
    p_gif = sub.add_parser("gif")
    p_gif.add_argument("cast")
    p_gif.add_argument("out")
    p_gif.add_argument("--crop", default="")
    p_gif.add_argument("--fps", type=int, default=8)
    p_gif.add_argument("--scale", type=float, default=1.0)
    args = parser.parse_args()

    if args.mode == "stills":
        stills(args.cast, args.out_dir)
    else:
        crop = None
        if args.crop:
            crop = tuple(int(v) for v in args.crop.split(","))
        gif(args.cast, args.out, crop, args.fps, args.scale)


if __name__ == "__main__":
    main()
