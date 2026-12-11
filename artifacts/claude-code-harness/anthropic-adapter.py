"""Local Anthropic-Messages adapter for proof runs.

Claude Code speaks the Anthropic Messages API. The genlabs gateway speaks
OpenAI chat completions only. This adapter translates one to the other so
the real Claude Code harness can run on deca models in this sandbox. It is
proof scaffolding, not part of star.
"""
import json, os, queue, threading, time, uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import litellm

UPSTREAM_MODEL = os.environ.get("SHIM_MODEL", "openai/deca-2.6-pro")
UPSTREAM_BASE = os.environ.get("SHIM_BASE", "https://api.genlabs.dev/deca/v1")
UPSTREAM_KEY = os.environ["DECA_API_KEY"]

def blocks_text(content):
    if isinstance(content, str):
        return content
    out = []
    for b in content or []:
        if b.get("type") == "text":
            out.append(b.get("text", ""))
    return "\n".join(out)

def to_openai(body):
    msgs = []
    system = body.get("system")
    if system:
        msgs.append({"role": "system", "content": blocks_text(system)})
    for m in body.get("messages", []):
        role, content = m.get("role"), m.get("content")
        if isinstance(content, str):
            msgs.append({"role": role, "content": content})
            continue
        parts, tool_calls, tool_results = [], [], []
        for b in content or []:
            t = b.get("type")
            if t == "text":
                parts.append({"type": "text", "text": b.get("text", "")})
            elif t == "image":
                src = b.get("source", {})
                parts.append({"type": "image_url", "image_url": {
                    "url": f"data:{src.get('media_type')};base64,{src.get('data')}"}})
            elif t == "tool_use":
                tool_calls.append({"id": b.get("id"), "type": "function", "function": {
                    "name": b.get("name"), "arguments": json.dumps(b.get("input") or {})}})
            elif t == "tool_result":
                tool_results.append({"role": "tool", "tool_call_id": b.get("tool_use_id"),
                                     "content": blocks_text(b.get("content"))})
            # thinking blocks are dropped: the next call does not need them.
        msgs.extend(tool_results)
        if tool_calls:
            msgs.append({"role": "assistant", "content": blocks_text(content) or None, "tool_calls": tool_calls})
        elif parts:
            has_image = any(p["type"] == "image_url" for p in parts)
            msgs.append({"role": role, "content": parts if has_image else blocks_text(content)})
    kwargs = {"model": UPSTREAM_MODEL, "api_base": UPSTREAM_BASE, "api_key": UPSTREAM_KEY,
              "messages": msgs, "max_tokens": body.get("max_tokens", 4096)}
    tools = body.get("tools") or []
    if tools:
        kwargs["tools"] = [{"type": "function", "function": {
            "name": t["name"], "description": t.get("description", ""),
            "parameters": t.get("input_schema") or {"type": "object", "properties": {}}}} for t in tools]
        tc = body.get("tool_choice") or {}
        kind = tc.get("type") if isinstance(tc, dict) else None
        if kind == "any":
            kwargs["tool_choice"] = "required"
        elif kind == "tool" and tc.get("name"):
            kwargs["tool_choice"] = {"type": "function", "function": {"name": tc["name"]}}
        elif kind == "none":
            kwargs["tool_choice"] = "none"
    for k in ("temperature", "top_p", "stop"):
        if body.get(k) is not None:
            kwargs[k] = body[k]
    return kwargs

def sse(write, event, data):
    write(f"event: {event}\ndata: {json.dumps(data)}\n\n".encode())

