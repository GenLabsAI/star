#!/usr/bin/env python3
"""A scripted OpenAI-compatible model, used only to drive a proof recording.

There is no model credential on the machine that produced the recording, so
this server stands in for the LLM. It speaks the OpenAI Responses API, which
is what Star's openai provider calls, and answers with a fixed sequence of
`browser` tool calls. Everything below the model is real: Star's agent loop,
the browser tool, the CLI bridge, Chromium and the app.

The model plays one scenario: navigate to the login page, look at it, fill the
form, submit, wait for the signed-in page, screenshot it, then report.
"""

import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1] if len(sys.argv) > 1 else 8899)
APP_URL = sys.argv[2] if len(sys.argv) > 2 else "http://127.0.0.1:8799/login"
EMAIL = "ada@example.com"
PASSWORD = "correct horse battery staple"

# One step per assistant turn; the index is how many tool results have come
# back so far, which is exactly how far the scenario has progressed.
STEPS = [
    ("Opening the login page in the browser.", "navigate", {"url": APP_URL}),
    ("Reading the form so I can address its fields.", "snapshot", {}),
    ("Filling the email field.", "fill", {"ref": "#email", "text": EMAIL}),
    ("Filling the password field.", "fill", {"ref": "#password", "text": PASSWORD}),
    ("Submitting the form.", "click", {"ref": "#submit"}),
    ("Waiting for the signed-in page.", "wait", {"text": "Signed in"}),
    ("Capturing a screenshot of the result.", "screenshot", {}),
]

FINAL = (
    "Verified end to end in the browser: the login form accepted the "
    "credentials, the app set a session cookie and redirected to the "
    "dashboard, and the dashboard rendered \"Signed in\" for "
    f"{EMAIL}. The screenshot above is the signed-in page, taken after the "
    "redirect rather than from source."
)


def finished_tool_calls(items):
    return sum(1 for it in items if it.get("type") == "function_call_output")


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_GET(self):
        path = self.path.split("?")[0].rstrip("/")
        print("GET", path, flush=True)
        if path.endswith("/models"):
            return self.json(200, {"data": [{"id": "scripted", "object": "model"}]})
        self.json(404, {"error": "not found"})

    def do_POST(self):
        length = int(self.headers.get("content-length") or 0)
        body = json.loads(self.rfile.read(length) or b"{}")
        path = self.path.split("?")[0].rstrip("/")
        print("POST", path, "stream=", body.get("stream"), flush=True)

        if not path.endswith("/responses"):
            return self.json(404, {"error": "not found"})

        items = body.get("input") or []
        step = finished_tool_calls(items)
        stream = bool(body.get("stream"))

        if step >= len(STEPS):
            return self.response(FINAL, None, "resp_final", stream)
        text, action, args = STEPS[step]
        call = {
            "id": "fc_%d" % (step + 1),
            "call_id": "call_%d" % (step + 1),
            "name": "browser",
            "arguments": json.dumps({"action": action, **args}),
        }
        return self.response(text, call, "resp_%d" % (step + 1), stream)

    # -- Responses API shapes --------------------------------------------
    def response(self, text, call, response_id, stream):
        now = int(time.time())
        output = []
        if call:
            output.append({
                "type": "function_call",
                "id": call["id"],
                "call_id": call["call_id"],
                "name": call["name"],
                "arguments": call["arguments"],
                "status": "completed",
            })
        else:
            output.append({
                "type": "message",
                "id": "msg_final",
                "role": "assistant",
                "status": "completed",
                "content": [{"type": "output_text", "text": text}],
            })

        completed = {
            "type": "response.completed",
            "response": {
                "id": response_id,
                "object": "response",
                "created_at": now,
                "status": "completed",
                "model": "scripted",
                "output": output,
                "incomplete_details": None,
                "usage": {"input_tokens": 10, "output_tokens": 10, "total_tokens": 20},
            },
        }

        if not stream:
            payload = dict(completed["response"])
            return self.json(200, payload)

        events = []
        events.append({
            "type": "response.created",
            "response": {
                "id": response_id,
                "object": "response",
                "created_at": now,
                "status": "in_progress",
                "model": "scripted",
                "output": [],
            },
        })
        if call:
            events.append({
                "type": "response.output_item.added",
                "output_index": 0,
                "item": {
                    "type": "function_call",
                    "id": call["id"],
                    "call_id": call["call_id"],
                    "name": call["name"],
                    "arguments": "",
                    "status": "in_progress",
                },
            })
            # Streamed as one delta: the model is scripted, so there is
            # nothing to reveal progressively.
            events.append({
                "type": "response.function_call_arguments.delta",
                "item_id": call["id"],
                "output_index": 0,
                "delta": call["arguments"],
            })
            events.append({
                "type": "response.output_item.done",
                "output_index": 0,
                "item": output[0],
            })
        else:
            events.append({
                "type": "response.output_item.added",
                "output_index": 0,
                "item": {
                    "type": "message",
                    "id": "msg_final",
                    "role": "assistant",
                    "status": "in_progress",
                    "content": [],
                },
            })
            events.append({
                "type": "response.output_text.delta",
                "item_id": "msg_final",
                "output_index": 0,
                "content_index": 0,
                "delta": text,
            })
            events.append({
                "type": "response.output_item.done",
                "output_index": 0,
                "item": output[0],
            })
        events.append(completed)

        self.send_response(200)
        self.send_header("content-type", "text/event-stream")
        self.send_header("cache-control", "no-cache")
        self.send_header("connection", "close")
        self.end_headers()
        for event in events:
            self.wfile.write(b"event: " + event["type"].encode() + b"\n")
            self.wfile.write(b"data: " + json.dumps(event).encode() + b"\n\n")
            self.wfile.flush()
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()
        self.close_connection = True

    def json(self, status, payload):
        data = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


if __name__ == "__main__":
    print(f"scripted model on http://127.0.0.1:{PORT}/v1", flush=True)
    ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
