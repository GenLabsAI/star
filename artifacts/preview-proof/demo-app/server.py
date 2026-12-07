#!/usr/bin/env python3
"""The app a cloud agent would start. It serves one page and logs its port."""
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

PORT = int(sys.argv[1])
BUILD = "preview-proof-app"


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        body = f"""<!doctype html>
<html>
<head><meta charset="utf-8"><title>Preview proof</title>
<style>
  html,body{{height:100%;margin:0}}
  body{{display:grid;place-items:center;background:#0b0b0c;color:#f5f0e6;
       font:600 28px/1.3 ui-monospace,Menlo,monospace;text-align:center}}
  .dot{{display:inline-block;width:12px;height:12px;border-radius:50%;
       background:#7ddc7d;margin-right:10px}}
  small{{display:block;margin-top:14px;color:#8a8578;font-weight:400;font-size:15px}}
</style></head>
<body><div><div><span class="dot"></span>{BUILD} on port {PORT}</div>
<small>{self.path}</small></div></body></html>"""
        data = body.encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, fmt, *args):
        sys.stderr.write("[app] " + (fmt % args) + "\n")


print(f"[app] listening on 127.0.0.1:{PORT}", flush=True)
HTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
