"""Scripted OpenAI-compatible model for the monitor proof recording.

This is the model, and only the model. Star's agent loop, its tool list, the
monitor tool, the background job report and the TUI are the real binary built
from the worktree (before runs use the binary built from the base commit).
This machine has no provider credentials, so the model is scripted; every
request is logged to requests.jsonl so the recording can be audited
afterwards.

The script covers the issue #45 proof:
  - start a watch with the monitor tool;
  - answer a question the user asks while the watch runs;
  - report the exit when Star wakes the agent with the monitor result.

Usage: python3 stub_model.py <port> <log-path>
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
    users = [text_of(m) for m in messages if m.get("role") == "user"]
    last = users[-1] if users else ""
    last_role = messages[-1].get("role") if messages else ""
    results = " ".join(text_of(m) for m in messages if m.get("role") == "tool")
    system = " ".join(text_of(m) for m in messages if m.get("role") == "system")

    if "generate a short title" in system.lower():
        return {"content": "Monitor proof"}, "title"

    # The exit report: either the old hidden wakeup or the job report sent
    # when the monitor's command exits. Both are accepted so the scripted model
    # can drive the before and after binaries.
    is_exit = (
        ("Star's monitor" in last and "finished" in last)
        or ("<job-report" in last and "dev server" in last)
    )
    if is_exit:
        return {
            "content": "The dev server exited: it was killed while I was watching "
            "it, so the server is gone. It had printed \"dev server listening on "
            ":3000\" before that."
        }, "monitor-exited"

    if last_role == "tool":
        if "watching monitor" in results:
            return {
                "content": "Watching job. The server is in the background; I will "
                "tell you the moment it exits."
            }, "watch-started"
        return {"content": "ok"}, "after-tool"

    if "watch it" in last.lower() or "dev server" in last.lower():
        marker = os.environ.get("STAR_PROOF_MARKER", "monitor45devserver")
        command = (
            "python3 -c 'import time;print(\"dev server listening on :3000\", "
            f"flush=True);time.sleep(600);print(\"{marker}\")'"
        )
        return {
            "tool_call": (
                "monitor",
                json.dumps({"command": command, "description": "Watch the dev server"}),
            )
        }, "start-monitor"

    if "port" in last.lower():
        return {
            "content": "It listens on :3000. The monitor is still running, so I "
            "will tell you when it exits."
        }, "midrun-answer"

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
                "tools": [t.get("function", {}).get("name", "") for t in request.get("tools", [])],
                "user": [text_of(m) for m in messages if m.get("role") == "user"][-1:],
                "last_tool_result": [
                    text_of(m)[:300] for m in messages if m.get("role") == "tool"
                ][-1:],
            }
        )
        if kind == "midrun-answer":
            delay = float(os.environ.get("STAR_PROOF_ANSWER_DELAY", "0"))
            if delay > 0:
                time.sleep(delay)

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
