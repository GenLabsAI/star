#!/usr/bin/env python3
"""Rebuild the desktop halves of patches/0023-session-search.patch.

The desktop TypeScript in this folder is the source: this script copies it into
the patch (as new files) and copies the shared interfaces into the app's host
bridge, recomputing every hunk header. Run it after editing the .ts or .tsx:

  python3 artifacts/session-search-proof/desktop/apply-to-patch.py
"""

import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(os.path.join(HERE, "..", "..", ".."))
PATCH = os.path.join(REPO, "patches", "0021-session-search.patch")

HOST = "packages/app/src/desktop/host.ts"
TSX = "packages/app/src/features/star-session-search.tsx"
SESSIONS = "packages/desktop/src/features/star-sessions.ts"

SHARED = [
    "StarSessionHit",
    "StarSessionCloud",
    "StarSessionSearchResult",
    "StarSessionTranscriptLine",
    "StarSessionTranscript",
]

HUNK = re.compile(r"^@@ -(\d+),(\d+) \+(\d+),(\d+) @@(.*)$")


def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


def section(lines, path):
    """Return (start, end) of one file's diff block."""
    head = f"diff --git a/{path} b/{path}"
    for start, line in enumerate(lines):
        if line.rstrip("\n") == head:
            for end in range(start + 1, len(lines)):
                if lines[end].startswith("diff --git "):
                    return start, end
            return start, len(lines)
    raise SystemExit(f"patch has no block for {path}")


def body_of(lines, start, end):
    """Return (header lines, body lines) of a diff block."""
    header = []
    for index in range(start, end):
        if lines[index].startswith("@@"):
            return header, lines[index:end]
        header.append(lines[index])
    raise SystemExit("block has no hunk")


def rebuild_new_file(lines, path, text):
    """Replace a new-file block with the current contents of text."""
    start, end = section(lines, path)
    header, _ = body_of(lines, start, end)
    kept = [line for line in header if not line.startswith("@@")]
    body = ["+" + line if line.strip() else "+" for line in text.splitlines()]
    body = [line + "\n" for line in body]
    counts = f"@@ -0,0 +1,{len(body)} @@\n"
    return lines[:start] + kept + [counts] + body + lines[end:]


def interfaces(text):
    """Return the shared interface declarations, comments included."""
    blocks = []
    for name in SHARED:
        match = re.search(rf"^export interface {name} \{{\n.*?^\}}\n", text, re.S | re.M)
        if not match:
            raise SystemExit(f"star-sessions.ts has no interface {name}")
        before = text[: match.start()].rstrip("\n").split("\n")
        comments = []
        while before and (
            before[-1].startswith("/**")
            or before[-1].startswith(" *")
            or before[-1].startswith(" */")
        ):
            comments.insert(0, before.pop())
        blocks.append("\n".join(comments + [match.group(0).rstrip("\n")]))
    return "\n\n".join(blocks) + "\n"


def rebuild_host(lines, block):
    """Replace the interfaces added to host.ts and fix both hunk headers."""
    start, end = section(lines, HOST)
    header, body = body_of(lines, start, end)

    # Split the block into its hunks, keeping the header lines before the first.
    preamble = []
    hunks = []
    current = None
    for line in body:
        if line.startswith("@@"):
            current = [line, []]
            hunks.append(current)
        elif current is None:
            preamble.append(line)
        else:
            current[1].append(line)

    first = hunks[0][1]
    added = [index for index, line in enumerate(first) if line.startswith("+")]
    if not added:
        raise SystemExit("host.ts hunk adds nothing")
    first_add, last_add = added[0], added[-1]
    added_lines = ["+" + line if line.strip() else "+" for line in block.splitlines()]
    first[first_add : last_add + 1] = [line + "\n" for line in added_lines]

    out = list(preamble)
    shift = 0
    for index, (head, hunk) in enumerate(hunks):
        match = HUNK.match(head.rstrip("\n"))
        old_start, _, new_start, _ = (int(match.group(i)) for i in range(1, 5))
        old_count = sum(1 for line in hunk if line.startswith(" ") or line.startswith("-"))
        new_count = sum(1 for line in hunk if line.startswith(" ") or line.startswith("+"))
        out.append(f"@@ -{old_start},{old_count} +{old_start + shift},{new_count} @@{match.group(5)}\n")
        shift += new_count - old_count
        out.extend(hunk)

    return lines[:start] + header + out + lines[end:]


def validate(lines):
    """Check every hunk header against the lines it really carries.

    Git accepts a gap between hunks, so the check is that old line numbers only
    move forward, that each new start is the old start plus the lines added so
    far, and that each header's counts match its body.
    """
    path = None
    old_pos = 0
    shift = 0
    index = -1
    while index < len(lines) - 1:
        index += 1
        line = lines[index].rstrip("\n")
        if line.startswith("diff --git "):
            path = line.split(" b/")[-1]
            old_pos = shift = 0
            continue
        if not line.startswith("@@"):
            continue
        match = HUNK.match(line)
        if not match:
            raise SystemExit(f"{path}: unreadable hunk header {line!r}")
        old_start, old_count, new_start, new_count = (int(match.group(i)) for i in range(1, 5))
        if old_start < old_pos:
            raise SystemExit(f"{path}: hunk at {old_start} runs backwards")
        # A new file starts at line 0 on the old side and line 1 on the new one.
        expected = 1 if old_start == 0 else old_start + shift
        if new_start != expected:
            raise SystemExit(f"{path}: new hunk starts at {new_start}, expected {expected}")
        seen_old = seen_new = 0
        while index + 1 < len(lines) and not lines[index + 1].startswith(("@@", "diff --git ")):
            index += 1
            body = lines[index]
            if body.startswith(" "):
                seen_old += 1
                seen_new += 1
            elif body.startswith("-"):
                seen_old += 1
            elif body.startswith("+"):
                seen_new += 1
            elif body.strip():
                raise SystemExit(f"{path}: stray line {body[:40]!r}")
        if (seen_old, seen_new) != (old_count, new_count):
            raise SystemExit(
                f"{path}: header says {old_count}/{new_count} lines, body has {seen_old}/{seen_new}"
            )
        old_pos = old_start + old_count
        shift += new_count - old_count
    print("patch headers checked")


def main():
    lines = read(PATCH).splitlines(keepends=True)
    sessions = read(os.path.join(HERE, "star-sessions.ts"))
    tsx = read(os.path.join(HERE, "star-session-search.tsx"))

    lines = rebuild_new_file(lines, TSX, tsx)
    lines = rebuild_new_file(lines, SESSIONS, sessions)
    lines = rebuild_host(lines, interfaces(sessions))

    with open(PATCH, "w", encoding="utf-8") as handle:
        handle.write("".join(lines))
    print(f"rewrote {os.path.relpath(PATCH, REPO)}")
    validate(read(PATCH).splitlines(keepends=True))


if __name__ == "__main__":
    sys.exit(main())
