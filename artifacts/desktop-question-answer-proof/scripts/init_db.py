#!/usr/bin/env python3
"""Create the local proof schema, accounts, team and thread fixtures.

Only local @local.test accounts and a local Postgres are used.
"""
import json
import os
import secrets
import sys
from datetime import datetime, timedelta, timezone

HERE = os.path.dirname(os.path.abspath(__file__))
WORK = os.environ.get("PROOF_WORK", os.path.join(HERE, "work"))
API_ROOT = os.environ.get("GENLABSAPI_ROOT", "/tmp/GenlabsAPI")
sys.path.insert(0, os.path.join(API_ROOT, "endpoints"))
PGDATA = os.path.join(WORK, "pgdata")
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

cur.execute("SET session_replication_role = replica")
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
cur.execute("SET session_replication_role = origin")

accounts = {
    "owner": "owner@local.test",
    "member": "member@local.test",
    "viewer": "viewer@local.test",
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
    with open(os.path.join(WORK, name + ".sid"), "w") as fh:
        fh.write(sid)

TEAM_ID = "11111111-1111-1111-1111-111111111111"
TEAM_PROJECT = "github.com/acme/app"
THREAD_ID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa3"
now = datetime.now(timezone.utc)


def iso(minutes_ago):
    return now - timedelta(minutes=minutes_ago)


cur.execute(
    'INSERT INTO "public"."DecaTeams" (id, owner_id, name, created_at) VALUES (%s, %s, %s, %s)',
    (TEAM_ID, accounts["owner"], "Acme", iso(600)),
)
for email, role in [(accounts["owner"], "owner"), (accounts["member"], "member"), (accounts["viewer"], "viewer")]:
    cur.execute(
        'INSERT INTO "public"."DecaTeamMembers" (team_id, email, role, created_at) VALUES (%s, %s, %s, %s)',
        (TEAM_ID, email, role, iso(500)),
    )
cur.execute(
    'INSERT INTO "public"."DecaTeamProjects" (team_id, project_key, added_by, created_at) VALUES (%s, %s, %s, %s)',
    (TEAM_ID, TEAM_PROJECT, accounts["owner"], iso(400)),
)
cur.execute(
    '''INSERT INTO "public"."DecaThreads"
       (id, owner_id, project_key, source, title, state, created_at, updated_at, last_event_at)
       VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s)''',
    (THREAD_ID, accounts["owner"], TEAM_PROJECT, "cloud", "Fix login timeout", "active",
     iso(17), iso(2), iso(2)),
)
events = [
    (1, "message", {"message_id": THREAD_ID + "-m1", "role": "user",
                    "parts": [{"type": "text", "text": "The login page drops the session after one minute. Can we fix it?"}]}, iso(4)),
    (2, "message", {"message_id": THREAD_ID + "-m2", "role": "assistant", "model": "cloud-demo", "provider": "local",
                    "parts": [{"type": "text", "text": "The session cookie has a one minute max-age. I will raise it to seven days and add a test."}]}, iso(2)),
]
for sequence, kind, payload, created_at in events:
    cur.execute(
        '''INSERT INTO "public"."DecaThreadEvents" (thread_id, sequence, kind, payload, created_at)
           VALUES (%s, %s, %s, %s::jsonb, %s)''',
        (THREAD_ID, sequence, kind, json.dumps(payload), created_at),
    )
conn.commit()
cur.close()
conn.close()
meta = {"team_id": TEAM_ID, "team_project": TEAM_PROJECT, "thread_id": THREAD_ID,
        "accounts": accounts, "sessions": sessions}
with open(os.path.join(WORK, "seed.json"), "w") as fh:
    json.dump(meta, fh, indent=2)
print("db ready", json.dumps({"accounts": list(accounts), "thread_id": THREAD_ID}))
