#!/usr/bin/env python3
"""A scripted OpenAI-compatible model, used only to drive the proof recording.

There is no model credential on this machine, so this server stands in for
the LLM. It speaks the OpenAI Responses API (what Star's openai provider
calls) and answers with one `view` tool call on the tall screenshot, then a
closing sentence. Everything below the model is real: Star's agent loop, the
view tool, the image block and the keys.
"""

import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1] if len(sys.argv) > 1 else 8899)
SCREENSHOT = sys.argv[2] if len(sys.argv) > 2 else "screenshots/tall-screenshot.png"

STEP = (
    "Opening the screenshot so I can read it.",
    {
        "file_path": SCREENSHOT,
    },
)

FINAL = (
    "The screenshot is a tall deployments dashboard, 1280 by 4000 pixels. "
    "It stays a small thumbnail in the transcript until I press space; o "
    "opens the full-resolution file in the browser."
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

        if step >= 1:
            return self.response(FINAL, None, "resp_final", stream)
        text, args = STEP
        call = {
            "id": "fc_1",
            "call_id": "call_1",
            "name": "view",
            "arguments": json.dumps(args),
        }
        return self.response(text, call, "resp_1", stream)

    # -- Responses API shapes --------------------------------------------
    def response(self, text, call, response_id, stream):
        now = int(time.time())
        output = []
        if call:
            output.append(
                {
                    "type": "function_call",
                    "id": call["id"],
                    "call_id": call["call_id"],
                    "name": call["name"],
                    "arguments": call["arguments"],
                    "status": "completed",
                }
            )
        else:
            output.append(
                {
                    "type": "message",
                    "id": "msg_final",
                    "role": "assistant",
                    "status": "completed",
                    "content": [{"type": "output_text", "text": text}],
                }
            )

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
                "usage": {
                    "input_tokens": 10,
                    "output_tokens": 10,
                    "total_tokens": 20,
                },
            },
        }

        if not stream:
            return self.json(200, dict(completed["response"]))

        events = [
            {
                "type": "response.created",
                "response": {
                    "id": response_id,
                    "object": "response",
                    "created_at": now,
                    "status": "in_progress",
                    "model": "scripted",
                    "output": [],
                },
            }
        ]
        if call:
            events.append(
                {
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
                }
            )
            events.append(
                {
                    "type": "response.function_call_arguments.delta",
                    "item_id": call["id"],
                    "output_index": 0,
                    "delta": call["arguments"],
                }
            )
            events.append(
                {
                    "type": "response.output_item.done",
                    "output_index": 0,
                    "item": output[0],
                }
            )
        else:
            events.append(
                {
                    "type": "response.output_item.added",
                    "output_index": 0,
                    "item": {
                        "type": "message",
                        "id": "msg_final",
                        "role": "assistant",
                        "status": "in_progress",
                        "content": [],
                    },
                }
            )
            events.append(
                {
                    "type": "response.output_text.delta",
                    "item_id": "msg_final",
                    "output_index": 0,
                    "content_index": 0,
                    "delta": text,
                }
            )
            events.append(
                {
                    "type": "response.output_item.done",
                    "output_index": 0,
                    "item": output[0],
                }
            )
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
