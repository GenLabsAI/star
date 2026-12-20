#!/usr/bin/env python3
"""Local stand-in model endpoint on the GenlabsAPI chat route.

Serves POST /deca/v1/chat/completions, the same OpenAPI-compatible chat
route GenlabsAPI uses locally. It is only the model; the runner is real.
The first call asks the owner a question through the ACP ask tool. The
second call receives the owner's answer as the tool result and replies.
"""
import json
import os
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
WORK = os.environ.get("PROOF_WORK", os.path.join(HERE, "work"))
LOG = os.path.join(WORK, "model_requests.log")
QUESTION = "Should the fix also cover the refresh route?"
OPTIONS = ["Yes, cover refresh too", "No, keep it small"]


def log(entry):
    entry["at"] = time.strftime("%H:%M:%S")
    with open(LOG, "a") as fh:
        fh.write(json.dumps(entry) + "\n")


def text_of(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return " ".join(str(p.get("text", "")) for p in content if isinstance(p, dict))
    return ""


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

    def reply_stream(self, chunks):
        lines = ["data: " + json.dumps(c) + "\n\n" for c in chunks]
        lines.append("data: [DONE]\n\n")
        body = "".join(lines).encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path.endswith("/models"):
            return self.reply(200, {"data": [{"id": "cloud-demo", "object": "model"}]})
        return self.reply(404, {"error": "not found"})

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length) if length else b"{"
        try:
            req = json.loads(raw or b"{}")
        except ValueError:
            req = {}
        if not self.path.endswith("/chat/completions"):
            log({"route": self.path, "status": 404})
            return self.reply(404, {"error": "not found"})
        messages = req.get("messages", [])
        tools = [t.get("function", {}).get("name") for t in (req.get("tools") or []) if isinstance(t, dict)]
        log({
            "route": self.path,
            "model": req.get("model"),
            "stream": bool(req.get("stream")),
            "tool_names": tools,
            "roles": [m.get("role") for m in messages],
            "last": messages[-1] if messages else None,
        })
        stream = bool(req.get("stream"))
        model = req.get("model", "cloud-demo")
        created = int(time.time())
        tool_result = messages[-1] if messages and messages[-1].get("role") == "tool" else None
        if tool_result is None:
            args = json.dumps({"question": QUESTION, "options": OPTIONS})
            log({"route": self.path, "reply": "ask tool call", "question": QUESTION})
            if stream:
                return self.reply_stream([
                    {"id": "chatcmpl-local-1", "object": "chat.completion.chunk", "created": created, "model": model,
                     "choices": [{"index": 0, "delta": {"role": "assistant", "content": None, "tool_calls": [
                         {"index": 0, "id": "call_ask_1", "type": "function",
                          "function": {"name": "ask", "arguments": args}}]}, "finish_reason": None}]},
                    {"id": "chatcmpl-local-1", "object": "chat.completion.chunk", "created": created, "model": model,
                     "choices": [{"index": 0, "delta": {}, "finish_reason": "tool_calls"}]},
                    {"id": "chatcmpl-local-1", "object": "chat.completion.chunk", "created": created, "model": model,
                     "choices": [], "usage": {"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20}},
                ])
            answer = {
                "id": "chatcmpl-local-1",
                "object": "chat.completion",
                "created": created,
                "model": model,
                "choices": [{
                    "index": 0,
                    "message": {
                        "role": "assistant",
                        "content": None,
                        "tool_calls": [{
                            "id": "call_ask_1",
                            "type": "function",
                            "function": {"name": "ask", "arguments": args},
                        }],
                    },
                    "finish_reason": "tool_calls",
                }],
                "usage": {"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20},
            }
            return self.reply(200, answer)
        try:
            picked = json.loads(tool_result.get("content") or "{}")
        except ValueError:
            picked = {"answer": text_of(tool_result.get("content"))}
        label = picked.get("label") or picked.get("answer") or "Yes, cover refresh too"
        extra = " Patching the login form and its refresh route now." if "refresh" in str(label).lower() else " Patching the login form now."
        reply = f"Thanks, I have the answer: {label}.{extra}"
        log({"route": self.path, "reply": reply})
        if stream:
            mid = len(reply) // 2
            return self.reply_stream([
                {"id": "chatcmpl-local-2", "object": "chat.completion.chunk", "created": created, "model": model,
                 "choices": [{"index": 0, "delta": {"role": "assistant", "content": reply[:mid]}, "finish_reason": None}]},
                {"id": "chatcmpl-local-2", "object": "chat.completion.chunk", "created": created, "model": model,
                 "choices": [{"index": 0, "delta": {"content": reply[mid:]}, "finish_reason": None}]},
                {"id": "chatcmpl-local-2", "object": "chat.completion.chunk", "created": created, "model": model,
                 "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]},
                {"id": "chatcmpl-local-2", "object": "chat.completion.chunk", "created": created, "model": model,
                 "choices": [], "usage": {"prompt_tokens": 30, "completion_tokens": 18, "total_tokens": 48}},
            ])
        answer = {
            "id": "chatcmpl-local-2",
            "object": "chat.completion",
            "created": created,
            "model": model,
            "choices": [{
                "index": 0,
                "message": {"role": "assistant", "content": reply},
                "finish_reason": "stop",
            }],
            "usage": {"prompt_tokens": 30, "completion_tokens": 18, "total_tokens": 48},
        }
        return self.reply(200, answer)


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8970
    open(LOG, "a").close()
    print("local model endpoint on", port, flush=True)
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
