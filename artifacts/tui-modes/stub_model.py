"""Scripted OpenAI-compatible model for the TUI mode proof.

Logs every model request to a JSONL file so the proof can show which tools
and system prompt each mode sent, and whether Yeehaw's autopilot meta-agent
ran. The real Star binary, agent loop, tools and TUI are production code.

Usage: python3 stub_model.py <port> <log-path>
"""
import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG_PATH = None


def log(event):
    event["at"] = time.strftime("%H:%M:%S")
    with open(LOG_PATH, "a") as f:
        f.write(json.dumps(event) + "\n")


def text_of(m):
    c = m.get("content")
    if isinstance(c, list):
        return " ".join(p.get("text", "") for p in c if isinstance(p, dict))
    return c or ""


def tool_text(messages):
    return " | ".join(text_of(m) for m in messages if m.get("role") == "tool")


def decide(request):
    messages = request.get("messages", [])
    roles = [m.get("role") for m in messages]
    system = " ".join(text_of(m) for m in messages if m.get("role") == "system")
    tools = [t.get("function", {}).get("name", "") for t in request.get("tools", [])]
    users = [text_of(m) for m in messages if m.get("role") == "user"]
    joined = " | ".join(users)
    last_is_tool = bool(roles) and roles[-1] == "tool"

    # Separate tool-free helper requests.
    if "You maintain durable memory" in system:
        return {"content": '{"notes": []}'}, "memory"
    if "generate a short title" in system.lower():
        return {"content": "Mode proof"}, "title"
    if "You are the Yeehaw Autopilot" in system:
        transcript = users[-1] if users else ""
        if "Second turn after autopilot" in transcript:
            return {"content": "TERMINATE_YEEHAW_LOOP"}, "autopilot-terminate"
        return {"content": "Run the verification step now."}, "autopilot-command"
    if not users:
        return {"content": "ok"}, "no-user"

    if "CREATE_FILE" in joined:
        if last_is_tool:
            return {"content": "CREATE_FILE finished: " + tool_text(messages)[:600]}, "create-file-done"
        if "write" in tools:
            return {
                "content": "Writing the requested file.",
                "tool_call": (
                    "write",
                    json.dumps({"file_path": "mode-proof.txt", "content": "hello from agent"}),
                ),
            }, "write-file"
        # Plan mode lacks write and bash: still try the tool call to prove
        # that the tool is refused, not only hidden from the prompt.
        return {
            "content": "Trying to write even though plan mode should block it.",
            "tool_call": (
                "write",
                json.dumps({"file_path": "mode-proof.txt", "content": "plan should block this"}),
            ),
        }, "write-attempt-without-tool"

    if "AUTOPILOT_TEST" in joined:
        if "Run the verification step now." in joined:
            return {"content": "Second turn after autopilot: verification done."}, "after-autopilot"
        return {"content": "First turn done. I will stop here unless an autopilot continues."}, "first-turn"

    if "DANGEROUS_ECHO" in joined:
        if last_is_tool:
            return {"content": "DANGEROUS_ECHO finished: " + tool_text(messages)[:600]}, "dangerous-done"
        if "bash" in tools:
            return {
                "content": "Running the blocked command.",
                "tool_call": (
                    "bash",
                    json.dumps({"command": "curl --version", "description": "Run curl"}),
                ),
            }, "bash-curl-attempt"
        return {"content": "No bash tool in this mode."}, "no-bash"

    return {"content": "ok"}, "fallback"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        decision, kind = decide(request)
        messages = request.get("messages", [])
        system = " ".join(text_of(m) for m in messages if m.get("role") == "system")
        tools = [t.get("function", {}).get("name", "") for t in request.get("tools", [])]
        users = [text_of(m) for m in messages if m.get("role") == "user"]
        log({
            "kind": kind,
            "path": self.path,
            "tools": tools,
            "system_head": system[:120],
            "users": users,
            "content": decision.get("content", ""),
        })
        finish = "stop"
        chunks = []
        if "tool_call" in decision:
            name, arguments = decision["tool_call"]
            if decision.get("content"):
                chunks.append({"choices": [{"delta": {"role": "assistant", "content": decision["content"]}}]})
            chunks.append({"choices": [{"delta": {"tool_calls": [{"index": 0, "id": "call-" + name,
                "type": "function", "function": {"name": name, "arguments": arguments}}]}}]})
            finish = "tool_calls"
        else:
            chunks.append({"choices": [{"delta": {"role": "assistant", "content": decision["content"]}}]})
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
