"""Prove automated prompts render differently from typed ones, in a real pty.

Issue #53: a prompt an automated system sent (a scheduled wakeup, the
yeehaw autopilot) used to look exactly like something the user typed. This
script runs the real Star core in a real pseudo-terminal, opens a session
holding one typed prompt, one scheduled wakeup prompt and one yeehaw prompt,
and captures colour frames from the screen the binary actually painted.

The messages are seeded straight into Star's own SQLite store with the same
parts JSON the agent writes (``automated: true`` on the text part), so no
model or network is involved. Everything after that -- layout, colour,
badge, wrapping -- comes from the real TUI.

Usage:
    python3 make_proof.py <star-core-binary> <out-dir>

Needs pyte and Pillow (a venv is fine) and the monospace font helper next to
the other artifact scripts.
"""

from __future__ import annotations

import fcntl
import json
import os
import pty
import select
import shutil
import signal
import sqlite3
import struct
import subprocess
import sys
import tempfile
import termios
import time
import uuid

import pyte

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.dirname(HERE))
from tui_font import resolve_font  # noqa: E402

class ProofScreen(pyte.Screen):
    """pyte 0.8.2 raises on private (``CSI ? ... m``) SGR sequences, which
    Star emits. They carry no cell content, so ignore them."""

    def select_graphic_rendition(self, *attrs, private=False):
        if private:
            return
        return super().select_graphic_rendition(*attrs)


CANVAS = (1700, 1000)
BG = "#101014"
FG = "#e5e5e5"
CAPTION_FG = "#f0efe5"
ANSI16 = {
    "black": "#000000",
    "red": "#cd0000",
    "green": "#00cd00",
    "brown": "#cdcd00",
    "yellow": "#cdcd00",
    "blue": "#0000ee",
    "magenta": "#cd00cd",
    "cyan": "#00cdcd",
    "white": "#e5e5e5",
    "brightblack": "#7f7f7f",
    "brightred": "#ff0000",
    "brightgreen": "#00ff00",
    "brightyellow": "#ffff00",
    "brightblue": "#5c5cff",
    "brightmagenta": "#ff00ff",
    "brightcyan": "#00ffff",
    "brightwhite": "#ffffff",
}

WAKEUP_PROMPT = "Check the release build status and summarize any failures."
YEEHAW_PROMPT = (
    "Stop reading. Add debug logs to the entry point and run the server "
    "to trace the execution path."
)
TYPED_PROMPT = "Ship the fix for the flaky release job."


def text_part(text: str, automated: bool = False) -> dict:
    data = {"text": text}
    if automated:
        data["automated"] = True
    return {"type": "text", "data": data}


def finish_part() -> dict:
    return {"type": "finish", "data": {"reason": "stop", "time": int(time.time())}}


def parts(*items: dict) -> str:
    return json.dumps([*items, finish_part()])


def write_config(home: str) -> None:
    config_dir = os.path.join(home, ".config", "crush")
    os.makedirs(config_dir, exist_ok=True)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "local": {
                "name": "Local",
                "type": "openai",
                "base_url": "http://127.0.0.1:9/v1",
                "api_key": "unused",
                "models": [
                    {"id": "proof-model", "name": "Proof Model", "context_window": 200000}
                ],
            }
        },
        "models": {
            "large": {"provider": "local", "model": "proof-model"},
            "small": {"provider": "local", "model": "proof-model"},
        },
    }
    path = os.path.join(config_dir, "crush.json")
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as fh:
        json.dump(cfg, fh)


def env_for(home: str, work: str) -> dict:
    return {
        **os.environ,
        "HOME": home,
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CRUSH_GLOBAL_CONFIG": os.path.join(home, ".config", "crush"),
        "CRUSH_GLOBAL_DATA": os.path.join(home, ".local", "share", "crush"),
    }


def open_pty(core: str, home: str, work: str, cols: int, rows: int, args: list[str]):
    master, slave = pty.openpty()
    fcntl.ioctl(
        slave, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0)
    )
    proc = subprocess.Popen(
        [core, *args],
        stdin=slave,
        stdout=slave,
        stderr=slave,
        cwd=work,
        env=env_for(home, work),
        preexec_fn=os.setsid,
    )
    os.close(slave)
    return proc, master


def drain(master: int, stream, seconds: float) -> bool:
    end = time.time() + seconds
    while time.time() < end:
        ready, _, _ = select.select([master], [], [], 0.1)
        if not ready:
            continue
        try:
            data = os.read(master, 65536)
        except OSError:
            return False
        if not data:
            return False
        stream.feed(data)
    return True


def workspace_db(work: str) -> str:
    """Star keeps one SQLite store per workspace, under .crush."""
    return os.path.join(work, ".crush", "crush.db")


