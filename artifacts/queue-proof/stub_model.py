"""Scripted OpenAI-compatible model for the issue 64 queue proof recording.

This is the model, and only the model. Star's agent loop, its tool
execution, its message queue, its steering path and its TUI are the real
binary built from this worktree. The script exists because this machine
has no provider credentials, and because a scripted model makes the two
recordings repeatable.

The script is written so the story can be checked rather than believed:

- The first request streams a sentence and then a slow bash tool call.
  That gives the harness a wide window to type while the turn is running.
- The next request is inspected for a user message that arrived after a
  tool result. That can only be a message folded into the running turn,
  which is steering. If it carries the correction, the model says it is
  changing course, then reads the corrected file.
- A queued message must arrive as its own request, as a turn that starts
  after the first one ended. If instead it is folded into the running
  turn, the stub says so out loud and logs `queued-was-steered`, so a
  broken build cannot quietly pass as a good recording.

Every request is appended to the log path given on the command line, so
the recording can be audited afterwards.

Usage: python3 stub_model.py <port> <log-path>
"""

import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG_PATH = None

# The correction the harness types while the turn is running. The stub
# looks for this marker in a user message that arrived after a tool
# result.
CORRECTION_MARKER = "wrong file, this is the login path"

# The message the queue recording holds with alt+enter.
QUEUED_MARKER = "also update the changelog"


def log(event):
    event["at"] = time.strftime("%H:%M:%S")
    with open(LOG_PATH, "a") as f:
        f.write(json.dumps(event) + "\n")


def text_of(message):
    content = message.get("content")
    if isinstance(content, list):
        return " ".join(
            part.get("text", "") for part in content if isinstance(part, dict)
        )
    return content or ""


def tool_call(name, arguments):
    return {"tool_call": (name, json.dumps(arguments))}


def tool_text(messages):
    return " | ".join(
        text_of(m) for m in messages if m.get("role") == "tool"
    )


def decide(request):
    messages = request.get("messages", [])
    roles = [m.get("role") for m in messages]
    system = " ".join(text_of(m) for m in messages if m.get("role") == "system")
    tools = [t.get("function", {}).get("name", "") for t in request.get("tools", [])]
    users = [text_of(m) for m in messages if m.get("role") == "user"]

    # Post-turn memory extraction and title generation are separate,
    # tool-free questions. Answer both so the recording is not held up.
    if "You maintain durable memory" in system:
        return {"content": '{"notes": []}'}, "memory-extraction"
    if "generate a short title" in system.lower():
        return {"content": "Queue edit proof"}, "title"
    if not users:
        return {"content": "ok"}, "no-user"

    last_asst = max(
        (i for i, role in enumerate(roles) if role == "assistant"), default=-1
    )
    last_tool = max(
        (i for i, role in enumerate(roles) if role == "tool"), default=-1
    )
    last_user = max(
        (i for i, role in enumerate(roles) if role == "user"), default=-1
    )
    # The trail ends in a tool result whose caller is the last assistant
    # message, and a user message came after it. That is a message folded
    # into the running turn: steering. A message in a new turn arrives
    # after the previous turn's final assistant text, so it is not counted
    # here.
    steered = last_tool > last_asst and last_user > last_tool
    newest = users[-1]
    mid_turn = newest if steered else ""
    everything = " | ".join(users)
    has_correction = CORRECTION_MARKER in everything
    tool_output = tool_text(messages)
    # A grep of one file prints no filename, so look for the code too.
    read_session = (
        "type Session struct" in tool_output
        or "session.go:" in tool_output
        or "func (s Session) Expired" in tool_output
    )

    # A queued message that got folded into the running turn. Say so, so
    # the frame shows the wrong thing rather than hiding it.
    if QUEUED_MARKER in mid_turn:
        return {
            "content": "The changelog request arrived inside the running "
            "turn instead of waiting for it."
        }, "queued-was-steered"

    # The queued turn, run on its own after the first one ended.
    if QUEUED_MARKER in newest:
        return {
            "content": "Queued message ran as its own turn: added the "
            "CHANGELOG entry under Unreleased."
        }, "queued-turn"

    # A correction folded into the running turn: say the course changed
    # right away, then read the file the user named.
    if CORRECTION_MARKER in mid_turn:
        if "bash" in tools:
            # The command sleeps, so the row stays on screen long enough
            # for a still that shows the turn working in the new file.
            return {
                "content": "Course corrected: dropping the API handlers "
                "and following the login path into "
                "internal/auth/session.go.",
                "tool_call": (
                    "bash",
                    json.dumps(
                        {
                            "command": "sleep 3 && grep -n Expired "
                            "internal/auth/session.go",
                            "description": "Check the login session path",
                        }
                    ),
                ),
            }, "course-corrected-read"
        return {
            "content": "The expiry check in that file returns before the "
            "session refresh, so a refreshed cookie is rejected."
        }, "course-corrected-done"

    # A steering message that is not the correction (defensive): show it
    # was received mid-turn.
    if steered:
        return {
            "content": "Received mid-turn: %s" % newest[:160]
        }, "steered-other"

    # A tool result and no fold in this step: either the corrected file
    # was read, or the turn carried on without a correction.
    if last_tool >= 0:
        if read_session:
            return {
                "content": "The expiry check in that file returns before "
                "the session refresh, so a refreshed cookie is rejected."
            }, "read-done"
        return {
            "content": "No correction arrived while the turn ran, so I "
            "kept going with the API handlers."
        }, "no-correction"

    # First turn: hold a tool slot so the user has time to type into the
    # running turn.
    if "login fails" in newest.lower():
        if "bash" in tools:
            return {
                "content": "Reading the auth path first.",
                "tool_call": (
                    "bash",
                    json.dumps(
                        {
                            "command": "sleep 14 && grep -rn login internal/api | head -20",
                            "description": "Search the login path",
                        }
                    ),
                ),
            }, "first-bash"
        return {"content": "Reading the auth path first."}, "first-no-bash"

    return {"content": "Nothing to do."}, "fallback"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        decision, kind = decide(request)
        content = decision.get("content") or ""
        roles = [m.get("role") for m in request.get("messages", [])]
        users = [
            text_of(m) for m in request.get("messages", []) if m.get("role") == "user"
        ]
        log(
            {
                "kind": kind,
                "path": self.path,
                "roles": roles,
                "user_messages": users,
                "correction_delivered": CORRECTION_MARKER in " | ".join(users),
                "queued_delivered": QUEUED_MARKER in " | ".join(users),
                "content": content,
            }
        )

        # A response may carry text and a tool call in the same turn: the
        # text streams first, so the screen shows it before the tool runs.
        finish = "stop"
        chunks = []
        if "tool_call" in decision:
            name, arguments = decision["tool_call"]
            if decision.get("content"):
                chunks.append(
                    {"choices": [{"delta": {"role": "assistant", "content": decision["content"]}}]}
                )
            chunks.append(
                {
                    "choices": [
                        {
                            "delta": {
                                "tool_calls": [
                                    {
                                        "index": 0,
                                        "id": "call-" + name,
                                        "type": "function",
                                        "function": {
                                            "name": name,
                                            "arguments": arguments,
                                        },
                                    }
                                ]
                            }
                        }
                    ]
                }
            )
            finish = "tool_calls"
        else:
            chunks.append(
                {"choices": [{"delta": {"role": "assistant", "content": decision["content"]}}]}
            )
        chunks.append({"choices": [{"delta": {}, "finish_reason": finish}]})
        body = "".join("data: %s\n\n" % json.dumps(c) for c in chunks) + "data: [DONE]\n\n"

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
