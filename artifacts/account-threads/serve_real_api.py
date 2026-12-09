"""Run the real thread and run routes from GenlabsAPI locally.

This is proof harness, not a product server. It imports the real branch
(GenLabsAI/GenlabsAPI, branch freebuff/e9696b1f1f268113d8fbaeac) and serves
its actual Flask blueprint. Only the database is a stand-in: a dict-backed
store that copies the rules of thread_store (owner filter, append-only
events, MAX(sequence), 409 {"reason": "stale", "current": {"last_sequence"}},
final run states setting ended_at).

The same approach the API branch's own tests use, so the Go client is
checked against the real handlers rather than a second fake.

Usage:
    GENLABSAPI_ROOT=/path/to/GenlabsAPI \
      python3 serve_real_api.py --port 8811

Then:
    STAR_THREADS_API_URL=http://127.0.0.1:8811 \
      go test ./internal/threads -run TestRealAPI -v
"""

from __future__ import annotations

import argparse
import os
import sys
import threading
from datetime import datetime, timezone
from unittest.mock import MagicMock

SESSIONS = {"sid-real": "real@test"}
API_KEYS = {"key-real": "real@test"}
NOW = datetime(2026, 12, 9, 0, 0, 0, tzinfo=timezone.utc)
ENDED = datetime(2026, 12, 9, 1, 0, 0, tzinfo=timezone.utc)


class FakeStore:
    """The thread_store contract, in memory."""

    def __init__(self):
        self.threads = {}
        self.events = {}
        self.runs = {}
        self.helpers = {}
        self._counter = 0
        self._lock = threading.Lock()
        self.stales = 0

    def _next_id(self, prefix):
        self._counter += 1
        return f"{prefix}{self._counter}"

    def create_thread(self, cur, owner_id, project_key, source, title):
        with self._lock:
            thread_id = self._next_id("thread-")
            row = {
                "id": thread_id,
                "owner_id": owner_id,
                "project_key": project_key,
                "source": source,
                "title": title,
                "state": "active",
                "created_at": NOW,
                "updated_at": NOW,
                "last_event_at": NOW,
            }
            self.threads[thread_id] = row
            return row

    def get_thread(self, cur, owner_id, thread_id):
        row = self.threads.get(thread_id)
        if not row or row["owner_id"] != owner_id:
            return None
        return row

    def list_threads(self, cur, owner_id, project_key=None, state=None):
        rows = [row for row in self.threads.values() if row["owner_id"] == owner_id]
        if project_key is not None:
            rows = [row for row in rows if row["project_key"] == project_key]
        if state is not None:
            rows = [row for row in rows if row["state"] == state]
        return sorted(rows, key=lambda row: row["id"])

    def append_events(self, cur, owner_id, thread_id, events):
        with self._lock:
            if self.get_thread(cur, owner_id, thread_id) is None:
                return None
            log = self.events.setdefault(thread_id, [])
            last = log[-1]["sequence"] if log else 0
            if min(event["sequence"] for event in events) <= last:
                self.stales += 1
                return {"status": "stale", "last_sequence": last}
            for event in events:
                log.append(
                    {
                        "id": len(log) + 1,
                        "thread_id": thread_id,
                        "sequence": event["sequence"],
                        "kind": event["kind"],
                        "payload": event["payload"],
                        "created_at": NOW,
                    }
                )
            thread = self.threads[thread_id]
            thread["last_event_at"] = NOW
            thread["updated_at"] = NOW
            return {"status": "ok", "appended": len(events), "last_sequence": log[-1]["sequence"]}

    def list_events(self, cur, thread_id, limit=100):
        return list(self.events.get(thread_id, []))[-limit:]

    def create_run(self, cur, owner_id, thread_id, machine="", model=""):
        with self._lock:
            if self.get_thread(cur, owner_id, thread_id) is None:
                return None
            run_id = self._next_id("run-")
            row = {
                "id": run_id,
                "thread_id": thread_id,
                "owner_id": owner_id,
                "machine": machine,
                "model": model,
                "state": "created",
                "started_at": NOW,
                "ended_at": None,
            }
            self.runs[run_id] = row
            return row

    def get_run(self, cur, owner_id, run_id):
        row = self.runs.get(run_id)
        if not row or row["owner_id"] != owner_id:
            return None
        return row

    def list_runs(self, cur, owner_id, state=None, machine=None, thread_id=None):
        rows = [row for row in self.runs.values() if row["owner_id"] == owner_id]
        if state is not None:
            rows = [row for row in rows if row["state"] == state]
        if machine is not None:
            rows = [row for row in rows if row["machine"] == machine]
        if thread_id is not None:
            rows = [row for row in rows if row["thread_id"] == thread_id]
        return sorted(rows, key=lambda row: row["id"])

    def update_run_state(self, cur, owner_id, run_id, state):
        with self._lock:
            row = self.get_run(cur, owner_id, run_id)
            if row is None:
                return None
            row["state"] = state
            if state in ("done", "failed", "stopped"):
                row["ended_at"] = row["ended_at"] or ENDED
            else:
                row["ended_at"] = None
            return row

    def create_helper_run(self, cur, owner_id, parent_run_id, name, state="created"):
        return None

    def update_helper_run_state(self, cur, owner_id, helper_id, state):
        return None


PATCHED = (
    "append_events",
    "create_run",
    "create_thread",
    "get_run",
    "get_thread",
    "list_events",
    "list_runs",
    "list_threads",
    "update_run_state",
    "create_helper_run",
    "update_helper_run_state",
)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=8811)
    parser.add_argument("--root", default=os.environ.get("GENLABSAPI_ROOT", ""))
    args = parser.parse_args()
    if not args.root:
        print("Set GENLABSAPI_ROOT to the GenlabsAPI checkout", file=sys.stderr)
        return 2

    os.environ.setdefault("RUN_TOKEN_SECRET", "local-real-run-secret")
    sys.path.insert(0, args.root)

    from flask import Flask

    from endpoints.deca.v2_5_ultra_api.routes import thread_routes as TR

    store = FakeStore()
    for name in PATCHED:
        setattr(TR, name, getattr(store, name))

    def fake_get_db():
        conn = MagicMock()
        cur = MagicMock()
        conn.cursor.return_value.__enter__.return_value = cur
        return conn

    class ctx:
        def __enter__(self):
            return fake_get_db()

        def __exit__(self, *exc):
            return False

    TR.get_db = ctx
    TR.get_user_email_from_session_id = lambda sid: SESSIONS.get(sid)
    TR.get_user_email_from_api_key = lambda key: API_KEYS.get(key)

    app = Flask(__name__)
    app.register_blueprint(TR.thread_bp)

    @app.get("/__state")
    def state():
        return {
            "threads": len(store.threads),
            "events": {tid: [row["sequence"] for row in rows] for tid, rows in store.events.items()},
            "runs": {rid: row["state"] for rid, row in store.runs.items()},
            "stales": store.stales,
        }

    print(f"real thread routes on http://127.0.0.1:{args.port} from {args.root}", flush=True)
    app.run(host="127.0.0.1", port=args.port, threaded=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