def boot_database(core: str, home: str, work: str) -> None:
    """Run the real binary once so it creates and migrates its SQLite store."""
    db = workspace_db(work)
    if os.path.exists(db):
        return
    cols, rows = 120, 40
    screen = ProofScreen(cols, rows)
    stream = pyte.ByteStream(screen)
    proc, master = open_pty(core, home, work, cols, rows, [])
    for _ in range(60):
        drain(master, stream, 0.3)
        if os.path.exists(db):
            break
    try:
        os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
    except ProcessLookupError:
        pass
    proc.wait(timeout=10)
    os.close(master)
    if not os.path.exists(db):
        raise RuntimeError("the real binary never created its database")
    time.sleep(0.5)


def seed(db: str, sessions: list[dict]) -> None:
    conn = sqlite3.connect(db)
    now = int(time.time())
    try:
        for spec in sessions:
            session_id = spec["id"]
            conn.execute(
                "insert into sessions (id, title, updated_at, created_at) "
                "values (?, ?, ?, ?)",
                (session_id, spec["title"], now, now),
            )
            for message in spec["messages"]:
                conn.execute(
                    "insert into messages (id, session_id, role, parts, "
                    "created_at, updated_at, finished_at) "
                    "values (?, ?, ?, ?, ?, ?, ?)",
                    (
                        str(uuid.uuid4()),
                        session_id,
                        message["role"],
                        parts(*message["parts"]),
                        now,
                        now,
                        now,
                    ),
                )
        conn.commit()
    finally:
        conn.close()


def capture(core: str, home: str, work: str, session_id: str, cols: int, rows: int, expect):
    screen = ProofScreen(cols, rows)
    stream = pyte.ByteStream(screen)
    proc, master = open_pty(core, home, work, cols, rows, ["-s", session_id])
    deadline = time.time() + 90
    stable = 0
    last = ""
    try:
        while time.time() < deadline:
            if not drain(master, stream, 0.4):
                break
            display = "\n".join(screen.display)
            if all(token in display for token in expect):
                if display == last:
                    stable += 1
                    if stable >= 3:
                        break
                else:
                    stable = 0
                last = display
        display = "\n".join(screen.display)
        rows_snapshot = [screen.buffer[y] for y in range(rows)]
        return display, rows_snapshot, cols, rows
    finally:
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
        except ProcessLookupError:
            pass
        proc.wait(timeout=10)
        os.close(master)


def color_of(value: str, fallback: str) -> str:
    if not value or value == "default":
        return fallback
    if value.startswith("#"):
        return value
    # Truecolor arrives as bare hex digits with no leading '#'.
    if len(value) == 6 and all(c in "0123456789abcdef" for c in value.lower()):
        return "#" + value
    return ANSI16.get(value, fallback)


