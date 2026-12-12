#!/usr/bin/env python3
"""Reopen Star and open the live cloud turn to see whether it resumes.

Run 42f7f81c finished two steps and then went quiet when its client was
killed. This opens Star again, uses `/cloud work`, opens that turn, and
watches the account while the new client is attached.

  python3 reattach.py <star-core> <out.txt>
"""

from __future__ import annotations

import json
import os
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from real_run import Session, api, enroll, prepare, snapshot  # noqa: E402

THREAD = os.environ.get("PROOF_THREAD", "b094abc7-4a9c-4435-8fd1-b8fbb8bb96e7")


def main():
    binary, out = sys.argv[1], sys.argv[2]
    key = enroll()
    config_dir, data_dir, work_dir = prepare(key)
    lines = []

    def note(line):
        lines.append(line)
        print(line, flush=True)

    snap = snapshot(THREAD)
    note("before reopening: last_sequence=%d run state=%s"
         % (snap["last_sequence"], snap["runs"][0]["state"]))

    s = Session(binary, config_dir, data_dir, work_dir, key)
    for _ in range(90):
        s.drain(1)
        if "Ready for instructions" in s.view():
            break
    s.send("/cloud work", 1.2)
    s.enter(5.0)
    lines.append("\n=== cloud work list ===\n" + s.view())
    s.enter(10.0)
    lines.append("\n=== the live turn, opened again ===\n" + s.view())

    for _ in range(12):
        time.sleep(10)
        snap = snapshot(THREAD)
        note("client attached again: last_sequence=%d events=%d run=%s"
             % (snap["last_sequence"], len(snap["events"]), snap["runs"][0]["state"]))
        if snap["runs"][0]["state"] in ("done", "failed", "stopped"):
            break

    lines.append("\n=== the turn after the wait ===\n" + s.view())
    s.kill()
    with open(out, "w") as fh:
        fh.write("\n".join(lines) + "\n")
    print("wrote", out)


if __name__ == "__main__":
    main()
