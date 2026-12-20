#!/usr/bin/env python3
"""Drive the real Star TUI against the live cloud search route and save frames.

The Star binary is built from this worktree. The store is seeded through
tools/searchproof, plus one local copy of cloud thread e211f693-... so the
local and cloud halves overlap on purpose: the merged list must show that
session once, not twice.

The test account's session cookie comes from TEST_SESSION_ID in the
environment; it is never written to a frame.

Usage:
  drive_star.py <star> <project-dir> <home> <frames-dir>
"""

import json
import os
import sys
import time

import pyte

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "session-search-proof"))
from cast import Recorder, tui_env, _wait_or_none  # noqa: E402


def write_frame(rec, path):
    with open(path, "w", encoding="utf-8") as handle:
        handle.write("\n".join(line.rstrip() for line in rec.screen.display).rstrip() + "\n")


def main():
    if len(sys.argv) != 5:
        raise SystemExit(__doc__)
    star, project, home, out = sys.argv[1:5]
    os.makedirs(out, exist_ok=True)

    env = tui_env(home)
    env["DECA_SESSION_ID"] = os.environ["TEST_SESSION_ID"]
    env["DECA_API_KEY"] = os.environ.get("DECA_API_KEY", "")

    rec = Recorder([star], env, project, os.path.join(home, "tui.cast"), 130, 42)
    try:
        _wait_or_none(rec, "Would you like to initialize", 30)
        rec.send("\x1b")
        rec.wait_for("Ready", timeout=40)
        rec.hold(1.0)

        # Open the search box from the command palette, as a person would.
        rec.send("\x10")
        rec.wait_for("Commands", timeout=15)
        rec.type_text("search", delay=0.05)
        rec.send("\r")
        rec.wait_for("Search every session", timeout=15)
        rec.hold(0.8)

        # The real word from the test account's cloud threads.
        rec.type_text("CLOUD-STEP-TWO", delay=0.05)
        rec.wait_for("cloud text", timeout=25)
        rec.hold(2.0)
        write_frame(rec, os.path.join(out, "star-tui-cloud-hits.txt"))

        # Move to a cloud row (the local copy is first), then open it.
        rec.send("\x1b[B")
        rec.hold(0.3)
        write_frame(rec, os.path.join(out, "star-tui-cloud-selected.txt"))
        rec.send("\r")
        rec.wait_for("Cloud session (read-only)", timeout=20)
        rec.wait_for("CLOUD-STEP-TWO", timeout=20)
        rec.hold(1.5)
        write_frame(rec, os.path.join(out, "star-tui-cloud-open.txt"))

        # Close the read-only viewer; the TUI is still alive.
        rec.send("\x1b")
        rec.hold(0.4)
        write_frame(rec, os.path.join(out, "star-tui-after-close.txt"))
    finally:
        rec.close()


if __name__ == "__main__":
    main()
