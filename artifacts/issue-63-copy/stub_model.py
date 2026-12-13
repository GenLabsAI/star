"""Scripted OpenAI-compatible model for the issue #63 copy recording.

This is the model, and only the model. Star's TUI, its copy command and its
clipboard code are the real binary built from this worktree. The script
exists because the proof machine has no provider credentials.

The reply is fixed and deliberately contains the three shapes the issue
names: a short command, a diff and a paragraph of prose. Every request is
appended to the log so the recording can be audited afterwards.

Usage: python3 stub_model.py <port> <log-path>
"""

import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG_PATH = None

REPLY = """\
Here is the whole answer, so there is something to copy.

Run the copy test with this command:

go test ./internal/ui/common -run TestCopy -count=1

And here is the diff it should produce:

    -old line
    +new line

The paragraph after the diff is long enough that the terminal wraps it
across more than one row at the width of this recording.
"""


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

    if "generate a short title" in system.lower():
        return "Copy proof", "title"

    return REPLY, "reply"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        content, kind = decide(request)
        log(
            {
                "kind": kind,
                "path": self.path,
                "user": [
                    text_of(m)
                    for m in request.get("messages", [])
                    if m.get("role") == "user"
                ][-1:],
            }
        )

        delta = {"role": "assistant", "content": content}
        first = json.dumps({"choices": [{"delta": delta}]})
        last = json.dumps(
            {"choices": [{"delta": {}, "finish_reason": "stop"}]}
        )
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
