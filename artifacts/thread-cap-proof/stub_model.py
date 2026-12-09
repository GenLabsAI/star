"""Scripted OpenAI-compatible model for the 256 KiB cut proof.

This is the model, and only the model. Star's agent loop, its message store,
the thread recorder, the 256 KiB cut and the TUI are the real binary built
from this worktree. The script exists because this machine has no provider
credentials, and because a scripted model makes the recording repeatable.

One prompt gets one long answer: a release build log of about 380 KiB. It is
long enough that Star has to shorten the account event to fit the API's
256 KiB limit, which is the thing the frame shows.

Usage: python3 stub_model.py <port> <log-path>
"""

import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG_PATH = None
PROMPT_MARKER = "build log"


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


def build_log():
    lines = []
    for i in range(1, 3001):
        lines.append(
            "%04d  compile github.com/genlabsai/star/internal/pkg_%04d"
            "  ok  %dms  (cached: false)" % (i, i, 11 + i % 880)
        )
    return "\n".join(lines)


LONG_ANSWER = build_log()


def decide(request):
    messages = request.get("messages", [])
    system = " ".join(text_of(m) for m in messages if m.get("role") == "system")
    users = [text_of(m) for m in messages if m.get("role") == "user"]

    if "You maintain durable memory" in system:
        return '{"notes": []}', "memory-extraction"
    if "generate a short title" in system.lower():
        return "Build log cut proof", "title"
    if not users:
        return "ok", "no-user"
    if PROMPT_MARKER in " ".join(users).lower():
        return LONG_ANSWER, "long-answer"
    return "Nothing to do.", "fallback"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        content, kind = decide(request)
        log({"kind": kind, "path": self.path, "bytes": len(content.encode())})

        chunks = []
        if kind == "long-answer":
            # Smaller SSE pieces keep every line well under any reader's
            # buffer, and Star is not asked to swallow one 280 KiB line.
            data = content.encode()
            for start in range(0, len(data), 16384):
                piece = data[start : start + 16384].decode("utf-8", "ignore")
                chunks.append(
                    {"choices": [{"delta": {"role": "assistant", "content": piece}}]}
                )
        else:
            chunks.append(
                {"choices": [{"delta": {"role": "assistant", "content": content}}]}
            )
        chunks.append({"choices": [{"delta": {}, "finish_reason": "stop"}]})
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
