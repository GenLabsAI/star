#!/usr/bin/env python3
"""Create the local proof schema and test accounts in the local Postgres."""
import os
import sys
import secrets
from datetime import datetime, timedelta, timezone

ROOT = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(ROOT, "GenlabsAPI", "endpoints"))
PGDATA = os.path.join(ROOT, "pgdata")
os.environ.setdefault("DB_NAME", "postgres")
os.environ.setdefault("DBUSER", "local")
os.environ.setdefault("DBPASS", "localpass")
os.environ.setdefault("DB_HOST", PGDATA)
os.environ.setdefault("DB_PORT", "5432")
os.environ.setdefault("SECRET_KEY", "local-secret")
os.environ.setdefault("RUN_TOKEN_SECRET", "local-run-secret")

import psycopg2
import pgserver
from psycopg2.extras import RealDictCursor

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

accounts = {
    "owner": "owner@local.test",
    "member": "member@local.test",
    "other": "other@local.test",
    "viewer": "viewer@local.test",
}
sessions = {}
for name, email in accounts.items():
    cur.execute('SELECT id FROM "public"."Users" WHERE email = %s', (email,))
    row = cur.fetchone()
    if row:
        uid = row[0]
    else:
        uid = "user-" + name
        cur.execute('INSERT INTO "public"."Users" (id, email, email_verified, tier) VALUES (%s, %s, TRUE, %s)', (uid, email, "pro"))
    sid = secrets.token_hex(32)
    cur.execute('DELETE FROM "public"."Sessions" WHERE user_id = %s', (uid,))
    cur.execute('INSERT INTO "public"."Sessions" (session_id, user_id, expires_at) VALUES (%s, %s, %s)',
                (sid, uid, datetime.now(timezone.utc) + timedelta(days=7)))
    sessions[name] = sid
    with open(os.path.join(ROOT, name + ".sid"), "w") as fh:
        fh.write(sid)
conn.commit()
print("db ready; accounts:", {k: v for k, v in accounts.items()})
