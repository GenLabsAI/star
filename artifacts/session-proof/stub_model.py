"""Scripted OpenAI-compatible model for the thread proof.

The model is scripted; Star itself is the real binary built from this
worktree. Every request is logged so the recording can be audited.

The script: on a prompt it runs `pwd` with the bash tool, then reports
where the thread is working. That makes the turn prove which directory
the tools really run in.
"""

import json
import os
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG_PATH = None


def log(event):
    event["at"] = time.strftime("%H:%M:%S")
    with open(LOG_PATH, "a") as f:
        f.write(json.dumps(event) + "\n")


def text_of(message):
    content = message.get("content")
    if isinstance(content, list):
        return " ".join(part.get("text", "") for part in content if isinstance(part, dict))
    return content or ""


def decide(request):
    messages = request.get("messages", [])
    system = " ".join(text_of(m) for m in messages if m.get("role") == "system")
    if "generate a short title" in system.lower():
        return {"content": "Thread proof"}, "title"

    last_role = messages[-1].get("role") if messages else ""
    if last_role == "tool":
        return {
            "content": "Done. I ran `pwd`; this thread is working in the directory shown above."
        }, "after-tool"

    return {
        "tool_call": ("bash", json.dumps({"command": "pwd", "description": "Show the working directory"}))
    }, "pwd"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        decision, kind = decide(request)
        messages = request.get("messages", [])
        log({
            "kind": kind,
            "user": [text_of(m) for m in messages if m.get("role") == "user"][-1:],
            "last_tool_result": [text_of(m)[:200] for m in messages if m.get("role") == "tool"][-1:],
        })

        delta = {"role": "assistant"}
        finish = "stop"
        if "tool_call" in decision:
            name, arguments = decision["tool_call"]
            delta["tool_calls"] = [{
                "index": 0,
                "id": "call-" + name,
                "type": "function",
                "function": {"name": name, "arguments": arguments},
            }]
            finish = "tool_calls"
        else:
            delta["content"] = decision["content"]

        first = json.dumps({"choices": [{"delta": delta}]})
        last = json.dumps({"choices": [{"delta": {}, "finish_reason": finish}]})
        body = "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n" % (first, last)

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body.encode())

    def do_GET(self):
        body = json.dumps({"data": [{"id": "mock-model", "object": "model"}]}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def main():
    global LOG_PATH
    port = int(sys.argv[1])
    LOG_PATH = sys.argv[2]
    open(LOG_PATH, "w").close()
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()


if __name__ == "__main__":
    main()
