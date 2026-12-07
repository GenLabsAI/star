#!/usr/bin/env python3
"""Write the four deliberate problems into a scratch worktree.

The tree is a fresh git repository with one committed file. This script
overwrites store.go and adds handler.go, leaving both uncommitted so
`/review` sees them as the working tree's changes.
"""

import os
import shutil

HERE = os.path.dirname(os.path.abspath(__file__))

FILES = ("store.go", "handler.go")


def apply(workdir: str) -> None:
    for name in FILES:
        shutil.copyfile(os.path.join(HERE, name), os.path.join(workdir, name))
