#!/usr/bin/env python3
"""A tiny OpenAI-compatible streaming server that replays a scripted turn.

Turn shape: bash (long output) -> write (code panel) -> final text. It exists
so the TUI can be driven into the states the owner screenshotted without a
real model behind it.
"""

import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LONG_OUTPUT = "\n".join(
    f"line {i:02d}: the assistant is checking the pipeline stage {i}"
    for i in range(1, 121)
)

PANEL_BODY = """# The "lift" experiment prompt

Give this to any AI coding agent with shell + Python. It builds a
cheap, auto-graded version of the FrontierSWE notebook-compression
task and runs the 3-cell comparison (inkling solo, deepseek solo,
alternating) to test whether two LLMs taking turns beats both
solos.

---

You are testing a hypothesis: "Do two LLMs take turns to lift each
other above both of their solo scores?"
"""

CALLS = [
    {
        "name": "bash",
        "args": {
            "description": "List pipeline stages",
            "command": "for i in $(seq 1 40); do echo line $i; done",
        },
        "result_hint": LONG_OUTPUT,
    },
    {
        "name": "bash",
        "args": {"description": "Show status", "command": "git status --short"},
        "result_hint": " M internal/auth/middleware.go\n?? internal/auth/token.go",
    },
    {
        "name": "view",
        "args": {"file_path": "/tmp/proj/README.md"},
        "result_hint": "README",
    },
    {
        "name": "glob",
        "args": {"pattern": "**/*.go"},
        "result_hint": "main.go",
    },
    {
        "name": "bash",
        "args": {"description": "Recent commits", "command": "git log --oneline -5"},
        "result_hint": "abc123 first\ndef456 second",
    },
    {
        "name": "bash",
        "args": {"description": "Show diff stat", "command": "git diff --stat"},
        "result_hint": " 1 file changed, 12 insertions(+)",
    },
    {
        "name": "write",
        "args": {
            "file_path": "/tmp/proj/lift_experiment_prompt.md",
            "content": PANEL_BODY,
        },
        "result_hint": "Wrote lift_experiment_prompt.md",
    },
]

FINAL = (
    "Saved. Here's the plan I encoded:\n\n"
    "* **Repo-based:** clone `frontier-swe-v2` and run the "
    "`notebook-compression` task with the exact 2**u-1 curve and round-trip "
    "rules from the repo's `compute_reward.py` / `verify.py`.\n"
    "* **No Docker** (since we're on Windows): the agent simulates the `/app` "
    "workspace and runs the scorer locally as a stand-in.\n"
    "* **2 cells** (per your instructions):\n"
    "  1. `agnes_solo` -- Agnes alone, up to 8 improvement rounds.\n"
    "  2. `alternating` -- Inklings-Agnes, 6 rounds, with undo rights.\n"
    "* **Inkling solo is borrowed**, not re-run -- it cites the leaderboard's "
    "notebook-compression mean (0.421, runs 0).\n"
)


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path.endswith("/models"):
            body = json.dumps(
                {"data": [{"id": "deca-2.6-mini", "object": "model"}]}
            ).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self.send_response(404)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length)
        try:
            req = json.loads(raw or b"{}")
        except json.JSONDecodeError:
            req = {}

        remote = str(self.headers.get("X-Fake-Step", ""))
        with open("/tmp/fake-agent.log", "a") as f:
            f.write(f"POST {self.path} step={remote}\n")

        # Count tool results in the conversation to pick the next step.
        msgs = req.get("messages", [])
        tool_results = [
            m for m in msgs if isinstance(m, dict) and m.get("role") == "tool"
        ]
        step = len(tool_results)

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()

        def send(obj):
            self.wfile.write(f"data: {json.dumps(obj)}\n\n".encode())
            self.wfile.flush()

        base = {
            "id": "chatcmpl-fake",
            "object": "chat.completion.chunk",
            "created": int(time.time()),
            "model": "deca-2.6-mini",
        }

        if step < len(CALLS):
            call = CALLS[step]
            chunk = dict(base)
            chunk["choices"] = [
                {
                    "index": 0,
                    "delta": {
                        "role": "assistant",
                        "tool_calls": [
                            {
                                "index": 0,
                                "id": f"call_{step + 1}",
                                "type": "function",
                                "function": {
                                    "name": call["name"],
                                    "arguments": json.dumps(call["args"]),
                                },
                            }
                        ],
                    },
                    "finish_reason": None,
                }
            ]
            send(chunk)
        else:
            for i in range(0, len(FINAL), 24):
                chunk = dict(base)
                chunk["choices"] = [
                    {
                        "index": 0,
                        "delta": {"content": FINAL[i : i + 24]},
                        "finish_reason": None,
                    }
                ]
                send(chunk)
                time.sleep(0.01)

        done = dict(base)
        done["choices"] = [{"index": 0, "delta": {}, "finish_reason": "stop"}]
        if step < len(CALLS):
            done["choices"][0]["finish_reason"] = "tool_calls"
        send(done)
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()
        self.close_connection = True


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8899
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
