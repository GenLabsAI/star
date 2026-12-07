#!/usr/bin/env python3
"""Drive the real Star TUI through a palette Bring Back and record it.

This is the same pty recorder as `artifacts/handoff-proof/tui/record_tui.py`
(real `star-core` process, real keystrokes, raw pty bytes), with two runs
aimed at the Bring Back bug the click-through found:

  return  publish through the palette, run one real cloud turn that edits
          the tree, then Bring Back through the palette and show the tree
          actually restored on the laptop.
  gone    the same two steps, then delete the cloud session behind the
          user's back (an orb reaped / a session that expired) and show
          that Bring Back names the failure instead of hanging.

Both runs use `deca-2.6-mini` only, a real Deca runner and the real handoff
git branches on GenLabsAI/star. Environment comes from the exported shell;
no secret is written into the repo or the recording.

Usage:
  python3 artifacts/handoff-proof/bringback/record_bringback.py \
    --binary bin/star-core --workdir tui-laptop --run return \
    --out artifacts/handoff-proof/bringback/return
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, "..", "tui"))

import record_tui as base  # noqa: E402

VALID_RUNS = ("return", "gone")

# One command on the cloud machine: it changes the tree the session holds and
# reports the dirty state, without committing or pushing anything. The path is
# spelled out because the cloud agent's shell does not start in the checkout
# (a bare `cd star` resolved nowhere and the edit never landed).
CLOUD_CHECKOUT = "/tmp/agent-workspace/star"
CLOUD_PROMPT = (
    "The session's checkout on this machine is " + CLOUD_CHECKOUT + ". "
    "Run exactly this one shell command: cd " + CLOUD_CHECKOUT + " && "
    "printf '\\ncloud edit: this line was written on the cloud machine.\\n' "
    ">> NOTES.md && printf 'written on the cloud machine\\n' > cloud-note.txt && "
    "git status --porcelain=v1 --untracked-files=all | head -6 . "
    "Then reply exactly DONE. Do not commit, do not push, do not change anything else."
)

API_BASE = os.environ.get("DECA_AGENT_API_BASE_URL", "https://api.genlabs.dev")


def idle(rec: base.Recorder) -> bool:
    """True when the input row is idle.

    The placeholder changes with session state (`> Ready?`, `> Ready!`,
    `> Ready for instructions`), so match the prefix on its own line instead
    of one wording. A running turn replaces it with `> Working...`.
    """
    return any(
        ln.strip().startswith("> Ready") for ln in rec.screen.display
    )


def publish(rec: base.Recorder, label: str) -> bool:
    base.open_palette(rec)
    base.choose(rec, "handoff", label)
    ok = rec.wait_for("Working tree published", 240) is not None
    rec.frame(
        label + "-published" if ok else label + "-publish-timeout",
        "Hand Off to Cloud selected from the palette",
    )
    if ok:
        # Wait out the toast so the CLOUD badge is the product's own state.
        rec.drain(6)
        rec.frame(label + "-cloud-badge", "CLOUD badge after the publish toast")
    return ok


def cloud_turn(rec: base.Recorder, label: str) -> bool:
    """Run one cloud turn that edits the tree and prove the edit happened.

    The prompt itself contains the words the model is asked to answer with, so
    completion is judged by the cloud agent's own `git status` output (the
    dirty NOTES.md and the untracked cloud-note.txt), never by the prompt text.
    """
    rec.type_text(CLOUD_PROMPT)
    rec.send("\r", 1.5)
    rec.frame(label + "-prompt-sent", "the cloud turn starts")
    worked = False
    for i in range(1, 46):
        rec.drain(10)
        view = rec.view()
        # A collapsed tool row hides the `git status` output, so the proof the
        # edit landed is the product's own end-of-turn note, which only exists
        # when the cloud checkout is dirty and the turn ended cleanly. It never
        # appears in the prompt itself.
        if not worked and (
            "Cloud work is ready on the cloud machine" in view
            or (" M NOTES.md" in view and "cloud-note.txt" in view)
        ):
            worked = True
            rec.frame(
                label + "-cloud-done",
                "the cloud machine edited the tree and reported the dirty state",
            )
        if "initialize failed" in view or "Cloud ACP" in view and "failed" in view:
            rec.frame(label + "-turn-error", "the cloud turn failed before any work")
            return False
        if idle(rec):
            name = "-turn-ended" if worked else "-turn-ended-without-work"
            rec.frame(
                label + name,
                "the turn ended" + (" with the cloud edit on screen" if worked else " without the cloud edit"),
            )
            return worked
        if i in (2, 6, 12):
            rec.frame(
                label + f"-cloud-turn-{i:02d}",
                "a cold orb boots, clones and applies the handoff before it answers",
            )
    rec.frame(label + "-turn-timeout", "the cloud turn did not end in time")
    return False


def session_runtime(workdir: str) -> dict:
    """Read where Star says this session runs, straight from its database."""
    db = os.path.join(workdir, ".crush", "crush.db")
    for _ in range(30):
        if os.path.exists(db):
            break
        time.sleep(0.5)
    conn = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
    try:
        row = conn.execute(
            "SELECT session_id, where_, cloud_session_id, handoff_id, state FROM session_runtime"
        ).fetchall()
    finally:
        conn.close()
    if not row:
        return {}
    session_id, where, cloud_session_id, handoff_id, state = row[-1]
    return {
        "session_id": session_id,
        "where": where,
        "cloud_session_id": cloud_session_id,
        "handoff_id": handoff_id,
        "state": state,
    }


def delete_cloud_session(cloud_session_id: str) -> tuple[bool, str]:
    """Delete the cloud session the way an orb being reaped would remove it."""
    req = urllib.request.Request(
        f"{API_BASE}/deca/v1/terminal/session/{cloud_session_id}",
        method="DELETE",
        headers={
            "Authorization": "Bearer " + os.environ.get("DECA_API_KEY", ""),
            "Cookie": "sessionid=" + os.environ.get("DECA_SESSION_ID", ""),
            "User-Agent": "star-handoff-proof",
        },
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            return resp.status < 300, f"HTTP {resp.status}"
    except urllib.error.HTTPError as err:
        return err.code < 300, f"HTTP {err.code}: {err.read()[:200]!r}"
    except Exception as err:  # noqa: BLE001 - a proof must record the failure
        return False, repr(err)


def bring_back(rec: base.Recorder, label: str, timeout: float) -> tuple[str, str]:
    """Click Bring Back and wait for one of the three honest endings."""
    base.open_palette(rec)
    base.choose(rec, "bring back", label)
    deadline = time.time() + timeout
    saw_bringing = False
    while time.time() < deadline:
        rec.drain(0.5)
        view = rec.view()
        if "Bringing this session's working tree back" in view and not saw_bringing:
            saw_bringing = True
            rec.frame(label + "-bringing", "the accepted bring-back, before any result")
        for needle, kind in (
            ("Working tree brought back", "success"),
            ("could not attach to the cloud session", "gone"),
            ("Bring Back timed out", "timeout"),
            ("published no return snapshot", "nosnapshot"),
            ("Bring Back canceled", "canceled"),
            ("ERROR", "error"),
        ):
            if needle in view:
                rec.frame(label + "-" + kind, "the bring-back ended with: " + needle)
                return kind, view
    rec.frame(label + "-never-ended", "no result inside the wait; this is the old hang")
    return "hang", rec.view()


def palette_sizes(rec: base.Recorder) -> None:
    """The two short terminals from the same click-through."""
    for cols, rows, tag in ((100, 24, "100x24"), (80, 20, "80x20")):
        rec.setsize(cols, rows)
        rec.drain(1.5)
        rec.frame("short-" + tag, tag + " with the chat restored")
        base.open_palette(rec)
        rec.frame("short-palette-" + tag, "the palette over a " + tag + " screen")
        rec.send("\x1b", 0.6)
    rec.setsize(140, 45)
    rec.drain(1.2)


def run_return(rec: base.Recorder) -> None:
    rec.drain(8)
    rec.frame("startup", "a local session with a dirty laptop tree")
    if not publish(rec, "handoff"):
        return
    if not cloud_turn(rec, "turn"):
        return
    rec.frame("before-bring-back", "the tree and the cloud session are both live")

    kind, _ = bring_back(rec, "bring-back", 300)
    rec.drain(6)
    rec.frame("after-bring-back", "the laptop after Bring Back returned " + kind)
    if kind == "success":
        palette_sizes(rec)
    rec.send("\x03", 0.8)
    rec.send("\x03", 1.0)
    rec.drain(1)


def run_gone(rec: base.Recorder) -> None:
    rec.drain(8)
    rec.frame("startup", "a local session with a dirty laptop tree")
    if not publish(rec, "handoff"):
        return
    if not cloud_turn(rec, "turn"):
        return

    rt = session_runtime(rec.workdir)
    with open(os.path.join(rec.out_dir, "session-runtime.json"), "w") as fh:
        json.dump(rt, fh, indent=2)
    cloud_session = rt.get("cloud_session_id", "")
    rec.frame(
        "session-runtime",
        "session_runtime records the cloud session that holds the handoff",
    )
    if not cloud_session:
        rec.frame("no-cloud-session", "session_runtime has no cloud session id to delete")
        return
    ok, detail = delete_cloud_session(cloud_session)
    with open(os.path.join(rec.out_dir, "delete-cloud-session.txt"), "w") as fh:
        fh.write(f"cloud session: {cloud_session}\nresult: {ok} {detail}\n")
    rec.drain(1)
    rec.frame("cloud-session-deleted", f"the cloud session was deleted ({detail})")

    kind, _ = bring_back(rec, "bring-back-gone", 120)
    rec.drain(6)
    rec.frame("after-bring-back", "Bring Back after the session was gone: " + kind)
    rec.send("\x03", 0.8)
    rec.send("\x03", 1.0)
    rec.drain(1)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--binary", default="bin/star-core")
    ap.add_argument("--workdir", required=True)
    ap.add_argument("--home", default="")
    ap.add_argument("--out", required=True)
    ap.add_argument("--run", default="return", choices=VALID_RUNS)
    ap.add_argument("--width", type=int, default=140)
    ap.add_argument("--height", type=int, default=45)
    args = ap.parse_args()

    for var in ("DECA_API_KEY", "DECA_SESSION_ID", "GITHUB_TOKEN"):
        if not os.environ.get(var):
            print(f"{var} is not set", file=sys.stderr)
            return 2

    home = args.home or os.path.join(args.out, "home")
    if os.path.isdir(home):
        shutil.rmtree(home)
    os.makedirs(home, exist_ok=True)

    rec = base.Recorder(
        args.binary, args.workdir, home, args.out, args.width, args.height, args.run
    )
    rec.prepare()
    rec.spawn()
    try:
        {"return": run_return, "gone": run_gone}[rec.run](rec)
    finally:
        rec.close()
        rec.write_outputs()
        shutil.rmtree(home, ignore_errors=True)

    # The laptop's own git, not the screen: what the user would see next.
    status = subprocess.run(
        ["git", "status", "--porcelain=v1", "--untracked-files=all"],
        cwd=args.workdir, capture_output=True, text=True,
    ).stdout
    diffstat = subprocess.run(
        ["git", "diff", "--stat"], cwd=args.workdir, capture_output=True, text=True
    ).stdout
    returns = subprocess.run(
        ["git", "ls-remote", "--heads", "origin", "refs/heads/star/return/*"],
        cwd=args.workdir, capture_output=True, text=True,
    ).stdout
    with open(os.path.join(rec.out_dir, "laptop-tree.txt"), "w") as fh:
        fh.write("== git status --porcelain=v1 --untracked-files=all ==\n")
        fh.write(status)
        fh.write("\n== git diff --stat ==\n")
        fh.write(diffstat)
        fh.write("\n== refs/heads/star/return/* on origin ==\n")
        fh.write(returns)
    print(f"{rec.run}: {rec.frame_no} frames, {len(rec.raw)} bytes, {rec.now():.1f}s")
    print(os.path.join(rec.out_dir, "capture.cast"))
    return 0


if __name__ == "__main__":
    sys.exit(main())
