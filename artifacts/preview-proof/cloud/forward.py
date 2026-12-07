#!/usr/bin/env python3
"""Loopback control-plane forwarder for the cloud preview proof.

The TUI polls its preview edge every four seconds. In production that
edge is the `/deca/v1/preview/session` route on the agent API, so the
default base is the agent API. In this proof the edge is the reference
implementation (`internal/preview/edge`) running *inside* the cloud
environment, reachable only through an ephemeral tunnel whose hostname
does not exist until the environment starts it -- and the TUI's
environment cannot change after launch. So the TUI points at this fixed
loopback port, and this process forwards each control request to
whatever tunnel the target file currently names.

It is transport plumbing, nothing else: no preview state, no minting, no
proxy of the preview itself. The bearer it presents is the proof edge's
own admin token, standing in for the platform route that maps a user key
to that user's previews.
"""

from __future__ import annotations

import os
import sys
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

TARGET_FILE = os.environ.get("PREVIEW_FORWARD_TARGET_FILE", "/tmp/preview-proof-tunnel")
EDGE_TOKEN = os.environ.get("PREVIEW_EDGE_TOKEN", "")
PORT = int(os.environ.get("PREVIEW_FORWARD_PORT", "18100"))


def target_host() -> str | None:
    try:
        with open(TARGET_FILE, encoding="utf-8") as fh:
            raw = fh.read().strip()
    except OSError:
        return None
    if not raw:
        return None
    return raw.replace("https://", "").replace("http://", "").rstrip("/")


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt: str, *args) -> None:  # noqa: A003
        sys.stderr.write("forward: " + fmt % args + "\n")

    def _reply(self, status: int, body: bytes, ctype: str) -> None:
        self.send_response(status)
        self.send_header("content-type", ctype)
        self.send_header("content-length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _forward(self) -> None:
        host = target_host()
        if not host:
            # Nothing to forward to yet. Answer the list question the way
            # a healthy edge with no previews would, so the TUI's poll does
            # not fall into its error backoff before the environment has a
            # tunnel; any other method is reported as unavailable.
            if self.command == "GET":
                self._reply(200, b'{"previews":[]}', "application/json")
            else:
                self._reply(503, b'{"error":"no tunnel yet"}', "application/json")
            return
        length = int(self.headers.get("content-length") or 0)
        body = self.rfile.read(length) if length else None
        req = urllib.request.Request(
            f"https://{host}{self.path}", data=body, method=self.command
        )
        req.add_header("Authorization", f"Bearer {EDGE_TOKEN}")
        if body is not None:
            req.add_header("content-type", self.headers.get("content-type", "application/json"))
        try:
            with urllib.request.urlopen(req, timeout=25) as resp:
                self._reply(
                    resp.status,
                    resp.read(),
                    resp.headers.get("content-type", "application/json"),
                )
        except urllib.error.HTTPError as exc:
            self._reply(
                exc.code, exc.read(), exc.headers.get("content-type", "application/json")
            )
        except Exception as exc:  # noqa: BLE001 - report, never crash the forwarder
            self.log_message("upstream failed: %s", exc)
            self._reply(502, b'{"error":"upstream unreachable"}', "application/json")

    do_GET = _forward
    do_POST = _forward
    do_DELETE = _forward


def main() -> None:
    server = ThreadingHTTPServer(("127.0.0.1", PORT), Handler)
    sys.stderr.write(f"forward: 127.0.0.1:{PORT} -> target in {TARGET_FILE}\n")
    sys.stderr.flush()
    server.serve_forever()


if __name__ == "__main__":
    main()
