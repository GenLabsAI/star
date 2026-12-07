#!/usr/bin/env python3
"""Strip session identifiers from the captured proof material.

The transcripts and screen snapshots are the record, but a session id is
a handle to a cloud environment and must not be committed. Ids are
replaced in place; the captures are otherwise untouched.
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

UUID = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}")
OPAQUE = re.compile(r"lEBN6o[A-Za-z0-9_-]+")


def main() -> None:
    files = [Path(p) for p in sys.argv[1:]]
    for path in files:
        text = path.read_text(encoding="utf-8", errors="replace")
        redacted = OPAQUE.sub("<session-id>", UUID.sub("<session-id>", text))
        if redacted != text:
            path.write_text(redacted, encoding="utf-8")
            print(f"redacted {path}")


if __name__ == "__main__":
    main()
