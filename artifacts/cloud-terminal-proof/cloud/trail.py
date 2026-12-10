"""Print the terminal trail of one run.

    DECA_SESSION_ID=... /tmp/venv/bin/python trail.py <run_id>
"""

from __future__ import annotations

import json
import os
import sys
import urllib.error
import urllib.request

API = os.environ.get("DECA_API_BASE_URL", "https://api.genlabs.dev").rstrip("/")


def main() -> int:
    session = os.environ.get("DECA_SESSION_ID", "").strip()
    if not session or len(sys.argv) < 2:
        print("usage: DECA_SESSION_ID=... trail.py <run_id>")
        return 2
    run_id = sys.argv[1]
    req = urllib.request.Request(
        f"{API}/deca/v1/runs/{run_id}/terminals",
        headers={"Cookie": "sessionid=" + session, "User-Agent": "star-cloud-proof"},
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            body = resp.read().decode()
            print(f"GET trail -> {resp.status}")
    except urllib.error.HTTPError as exc:
        print(f"GET trail -> {exc.code}")
        print(exc.read().decode()[:300])
        return 1
    for row in json.loads(body).get("terminals", []):
        print(
            f"  session {row['session_id']}  opened {row['opened_at']}  "
            f"closed {row['closed_at']}  reason {row['close_reason']!r}"
        )
    return 0


if __name__ == "__main__":
    sys.exit(main())
