#!/usr/bin/env python3
"""Local GenlabsAPI server: the real routes, local Postgres, local account.

Only two things are local stand-ins: the database (a local Postgres on a
unix socket under WORK) and the GitHub workflow dispatch call, replaced
by a recorder that writes the dispatched session to runner_input.log so
the local cloud runner can attach to the real relay. No request leaves
127.0.0.1 and no production secret is read.
"""
import json
import os
import sys
from contextlib import contextmanager

HERE = os.path.dirname(os.path.abspath(__file__))
PROOF = os.path.dirname(HERE)
WORK = os.environ.get("PROOF_WORK", os.path.join(PROOF, "work"))
API_ROOT = os.environ.get("GENLABSAPI_ROOT", "/workspace/homes/90d81e77931b204d8181101f/genlabsapi")
sys.path.insert(0, os.path.join(API_ROOT, "endpoints"))
PGDATA = os.path.join(WORK, "pgdata")
PORT = int(os.environ.get("PORT", "18100"))
os.environ.setdefault("DB_NAME", "postgres")
os.environ.setdefault("DBUSER", "local")
os.environ.setdefault("DBPASS", "localpass")
os.environ.setdefault("DB_HOST", PGDATA)
os.environ.setdefault("DB_PORT", "5432")
os.environ.setdefault("SECRET_KEY", "local-secret")
os.environ.setdefault("MEMORY_TOKEN_SECRET", "local-memory-secret")
os.environ.setdefault("RUN_TOKEN_SECRET", "local-run-secret")
os.environ.setdefault("TERMINAL_RELAY_WSS", f"ws://127.0.0.1:{PORT}")
os.environ.setdefault("TERMINAL_API_BASE_URL", f"http://127.0.0.1:{PORT}")
os.environ.setdefault("TERMINAL_GITHUB_OWNER", "local")
os.environ.setdefault("TERMINAL_GITHUB_REPO", "local")
# Belt and braces: never let a real GitHub or GenLabs credential in.
for secret in ("GITHUB_TOKEN", "CUA_GITHUB_TOKEN", "HF_TOKEN", "DECA_API_KEY", "DECA_SESSION_ID"):
    os.environ.pop(secret, None)

import psycopg2.pool
from psycopg2.extras import RealDictCursor
from flask import Flask, request, jsonify

from deca.v2_5_ultra_api import cloud_acp_recorder, cloud_hub, db_utils, memory_store, thread_store
from deca.v2_5_ultra_api.routes import terminal_routes
from deca.v2_5_ultra_api.routes.auth_routes import auth_bp
from deca.v2_5_ultra_api.routes.cloud_hub_routes import cloud_hub_bp
from deca.v2_5_ultra_api.routes.memory_routes import memory_bp, set_get_db as set_memory_db
from deca.v2_5_ultra_api.routes.terminal_routes import terminal_bp, set_get_db as set_terminal_db
from deca.v2_5_ultra_api.routes.thread_routes import thread_bp, set_get_db as set_thread_db
from deca.v2_5_ultra_api.cloud_hub import set_get_db as set_cloud_hub_db
from deca.v2_5_ultra_api.cloud_acp_recorder import set_get_db as set_recorder_db
from deca.v2_5_ultra_api.terminal_relay.flask_relay import handle_browser_ws, handle_runner_ws

INPUT_LOG = os.path.join(WORK, "runner_input.log")


def local_dispatch(session_id, session_token, terminal_api_key, workflow=None, extra_inputs=None):
    """Record the dispatched runner instead of calling api.github.com."""
    entry = {
        "session_id": session_id,
        "relay_url": f"ws://127.0.0.1:{PORT}/terminal/runner/{session_id}",
        "session_token": session_token,
        "workflow": workflow,
        **(extra_inputs or {}),
    }
    with open(INPUT_LOG, "a") as fh:
        fh.write(json.dumps(entry) + "\n")
    print("local dispatch", json.dumps({"session_id": session_id, "workflow": workflow}), flush=True)
    return {"run_id": 1, "owner": "local", "repo": "local"}


terminal_routes._dispatch_terminal_workflow = local_dispatch

pool = psycopg2.pool.ThreadedConnectionPool(
    minconn=1, maxconn=20, cursor_factory=RealDictCursor, **db_utils.params
)


@contextmanager
def get_db():
    conn = pool.getconn()
    try:
        yield conn
    finally:
        pool.putconn(conn)


set_thread_db(get_db)
set_cloud_hub_db(get_db)
set_terminal_db(get_db)
set_memory_db(get_db)
set_recorder_db(get_db)

app = Flask(__name__)
app.register_blueprint(auth_bp)
app.register_blueprint(thread_bp)
app.register_blueprint(cloud_hub_bp)
app.register_blueprint(terminal_bp)
app.register_blueprint(memory_bp)

from flask_sock import Sock

sock = Sock(app)


@sock.route("/terminal/browser/<session_id>")
def terminal_browser(ws, session_id):
    handle_browser_ws(ws, session_id, token=request.args.get("token"))


@sock.route("/terminal/runner/<session_id>")
def terminal_runner(ws, session_id):
    auth = request.headers.get("Authorization", "")
    token = auth[7:].strip() if auth.lower().startswith("bearer ") else ""
    handle_runner_ws(ws, session_id, token=token, preview=request.args.get("preview") == "1")


@app.get("/healthz")
def healthz():
    return jsonify({"ok": True})


if __name__ == "__main__":
    open(INPUT_LOG, "a").close()
    print("local GenlabsAPI on", PORT, "db", PGDATA, flush=True)
    app.run(host="127.0.0.1", port=PORT, threaded=True, use_reloader=False)
