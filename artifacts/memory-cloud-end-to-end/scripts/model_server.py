#!/usr/bin/env python3
"""Local stub model (OpenAI-compatible chat completions) for the proof.

No provider is called. On the first request it asks for the `memory` tool
to save one note; after the tool result comes back it answers with a short
plain-text confirmation. Every request is logged to the run log.
"""
import json
import os
import sys
import time
from flask import Flask, request, jsonify

HERE = os.path.dirname(os.path.abspath(__file__))
PROOF = os.path.dirname(HERE)
WORK = os.environ.get("PROOF_WORK", os.path.join(PROOF, "work"))
PORT = int(os.environ.get("MODEL_PORT", "18101"))
LOG = os.path.join(WORK, "model_requests.log")

app = Flask(__name__)


def note_call():
    args = {
        "action": "save",
        "scope": "repo",
        "name": "build-tool",
        "body": "This project builds with pnpm. Written by the cloud run (local stub model).",
    }
    return {
        "id": "chatcmpl-local-1", "object": "chat.completion", "created": int(time.time()),
        "model": "local-stub-model",
        "choices": [{
            "index": 0, "finish_reason": "tool_calls",
            "message": {
                "role": "assistant", "content": None,
                "tool_calls": [{"id": "call_memory_1", "type": "function",
                                "function": {"name": "memory", "arguments": json.dumps(args)}}],
            },
        }],
        "usage": {"prompt_tokens": 10, "completion_tokens": 8, "total_tokens": 18},
    }


def final_reply():
    return {
        "id": "chatcmpl-local-2", "object": "chat.completion", "created": int(time.time()),
        "model": "local-stub-model",
        "choices": [{
            "index": 0, "finish_reason": "stop",
            "message": {"role": "assistant", "content": "Saved the build tool note (pnpm) to account memory."},
        }],
        "usage": {"prompt_tokens": 20, "completion_tokens": 12, "total_tokens": 32},
    }


@app.post("/v1/chat/completions")
@app.post("/chat/completions")
def chat():
    body = request.get_json(silent=True) or {}
    messages = body.get("messages") or []
    has_tool_result = any(m.get("role") == "tool" for m in messages)
    tools = [t.get("function", {}).get("name") for t in (body.get("tools") or [])]
    with open(LOG, "a") as fh:
        fh.write(json.dumps({
            "ts": time.time(), "model": body.get("model"), "tool_names": tools,
            "messages": [{"role": m.get("role"), "content": m.get("content"),
                          "tool_call_id": m.get("tool_call_id")} for m in messages],
            "has_tool_result": has_tool_result,
        }) + "\n")
    return jsonify(final_reply() if has_tool_result else note_call())


if __name__ == "__main__":
    open(LOG, "a").close()
    print("local stub model on", PORT, flush=True)
    app.run(host="127.0.0.1", port=PORT, threaded=True, use_reloader=False)
