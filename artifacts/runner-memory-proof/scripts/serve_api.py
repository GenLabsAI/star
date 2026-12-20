#!/usr/bin/env python3
"""Local GenlabsAPI server for the real-runner proof.

Uses the real GenlabsAPI routes (memory, terminal/relay, auth, threads,
cloud ACP session) against a local Postgres. Two things are local:

* Postgres + one @local.test account (local database, local keys).
* The model endpoint: a stub served by this same app at
  /v1/chat/completions that asks the bridge for one `memory` save.

The relay and the memory routes are exposed to the GitHub Actions runner
through a public SSH tunnel to 127.0.0.1:$PORT (PUBLIC_BASE). The GitHub
workflow dispatch is the real one from the GenlabsAPI route (it needs
GITHUB_TOKEN with actions:write on the harness repo). No request goes to
api.genlabs.dev and no production credential is used.
"""
import json
import os
import secrets
import sys
import time
from contextlib import contextmanager

HERE = os.path.dirname(os.path.abspath(__file__))
PROOF = os.path.dirname(HERE)
WORK = os.environ.get("PROOF_WORK", os.path.join(PROOF, "work"))
API_ROOT = os.environ.get("GENLABSAPI_ROOT", "")
if not API_ROOT:
    print("GENLABSAPI_ROOT is required", file=sys.stderr)
    sys.exit(2)
sys.path.insert(0, os.path.join(API_ROOT, "endpoints"))
PGDATA = os.path.join(WORK, "pgdata")
PORT = int(os.environ.get("PORT", "18100"))
PUBLIC_BASE = os.environ.get("PUBLIC_BASE", "").rstrip("/")
if not PUBLIC_BASE:
    print("PUBLIC_BASE is required (https URL of the tunnel to this port)", file=sys.stderr)
    sys.exit(2)
PUBLIC_WSS = PUBLIC_BASE.replace("https://", "wss://").replace("http://", "ws://")

os.environ.setdefault("DB_NAME", "postgres")
os.environ.setdefault("DBUSER", "local")
os.environ.setdefault("DBPASS", "localpass")
os.environ.setdefault("DB_HOST", PGDATA)
os.environ.setdefault("DB_PORT", "5432")
os.environ.setdefault("SECRET_KEY", "local-secret")
os.environ.setdefault("MEMORY_TOKEN_SECRET", "local-memory-secret")
os.environ.setdefault("RUN_TOKEN_SECRET", "local-run-secret")
# The relay URL and API base that Star and the runner get in acp_init and in
# the workflow dispatch point at this local server through the public tunnel.
os.environ["TERMINAL_RELAY_WSS"] = PUBLIC_WSS
os.environ["TERMINAL_API_BASE_URL"] = PUBLIC_BASE
os.environ.setdefault("TERMINAL_GITHUB_OWNER", "GenLabsAI")
os.environ.setdefault("TERMINAL_GITHUB_REPO", "opencode-action-harness")
os.environ.setdefault("TERMINAL_GITHUB_WORKFLOW", "acp-session.yml")

# Never let a live account or provider credential in. GITHUB_TOKEN is kept
# because the real dispatch route uses it to start the harness workflow.
for secret in ("DECA_API_KEY", "DECA_SESSION_ID", "HF_TOKEN", "CUA_GITHUB_TOKEN"):
    os.environ.pop(secret, None)
if not os.environ.get("GITHUB_TOKEN"):
    print("GITHUB_TOKEN is required to dispatch the harness workflow", file=sys.stderr)
    sys.exit(2)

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


# ── Stub model (the runner calls this over the tunnel from GitHub) ──
MODEL_NOTE = "cloud-actions-note"
MODEL_BODY = (
    "Written by the real GitHub Actions cloud runner through the sealed "
    "bridge memory tool."
)
MODEL_LOG = os.path.join(WORK, "model_requests.log")


def _note_call():
    args = {"action": "save", "scope": "repo", "name": MODEL_NOTE, "body": MODEL_BODY}
    return {
        "id": "chatcmpl-runner-1", "object": "chat.completion", "created": int(time.time()),
        "model": "local-stub-model",
        "choices": [{
            "index": 0, "finish_reason": "tool_calls",
            "message": {
                "role": "assistant", "content": None,
                "tool_calls": [{"id": "call_memory_1", "type": "function",
                                "function": {"name": "memory", "arguments": json.dumps(args)}}],
            },
        }],
        "usage": {"prompt_tokens": 10, "completion_tokens": 8, "total_tokens": 18},
    }


def _final_reply():
    return {
        "id": "chatcmpl-runner-2", "object": "chat.completion", "created": int(time.time()),
        "model": "local-stub-model",
        "choices": [{
            "index": 0, "finish_reason": "stop",
            "message": {"role": "assistant",
                        "content": "Saved the runner-proof note to account memory from the GitHub Actions runner."},
        }],
        "usage": {"prompt_tokens": 20, "completion_tokens": 12, "total_tokens": 32},
    }


@app.post("/v1/chat/completions")
@app.post("/chat/completions")
def chat():
    body = request.get_json(silent=True) or {}
    messages = body.get("messages") or []
    has_tool_result = any(m.get("role") == "tool" for m in messages)
    tools = [t.get("function", {}).get("name") for t in (body.get("tools") or [])]
    with open(MODEL_LOG, "a") as fh:
        fh.write(json.dumps({
            "ts": time.time(), "model": body.get("model"), "tool_names": tools,
            "messages": [{"role": m.get("role"), "content": m.get("content"),
                          "tool_call_id": m.get("tool_call_id")} for m in messages],
            "has_tool_result": has_tool_result,
        }) + "\n")
    return jsonify(_final_reply() if has_tool_result else _note_call())


# ── Local-only control: end the relay session so the runner exits cleanly ──
CONTROL_TOKEN = secrets.token_hex(24)
with open(os.path.join(WORK, "control_token"), "w") as fh:
    fh.write(CONTROL_TOKEN)


@app.post("/local/close-relay/<session_id>")
def close_relay(session_id):
    if request.headers.get("X-Local-Control") != CONTROL_TOKEN:
        return jsonify({"error": "forbidden"}), 403
    from deca.v2_5_ultra_api.terminal_relay.flask_relay import get_session, remove_session
    sess = get_session(session_id)
    if sess is None:
        return jsonify({"closed": False, "reason": "no such relay session"}), 404
    sess.close()
    remove_session(session_id)
    print(f"local control: closed relay session {session_id}", flush=True)
    return jsonify({"closed": True})


if __name__ == "__main__":
    open(MODEL_LOG, "a").close()
    print("local GenlabsAPI on", PORT, "db", PGDATA, "public", PUBLIC_BASE, flush=True)
    app.run(host="127.0.0.1", port=PORT, threaded=True, use_reloader=False)
