#!/usr/bin/env python3
"""Drive the real Star TUI against the local team stub and save frames.

The binary, local store and TUI are real. Only the account API is the stub in
serve_stub.py, because the live test account has no teams. Account calls are
pointed at it with DECA_AGENT_API_BASE_URL.

Usage: drive_stub.py <star> <project-dir> <home> <out-dir>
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


def open_filtered(rec, query, expected, out, path):
    rec.type_text(query, delay=0.04)
    rec.wait_for(expected, timeout=10)
    rec.hold(0.5)
    rec.send("\r")
    deadline = time.time() + 25
    while time.time() < deadline:
        rec.pump(0.05)
        text = frame_text(rec)
        if expected in text and "Alpha" in text and "Ready for instructions" in text:
            break
    rec.hold(1.0)
    write_frame(rec, os.path.join(out, path))


def main():
    if len(sys.argv) != 5:
        raise SystemExit(__doc__)
    star, project, home, out = sys.argv[1:5]
    os.makedirs(out, exist_ok=True)

    env = tui_env(home)
    env["DECA_SESSION_ID"] = "stub-session"
    env["DECA_API_KEY"] = "stub-key"
    env["DECA_AGENT_API_BASE_URL"] = "http://127.0.0.1:8877"

    rec = Recorder([star], env, project, os.path.join(home, "stub.cast"), 150, 46)
    try:
        if _wait_or_none(rec, "Would you like to initialize", 20):
            rec.send("\x1b")
        rec.wait_for("Ready", timeout=40)
        rec.hold(1.0)

        rec.send("\x13")
        wait_both(rec, ["[this device]", "[cloud] Cloud from stub", "[team Alpha]"], timeout=30)
        rec.hold(1.0)
        write_frame(rec, os.path.join(out, "stub-01-merged-list.txt"))

        # Open a public team cloud thread: it should read/write for a member.
        rec.type_text("Team cloud plan", delay=0.04)
        rec.wait_for("[team Alpha] Team cloud plan", timeout=10)
        rec.hold(0.5)
        rec.send("\r")
        deadline = time.time() + 25
        while time.time() < deadline:
            rec.pump(0.05)
            text = frame_text(rec)
            if "Team cloud plan" in text and "Alpha" in text and "Ready for instructions" in text:
                break
        rec.hold(1.0)
        write_frame(rec, os.path.join(out, "stub-02-team-cloud-open.txt"))

        # Open a public team local thread: the same viewer, server reports
        # read-only access for this member.
        rec.send("\x13")
        wait_both(rec, ["[team Alpha]"], timeout=20)
        rec.type_text("Team local run", delay=0.04)
        rec.wait_for("[team Alpha] Team local run", timeout=10)
        rec.hold(0.5)
        rec.send("\r")
        deadline = time.time() + 25
        while time.time() < deadline:
            rec.pump(0.05)
            text = frame_text(rec)
            if "Team local run" in text and "Alpha" in text and "Ready for instructions" in text:
                break
        rec.hold(1.0)
        write_frame(rec, os.path.join(out, "stub-03-team-local-open.txt"))
    finally:
        rec.close()


if __name__ == "__main__":
    main()
