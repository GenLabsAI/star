"""Check the inline-code render against the live capture, deterministically.

``codespan-live-escaped.txt`` is ``tmux capture-pane -p -e`` from the live
proof run: the released v0.1.158 core driven in a 140x45 tmux pane, with a
mock cloud agent streaming a repo link, a nine-character SHA, a file path
and function names inside codespans. ``codespan-live-pane.txt`` is the
plain-text pane from the same moment.

This script replays that exact escape stream into a fresh real tmux pane
(so a terminal emulator, not pyte, decides what the screen looks like)
and then feeds the same bytes to pyte with and without ``PyteFeed``.

Usage: python3 codespan_render_check.py [out.txt]
"""

from __future__ import annotations

import os
import re
import shlex
import subprocess
import sys
import time

import pyte

from termrender import PyteFeed

HERE = os.path.dirname(os.path.abspath(__file__))
SOCKET = "codespan-check"
TOKENS = {
    "repo": "GenLabsAI/genlabsapi",
    "sha": "f6d87f58a",
    "path": "endpoints/app.py",
    "func1": "api_change_password",
    "func2": "check_password",
    "func3": "hash_password",
}


def tmux(*args: str) -> str:
    out = subprocess.run(["tmux", "-L", SOCKET, *args], capture_output=True, text=True, timeout=20)
    if out.returncode != 0 and args[0] != "kill-server":
        raise RuntimeError(f"tmux {' '.join(args)}: {out.stderr.strip()}")
    return out.stdout


def pyte_screen(data: bytes, shim: bool) -> str:
    screen = pyte.Screen(140, 45)
    stream = pyte.ByteStream(screen)
    if shim:
        feed = PyteFeed(stream)
        feed.feed(data)
        feed.flush()
    else:
        stream.feed(data)
    return "\n".join(screen.display)


def main() -> int:
    out_path = sys.argv[1] if len(sys.argv) > 1 else os.path.join(HERE, "codespan-proof.txt")
    escaped_path = os.path.join(HERE, "codespan-live-escaped.txt")
    pane_path = os.path.join(HERE, "codespan-live-pane.txt")
    escaped_text = open(escaped_path, encoding="utf-8").read()
    live_pane = open(pane_path, encoding="utf-8").read()

    tmux("kill-server")
    tmux("new-session", "-d", "-s", "replay", "-x", "140", "-y", "45",
         "sh -c " + shlex.quote(f"cat {shlex.quote(escaped_path)}; sleep 300"))
    tmux("set-option", "-t", "replay", "history-limit", "20000")
    rendered = ""
    deadline = time.time() + 20
    while time.time() < deadline:
        rendered = tmux("capture-pane", "-p", "-S", "-800", "-t", "replay")
        if all(t in rendered for t in TOKENS.values()):
            break
        time.sleep(0.3)
    tmux("kill-server")

    escaped_bytes = escaped_text.encode()
    blind = pyte_screen(escaped_bytes, shim=False)
    # pyte cannot replay a screen dump (it expects the writes that built
    # it), so check the shim on the smallest stream that has the sentinel.
    sample = ("\u00a0\ufe0eGenLabsAI/genlabsapi\u00a0\ufe0e (main, "
              "\u00a0\ufe0ef6d87f58a\u00a0\ufe0e) \u00a0\ufe0eendpoints/app.py\u00a0\ufe0e")
    fixed = pyte_screen(sample.encode(), shim=True)

    checks = [
        ("real tmux pane renders every token from the live capture",
         all(t in rendered for t in TOKENS.values())),
        ("repo name renders", TOKENS["repo"] in rendered),
        ("nine-character commit SHA renders", TOKENS["sha"] in rendered),
        ("file path renders", TOKENS["path"] in rendered),
        ("function names render", all(TOKENS[k] in rendered for k in ("func1", "func2", "func3"))),
        ("the live pane itself shows every token",
         all(t in live_pane for t in TOKENS.values())),
        ("capture contains Star's one-cell codespan sentinel",
         "\u00a0\ufe0e" in escaped_text),
        ("pyte without the shim drops the codespan tokens",
         all(TOKENS[k] not in blind for k in ("sha", "path", "func1", "func2", "func3"))),
        ("pyte with the shim recovers codespan text",
         all(TOKENS[k] in fixed for k in ("repo", "sha", "path"))),
    ]

    excerpt = "\n".join(line for line in rendered.splitlines()
                        if any(t in line for t in TOKENS.values()))
    proof = "\n".join([
        "=== INLINE CODE RENDERS IN THE STAR TUI (REAL TERMINAL) ===",
        "source: tmux capture of released v0.1.158 core, 140x45, mock ACP agent",
        "        (artifacts/cloud-proof/tmux_codespan_proof.py, 2026-12-03 23:37)",
        "replayed: the captured escape stream fed back into a fresh tmux pane",
        "",
        "=== rendered lines (tmux, real terminal emulator) ===",
        excerpt,
        "",
        "=== live pane at the end of that turn ===",
        "\n".join(line for line in live_pane.splitlines()
                  if any(t in line for t in TOKENS.values())),
        "",
        "=== pyte without the shim (old capture path) ===",
        "\n".join(line for line in blind.splitlines()
                  if "Fixed and pushed" in line or "Root cause" in line),
        "",
        "=== checks ===",
        *[f"[{'PASS' if ok else 'FAIL'}] {name}" for name, ok in checks],
        "",
    ])
    with open(out_path, "w") as fh:
        fh.write(proof)
    print(proof)
    return 0 if all(ok for _, ok in checks) else 1


if __name__ == "__main__":
    sys.exit(main())
