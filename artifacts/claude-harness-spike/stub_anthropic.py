#!/usr/bin/env python3
"""A scripted Anthropic Messages API, for driving the real Claude Code CLI.

No model is called here. The endpoint answers /v1/messages with a canned
stream: first a Bash tool_use, then a final text answer once the tool result
comes back. Every request is appended to the request log so the harness run
can be audited rather than believed.

Usage: stub_anthropic.py <port> <request-log>
"""

import json
import os
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
LOG = sys.argv[2]
LOCK = threading.Lock()

TOOL_COMMAND = "sleep 2; uname -sr && pwd && ls -1"
# The scripted model answers slowly on purpose: a turn that finishes in one
# second leaves no still of the running tool row to review.
STEP_DELAY = float(os.environ.get("STUB_STEP_DELAY_S", "1.5"))
FINAL_TEXT = (
    "I ran the check on this machine with the Bash tool. "
    "The kernel is reported by uname, the working directory is the project "
    "root, and the listing shows the repository files. "
    "This reply came through the real Claude Code harness; the model behind "
    "it was the local scripted endpoint."
)


def log_request(path, body):
    with LOCK:
        with open(LOG, "a") as fh:
            fh.write(json.dumps({"path": path, "body": body}) + "\n")


def sse(event, data):
    return f"event: {event}\ndata: {json.dumps(data)}\n\n".encode()


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def _json(self, payload, status=200):
        data = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_HEAD(self):
        self.send_response(200)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def do_GET(self):
        if self.path.rstrip("/").endswith("/v1/models"):
            self._json({
                "data": [{"id": "claude-scripted-1", "display_name": "Scripted",
                          "created_at": "2026-01-01T00:00:00Z", "type": "model"}],
                "has_more": False,
            })
            return
        self._json({"ok": True})

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        try:
            body = json.loads(raw or b"{}")
        except Exception:
            body = {}
        path = self.path.split("?")[0]
        log_request(path, body)

        if path.endswith("/count_tokens"):
            self._json({"input_tokens": 100})
            return
        if not path.endswith("/messages"):
            self._json({"ok": True})
            return

        messages = body.get("messages") or []
        # A tool result is any user-role message holding a tool_result block.
        saw_tool_result = False
        for m in messages:
            content = m.get("content")
            if isinstance(content, list):
                for block in content:
                    if isinstance(block, dict) and block.get("type") == "tool_result":
                        saw_tool_result = True
        use_tool = not saw_tool_result
        time.sleep(STEP_DELAY)

        model = body.get("model", "claude-scripted-1")
        chunks = [
            sse("message_start", {"type": "message_start", "message": {
                "id": "msg_scripted", "type": "message", "role": "assistant",
                "model": model, "content": [], "stop_reason": None,
                "usage": {"input_tokens": 100, "output_tokens": 1}}}),
            sse("content_block_start", {"type": "content_block_start", "index": 0,
                                        "content_block": {"type": "text", "text": ""}}),
        ]
        if use_tool:
            chunks += [
                sse("content_block_delta", {"type": "content_block_delta", "index": 0,
                                            "delta": {"type": "text_delta",
                                                      "text": "Let me check the machine this session runs on."}}),
                sse("content_block_stop", {"type": "content_block_stop", "index": 0}),
                sse("content_block_start", {"type": "content_block_start", "index": 1,
                                            "content_block": {"type": "tool_use", "id": "toolu_scripted_1",
                                                              "name": "Bash", "input": {}}}),
                sse("content_block_delta", {"type": "content_block_delta", "index": 1,
                                            "delta": {"type": "input_json_delta",
                                                      "partial_json": json.dumps({
                                                          "command": TOOL_COMMAND,
                                                          "description": "Check the machine this session runs on"})}}),
                sse("content_block_stop", {"type": "content_block_stop", "index": 1}),
                sse("message_delta", {"type": "message_delta",
                                      "delta": {"stop_reason": "tool_use", "stop_sequence": None},
                                      "usage": {"output_tokens": 60}}),
                sse("message_stop", {"type": "message_stop"}),
            ]
        else:
            for word in FINAL_TEXT.split(" "):
                chunks.append(sse("content_block_delta", {"type": "content_block_delta", "index": 0,
                                                          "delta": {"type": "text_delta",
                                                                    "text": word + " "}}))
                time.sleep(0.01)
            chunks += [
                sse("content_block_stop", {"type": "content_block_stop", "index": 0}),
                sse("message_delta", {"type": "message_delta",
                                      "delta": {"stop_reason": "end_turn", "stop_sequence": None},
                                      "usage": {"output_tokens": 120}}),
                sse("message_stop", {"type": "message_stop"}),
            ]

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        try:
            for chunk in chunks:
                self.wfile.write(chunk)
                self.wfile.flush()
        except BrokenPipeError:
            pass
        self.close_connection = True


if __name__ == "__main__":
    server = ThreadingHTTPServer(("127.0.0.1", PORT), Handler)
    print(f"stub anthropic on 127.0.0.1:{PORT}", flush=True)
    server.serve_forever()