def render_png(snapshot, cols: int, rows: int, caption: str, out_path: str) -> None:
    from PIL import Image, ImageDraw, ImageFont

    font_path = resolve_font(None, os.path.dirname(HERE))
    canvas_w, canvas_h = CANVAS
    pad = 28
    caption_font = ImageFont.truetype(font_path, 24)
    caption_h = caption_font.getbbox("Ag")[3] + 18

    # Render the terminal grid at its natural cell size first, then scale it
    # to fill the canvas while keeping the monospace aspect.
    grid_font = ImageFont.truetype(font_path, 16)
    bbox = grid_font.getbbox("M")
    cell_w = max(1, bbox[2] - bbox[0])
    ascent, descent = grid_font.getmetrics()
    cell_h = ascent + descent + 2
    grid = Image.new("RGB", (cols * cell_w, rows * cell_h), BG)
    draw = ImageDraw.Draw(grid)
    for y in range(min(rows, len(snapshot))):
        row_cells = snapshot[y]
        for x in range(cols):
            cell = row_cells[x]
            ch = cell.data
            fg = color_of(cell.fg, FG)
            bg = color_of(cell.bg, BG)
            x0, y0 = x * cell_w, y * cell_h
            if bg.lower() != BG.lower():
                draw.rectangle([x0, y0, x0 + cell_w, y0 + cell_h], fill=bg)
            if ch and ch != " ":
                draw.text((x0, y0), ch, font=grid_font, fill=fg)

    img = Image.new("RGB", CANVAS, BG)
    draw = ImageDraw.Draw(img)
    draw.text((pad, 10), caption, font=caption_font, fill=CAPTION_FG)
    avail_w, avail_h = canvas_w - pad * 2, canvas_h - pad * 2 - caption_h
    scale = min(avail_w / grid.width, avail_h / grid.height)
    size = (max(1, int(grid.width * scale)), max(1, int(grid.height * scale)))
    scaled = grid.resize(size, Image.LANCZOS)
    img.paste(
        scaled,
        (pad + (avail_w - size[0]) // 2, pad + caption_h + (avail_h - size[1]) // 2),
    )
    img.save(out_path)
    print(f"wrote {os.path.basename(out_path)} ({img.width}x{img.height})")


def main() -> int:
    core = os.path.abspath(sys.argv[1])
    out_dir = os.path.abspath(sys.argv[2])
    os.makedirs(out_dir, exist_ok=True)
    # Keep the scratch workspace outside the repository: Star adopts a
    # .crush directory found at the project root, and the repo has one.
    scratch = os.path.join(tempfile.gettempdir(), "automated-prompt-proof")
    shutil.rmtree(scratch, ignore_errors=True)
    home = os.path.join(scratch, "home")
    work = os.path.join(home, "work")
    for sub in ("", ".config/crush", ".local/share/crush", "work"):
        os.makedirs(os.path.join(home, sub), exist_ok=True)
    write_config(home)

    boot_database(core, home, work)

    wakeup_session = str(uuid.uuid4())
    yeehaw_session = str(uuid.uuid4())
    seed(
        workspace_db(work),
        [
            {
                "id": wakeup_session,
                "title": "Release check",
                "messages": [
                    {"role": "user", "parts": [text_part(TYPED_PROMPT)]},
                    {
                        "role": "assistant",
                        "parts": [
                            text_part(
                                "Fixed the flaky job and pushed the branch. "
                                "The release workflow is running now."
                            )
                        ],
                    },
                    {"role": "user", "parts": [text_part(WAKEUP_PROMPT, automated=True)]},
                ],
            },
            {
                "id": yeehaw_session,
                "title": "Yeehaw autopilot",
                "messages": [
                    {
                        "role": "user",
                        "parts": [text_part("Refactor the auth module to pre-validate tokens.")],
                    },
                    {"role": "assistant", "parts": [text_part("I viewed 10 files and cannot find the bug.")]},
                    {"role": "user", "parts": [text_part(YEEHAW_PROMPT, automated=True)]},
                ],
            },
        ],
    )

    wide_typed, wide_typed_rows, wcols, wrows = capture(
        core, home, work, wakeup_session, 170, 45, [TYPED_PROMPT, "Automated"]
    )
    wide_yeehaw, wide_yeehaw_rows, _, _ = capture(
        core, home, work, yeehaw_session, 170, 45, ["Automated", "trace the execution path"]
    )
    narrow, narrow_rows, ncols, nrows = capture(
        core, home, work, wakeup_session, 80, 45, [TYPED_PROMPT, "Automated"]
    )

    render_png(
        wide_typed_rows,
        wcols,
        wrows,
        "Real Star in a pty: a typed prompt (normal) and a scheduled wakeup prompt "
        "(muted, badged Automated)",
        os.path.join(out_dir, "automated-wakeup-1700x1000.png"),
    )
    render_png(
        wide_yeehaw_rows,
        wcols,
        wrows,
        "Real Star in a pty: the yeehaw autopilot prompt draws muted with the "
        "Automated badge",
        os.path.join(out_dir, "automated-yeehaw-1700x1000.png"),
    )
    render_png(
        narrow_rows,
        ncols,
        nrows,
        "Real Star in a pty at 80 columns: the badge sits at the right edge and "
        "the prompt text still fits",
        os.path.join(out_dir, "automated-narrow-80cols-1700x1000.png"),
    )

    for name, display in (
        ("wakeup", wide_typed),
        ("yeehaw", wide_yeehaw),
        ("narrow", narrow),
    ):
        with open(os.path.join(out_dir, f"screen-{name}.txt"), "w") as fh:
            fh.write(display)

    narrow_lines = [line for line in narrow.splitlines() if line.strip()]
    checks = [
        ("typed prompt renders", TYPED_PROMPT[:24] in wide_typed),
        ("scheduled wakeup prompt renders", WAKEUP_PROMPT[:24] in wide_typed),
        ("exactly one Automated badge in the wakeup frame", wide_typed.count("Automated") == 1),
        ("yeehaw prompt renders", YEEHAW_PROMPT[:24] in wide_yeehaw),
        ("exactly one Automated badge in the yeehaw frame", wide_yeehaw.count("Automated") == 1),
        ("narrow frame keeps the badge", "Automated" in narrow),
        ("no narrow line exceeds 80 columns", all(len(line) <= 80 for line in narrow_lines)),
    ]
    report = "\n".join([f"[{'PASS' if ok else 'FAIL'}] {name}" for name, ok in checks])
    with open(os.path.join(out_dir, "checks.txt"), "w") as fh:
        fh.write(report + "\n")
    print(report)
    return 0 if all(ok for _, ok in checks) else 1


if __name__ == "__main__":
    sys.exit(main())
