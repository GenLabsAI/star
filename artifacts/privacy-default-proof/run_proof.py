#!/usr/bin/env python3
"""Real TUI proof that a new thread lands private (team-grid accounts).

Run with the project venv that has pyte:

    /tmp/privacy-venv/bin/python artifacts/privacy-default-proof/run_proof.py /tmp/star-privacy-proof/star

The TUI is the binary built from this worktree. It signs in with the saved
session id like `star login` does, for the teamgrid1228-owner account. A
local recording proxy forwards account API calls to api.genlabs.dev and logs
the POST /deca/v1/threads request and response. A local stub model answers the
local turn, so only the model is scripted. The account, team, thread create,
visibility, and member refusal are real.
"""

from __future__ import annotations

import fcntl
import json
import os
import pty
import select
import struct
import sys
import termios
import threading
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pyte
import pyte.screens as pyte_screens

_orig_sgr = pyte_screens.Screen.select_graphic_rendition


def _sgr(self, *args, private=False, **kwargs):
    return _orig_sgr(self, *args)


pyte_screens.Screen.select_graphic_rendition = _sgr

API = "https://api.genlabs.dev"
PROJECT = "github.com/genlabsai/teamgrid-1228"
OWNER_EMAIL = "teamgrid1228-owner@maildrop.cc"
MEMBER_EMAIL = "teamgrid1228-member@maildrop.cc"
PASSWORD = os.environ.get("STAR_PROOF_PASSWORD", "")
OUT = os.path.dirname(os.path.abspath(__file__))
PROXY_PORT = 18971
MODEL_PORT = 18972
PROMPT = "Privacy default proof prompt 2026-12-29."


def api_call(method, path, sid, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(API + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if sid:
        req.add_header("Cookie", "sessionid=" + sid)
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            raw = resp.read()
            try:
                return resp.status, json.loads(raw or b"{}")
            except json.JSONDecodeError:
                return resp.status, {"raw": raw.decode("utf-8", "replace")[:1000]}
    except urllib.error.HTTPError as err:
        raw = err.read()
        try:
            return err.code, json.loads(raw or b"{}")
        except json.JSONDecodeError:
            return err.code, {"raw": raw.decode("utf-8", "replace")[:1000]}


def login(email, password):
    status, out = api_call("POST", "/login", "", {"email": email, "password": password})
    sid = ((out.get("data") or {}).get("session_id") or "").strip()
    if status != 200 or not sid:
        raise SystemExit("login failed for %s: HTTP %d %s" % (email, status, out))
    return sid


# ---- local stub model ---------------------------------------------------

class ModelHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        messages = request.get("messages", [])
        system = " ".join(
            str(m.get("content") or "") for m in messages if m.get("role") == "system"
        )
        if "generate a short title" in system.lower():
            content = "Privacy default proof"
        else:
            content = "READY"
        first = json.dumps({"choices": [{"delta": {"role": "assistant", "content": content}}]})
        last = json.dumps({"choices": [{"delta": {}, "finish_reason": "stop"}]})
        body = ("data: %s\n\ndata: %s\n\ndata: [DONE]\n\n" % (first, last)).encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        body = b'{"data": []}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


# ---- recording proxy to the live account API ---------------------------

PROXY_LOG = []
PROXY_LOCK = threading.Lock()


class ProxyHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def _forward(self):
        length = int(self.headers.get("Content-Length", "0"))
        req_body = self.rfile.read(length) if length else b""
        headers = {
            k: v
            for k, v in self.headers.items()
            if k.lower() not in ("host", "content-length", "connection", "accept-encoding")
        }
        req = urllib.request.Request(
            API + self.path, data=req_body if req_body else None, method=self.command
        )
        for k, v in headers.items():
            req.add_header(k, v)
        try:
            with urllib.request.urlopen(req, timeout=60) as resp:
                status = resp.status
                resp_body = resp.read()
                resp_headers = dict(resp.headers.items())
        except urllib.error.HTTPError as err:
            status = err.code
            resp_body = err.read()
            resp_headers = dict(err.headers.items())
        record = {
            "method": self.command,
            "path": self.path,
            "request_body": req_body.decode("utf-8", "replace"),
            "status": status,
            "response_body": resp_body.decode("utf-8", "replace"),
        }
        with PROXY_LOCK:
            PROXY_LOG.append(record)
            with open(os.path.join(OUT, "server-exchange.jsonl"), "a") as fh:
                fh.write(json.dumps(record) + "\n")
        self.send_response(status)
        for k, v in resp_headers.items():
            if k.lower() in ("transfer-encoding", "connection", "content-encoding"):
                continue
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(resp_body)))
        self.end_headers()
        self.wfile.write(resp_body)

    do_GET = _forward
    do_POST = _forward
    do_PUT = _forward
    do_DELETE = _forward
    do_PATCH = _forward


