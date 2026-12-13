#!/usr/bin/env python3
"""Run one mouse/keyboard copy case per fresh Star session and report what
Star wrote to the clipboard for that case.

Each case boots the real binary in a pty (see record.py), asks the scripted
model for a fixed reply, performs exactly one copy gesture, and prints the
OSC 52 writes Star emitted plus a screen snapshot of the rows it dragged
over.

Usage: matrix.py <case|all> <out-dir>
"""

import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import record  # noqa: E402

CASES = {}


def case(name):
    def wrap(fn):
        CASES[name] = fn
        return fn

    return wrap


def at(session, *needles):
    for needle in needles:
        pos = session.find(needle)
        if pos is not None:
            return pos
    print(session.text())
    raise RuntimeError(f"not on screen: {needles!r}")


def rows_for(session, start, end):
    """Return the visible lines between two screen rows, for the record."""
    lines = session.screen.display
    lo, hi = sorted((start, end))
    return [
        f"{y:2d}|{lines[y].rstrip()}" for y in range(lo, min(hi + 1, len(lines)))
    ]


@case("forward-one-line")
def forward_one_line(s, out):
    x, y = at(s, "Here is the whole answer")
    s.drag(x, y, x + 40, y)
    return (y, y)


@case("backward-one-line")
def backward_one_line(s, out):
    x, y = at(s, "go test ./internal/ui/common")
    s.drag(x + 40, y, x, y)
    return (y, y)


@case("across-two-items")
def across_two_items(s, out):
    x, y = at(s, "Here is the whole answer")
    _, y2 = at(s, "Mock via Mock in")
    s.drag(x, y, x + 20, y2)
    return (y, y2)


@case("blank-rows-only")
def blank_rows_only(s, out):
    _, y = at(s, "across more", "across more than one row")
    s.drag(4, y + 2, 4, y + 4)
    return (y + 2, y + 4)


@case("reply-to-empty-chat")
def reply_to_empty_chat(s, out):
    x, y = at(s, "The paragraph after")
    s.drag(x, y, x + 20, 30)
    return (y, 30)


@case("user-to-reply")
def user_to_reply(s, out):
    x, y = at(s, "give me something")
    _, y2 = at(s, "Here is the whole answer")
    s.drag(x, y, x + 20, y2 + 1)
    return (y, y2 + 1)


@case("double-click-word")
def double_click_word(s, out):
    x, y = at(s, "paragraph after")
    s.send(f"\x1b[<0;{x + 1};{y + 1}M")
    s.send(f"\x1b[<0;{x + 1};{y + 1}m")
    s.pump(0.08)
    s.send(f"\x1b[<0;{x + 1};{y + 1}M")
    s.send(f"\x1b[<0;{x + 1};{y + 1}m")
    s.pump(0.4)
    return (y, y)


@case("triple-click-line")
def triple_click_line(s, out):
    x, y = at(s, "go test ./internal/ui/common")
    for _ in range(3):
        s.send(f"\x1b[<0;{x + 1};{y + 1}M")
        s.send(f"\x1b[<0;{x + 1};{y + 1}m")
        s.pump(0.08)
    s.pump(0.4)
    return (y, y)


@case("drag-then-c")
def drag_then_c(s, out):
    x, y = at(s, "Here is the whole answer")
    s.drag(x, y, x + 25, y)
    s.pump(0.2)
    s.send("c")
    s.pump(1.0)
    return (y, y)


@case("blank-inside-item")
def blank_inside_item(s, out):
    x, y = at(s, "Here is the whole answer")
    s.drag(2, y + 1, 2, y + 3)
    return (y + 1, y + 3)


@case("release-over-editor")
def release_over_editor(s, out):
    x, y = at(s, "Here is the whole answer")
    s.drag(x, y, x + 20, record.ROWS - 4)
    return (y, record.ROWS - 4)


@case("release-over-sidebar")
def release_over_sidebar(s, out):
    x, y = at(s, "Here is the whole answer")
    s.drag(x, y, record.COLS - 4, y + 3)
    return (y, y + 3)


@case("drag-up-from-empty")
def drag_up_from_empty(s, out):
    x, y = at(s, "Here is the whole answer")
    empty = 24
    s.drag(6, empty, x, y)
    return (empty, y)


@case("answer-down-to-empty")
def answer_down_to_empty(s, out):
    x, y = at(s, "Here is the whole answer")
    s.drag(x, y, x + 20, 24)
    return (y, 24)


@case("c-with-no-selection")
def c_with_no_selection(s, out):
    s.send("c")
    s.pump(1.0)
    return (0, 0)


@case("c-immediately-after-drag")
def c_immediately_after_drag(s, out):
    x, y = at(s, "Here is the whole answer")
    s.drag(x, y, x + 25, y, steps=2)
    s.send("c")
    s.pump(1.2)
    return (y, y)


def run(name, workspace, home, root):
    out = os.path.join(root, "matrix")
    os.makedirs(out, exist_ok=True)
    s = record.Session(workspace, home)
    result = {"case": name}
    try:
        record.boot(workspace, home, session=s)
        record.ask(s)
        s.stable(0.8)
        s.shot(out, name)
        rows = CASES[name](s, out)
        s.stable(1.2)
        s.shot(out, name + "-after")
        result["rows"] = rows_for(s, *rows)
    finally:
        with open(os.path.join(out, name + ".bin"), "wb") as f:
            f.write(s.raw)
        result["osc52"] = record.osc52(s.raw)
        os.kill(s.pid, 9)
    return result


def main():
    name = sys.argv[1]
    root = sys.argv[2]
    workspace = os.path.join(root, "workspace")
    home = os.path.join(root, "home")
    names = list(CASES) if name == "all" else [name]
    all_results = []
    for n in names:
        res = run(n, workspace, home, root)
        all_results.append(res)
        writes = [w for w in res["osc52"] if "text" in w]
        if not writes:
            verdict = "NO COPY (0 OSC 52 writes)"
        elif all(w["text"].strip() == "" for w in writes):
            verdict = f"EMPTY COPY ({len(writes)} write(s), payload {len(writes[0]['text'])} chars)"
        else:
            verdict = f"copied {len(writes[0]['text'])} chars"
        print(f"== {n}: {verdict}")
        for line in res["rows"]:
            print("   " + line)
        for w in writes:
            text = w["text"]
            print("   copy text: " + repr(text[:200]))
    with open(os.path.join(root, "matrix", "results.json"), "w") as f:
        json.dump(all_results, f, indent=2)


if __name__ == "__main__":
    main()
