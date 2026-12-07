#!/usr/bin/env python3
"""Drive one full handoff trip through the real Star TUI on the merged stack.

This is the same pty recorder as `artifacts/handoff-proof/tui/record_tui.py`
and `artifacts/handoff-proof/bringback/record_bringback.py`: the real
`star-core` process, real key bytes, raw pty output. The run is:

  laptop tree -> Hand Off to Cloud -> a real deca-2.6-mini cloud turn that
  edits the tree -> Bring Back to Laptop

It also captures the laptop's git state before and after the trip (porcelain
plus the git object id and sha256 of every dirty path) and hands it to
`compare_return_bundle.py`, which compares those hashes with the return
bundle the cloud machine published. That comparison is the proof, not the
screen text.

Auth note: this project stores `DECA_API_KEY` (a Bearer key the cloud session
route accepts) and `GITHUB_TOKEN`; it has no `DECA_SESSION_ID` web cookie.
The earlier driver refused to run without the cookie, so the check here
accepts either credential. The model, the runner and the git branches are
real either way.

Usage:
  python3 artifacts/handoff-proof/stack-runtime/record_stack_runtime.py \
    --binary /tmp/verify-stack/bin/star-core \
    --workdir /tmp/tui-laptop \
    --out artifacts/handoff-proof/stack-runtime/run2

  # Re-run only the hash comparison against a finished run:
  python3 .../record_stack_runtime.py --workdir /tmp/tui-laptop \
    --out artifacts/handoff-proof/stack-runtime/run2 --compare-only
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, "..", "tui"))
sys.path.insert(0, HERE)

import compare_return_bundle as compare_mod  # noqa: E402
import record_tui as base  # noqa: E402

CLOUD_CHECKOUT = "/tmp/agent-workspace/star"
CLOUD_PROMPT = (
    "The session's checkout on this machine is " + CLOUD_CHECKOUT + ". "
    "Run exactly this one shell command: cd " + CLOUD_CHECKOUT + " && "
    "printf '\\ncloud edit: this line was written on the cloud machine for the "
    "stack runtime proof.\\n' >> NOTES.md && "
    "printf 'written on the cloud machine for the stack runtime proof\\n' > "
    "cloud-note.txt && "
    "git status --porcelain=v1 --untracked-files=all | head -8 . "
    "Then reply exactly DONE. Do not commit, do not push, do not change "
    "anything else."
)

HANDOFF_RE = re.compile(r"handoff (ho_[0-9a-f]+)")


def idle(rec: base.Recorder) -> bool:
    return any(ln.strip().startswith("> Ready") for ln in rec.screen.display)


def publish(rec: base.Recorder, label: str) -> str:
    """Hand Off to Cloud; return the outbound handoff id or ''."""
    base.open_palette(rec)
    base.choose(rec, "handoff", label)
    ok = rec.wait_for("Working tree published", 240) is not None
    rec.frame(
        label + "-published" if ok else label + "-publish-timeout",
        "Hand Off to Cloud selected from the palette",
    )
    if not ok:
        return ""
    match = HANDOFF_RE.search(rec.view())
    rec.drain(6)
    rec.frame(label + "-cloud-badge", "CLOUD badge after the publish toast")
    return match.group(1) if match else ""


def cloud_turn(rec: base.Recorder, label: str) -> bool:
    """Run one real cloud turn that edits the tree and prove it landed."""
    rec.type_text(CLOUD_PROMPT)
    rec.send("\r", 1.5)
    rec.frame(label + "-prompt-sent", "the cloud turn starts")
    worked = False
    for i in range(1, 46):
        rec.drain(10)
        view = rec.view()
        if not worked and (
            "Cloud work is ready on the cloud machine" in view
            or (" M NOTES.md" in view and "cloud-note.txt" in view)
        ):
            worked = True
            rec.frame(
                label + "-cloud-done",
                "the cloud machine edited the tree and reported the dirty state",
            )
        if idle(rec):
            rec.frame(
                label + ("-turn-ended" if worked else "-turn-ended-without-work"),
                "the turn ended"
                + (" with the cloud edit on screen" if worked else " without the cloud edit"),
            )
            return worked
        if i in (2, 6, 12):
            rec.frame(
                label + f"-cloud-turn-{i:02d}",
                "a cold orb boots, clones and applies the handoff before it answers",
            )
    rec.frame(label + "-turn-timeout", "the cloud turn did not end in time")
    return False


def bring_back(rec: base.Recorder, label: str, timeout: float) -> str:
    base.open_palette(rec)
    base.choose(rec, "bring back", label)
    deadline = time.time() + timeout
    while time.time() < deadline:
        rec.drain(0.5)
        view = rec.view()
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
                return kind
    rec.frame(label + "-never-ended", "no result inside the wait")
    return "hang"


def run_stack(rec: base.Recorder) -> None:
    rec.drain(8)
    rec.frame("startup", "a local session with a dirty laptop tree")
    handoff_id = publish(rec, "handoff")
    rec.handoff_id = handoff_id
    if not handoff_id:
        return
    if not cloud_turn(rec, "turn"):
        return
    rec.frame("before-bring-back", "the tree and the cloud session are both live")
    kind = bring_back(rec, "bring-back", 300)
    rec.drain(6)
    rec.frame("after-bring-back", "the laptop after Bring Back returned " + kind)
    rec.send("\x03", 0.8)
    rec.send("\x03", 1.0)
    rec.drain(1)


def run_comparison(workdir: str, out_dir: str, handoff_id: str) -> bool:
    before_path = os.path.join(out_dir, "laptop-before.json")
    if not os.path.isfile(before_path):
        print("no laptop-before.json in " + out_dir, file=sys.stderr)
        return False
    before = json.load(open(before_path))
    return compare_mod.compare(workdir, out_dir, handoff_id, before)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--binary", default="bin/star-core")
    ap.add_argument("--workdir", required=True)
    ap.add_argument("--home", default="")
    ap.add_argument("--out", required=True)
    ap.add_argument("--width", type=int, default=140)
    ap.add_argument("--height", type=int, default=45)
    ap.add_argument("--compare-only", action="store_true")
    args = ap.parse_args()

    if args.compare_only:
        meta = json.load(open(os.path.join(args.out, "meta.json")))
        ok = run_comparison(args.workdir, args.out, meta.get("handoff_id", ""))
        print("hash comparison: " + ("PASS" if ok else "FAIL"))
        return 0 if ok else 1

    if not os.environ.get("DECA_API_KEY") and not os.environ.get("DECA_SESSION_ID"):
        print("Neither DECA_API_KEY nor DECA_SESSION_ID is set", file=sys.stderr)
        return 2
    if not os.environ.get("GITHUB_TOKEN") and not os.environ.get("DECA_GIT_TOKEN"):
        print("Neither GITHUB_TOKEN nor DECA_GIT_TOKEN is set", file=sys.stderr)
        return 2

    home = args.home or os.path.join(args.out, "home")
    if os.path.isdir(home):
        shutil.rmtree(home)
    os.makedirs(home, exist_ok=True)

    before = compare_mod.tree_state(args.workdir)
    os.makedirs(args.out, exist_ok=True)
    compare_mod.write_state(os.path.join(args.out, "laptop-before.txt"), before)
    with open(os.path.join(args.out, "laptop-before.json"), "w") as fh:
        json.dump(before, fh, indent=2)
    with open(os.path.join(args.out, "return-refs-before.txt"), "w") as fh:
        fh.write("\n".join(sorted(compare_mod.return_refs(args.workdir))) + "\n")

    rec = base.Recorder(
        args.binary, args.workdir, home, args.out, args.width, args.height, "stack"
    )
    rec.prepare()
    rec.spawn()
    try:
        run_stack(rec)
    finally:
        rec.close()
        rec.write_outputs()
        shutil.rmtree(home, ignore_errors=True)

    after = compare_mod.tree_state(args.workdir)
    compare_mod.write_state(os.path.join(args.out, "laptop-after.txt"), after)
    with open(os.path.join(args.out, "laptop-after.json"), "w") as fh:
        json.dump(after, fh, indent=2)

    handoff_id = getattr(rec, "handoff_id", "")
    meta_path = os.path.join(args.out, "meta.json")
    meta = json.load(open(meta_path))
    meta["handoff_id"] = handoff_id
    with open(meta_path, "w") as fh:
        json.dump(meta, fh, indent=2)

    ok = run_comparison(args.workdir, args.out, handoff_id)
    print(f"stack: {rec.frame_no} frames, {len(rec.raw)} bytes, {rec.now():.1f}s")
    print("hash comparison: " + ("PASS" if ok else "FAIL"))
    print(os.path.join(args.out, "capture.cast"))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