# ---- TUI driver ---------------------------------------------------------

class Session:
    def __init__(self, binary, env, work_dir):
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.chdir(work_dir)
            os.execve(binary, [binary], env)
            os._exit(127)
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", 45, 140, 0, 0))
        self.screen = pyte.Screen(140, 45)
        self.stream = pyte.ByteStream(self.screen)

    def drain(self, seconds):
        end = time.time() + seconds
        while time.time() < end:
            ready, _, _ = select.select([self.fd], [], [], 0.1)
            if not ready:
                continue
            try:
                data = os.read(self.fd, 65536)
            except OSError:
                return
            if not data:
                return
            self.stream.feed(data)

    def send(self, text, pause=0.5, per_char=0.02):
        for ch in text:
            os.write(self.fd, ch.encode())
            time.sleep(per_char)
        self.drain(pause)

    def enter(self, pause=1.0):
        os.write(self.fd, b"\r")
        self.drain(pause)

    def view(self):
        return "\n".join(self.screen.display).rstrip()

    def kill(self):
        try:
            os.kill(self.pid, 9)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(self.pid, 0)
        except ChildProcessError:
            pass


def main():
    binary = sys.argv[1]
    if not PASSWORD:
        raise SystemExit("Set STAR_PROOF_PASSWORD to the test account password.")
    for name in ("server-exchange.jsonl", "proof.txt"):
        path = os.path.join(OUT, name)
        if os.path.exists(path):
            os.remove(path)

    owner_sid = login(OWNER_EMAIL, PASSWORD)
    member_sid = login(MEMBER_EMAIL, PASSWORD)

    model_server = ThreadingHTTPServer(("127.0.0.1", MODEL_PORT), ModelHandler)
    proxy_server = ThreadingHTTPServer(("127.0.0.1", PROXY_PORT), ProxyHandler)
    threading.Thread(target=model_server.serve_forever, daemon=True).start()
    threading.Thread(target=proxy_server.serve_forever, daemon=True).start()

    root = "/tmp/star-privacy-proof/home"
    config_dir = os.path.join(root, ".config", "crush")
    data_dir = os.path.join(root, ".local", "share", "crush")
    work_dir = os.path.join(root, "work")
    for path in (config_dir, data_dir, work_dir):
        os.makedirs(path, exist_ok=True)
    # Sign in as the owner the same way `star login` saves the session.
    with open(os.path.join(config_dir, "deca-session.json"), "w") as fh:
        json.dump({"session_id": owner_sid, "saved_at": "2026-12-29T00:00:00Z"}, fh)
    os.chmod(os.path.join(config_dir, "deca-session.json"), 0o600)
    cfg = {
        "options": {
            "disable_default_providers": True,
            "disable_notifications": True,
        },
        "providers": {
            "mock": {
                "name": "Mock",
                "type": "openai-compat",
                "base_url": "http://127.0.0.1:%d/v1" % MODEL_PORT,
                "api_key": "proof",
                "models": [
                    {"id": "mock", "name": "Mock", "context_window": 200000}
                ],
            }
        },
        "models": {
            "large": {"provider": "mock", "model": "mock"},
            "small": {"provider": "mock", "model": "mock"},
        },
    }
    with open(os.path.join(config_dir, "crush.json"), "w") as fh:
        json.dump(cfg, fh)
    os.system("git -C %s init -q" % work_dir)
    os.system("git -C %s remote remove origin 2>/dev/null" % work_dir)
    os.system(
        "git -C %s remote add origin https://github.com/genlabsai/teamgrid-1228.git"
        % work_dir
    )
    os.system("git -C %s config user.email proof@local.test" % work_dir)
    os.system("git -C %s config user.name Proof" % work_dir)
    open(os.path.join(work_dir, "README.md"), "w").write("privacy proof\n")
    os.system("git -C %s add README.md && git -C %s commit -qm init" % (work_dir, work_dir))

    env = {
        "HOME": root,
        "PATH": os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CRUSH_GLOBAL_CONFIG": config_dir,
        "CRUSH_GLOBAL_DATA": data_dir,
        "DECA_AGENT_API_BASE_URL": "http://127.0.0.1:%d" % PROXY_PORT,
    }

    lines = []

    def note(line):
        lines.append(line)
        print(line, flush=True)

    session = Session(binary, env, work_dir)
    started = time.time()
    deadline = started + 120
    new_screen = ""
    while time.time() < deadline:
        session.drain(1)
        view = session.view()
        if "enter confirm" in view:
            session.enter(0.5)
        elif "Would you like to initialize" in view:
            os.write(session.fd, b"\x1b")
            session.drain(0.5)
        elif "New Session" in view or "Ready!" in view:
            new_screen = view
            break
    if not new_screen:
        new_screen = session.view()
        note("WARN: new session screen marker not matched; captured current view")
    with open(os.path.join(OUT, "new-thread-screen.txt"), "w") as fh:
        fh.write(new_screen + "\n")
    note("CAPTURED new-thread screen (%d lines)" % len(new_screen.splitlines()))

    session.send(PROMPT, 0.5)
    session.enter(1.0)
    note("SUBMITTED prompt in TUI")
    reply = False
    deadline = time.time() + 120
    while time.time() < deadline:
        session.drain(1)
        if "READY" in session.view():
            reply = True
            break
    if reply:
        session.drain(2)
        note("TUI local turn got READY from stub model")
    else:
        note("ERROR: TUI turn got no reply")
    with open(os.path.join(OUT, "after-turn-screen.txt"), "w") as fh:
        fh.write(session.view() + "\n")
    session.kill()

    # Give the recorder a moment to finish its writes before reading logs.
    time.sleep(1)
    with PROXY_LOCK:
        creates = [
            r
            for r in PROXY_LOG
            if r["method"] == "POST" and r["path"].split("?")[0] == "/deca/v1/threads"
        ]
    note("POST /deca/v1/threads count: %d" % len(creates))
    if not creates:
        note("ERROR: TUI did not create a thread")
        return 1
    create = creates[0]
    req_body = json.loads(create["request_body"] or "{}")
    resp_body = json.loads(create["response_body"] or "{}")
    thread = resp_body.get("thread") or {}
    thread_id = thread.get("id", "")
    note("CREATE REQUEST: %s" % json.dumps(req_body, sort_keys=True))
    note("CREATE RESPONSE: HTTP %d %s" % (create["status"], json.dumps(thread, sort_keys=True)))

    # Owner view: the thread is in the owner's list and is private.
    owner_status, owner_snapshot = api_call("GET", "/deca/v1/threads/%s" % thread_id, owner_sid)
    owner_thread = (owner_snapshot.get("thread") or {}) if isinstance(owner_snapshot, dict) else {}
    note(
        "OWNER GET /deca/v1/threads/%s: HTTP %d visibility=%s"
        % (thread_id, owner_status, owner_thread.get("visibility"))
    )

    # Member view: the member cannot open it and does not see it in the list.
    member_status, member_body = api_call("GET", "/deca/v1/threads/%s" % thread_id, member_sid)
    note(
        "MEMBER GET /deca/v1/threads/%s: HTTP %d %s"
        % (thread_id, member_status, json.dumps(member_body, sort_keys=True)[:300])
    )
    list_status, member_list = api_call("GET", "/deca/v1/threads?limit=100", member_sid)
    ids = [t.get("id") for t in member_list.get("threads", [])]
    note(
        "MEMBER list: HTTP %d thread_count=%d contains_new_thread=%s"
        % (list_status, len(ids), thread_id in ids)
    )

    passed = (
        len(creates) == 1
        and create["status"] == 201
        and req_body.get("visibility") == "private"
        and thread.get("visibility") == "private"
        and owner_status == 200
        and owner_thread.get("visibility") == "private"
        and member_status in (403, 404)
        and thread_id not in ids
    )
    note("RESULT: %s" % ("PASS" if passed else "FAIL"))
    note("THREAD_ID: %s" % thread_id)
    with open(os.path.join(OUT, "proof.txt"), "w") as fh:
        fh.write("\n".join(lines) + "\n")
    return 0 if passed else 1


if __name__ == "__main__":
    raise SystemExit(main())
