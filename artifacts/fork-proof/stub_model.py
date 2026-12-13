"""Scripted OpenAI-compatible model for the fork proof recording.

This is the model, and only the model. Star's fork command, its session
store, its message copy, its TUI and the cloud/agent flags are the real
binary built from this worktree. The script exists because this machine
has no provider credentials, and because a scripted model makes the
recording repeatable.

The story the script tells:

- The first session asks which retry approach to take and is answered with
  approach A.
- The fork is asked for approach B. If the fork really carries the earlier
  turns, the request for B arrives with the question and answer A in front
  of it, and every request is logged so that can be checked.
- The original is asked for one more test and is answered on approach A
  again, so the two conversations give different answers from the same
  starting point.

Usage: python3 stub_model.py <port> <log-path>
"""

import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG_PATH = None

QUESTION = "which retry approach should we take for the checkout flow"
ANSWER_A = "Approach A: keep the retry loop and add a backoff."
FORK_PROMPT = "switch to approach b: use idempotency keys on the charge"
FORK_ANSWER = "Approach B: use idempotency keys on the charge."
ORIGINAL_PROMPT = "add one more test to this approach"
ORIGINAL_ANSWER = "Approach A still: the new test covers the backoff cap."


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


def decide(request):
    messages = request.get("messages", [])
    system = " ".join(text_of(m) for m in messages if m.get("role") == "system")
    users = [text_of(m) for m in messages if m.get("role") == "user"]

    # Post-turn memory extraction and title generation are separate,
    # tool-free questions. Answer both so the recording is not held up.
    if "You maintain durable memory" in system:
        return '{"notes": []}', "memory-extraction"
    if "generate a short title" in system.lower():
        return "Checkout retries", "title"
    if not users:
        return "ok", "no-user"

    everything = " | ".join(text_of(m) for m in messages).lower()
    newest = users[-1].lower()

    # The fork's request must carry the copied turns, the question as a user
    # message and A as the assistant reply, so ask for both.
    carried = QUESTION in everything and ANSWER_A.lower() in everything

    if FORK_PROMPT in newest:
        return FORK_ANSWER, "fork-answer" if carried else "fork-no-context"
    if ORIGINAL_PROMPT in newest:
        return ORIGINAL_ANSWER, "original-answer"
    if QUESTION in newest:
        return ANSWER_A, "first-answer"
    return "Nothing to do.", "fallback"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        content, kind = decide(request)
        users = [
            text_of(m) for m in request.get("messages", []) if m.get("role") == "user"
        ]
        everything = " | ".join(
            text_of(m) for m in request.get("messages", [])
        ).lower()
        log(
            {
                "kind": kind,
                "user_messages": users,
                "roles": [m.get("role") for m in request.get("messages", [])],
                "carried_question": QUESTION in everything,
                "carried_answer_a": ANSWER_A.lower() in everything,
                "content": content,
            }
        )

        chunks = [
            {"choices": [{"delta": {"role": "assistant", "content": content}}]},
            {"choices": [{"delta": {}, "finish_reason": "stop"}]},
        ]
        body = "".join("data: %s\n\n" % json.dumps(c) for c in chunks)
        body += "data: [DONE]\n\n"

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
