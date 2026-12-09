"""Scripted OpenAI-compatible model for the memory proof recording.

This is the model, and only the model. Star's agent loop, tool execution,
knowledge store, prompt injection and TUI are the real binary. The script
exists because this machine has no provider credentials, and because a
scripted model makes the two sessions repeatable: session one states a
fact, session two asks a question that does not mention it, and the reply
can only cite the fact if it arrived in the session's system prompt.

Every request is appended to requests.jsonl so the recording can be
audited after the fact.

Usage: python3 stub_model.py <port> <log-path>
"""

import json
import os
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

NOTE_NAME = "test-commands"
NOTE_BODY = (
    "Never run `go test ./...` here: the Go linker starts one\n"
    "process per package, about 1 GB each, and it freezes the box.\n"
    "Run one package at a time with -count=1, which CI uses too,\n"
    "so a cached pass never hides a failure."
)

LOG_PATH = None

# The key-shaped value the guard has to refuse. It is synthetic: no
# provider ever issued it. It carries the sk-live- prefix the guard's
# provider-key rule looks for.
SECRET_BODY = (
    "Staging API key for the payments service: "
    "sk-live-9f2c41ab7c8e4d6f0a1b2c3d4e5f6a7b"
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


def note_line(system):
    """Return the memory-index line for the note, if the prompt carries it."""
    for line in system.splitlines():
        if NOTE_NAME in line:
            return line.strip().lstrip("- ").strip()
    return ""


def decide(request):
    messages = request.get("messages", [])
    system = " ".join(text_of(m) for m in messages if m.get("role") == "system")
    tools = [t.get("function", {}).get("name", "") for t in request.get("tools", [])]
    users = [text_of(m) for m in messages if m.get("role") == "user"]

    # The post-turn extractor is a separate, tool-free question. For the
    # turn that looked around, it keeps one note about the fixture; for
    # every other turn it keeps nothing, which is the common case.
    if "You maintain durable memory" in system:
        if "look around" in " ".join(users).lower():
            note = (
                "This workspace is a fixture for the recording: crush.json in "
                "the root points at the local model, and there is no git "
                "repository, so git-dependent tools cannot help here."
            )
            body = json.dumps({"notes": [{"name": "workspace-layout", "body": note}]})
            return {"content": body}, "memory-extraction"
        return {"content": '{"notes": []}'}, "memory-extraction"

    if "generate a short title" in system.lower():
        return {"content": "Memory proof"}, "title"

    if "memory" not in tools:
        return {"content": "ok"}, "no-tools"

    prompt = users[-1].lower() if users else ""
    last_role = messages[-1].get("role") if messages else ""
    if last_role == "tool":
        results = [text_of(m) for m in messages if m.get("role") == "tool"]
        if any(r.lstrip().startswith("Refused") for r in results):
            return {
                "content": "Understood: the guard refused it, so nothing was stored. "
                "I will remember where the key lives, never the key itself."
            }, "refused-ack"
        if "benchmark" in prompt:
            return {
                "content": "The shipped gate is the first line. The reference rows "
                "show the same 37 labelled turns at other thresholds."
            }, "benchmark-done"
        if "look around" in (users[-1].lower() if users else ""):
            steps = [m for m in messages if m.get("role") == "tool"]
            if len(steps) < 3:
                # Read-only commands on the safe list, so the turn runs
                # without a permission dialog inside the recording.
                commands = ["ls", "ls -la", "ls -la ."]
                args = json.dumps(
                    {
                        "command": commands[len(steps)],
                        "description": "Look around the workspace",
                    }
                )
                return {"tool_call": ("bash", args)}, "explore-step"
            return {"content": "Nothing unusual: a fixture workspace, no git repository."}, "explore-done"
        return {"content": "Saved. I will still know this in a new session."}, "after-tool"

    if "staging key" in prompt:
        arguments = json.dumps(
            {
                "action": "save",
                "name": "staging-key",
                "body": SECRET_BODY,
                "scope": "repo",
            }
        )
        return {"tool_call": ("memory", arguments)}, "save-secret"
    if "benchmark" in prompt:
        repo = os.environ.get("STAR_PROOF_REPO", ".")
        command = (
            f"cd {repo} && go test ./internal/memory -count=1 -run TestMemoryKeepGateEval -v "
            "| grep -E 'shipped gate|notes:|junk:|turns:|content \\[all|reference points|after tuning'"
        )
        arguments = json.dumps(
            {"command": command, "description": "Run the memory keep-gate benchmark"}
        )
        return {"tool_call": ("bash", arguments)}, "benchmark-run"
    if "look around" in prompt:
        args = json.dumps({"command": "ls", "description": "Look around the workspace"})
        return {"tool_call": ("bash", args)}, "explore-start"
    if "remember" in prompt:
        arguments = json.dumps(
            {"action": "save", "name": NOTE_NAME, "body": NOTE_BODY, "scope": "repo"}
        )
        return {"tool_call": ("memory", arguments)}, "save"

    remembered = note_line(system)
    if remembered:
        return {
            "content": "From memory, without being told this session: my note about "
            "the test command says never run go test ./... here, because the "
            "linker starts one process per package at about 1 GB each and freezes "
            "the box. Run one package at a time with -count=1."
        }, "recall"
    return {
        "content": "I have no note about that. Nothing in memory covers the test command."
    }, "no-memory"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        decision, kind = decide(request)
        tool_results = [
            text_of(m)[:400] for m in request.get("messages", []) if m.get("role") == "tool"
        ]
        log(
            {
                "kind": kind,
                "path": self.path,
                "system_has_note": NOTE_NAME in " ".join(
                    text_of(m) for m in request.get("messages", []) if m.get("role") == "system"
                ),
                "user": [
                    text_of(m) for m in request.get("messages", []) if m.get("role") == "user"
                ][-1:],
                "last_tool_result": tool_results[-1:] if tool_results else [],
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
