"""Turn captured ANSI screens into the cell grids render_tui.py renders.

`tmux capture-pane -e` writes the screen with SGR colour sequences. pyte
parses them into cells; this script writes one JSON grid per frame, with
the same shape internal/ui/model's screenshot harness produces
(rows of {"ch", "fg", "bg"}).

Usage:
    python3 tools/harness-proof/ansi2grid.py <frame-dir>
"""

from __future__ import annotations

import fnmatch
import json
import os
import sys

import pyte

# pyte's stream asks Screen for private SGR handling on newer terminals;
# drop the flag for the installed Screen signature.
_orig_sgr = pyte.Screen.select_graphic_rendition


def _sgr(self, *args, **kwargs):  # type: ignore[no-untyped-def]
    kwargs.pop("private", None)
    return _orig_sgr(self, *args)


pyte.Screen.select_graphic_rendition = _sgr  # type: ignore[assignment]

PALETTE = {
    "black": "#1c1b22",
    "red": "#e4635b",
    "green": "#7fd88f",
    "brown": "#e0c07a",
    "blue": "#7aa2f7",
    "magenta": "#bb9af7",
    "cyan": "#7dcfff",
    "white": "#c0caf5",
    "brightblack": "#5c5b6b",
    "brightred": "#ff7a85",
    "brightgreen": "#9ece6a",
    "brightbrown": "#e0af68",
    "brightblue": "#7aa2f7",
    "brightmagenta": "#bb9af7",
    "brightcyan": "#7dcfff",
    "brightwhite": "#ffffff",
}


def colour(value: str, default: str) -> str:
    if not value or value == "default":
        return default
    if value in PALETTE:
        return PALETTE[value]
    if len(value) == 6:
        return "#" + value
    return default


def main() -> None:
    frame_dir = os.path.abspath(sys.argv[1])
    names = sorted(n for n in os.listdir(frame_dir) if fnmatch.fnmatch(n, "frame-*.ansi"))
    if not names:
        sys.exit(f"no frame-*.ansi files in {frame_dir}")
    for name in names:
        with open(os.path.join(frame_dir, name), encoding="utf-8", errors="replace") as fh:
            data = fh.read()
        screen = pyte.Screen(140, 45)
        stream = pyte.ByteStream(screen)
        stream.feed("\r\n".join(data.splitlines()).encode("utf-8", errors="replace"))
        rows = []
        for y in range(screen.lines):
            row = []
            for x in range(screen.columns):
                cell = screen.buffer[y][x]
                row.append(
                    {
                        "ch": cell.data or " ",
                        "fg": colour(cell.fg, "#e5e5e5"),
                        "bg": colour(cell.bg, "#101014"),
                    }
                )
            rows.append(row)
        out = os.path.join(frame_dir, name[: -len(".ansi")].replace("frame-", "tui-harness-") + ".json")
        with open(out, "w", encoding="utf-8") as fh:
            json.dump(rows, fh)
        print(f"wrote {os.path.basename(out)}")


if __name__ == "__main__":
    main()
