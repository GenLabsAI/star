#!/usr/bin/env python3
"""Local HTTPS stub for api.github.com workflow dispatch used by the proof.

The local GenlabsAPI calls api.github.com to start a cloud runner when a
thread is prompted with no active run. This proxy answers that call and
records the session credentials so the local fake runner can connect to
the real backend relay websocket on 127.0.0.1:8000.
"""
import json
import os
import socketserver
import ssl
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
CERT = os.path.join(HERE, "cert.pem")
KEY = os.path.join(HERE, "key.pem")
LOG = os.path.join(HERE, "dispatch.log")
INPUT = os.path.join(HERE, "runner_input.json")
STATE = os.path.join(HERE, "state.json")


def load_state():
    try:
        return json.load(open(STATE))
    except Exception:
        return {"used": []}


def save_state(st):
    json.dump(st, open(STATE, "w"))


def read_http(sock, prefix=b""):
    buf = prefix
    while b"\r\n\r\n" not in buf:
        chunk = sock.recv(65536)
        if not chunk:
            return None, None, b""
        buf += chunk
    head, rest = buf.split(b"\r\n\r\n", 1)
    lines = head.decode("latin1").split("\r\n")
    first = lines[0]
    headers = {}
    for line in lines[1:]:
        if ":" in line:
            k, v = line.split(":", 1)
            headers[k.strip().lower()] = v.strip()
    length = int(headers.get("content-length", "0") or 0)
    while len(rest) < length:
        chunk = sock.recv(65536)
        if not chunk:
            break
        rest += chunk
    return first, headers, rest[:length]


def respond(sock, status, body=b"", ctype="application/json"):
    reason = {200: "OK", 204: "No Content", 404: "Not Found"}.get(status, "OK")
    head = f"HTTP/1.1 {status} {reason}\r\nContent-Type: {ctype}\r\nContent-Length: {len(body)}\r\nConnection: close\r\n\r\n"
    sock.sendall(head.encode() + body)


class Handler(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.settimeout(20)
        first, headers, _ = read_http(self.request)
        if not first or not first.startswith("CONNECT "):
            return
        self.request.sendall(b"HTTP/1.1 200 Connection established\r\n\r\n")
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(CERT, KEY)
        try:
            tls = ctx.wrap_socket(self.request, server_side=True)
        except Exception as exc:
            print("proxy tls error", exc, flush=True)
            return
        try:
            first, headers, body = read_http(tls)
            if not first:
                return
            with open(LOG, "a") as fh:
                fh.write(json.dumps({"line": first, "len": len(body)}) + "\n")
            if "/dispatches" in first:
                payload = json.loads(body or b"{}")
                inputs = payload.get("inputs", {})
                st = load_state()
                if inputs.get("session_id") not in st.get("used", []):
                    st.setdefault("used", []).append(inputs.get("session_id"))
                    save_state(st)
                    json.dump(inputs, open(INPUT, "w"), indent=1)
                    with open(os.path.join(HERE, "runner_input.log"), "a") as fh:
                        fh.write(json.dumps(inputs) + "\n")
                respond(tls, 204)
            elif "/runs" in first:
                respond(tls, 200, json.dumps({"workflow_runs": [{"id": 1, "status": "in_progress"}]}).encode())
            else:
                respond(tls, 404, b"{}")
        finally:
            try:
                tls.close()
            except Exception:
                pass


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8899
    open(LOG, "a").close()
    print("github stub proxy on", port, flush=True)
    Server(("127.0.0.1", port), Handler).serve_forever()
