#!/usr/bin/env python3
"""Drive /review and /security-review through the real Star TUI and record it.

The binary is the real Go core built from this branch, the pty is real, the
keys are real bytes, and the model is `deca-2.6-mini` on the endpoint the
repository's own `internal/cloud/baseurl.go` names. The run:

  1. /review on a clean tree                -> the no-changes unhappy path
  2. seed four genuine defects              -> unchecked error, off-by-one,
                                               logged secret, missing lock
  3. /review                                -> REVIEWING badge, then findings
  4. t on a finding                         -> hand-back as an agent task
  5. /review again                          -> resolved / new / remaining diff
  6. Enter on a finding                     -> jump to file:line in $EDITOR
  7. /security-review                       -> injection/traversal/secret prompt
  8. /review on a >200 KB diff              -> the too-large unhappy path

Usage:
  DECA_API_KEY=... python3 artifacts/review-proof/deca/record_review.py \
      --binary bin/star-core --workdir bin/proof-work --out artifacts/review-proof/deca/run1

The worktree must be a clean git repository at the start; the script seeds
the defects itself (see seed/seed_scratch.py).
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
sys.path.insert(0, os.path.join(HERE, "seed"))

import record_tui as base  # noqa: E402


def idle(rec) -> bool:
    """A running turn owns the status row with "esc cancel".

    The old "Ready" check missed the end of a turn whose last line stayed
    in the transcript; the cancel hint disappears exactly when the turn
    does, whatever the transcript says.
    """
    return not any("esc cancel" in ln for ln in rec.screen.display)


def wait_dialog(rec, title: str, timeout: float = 240.0) -> bool:
    """Wait for one of the review dialogs to be on screen.

    The title alone is not enough: the toast after the run can overlay a
    line. The help row ("hand to agent") only exists inside the dialog.
    """
    deadline = time.time() + timeout
    while time.time() < deadline:
        if not rec.drain(0.3):
            return False
        view = rec.view()
        if title in view and "hand to agent" in view:
            return True
    return False


def enter_command(rec, query: str, label: str) -> bool:
    """Run a palette command the way a user does.

    A leading `/` is the palette's shortcut, so it never reaches the
    composer empty-handed: typing `/review` opens the palette with "review"
    already in its filter. Driving ctrl+p + the same text is that gesture
    from any focus, and it is what the cast shows.
    """
    rec.send("\x1b", 0.4)
    rec.send("\x15", 0.2)  # ctrl+u: no stray keys left from earlier steps
    rec.drain(0.3)
    rec.send("\x10", 0.8)  # ctrl+p
    if not rec.wait_for("Commands", 8):
        rec.frame(label + "-palette-missing", "the command palette did not open")
        return False
    rec.type_text(query)
    rec.drain(0.5)
    rec.send("\r", 0.3)
    return True


def run_review_command(rec, query: str, running_label: str, done_label: str,
                       title: str, timeout: float = 240.0, retries: int = 1) -> bool:
    """Run a review command, catch the badge, and stop at the findings.

    A model reply that does not parse is a real outcome and gets its own
    frame; the reviewer already re-asked once, so the driver runs the
    command again rather than losing the rest of the proof to one bad reply.
    """
    for attempt in range(retries + 1):
        if not enter_command(rec, query, done_label):
            return False
        badge = False
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not rec.drain(0.3):
                return False
            view = rec.view()
            if not badge and "REVIEWING" in view:
                badge = True
                rec.frame(running_label, "status bar shows REVIEWING while the model reads the diff")
            if title in view and "hand to agent" in view:
                rec.frame(done_label, "the findings dialog, with severity colour and file:line")
                return True
            for unhappy in ("Nothing to review", "nothing was sent", "refused", "No findings"):
                if unhappy in view:
                    rec.frame(done_label, "the unhappy path: " + unhappy)
                    return True
            if "not valid findings" in view:
                rec.frame(done_label + "-unparseable",
                          "the model replied with prose or bad JSON, so nothing was shown")
                if attempt == retries:
                    return True
                rec.drain(6)
                break
        else:
            rec.frame(done_label + "-timeout", "no review result inside the wait")
            return False
    return False


def palette_shot(rec) -> None:
    rec.send("\x10", 0.8)  # ctrl+p
    rec.frame("palette-open", "Ctrl+P opens the command palette")
    rec.type_text("review")
    rec.drain(0.5)
    rec.frame("palette-review", "the palette lists Review Changes and Security Review")
    rec.send("\x1b", 0.6)
    rec.drain(0.4)


def wait_turn_end(rec, timeout: float = 420.0) -> bool:
    """Wait until the agent's handed-off fix ends and the composer is idle."""
    deadline = time.time() + timeout
    sampled = False
    started = time.time()
    calm = 0
    while time.time() < deadline:
        if not rec.drain(0.5):
            return False
        if not sampled and time.time() - started > 12:
            sampled = True
            rec.frame("handoff-turn", "the main agent working the handed-off finding")
        if idle(rec):
            calm += 1
            # Two quiet samples: the hint can blink while output streams.
            if calm >= 2 and time.time() - started > 3:
                return True
        else:
            calm = 0
    return False


