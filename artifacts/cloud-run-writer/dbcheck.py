#!/usr/bin/env python3
"""Show one cloud thread, its run lease, events and helpers in local Postgres.

Local proof helper only. It reads DB_HOST/DB_PORT/DB_NAME/DB_USER/DB_PASSWORD
with local defaults and never reads production secrets.
"""
import argparse
import os

import psycopg2
import psycopg2.extras


def connect():
    return psycopg2.connect(
        host=os.environ.get("DB_HOST", "127.0.0.1"),
        port=os.environ.get("DB_PORT", "55432"),
        dbname=os.environ.get("DB_NAME", "star_local"),
        user=os.environ.get("DB_USER", "postgres.local"),
        password=os.environ.get("DB_PASSWORD", "localpass"),
    )


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--title", default="")
    parser.add_argument("--thread", default="")
    args = parser.parse_args()
    conn = connect()
    cur = conn.cursor(cursor_factory=psycopg2.extras.RealDictCursor)
    if args.thread:
        cur.execute(
            'SELECT * FROM "DecaThreads" WHERE id = %s', (args.thread,)
        )
    else:
        cur.execute(
            'SELECT * FROM "DecaThreads" WHERE title = %s ORDER BY created_at DESC LIMIT 1',
            (args.title,),
        )
    thread = cur.fetchone()
    if not thread:
        raise SystemExit("thread not found: %r" % (args.thread or args.title))
    tid = str(thread["id"])
    cur.execute('SELECT now() AS now')
    now = cur.fetchone()["now"]
    print("NOW:", now.isoformat())
    print(
        "THREAD: id=%s owner=%s project=%s source=%s state=%s title=%r"
        % (
            tid,
            thread["owner_id"],
            thread["project_key"],
            thread["source"],
            thread["state"],
            thread["title"],
        )
    )
    cur.execute(
        """SELECT id, machine, model, state, started_at, ended_at,
                  last_heartbeat_at, lease_expires_at, lease_seconds
           FROM "DecaRuns" WHERE thread_id = %s ORDER BY started_at DESC""",
        (tid,),
    )
    runs = cur.fetchall()
    print("RUNS: %d" % len(runs))
    for run in runs:
        lease_active = bool(
            run["lease_expires_at"] and run["lease_expires_at"] > now
        )
        print(
            "  RUN id=%s state=%s started_at=%s ended_at=%s"
            % (run["id"], run["state"], run["started_at"], run["ended_at"])
        )
        print(
            "      last_heartbeat_at=%s lease_expires_at=%s lease_seconds=%s lease_active=%s"
            % (
                run["last_heartbeat_at"],
                run["lease_expires_at"],
                run["lease_seconds"],
                lease_active,
            )
        )
    cur.execute(
        """SELECT sequence, kind, payload, created_at
           FROM "DecaThreadEvents" WHERE thread_id = %s ORDER BY sequence""",
        (tid,),
    )
    events = cur.fetchall()
    print("EVENTS: %d" % len(events))
    for event in events:
        payload = event["payload"] or {}
        detail = ""
        if event["kind"] == "message":
            texts = []
            for part in payload.get("parts") or []:
                if isinstance(part, dict) and part.get("type") == "text":
                    texts.append(str(part.get("text") or ""))
            detail = " role=%s message_id=%s text=%r" % (
                payload.get("role"),
                payload.get("message_id"),
                " ".join(texts),
            )
        elif event["kind"] == "run_heartbeat":
            detail = " run_id=%s at=%s lease_expires_at=%s lease_seconds=%s" % (
                payload.get("run_id"),
                payload.get("at"),
                payload.get("lease_expires_at"),
                payload.get("lease_seconds"),
            )
        print(
            "  seq=%s kind=%s created_at=%s%s"
            % (event["sequence"], event["kind"], event["created_at"], detail)
        )
    cur.execute(
        """SELECT id, name, state, started_at, ended_at
           FROM "DecaHelperRuns"
           WHERE parent_run_id IN (SELECT id FROM "DecaRuns" WHERE thread_id = %s)
           ORDER BY started_at""",
        (tid,),
    )
    helpers = cur.fetchall()
    print("HELPERS: %d" % len(helpers))
    for helper in helpers:
        print(
            "  HELPER id=%s name=%s state=%s ended_at=%s"
            % (helper["id"], helper["name"], helper["state"], helper["ended_at"])
        )


if __name__ == "__main__":
    main()
