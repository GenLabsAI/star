#!/usr/bin/env python3
"""Local OpenAI-compatible model stub for the local turn in the proof."""
import json
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        pass

    def reply(self, status, payload):
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path.endswith("/models"):
            return self.reply(200, {"data": [{"id": "cloud-demo", "object": "model"}]})
        return self.reply(404, {"error": "not found"})

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length) if length else b"{}"
        try:
            req = json.loads(raw or b"{}")
        except ValueError:
            req = {}
        if not self.path.endswith("/chat/completions"):
            return self.reply(404, {"error": "not found"})
        blob = json.dumps(req.get("messages", []))
        if "title" in blob.lower() and not req.get("tools"):
            text = "Local Watchtower session"
        elif "Remember the proof word" in blob:
            text = "OK"
        else:
            text = "OK"
        delta = {"role": "assistant", "content": text}
        first = json.dumps({"choices": [{"delta": delta}]})
        last = json.dumps({"choices": [{"delta": {}, "finish_reason": "stop"}]})
        data = ("data: %s\n\ndata: %s\n\ndata: [DONE]\n\n" % (first, last)).encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8978
    print("model stub on", port, flush=True)
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
