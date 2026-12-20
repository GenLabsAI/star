#!/usr/bin/env python3
"""Create the local proof schema, accounts, team and thread fixtures.

Only local @local.test accounts and a local Postgres are used.
"""
import json
import os
import secrets
import sys
from datetime import datetime, timedelta, timezone
from uuid import UUID

HERE = os.path.dirname(os.path.abspath(__file__))
API_ROOT = os.environ.get("GENLABSAPI_ROOT", "/tmp/GenlabsAPI")
sys.path.insert(0, os.path.join(API_ROOT, "endpoints"))
PGDATA = os.path.join(HERE, "pgdata")
os.environ.setdefault("DB_NAME", "postgres")
os.environ.setdefault("DBUSER", "local")
os.environ.setdefault("DBPASS", "localpass")
os.environ.setdefault("DB_HOST", PGDATA)
os.environ.setdefault("DB_PORT", "5432")
os.environ.setdefault("SECRET_KEY", "local-secret")
os.environ.setdefault("RUN_TOKEN_SECRET", "local-run-secret")

import pgserver
import psycopg2

srv = pgserver.get_server(PGDATA, cleanup_mode="stop")
uri = srv.get_uri()
admin = psycopg2.connect(uri)
admin.autocommit = True
cur = admin.cursor()
cur.execute("SELECT 1 FROM pg_roles WHERE rolname = 'postgres.local'")
if not cur.fetchone():
    cur.execute("CREATE ROLE \"postgres.local\" LOGIN SUPERUSER PASSWORD 'localpass'")
cur.close()
admin.close()

from deca.v2_5_ultra_api import thread_store

params = dict(dbname="postgres", user="postgres.local", password="localpass", host=PGDATA, port="5432")
conn = psycopg2.connect(**params)
cur = conn.cursor()
ddl = [
    '''CREATE TABLE IF NOT EXISTS "public"."Users" (
        id TEXT PRIMARY KEY,
        email TEXT UNIQUE NOT NULL,
        email_verified BOOLEAN DEFAULT TRUE,
        credits DOUBLE PRECISION DEFAULT 0,
        tier TEXT DEFAULT 'pro',
        is_free_pro BOOLEAN DEFAULT FALSE,
        is_discounted_ultra BOOLEAN DEFAULT FALSE,
        created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
    )''',
    '''CREATE TABLE IF NOT EXISTS "public"."Sessions" (
        session_id TEXT PRIMARY KEY,
        user_id TEXT NOT NULL,
        expires_at TIMESTAMP WITH TIME ZONE NOT NULL
    )''',
    '''CREATE TABLE IF NOT EXISTS "public"."TrustKeys" (
        key TEXT PRIMARY KEY,
        user_email TEXT NOT NULL
    )''',
    '''CREATE TABLE IF NOT EXISTS "public"."DecaUsageEvents" (
        id BIGSERIAL PRIMARY KEY,
        user_email TEXT NOT NULL,
        request_id TEXT,
        model TEXT,
        routed_model TEXT,
        prompt_tokens INTEGER DEFAULT 0,
        completion_tokens INTEGER DEFAULT 0,
        total_tokens INTEGER DEFAULT 0,
        cached_tokens INTEGER DEFAULT 0,
        cache_creation_tokens INTEGER DEFAULT 0,
        total_cost DOUBLE PRECISION DEFAULT 0,
        request_path TEXT,
        stream BOOLEAN DEFAULT FALSE,
        created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
    )''',
    '''CREATE TABLE IF NOT EXISTS "public"."deca_terminal_sessions" (
        session_id TEXT PRIMARY KEY,
        user_email TEXT NOT NULL,
        workflow_run_id BIGINT,
        relay_url TEXT,
        status TEXT DEFAULT 'active',
        created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
        last_activity TIMESTAMP WITH TIME ZONE DEFAULT NOW()
    )''',
    '''CREATE TABLE IF NOT EXISTS "public"."OpencodeDevices" (
        cluster_id UUID PRIMARY KEY,
        signals JSONB NOT NULL DEFAULT '{}'::jsonb,
        created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
        last_seen_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
    )''',
    '''CREATE TABLE IF NOT EXISTS "public"."OpencodeApiKeys" (
        api_key_hash TEXT PRIMARY KEY,
        cluster_id UUID REFERENCES "public"."OpencodeDevices"(cluster_id) ON DELETE CASCADE,
        user_email TEXT NOT NULL DEFAULT 'opencode@genlabs-managed-account.com',
        created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
        last_seen_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
        revoked_at TIMESTAMP WITH TIME ZONE
    )''',
]
for stmt in ddl:
    cur.execute(stmt)
for stmt in thread_store.SCHEMA_STATEMENTS:
    cur.execute("SAVEPOINT s")
    try:
        cur.execute(stmt)
    except Exception:
        cur.execute("ROLLBACK TO SAVEPOINT s")
    cur.execute("RELEASE SAVEPOINT s")

for table in [
    "DecaThreadEvents",
    "DecaRuns",
    "DecaHelperRuns",
    "DecaRunTerminals",
    "DecaThreadShares",
    "DecaThreadMembers",
    "DecaThreads",
    "DecaTeamInvites",
    "DecaTeamProjects",
    "DecaTeamMembers",
    "DecaTeams",
]:
    cur.execute(f'DELETE FROM "public"."{table}"')

