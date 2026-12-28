#!/usr/bin/env python3
"""Drive the real Star TUI against the live API and save session-list frames.

The binary is built from this worktree. The project store is seeded through
tools/searchproof, so the local half is real local sessions. The account half
is the live test account at api.genlabs.dev, signed in with TEST_SESSION_ID
and DECA_API_KEY from the environment (never written to a frame).

Usage: drive_live.py <star> <project-dir> <home> <out-dir>
"""

import os
import sys
import time

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "session-search-proof"))
from cast import Recorder, tui_env, _wait_or_none  # noqa: E402


def write_frame(rec, path):
    with open(path, "w", encoding="utf-8") as handle:
        handle.write("\n".join(line.rstrip() for line in rec.screen.display).rstrip() + "\n")


def frame_text(rec):
    return "\n".join(rec.screen.display)


def wait_both(rec, needles, timeout=45):
    deadline = time.time() + timeout
    while time.time() < deadline:
        rec.pump(0.05)
        text = frame_text(rec)
        if all(n in text for n in needles):
            return True
    raise TimeoutError(f"timed out waiting for all of {needles!r}")


def main():
    if len(sys.argv) != 5:
        raise SystemExit(__doc__)
    star, project, home, out = sys.argv[1:5]
    os.makedirs(out, exist_ok=True)

    env = tui_env(home)
    env["DECA_SESSION_ID"] = os.environ["TEST_SESSION_ID"]
    env["DECA_API_KEY"] = os.environ.get("DECA_API_KEY", "")

    rec = Recorder([star], env, project, os.path.join(home, "live.cast"), 150, 46)
    try:
        _wait_or_none(rec, "Would you like to initialize", 30)
        rec.send("\x1b")
        rec.wait_for("Ready", timeout=40)
        rec.hold(1.0)

        # ctrl+s is the normal session list.
        rec.send("\x13")
        wait_both(rec, ["[this device]", "[cloud]"], timeout=45)
        rec.hold(1.5)
        write_frame(rec, os.path.join(out, "live-01-merged-list.txt"))

        # Filter to a cloud thread that has never run on this device.
        rec.type_text("Pass 5 star clone freq 1", delay=0.04)
        rec.wait_for("Pass 5 star clone freq 1", timeout=10)
        rec.hold(0.5)
        write_frame(rec, os.path.join(out, "live-02-cloud-filtered.txt"))
        rec.send("\r")

        # The normal chat view opens the account thread from the account.
        wait_both(rec, ["Pass 5 star clone freq 1"], timeout=30)
        deadline = time.time() + 25
        while time.time() < deadline:
            rec.pump(0.05)
            text = frame_text(rec)
            if "Pass 5 star clone freq 1" in text and ("read-only" in text.lower() or "cloud" in text.lower()):
                break
        rec.hold(1.0)
        write_frame(rec, os.path.join(out, "live-03-cloud-open.txt"))
    finally:
        rec.close()


if __name__ == "__main__":
    main()
