#!/usr/bin/env python3
"""Record the real Star TUI searching cloud sessions with only DECA_API_KEY set.

The binary is built from this worktree and reads a store seeded by
tools/searchproof. No browser sign-in is set: DECA_SESSION_ID and the saved
session file are absent, so the cloud hits can only come from the key.

Usage:
  drive_live_search.py <star> <project-dir> <home> <data-dir> <out-dir>
"""

import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, "..", "session-search-proof"))
from cast import Recorder, tui_env, _wait_or_none  # noqa: E402


def write_frame(rec, path):
    with open(path, "w", encoding="utf-8") as handle:
        handle.write("\n".join(line.rstrip() for line in rec.screen.display).rstrip() + "\n")


def main():
    if len(sys.argv) != 6:
        raise SystemExit(__doc__)
    star, project, home, data_dir, out = sys.argv[1:6]
    if not os.environ.get("DECA_API_KEY"):
        raise SystemExit("DECA_API_KEY must be set")
    os.makedirs(out, exist_ok=True)
    os.makedirs(project, exist_ok=True)

    env = tui_env(home)
    env.pop("DECA_SESSION_ID", None)
    env["DECA_API_KEY"] = os.environ["DECA_API_KEY"]
    env.pop("DECA_AGENT_API_BASE_URL", None)

    rec = Recorder([star, "--data-dir", data_dir], env, project, os.path.join(out, "live-search.cast"), 130, 42)
    try:
        if _wait_or_none(rec, "Would you like to initialize", 30):
            rec.send("\x1b")
        rec.wait_for("Ready", timeout=40)
        rec.hold(1.0)

        rec.send("\x10")
        rec.wait_for("Commands", timeout=15)
        rec.type_text("search", delay=0.05)
        rec.send("\r")
        rec.wait_for("Search every session", timeout=15)
        rec.hold(0.8)

        rec.type_text("CLOUD-STEP-TWO", delay=0.05)
        rec.wait_for("cloud text", timeout=30)
        rec.wait_for("cloud sessions searched", timeout=30)
        rec.hold(2.0)
        write_frame(rec, os.path.join(out, "live-search-screen.txt"))
    finally:
        rec.close()


if __name__ == "__main__":
    main()
