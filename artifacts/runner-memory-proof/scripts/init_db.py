#!/usr/bin/env python3
"""Create the local proof schema and one local @local.test account.

Local Postgres only. No production account, key or database is touched.
"""
import json
import os
import secrets
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
PROOF = os.path.dirname(HERE)
WORK = os.environ.get("PROOF_WORK", os.path.join(PROOF, "work"))
API_ROOT = os.environ.get("GENLABSAPI_ROOT", "")
if not API_ROOT:
    print("GENLABSAPI_ROOT is required", file=sys.stderr)
    sys.exit(2)
sys.path.insert(0, os.path.join(API_ROOT, "endpoints"))
PGDATA = os.path.join(WORK, "pgdata")
os.environ.setdefault("DB_NAME", "postgres")
os.environ.setdefault("DBUSER", "local")
os.environ.setdefault("DBPASS", "localpass")
os.environ.setdefault("DB_HOST", PGDATA)
os.environ.setdefault("DB_PORT", "5432")
os.environ.setdefault("SECRET_KEY", "local-secret")
os.environ.setdefault("MEMORY_TOKEN_SECRET", "local-memory-secret")
os.environ.setdefault("RUN_TOKEN_SECRET", "local-run-secret")

import pgserver
import psycopg2

srv = pgserver.get_server(PGDATA, cleanup_mode=None)
uri = srv.get_uri()
admin = psycopg2.connect(uri)
admin.autocommit = True
cur = admin.cursor()
cur.execute("SELECT 1 FROM pg_roles WHERE rolname = 'postgres.local'")
if not cur.fetchone():
    cur.execute("CREATE ROLE \"postgres.local\" LOGIN SUPERUSER PASSWORD 'localpass'")
cur.close()
admin.close()

from deca.v2_5_ultra_api import memory_store, thread_store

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
for statements in (thread_store.SCHEMA_STATEMENTS, memory_store.SCHEMA_STATEMENTS):
    for stmt in statements:
        cur.execute("SAVEPOINT s")
        try:
            cur.execute(stmt)
        except Exception:
            cur.execute("ROLLBACK TO SAVEPOINT s")
        cur.execute("RELEASE SAVEPOINT s")

email = "owner@local.test"
uid = "user-owner"
api_key = "local-proof-key-" + secrets.token_hex(12)
session_id = secrets.token_hex(32)
cur.execute('DELETE FROM "public"."DecaMemoryNotes" WHERE user_id = %s', (email,))
cur.execute('DELETE FROM "public"."TrustKeys" WHERE user_email = %s', (email,))
cur.execute('DELETE FROM "public"."Sessions" WHERE user_id = %s', (uid,))
cur.execute('DELETE FROM "public"."Users" WHERE email = %s', (email,))
cur.execute('DELETE FROM "public"."deca_terminal_sessions" WHERE user_email = %s', (email,))
cur.execute('INSERT INTO "public"."Users" (id, email, email_verified, tier) VALUES (%s, %s, TRUE, %s)', (uid, email, "pro"))
cur.execute('INSERT INTO "public"."Sessions" (session_id, user_id, expires_at) VALUES (%s, %s, NOW() + INTERVAL \'7 days\')', (session_id, uid))
cur.execute('INSERT INTO "public"."TrustKeys" (key, user_email) VALUES (%s, %s)', (api_key, email))
conn.commit()
cur.close()
conn.close()
meta = {"email": email, "api_key": api_key, "session_id": session_id,
        "project_key": "github.com/acme/widget", "memory_secret": os.environ["MEMORY_TOKEN_SECRET"]}
with open(os.path.join(WORK, "seed.json"), "w") as fh:
    json.dump(meta, fh, indent=2)
print("db ready", json.dumps({"email": email, "project_key": meta["project_key"]}))