def run_stream(body, write):
    msg_id = f"msg_{uuid.uuid4().hex[:20]}"
    model = body.get("model", "deca")
    sse(write, "message_start", {"type": "message_start", "message": {
        "id": msg_id, "type": "message", "role": "assistant", "model": model,
        "content": [], "stop_reason": None, "stop_sequence": None,
        "usage": {"input_tokens": 0, "output_tokens": 0}}})
    index = -1
    open_kind = None
    tool_index = {}
    stop_reason = "end_turn"
    out_tokens = 0
    try:
        stream = litellm.completion(stream=True, stream_options={"include_usage": True}, **to_openai(body))
        for chunk in stream:
            if getattr(chunk, "usage", None):
                out_tokens = chunk.usage.completion_tokens or out_tokens
            if not chunk.choices:
                continue
            ch = chunk.choices[0]
            d = ch.delta
            text = getattr(d, "content", None)
            if text:
                if open_kind != "text":
                    if open_kind:
                        sse(write, "content_block_stop", {"type": "content_block_stop", "index": index})
                    index += 1
                    open_kind = "text"
                    sse(write, "content_block_start", {"type": "content_block_start", "index": index,
                        "content_block": {"type": "text", "text": ""}})
                sse(write, "content_block_delta", {"type": "content_block_delta", "index": index,
                    "delta": {"type": "text_delta", "text": text}})
            for call in getattr(d, "tool_calls", None) or []:
                key = call.index if call.index is not None else 0
                if key not in tool_index:
                    if open_kind:
                        sse(write, "content_block_stop", {"type": "content_block_stop", "index": index})
                    index += 1
                    open_kind = "tool"
                    tool_index[key] = index
                    sse(write, "content_block_start", {"type": "content_block_start", "index": index,
                        "content_block": {"type": "tool_use", "id": call.id or f"toolu_{uuid.uuid4().hex[:16]}",
                                          "name": call.function.name, "input": {}}})
                frag = call.function.arguments if call.function else None
                if frag:
                    sse(write, "content_block_delta", {"type": "content_block_delta", "index": tool_index[key],
                        "delta": {"type": "input_json_delta", "partial_json": frag}})
            if ch.finish_reason:
                if ch.finish_reason in ("tool_calls", "function_call"):
                    stop_reason = "tool_use"
                elif ch.finish_reason == "length":
                    stop_reason = "max_tokens"
                else:
                    stop_reason = "end_turn"
    except Exception as e:
        sse(write, "error", {"type": "error", "error": {"type": "api_error", "message": str(e)}})
        return
    if open_kind:
        sse(write, "content_block_stop", {"type": "content_block_stop", "index": index})
    sse(write, "message_delta", {"type": "message_delta",
        "delta": {"stop_reason": stop_reason, "stop_sequence": None},
        "usage": {"output_tokens": out_tokens}})
    sse(write, "message_stop", {"type": "message_stop"})

def run_once(body):
    r = litellm.completion(**to_openai(body))
    msg = r.choices[0].message
    content = []
    if msg.content:
        content.append({"type": "text", "text": msg.content})
    for c in msg.tool_calls or []:
        try:
            args = json.loads(c.function.arguments or "{}")
        except Exception:
            args = {}
        content.append({"type": "tool_use", "id": c.id, "name": c.function.name, "input": args})
    usage = r.usage
    return {"id": f"msg_{uuid.uuid4().hex[:20]}", "type": "message", "role": "assistant",
            "model": body.get("model", "deca"), "content": content,
            "stop_reason": "tool_use" if msg.tool_calls else "end_turn", "stop_sequence": None,
            "usage": {"input_tokens": getattr(usage, "prompt_tokens", 0) or 0,
                      "output_tokens": getattr(usage, "completion_tokens", 0) or 0}}

class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, fmt, *args):
        pass
    def do_GET(self):
        if self.path.endswith("/health"):
            self.reply(200, {"ok": True}); return
        self.reply(404, {"error": "not found"})
    def do_POST(self):
        length = int(self.headers.get("content-length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        try:
            body = json.loads(raw or b"{}")
        except Exception:
            self.reply(400, {"error": "bad json"}); return
        if self.path.endswith("/count_tokens"):
            text = json.dumps(body)
            self.reply(200, {"input_tokens": max(1, len(text) // 4)}); return
        if not body.get("stream"):
            try:
                self.reply(200, run_once(body))
            except Exception as e:
                self.reply(500, {"type": "error", "error": {"type": "api_error", "message": str(e)}})
            return
        self.send_response(200)
        self.send_header("content-type", "text/event-stream")
        self.send_header("cache-control", "no-cache")
        self.send_header("connection", "keep-alive")
        self.end_headers()
        run_stream(body, self.wfile.write)
        self.wfile.flush()
        self.close_connection = True
    def reply(self, code, obj):
        data = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

if __name__ == "__main__":
    port = int(os.environ.get("SHIM_PORT", "4000"))
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
