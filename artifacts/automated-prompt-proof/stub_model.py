"""Scripted OpenAI-compatible model for the automated-prompt live proof.

This is the model, and only the model. Star's scheduler, wakeup dispatcher,
agent loop, transcript and TUI are the real binary built from this worktree.
The machine has no provider credentials, so the model is scripted; every
request is logged so the recording can be audited.

The script covers issue #53:
  - answer the prompt the person typed, and schedule a real repeating
    wakeup 20 seconds out with a prompt no person typed;
  - cancel that schedule and answer the wakeup prompt Star sends by itself.

Usage: python3 stub_model.py <port> <log-path>
"""

import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG_PATH = None

TYPED = "Ship the fix for the flaky release job."
TYPED_REPLY = (
    "Pushed the fix for the flaky release job. The release workflow is "
    "running now."
)
WAKEUP = "Nightly check: report the build status of the release workflow."
WAKEUP_REPLY = (
    "Nightly check: the release workflow finished green. Nothing needs your "
    "attention."
)


def log(event):
    event["at"] = time.strftime("%H:%M:%S")
    with open(LOG_PATH, "a") as f:
        f.write(json.dumps(event) + "\n")


def text_of(message):
    content = message.get("content")
    if isinstance(content, list):
        return " ".join(part.get("text", "") for part in content if isinstance(part, dict))
    return content or ""


def tool_call(name, arguments):
    return {"tool_call": (name, json.dumps(arguments))}


def decide(request):
    messages = request.get("messages", [])
    system = " ".join(text_of(m) for m in messages if m.get("role") == "system")
    users = [text_of(m) for m in messages if m.get("role") == "user"]
    last = users[-1] if users else ""
    after_tool = bool(messages) and messages[-1].get("role") == "tool"

    if "generate a short title" in system.lower():
        return {"content": "Release check"}, "title"
    if after_tool and WAKEUP in last:
        return {"content": WAKEUP_REPLY}, "wakeup-answer"
    if WAKEUP in last:
        return tool_call(
            "schedule_wakeup",
            {"stop": True, "reason": "one nightly check is enough"},
        ), "wakeup-cancel"
    if after_tool:
        return {"content": TYPED_REPLY}, "typed-answer"
    if TYPED in last:
        return tool_call(
            "schedule_wakeup",
            {
                "cron": "@every 20s",
                "reason": "nightly release check",
                "prompt": WAKEUP,
            },
        ), "typed-schedule-wakeup"
    return {"content": "ok"}, "fallback"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        decision, kind = decide(request)
        messages = request.get("messages", [])
        log(
            {
                "kind": kind,
                "user": [text_of(m) for m in messages if m.get("role") == "user"][-1:],
            }
        )

        delta = {"role": "assistant"}
        finish = "stop"
        if "tool_call" in decision:
            name, arguments = decision["tool_call"]
            delta["tool_calls"] = [
                {
                    "index": 0,
                    "id": "call-" + name,
                    "type": "function",
                    "function": {"name": name, "arguments": arguments},
                }
            ]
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
        body = b'{"data": []}'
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