def make_too_large(workdir: str) -> None:
    """Commit a big file, then rewrite it, so the diff alone is over 200 KB."""
    def git(*args):
        subprocess.run(["git", "-C", workdir, *args], check=True,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    git("add", "-A")
    git("commit", "-qm", "agent fix")
    old = "A" * 150_000
    with open(os.path.join(workdir, "big.txt"), "w") as fh:
        fh.write(old + "\n")
    git("add", "big.txt")
    git("commit", "-qm", "add big.txt")
    with open(os.path.join(workdir, "big.txt"), "w") as fh:
        fh.write("B" * 150_000 + "\n")


def run(rec) -> None:
    rec.drain(10)
    rec.frame("startup", "the scratch worktree before any change")

    # 1. Nothing to review.
    enter_command(rec, "review", "no-changes")
    if rec.wait_for("Nothing to review", 30):
        rec.frame("no-changes", "a clean tree is refused with an explanation")
    else:
        rec.frame("no-changes-missing", "the no-changes message did not appear")
    rec.drain(6)  # let the toast expire

    # 2. Seed the four genuine problems.
    import seed_scratch
    seed_scratch.apply(rec.workdir)
    rec.frame("seeded", "four real defects are now uncommitted")

    # 3. The palette knows both commands.
    palette_shot(rec)

    # 4. A real review: badge, then findings.
    if not run_review_command(rec, "review", "review-running", "review-findings", "Code Review"):
        return

    # 5. Hand the first finding to the main agent as a task.
    rec.send("t", 0.8)
    rec.frame("handoff-sent", "t handed the selected finding to the main agent")
    if not wait_turn_end(rec, 240):
        # Do not abandon the rest of the proof: cancel the turn and carry
        # on, recording exactly that.
        rec.frame("handoff-timeout", "the handed-off turn did not end; cancelling it")
        rec.send("\x1b", 1.0)
        rec.drain(3)
        rec.frame("handoff-cancelled", "the turn was cancelled so the rerun can proceed")
    else:
        rec.frame("handoff-done", "the handed-off fix ended and the composer is idle")

    # 6. Re-review: the diff of findings, not a fresh unrelated list.
    if not run_review_command(rec, "review", "rereview-running", "rereview-diff", "Code Review"):
        return

    # 7. Enter jumps to the finding's line in the editor.
    rec.send("\r", 0.8)
    rec.frame("jump-editor", "Enter handed file:line to the editor")
    rec.drain(3.5)
    rec.frame("jump-returned", "the terminal came back from the editor")

    # 8. The security prompt, on the same tree.
    if not run_review_command(rec, "security", "security-running",
                              "security-findings", "Security Review", timeout=360):
        return
    rec.send("\x1b", 0.6)
    rec.drain(0.4)

    # 9. A diff too large to send.
    make_too_large(rec.workdir)
    enter_command(rec, "review", "too-large")
    if rec.wait_for("nothing was sent", 60):
        rec.frame("too-large", "a diff over the limit is refused with the limit named")
    else:
        rec.frame("too-large-missing", "the too-large message did not appear")
    rec.drain(2)

    rec.send("\x03", 0.8)
    rec.send("\x03", 1.0)
    rec.drain(1)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--binary", default="bin/star-core")
    ap.add_argument("--workdir", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--width", type=int, default=140)
    ap.add_argument("--height", type=int, default=45)
    args = ap.parse_args()

    if not os.environ.get("DECA_API_KEY"):
        raise SystemExit("DECA_API_KEY is not set")

    home = os.path.join(args.out, "home")
    if os.path.isdir(home):
        shutil.rmtree(home)
    os.makedirs(home, exist_ok=True)

    # -y: the handed-off fix must be able to edit and test without a human
    # at the keyboard. The badge in the cast says so.
    os.environ.setdefault("REC_ARGS", "-y")
    # Name the stub `vim`: x/editor only adds a position argument for editors
    # it recognises, and the point is to see file *and* line arrive.
    repo_root = os.path.abspath(os.path.join(HERE, "..", "..", ".."))
    proof_bin = os.path.join(repo_root, "bin", "proof-bin")
    os.makedirs(proof_bin, exist_ok=True)
    editor = os.path.join(proof_bin, "vim")
    shutil.copy(os.path.join(HERE, "proof-editor.sh"), editor)
    os.chmod(editor, 0o755)
    os.environ["EDITOR"] = editor

    rec = base.Recorder(args.binary, args.workdir, home, args.out,
                        args.width, args.height, "review")
    rec.prepare()
    rec.spawn()
    try:
        run(rec)
    finally:
        rec.close()
        rec.write_outputs()
        shutil.rmtree(home, ignore_errors=True)
    print(f"review: {rec.frame_no} frames, {len(rec.raw)} bytes, {rec.now():.1f}s")
    print(os.path.join(rec.out_dir, "capture.cast"))
    return 0


if __name__ == "__main__":
    sys.exit(main())
