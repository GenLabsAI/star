#!/usr/bin/env python3
"""Print one session's messages from Star's message store as plain text.

Used to record what the cloud turn actually produced: the tool calls the
TUI rendered, their inputs, their result text, and whether a picture came
back. Parts are stored as {"type": ..., "data": {...}}.

Usage: dump-tool-calls.py <crush.db> [session-id]
"""

import json
import sqlite3
import sys


def parts_of(raw):
    try:
        return json.loads(raw) if raw else []
    except json.JSONDecodeError:
        return []


def main():
    db = sys.argv[1]
    want = sys.argv[2] if len(sys.argv) > 2 else ""
    conn = sqlite3.connect(db)
    conn.row_factory = sqlite3.Row
    sessions = [r["id"] for r in conn.execute("select id from sessions order by created_at")]
    if not sessions:
        raise SystemExit("no sessions in the store")
    session = want or sessions[-1]
    print(f"session: {session}")

    calls = {}
    for row in conn.execute(
        "select role, parts from messages where session_id = ? order by created_at, rowid",
        (session,),
    ):
        for part in parts_of(row["parts"]):
            kind = part.get("type")
            data = part.get("data") or {}
            if kind == "tool_call":
                calls[data.get("id")] = data
                print(f"\ntool_call {data.get('id')}: {data.get('name')} {data.get('input', '')}")
            elif kind == "tool_result":
                call = calls.get(data.get("tool_call_id"), {})
                status = "error" if data.get("is_error") else "ok"
                print(f"  name: {data.get('name') or call.get('name')}")
                print(f"  status: {status}")
                for line in str(data.get("content", "")).splitlines():
                    print(f"  | {line}")
            elif kind == "text" and row["role"] == "assistant":
                text = (data.get("text") or "").strip()
                if text:
                    print(f"\nassistant: {text[:1500]}")
            elif kind == "binary":
                print(f"\nimage part: {data.get('path')} {data.get('mime_type')}")


if __name__ == "__main__":
    main()
