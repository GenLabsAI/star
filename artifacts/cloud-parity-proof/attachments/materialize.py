"""Materialize a captured ACP prompt frame with the harness launcher.

Proves the second half of the upload path offline: the exact
session/prompt blocks a released Star sent are handed to the launcher
that runs on the orb (opencode-action-harness:acp_launch.py), which writes
attachments/ and rewrites the prompt with a note per file.

Usage:
  python3 materialize.py --launcher PATH --capture FILE --out DIR
"""

from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import os


def load_launcher(path: str):
    spec = importlib.util.spec_from_file_location("acp_launch", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--launcher", required=True)
    parser.add_argument("--capture", required=True)
    parser.add_argument("--out", required=True)
    args = parser.parse_args()

    launcher = load_launcher(args.launcher)
    with open(args.capture, encoding="utf-8") as handle:
        blocks = json.load(handle)
    frame = {
        "jsonrpc": "2.0",
        "id": 3,
        "method": "session/prompt",
        "params": {"sessionId": "cloud-1", "prompt": blocks},
    }
    written = launcher.materialize(frame, args.out)
    for path in written:
        with open(path, "rb") as handle:
            data = handle.read()
        print(f"{os.path.basename(path)}  {len(data)} bytes  sha256 {hashlib.sha256(data).hexdigest()}")
    print("\nrewritten prompt blocks:")
    for block in frame["params"]["prompt"]:
        if block["type"] == "text":
            print(f"  text: {len(block['text'])} chars, ends with: {block['text'][-60:]!r}")
        else:
            print(f"  {block['type']}: {block.get('resource', {}).get('uri')} {block.get('_meta')}")


if __name__ == "__main__":
    main()
