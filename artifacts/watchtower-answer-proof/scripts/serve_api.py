#!/usr/bin/env python3
"""Trimmed local GenlabsAPI server (real routes from main 9a4e74d)."""
import os
import sys
import time
from contextlib import contextmanager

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
os.environ.setdefault("TERMINAL_RELAY_WSS", "ws://127.0.0.1:8000")
os.environ.setdefault("TERMINAL_API_BASE_URL", "http://127.0.0.1:8000")
os.environ.setdefault("ACP_GITHUB_WORKFLOW", "acp-session.yml")
os.environ.setdefault("TERMINAL_GITHUB_WORKFLOW", "terminal-session.yml")

import psycopg2
import psycopg2.pool
from psycopg2.extras import RealDictCursor
from flask import Flask, Blueprint, request, jsonify

from deca.v2_5_ultra_api import cloud_acp_recorder, cloud_hub, db_utils, memory_store, thread_store
from deca.v2_5_ultra_api.routes.auth_routes import auth_bp
from deca.v2_5_ultra_api.routes.cloud_hub_routes import cloud_hub_bp
from deca.v2_5_ultra_api.routes.memory_routes import memory_bp, set_get_db as set_memory_db
from deca.v2_5_ultra_api.routes.terminal_routes import terminal_bp, set_get_db as set_terminal_db
from deca.v2_5_ultra_api.routes.thread_routes import thread_bp, set_get_db as set_thread_db
from deca.v2_5_ultra_api.cloud_hub import set_get_db as set_cloud_hub_db
from deca.v2_5_ultra_api.cloud_acp_recorder import set_get_db as set_recorder_db
from deca.v2_5_ultra_api.terminal_relay.flask_relay import handle_browser_ws, handle_runner_ws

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


@app.after_request
def proof_answer_delay(resp):
    # Harness only: add a short network delay so the screen's "sending"
    # state can be captured from the real answer route.
    if request.method == "POST" and request.path.endswith("/answer"):
        time.sleep(float(os.environ.get("PROOF_ANSWER_DELAY", "0")))
    return resp


@app.get("/healthz")
def healthz():
    return jsonify({"ok": True})


if __name__ == "__main__":
    port = int(os.environ.get("PORT", "8000"))
    print("local GenlabsAPI on", port, flush=True)
    app.run(host="127.0.0.1", port=port, threaded=True, use_reloader=False)
