import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG = open("/tmp/proof/server.log", "a", buffering=1)

class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        LOG.write("http: " + (fmt % args) + "\n")

    def do_POST(self):
        n = int(self.headers.get("content-length", "0"))
        body = self.rfile.read(n)
        try:
            req = json.loads(body)
        except Exception:
            req = {}
        msgs = req.get("messages") or []
        has_tool_result = any(m.get("role") == "tool" for m in msgs)
        is_main = any("Run the bash tool now" in (m.get("content") or "") for m in msgs if m.get("role") == "user")
        LOG.write("request: tool_result=%s main=%s stream=%s\n" % (has_tool_result, is_main, req.get("stream")))
        if has_tool_result:
            chunk = {"id":"chatcmpl-2","object":"chat.completion.chunk","created":1,"model":"fake-model",
                "choices":[{"index":0,"delta":{"role":"assistant","content":"STAR-FINAL-ANSWER: the run continued after the refused call."},"finish_reason":None}]}
            final = {"id":"chatcmpl-2","object":"chat.completion.chunk","created":1,"model":"fake-model",
                "choices":[{"index":0,"delta":{},"finish_reason":"stop"}],
                "usage":{"prompt_tokens":10,"completion_tokens":8,"total_tokens":18}}
        elif not is_main:
            chunk = {"id":"chatcmpl-2","object":"chat.completion.chunk","created":1,"model":"fake-model",
                "choices":[{"index":0,"delta":{"role":"assistant","content":"STAR-TITLE"},"finish_reason":None}]}
            final = {"id":"chatcmpl-2","object":"chat.completion.chunk","created":1,"model":"fake-model",
                "choices":[{"index":0,"delta":{},"finish_reason":"stop"}],
                "usage":{"prompt_tokens":10,"completion_tokens":8,"total_tokens":18}}
        else:
            args = json.dumps({"command":"touch STAR-TOOL-RAN.txt && echo STAR-TOOL-RAN","description":"proof"})
            chunk = {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"fake-model",
                "choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"bash","arguments":args}}]},"finish_reason":None}]}
            final = {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"fake-model",
                "choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],
                "usage":{"prompt_tokens":10,"completion_tokens":8,"total_tokens":18}}
        if req.get("stream"):
            head = self.headers.get("accept", "")
            self.send_response(200)
            self.send_header("content-type", "text/event-stream")
            self.end_headers()
            for c in (chunk, final):
                self.wfile.write(b"data: " + json.dumps(c).encode() + b"\n\n")
                self.wfile.flush()
            self.wfile.write(b"data: [DONE]\n\n")
            self.wfile.flush()
        else:
            resp = {"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"fake-model",
                "choices":[{"index":0,"message":{"role":"assistant","content":"STAR-FINAL-ANSWER: the run continued."},"finish_reason":"stop"}],
                "usage":{"prompt_tokens":10,"completion_tokens":8,"total_tokens":18}}
            data = json.dumps(resp).encode()
            self.send_response(200)
            self.send_header("content-type", "application/json")
            self.send_header("content-length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

ThreadingHTTPServer(("127.0.0.1", 18080), Handler).serve_forever()
