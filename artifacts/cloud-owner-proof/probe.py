#!/usr/bin/env python3
"""Step through /cloud and a prompt in the real Star TUI, printing each frame.

A probe for the harness: it shows exactly which keystrokes leave the
command palette open, so the real run does not type a prompt into a filter.
"""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from real_run import Session, prepare, enroll, MODEL  # noqa: E402


def main():
    binary = sys.argv[1]
    key = enroll()
    config_dir, data_dir, work_dir = prepare(key)
    s = Session(binary, config_dir, data_dir, work_dir, key)
    for _ in range(90):
        s.drain(1)
        if "Ready for instructions" in s.view():
            break
    print("=== opened ===\n" + s.view())
    s.send("/cloud", 1.0)
    print("=== typed /cloud ===\n" + s.view())
    s.enter(2.0)
    print("=== after enter ===\n" + s.view())
    s.send("\x1b", 1.5)
    print("=== after esc ===\n" + s.view())
    s.send("say hi", 0.6)
    print("=== after typing prompt ===\n" + s.view())
    s.kill()


if __name__ == "__main__":
    main()
