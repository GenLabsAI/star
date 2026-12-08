"""Scripted OpenAI-compatible model for the monitor proof recording.

This is the model, and only the model. Star's agent loop, its effective tool
list, the monitor tool, the background shell, the wakeups and the TUI are the
real binary built from this worktree. This machine has no provider
credentials, so the model is scripted; every request is logged to
requests.jsonl so the recording can be audited afterwards.

The script covers two stages:
  failure - ask for the regression test as a bash tool call.
  watch   - answer the "start the dev server and watch it" prompt with a
            monitor tool call, then answer the monitor's own wakeups. The
            process is killed from outside Star (see cast.py), so the exit
            report can only come from the wakeup the monitor publishes.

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


def tool_calls(messages):
    calls = []
    for message in messages:
        for call in message.get("tool_calls") or []:
            function = call.get("function", {})
            calls.append((function.get("name", ""), function.get("arguments", "")))
    return calls


def decide(request):
    messages = request.get("messages", [])
    tools = [t.get("function", {}).get("name", "") for t in request.get("tools", [])]
    users = [text_of(m) for m in messages if m.get("role") == "user"]
    last = users[-1] if users else ""
    last_role = messages[-1].get("role") if messages else ""
    results = " ".join(text_of(m) for m in messages if m.get("role") == "tool")

    if "generate a short title" in " ".join(
        text_of(m) for m in messages if m.get("role") == "system"
    ).lower():
        return {"content": "Monitor proof"}, "title"

    # The monitor's own wakeups arrive as the turn's prompt.
    if "<monitor_exited" in last:
        return {
            "content": "The dev server exited: the monitor reported "
            "`<monitor_exited>` for the job, so the process I was watching is "
            "gone. It did not exit cleanly on its own, so treat it as killed."
        }, "monitor-exited"
    if "<monitor_output" in last:
        return {"content": "The dev server is up: it printed \"dev server listening on :3000\"."}, "monitor-output"

    # A tool result always belongs to a call this script already made, so it
    # must be answered before the original user prompt is looked at again.
    if last_role == "tool":
        if "not in its effective set" in results:
            return {
                "content": "The regression test fails: the monitor tool is not in "
                "the coder's effective tool list, so it never reaches the model."
            }, "test-failed"
        if "Started monitor" in results:
            return {
                "content": "Watching job. The server is in the background; I will "
                "tell you the moment it exits."
            }, "watch-started"
        return {"content": "ok"}, "after-tool"

    if "regression test" in last:
        repo = os.environ.get("STAR_PROOF_REPO", ".")
        command = (
            f"cd {repo} && go test ./internal/agent -count=1 "
            "-run TestCoderAgentCanMonitorBackgroundProcesses"
        )
        return {
            "tool_call": ("bash", json.dumps({"command": command, "description": "Run the monitor regression test"}))
        }, "run-test"

    if "watch it" in last.lower() or "dev server" in last.lower():
        marker = os.environ.get("STAR_PROOF_MARKER", "monitor45devserver")
        command = (
            "python3 -c 'import time;print(\"dev server listening on :3000\", "
            f"flush=True);time.sleep(600);print(\"{marker}\")'"
        )
        return {
            "tool_call": (
                "monitor",
                json.dumps(
                    {
                        "command": command,
                        "description": "Watch the dev server",
                    }
                ),
            )
        }, "start-monitor"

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
                "last_tool_call": tool_calls(messages)[-1:],
                "last_tool_result": [
                    text_of(m)[:300] for m in messages if m.get("role") == "tool"
                ][-1:],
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