accounts = {
    "owner": "owner@local.test",
    "member": "member@local.test",
    "viewer": "viewer@local.test",
    "direct": "direct@local.test",
    "other": "other@local.test",
}
sessions = {}
for name, email in accounts.items():
    uid = "user-" + name
    cur.execute('DELETE FROM "public"."Users" WHERE email = %s', (email,))
    cur.execute(
        'INSERT INTO "public"."Users" (id, email, email_verified, tier) VALUES (%s, %s, TRUE, %s)',
        (uid, email, "pro"),
    )
    sid = secrets.token_hex(32)
    cur.execute('DELETE FROM "public"."Sessions" WHERE user_id = %s', (uid,))
    cur.execute(
        'INSERT INTO "public"."Sessions" (session_id, user_id, expires_at) VALUES (%s, %s, %s)',
        (sid, uid, datetime.now(timezone.utc) + timedelta(days=7)),
    )
    sessions[name] = sid
    with open(os.path.join(HERE, name + ".sid"), "w") as fh:
        fh.write(sid)

TEAM_ID = "11111111-1111-1111-1111-111111111111"
TEAM_PROJECT = "github.com/acme/app"
LOCAL_PROJECT = "github.com/acme/star"
now = datetime.now(timezone.utc)
def iso(minutes_ago):
    return now - timedelta(minutes=minutes_ago)

cur.execute(
    'INSERT INTO "public"."DecaTeams" (id, owner_id, name, created_at) VALUES (%s, %s, %s, %s)',
    (TEAM_ID, accounts["owner"], "Acme", iso(600)),
)
for email, role in [
    (accounts["owner"], "owner"),
    (accounts["member"], "member"),
    (accounts["viewer"], "viewer"),
]:
    cur.execute(
        'INSERT INTO "public"."DecaTeamMembers" (team_id, email, role, created_at) VALUES (%s, %s, %s, %s)',
        (TEAM_ID, email, role, iso(500)),
    )
cur.execute(
    'INSERT INTO "public"."DecaTeamProjects" (team_id, project_key, added_by, created_at) VALUES (%s, %s, %s, %s)',
    (TEAM_ID, TEAM_PROJECT, accounts["owner"], iso(400)),
)

def add_thread(thread_id, owner, project, source, title, state, minutes_ago):
    cur.execute(
        '''INSERT INTO "public"."DecaThreads"
           (id, owner_id, project_key, source, title, state, created_at, updated_at, last_event_at)
           VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s)''',
        (thread_id, owner, project, source, title, state, iso(minutes_ago + 15), iso(minutes_ago), iso(minutes_ago)),
    )

def add_messages(thread_id, minutes_ago, user_text, assistant_text):
    events = [
        (1, "message", {"message_id": thread_id + "-m1", "role": "user", "parts": [{"type": "text", "text": user_text}]}, iso(minutes_ago + 2)),
        (2, "message", {"message_id": thread_id + "-m2", "role": "assistant", "model": "deca-local", "provider": "local", "parts": [{"type": "text", "text": assistant_text}]}, iso(minutes_ago)),
    ]
    for sequence, kind, payload, created_at in events:
        cur.execute(
            '''INSERT INTO "public"."DecaThreadEvents" (thread_id, sequence, kind, payload, created_at)
               VALUES (%s, %s, %s, %s::jsonb, %s)''',
            (thread_id, sequence, kind, json.dumps(payload), created_at),
        )

THREAD_IDS = {
    "member_local": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1",
    "private_notes": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa2",
    "fix_login": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa3",
    "review_patch": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa4",
    "owner_private": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa5",
}

add_thread(THREAD_IDS["member_local"], accounts["member"], "github.com/member/star", "local", "Member local notes", "active", 20)
add_messages(
    THREAD_IDS["member_local"],
    20,
    "Write down the release steps.",
    "Draft the release notes and run the checks.",
)

add_thread(THREAD_IDS["private_notes"], accounts["owner"], LOCAL_PROJECT, "local", "Private notes", "archived", 60)
add_messages(
    THREAD_IDS["private_notes"],
    60,
    "Keep this short.",
    "Private notes: rotate the staging key before the demo.",
)

add_thread(THREAD_IDS["fix_login"], accounts["owner"], TEAM_PROJECT, "cloud", "Fix login timeout", "waiting", 2)
add_messages(
    THREAD_IDS["fix_login"],
    2,
    "The login page drops the session after one minute. Can we fix it?",
    "The session cookie has a one minute max-age. I will raise it to seven days and add a test.",
)

add_thread(THREAD_IDS["review_patch"], accounts["owner"], TEAM_PROJECT, "cloud", "Review cookie patch", "done", 5)
add_messages(
    THREAD_IDS["review_patch"],
    5,
    "Review the cookie patch.",
    "The patch looks correct and has a test.",
)

add_thread(THREAD_IDS["owner_private"], accounts["owner"], LOCAL_PROJECT, "local", "Owner private thread", "active", 10)
add_messages(
    THREAD_IDS["owner_private"],
    10,
    "Check the release checklist.",
    "The checklist is ready. Run the build before tagging.",
)

for email, role in [
    (accounts["member"], "prompt"),
    (accounts["direct"], "prompt"),
]:
    cur.execute(
        '''INSERT INTO "public"."DecaThreadMembers" (thread_id, owner_id, member_email, role, created_at, updated_at)
           VALUES (%s, %s, %s, %s, %s, %s)''',
        (THREAD_IDS["private_notes"], accounts["owner"], email, role, iso(59), iso(59)),
    )

conn.commit()
cur.close()
conn.close()
meta = {
    "team_id": TEAM_ID,
    "team_project": TEAM_PROJECT,
    "threads": THREAD_IDS,
    "accounts": accounts,
}
with open(os.path.join(HERE, "seed.json"), "w") as fh:
    json.dump(meta, fh, indent=2)
print("db ready", json.dumps({"accounts": list(accounts), "threads": THREAD_IDS}))
