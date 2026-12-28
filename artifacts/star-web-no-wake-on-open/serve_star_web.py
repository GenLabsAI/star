#!/usr/bin/env python3
"""Serve the static Star Web export with SPA fallback and a same-origin proxy
for /deca/ to the live GenLabs API. The browser is signed in with its own
Authorization header, which this proxy forwards unchanged. Nothing is cached
and no secret is stored here."""
import argparse
import http.client
import http.server
import os
import socketserver

API_HOST = "api.genlabs.dev"


class Handler(http.server.SimpleHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def _proxy(self):
        length = int(self.headers.get("Content-Length", "0") or "0")
        body = self.rfile.read(length) if length > 0 else None
        headers = {}
        for name in ("Authorization", "Cookie", "Content-Type", "Accept", "Last-Event-ID"):
            value = self.headers.get(name)
            if value:
                headers[name] = value
        conn = http.client.HTTPSConnection(API_HOST, timeout=120)
        try:
            conn.request(self.command, self.path, body=body, headers=headers)
            upstream = conn.getresponse()
            data = upstream.read(1) if self.path.split("?")[0].endswith("/stream") else upstream.read()
            self.send_response(upstream.status)
            for name, value in upstream.getheaders():
                if name.lower() in ("content-type", "cache-control", "set-cookie"):
                    self.send_header(name, value)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            if self.path.split("?")[0].endswith("/stream"):
                while True:
                    chunk = upstream.read(1024)
                    if not chunk:
                        break
                    self.wfile.write(chunk)
                    self.wfile.flush()
        except (BrokenPipeError, ConnectionResetError):
            pass
        except Exception as exc:  # noqa: BLE001
            payload = ('{"error":"proxy failed: %s"}' % str(exc).replace('"', "'")).encode()
            self.send_response(502)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)
        finally:
            conn.close()

    def do_GET(self):
        if self.path.startswith("/deca/"):
            return self._proxy()
        path = self.translate_path(self.path.split("?", 1)[0])
        if not os.path.exists(path) or (os.path.isdir(path) and not os.path.exists(os.path.join(path, "index.html"))):
            self.path = "/index.html"
        return super().do_GET()

    def do_POST(self):
        if self.path.startswith("/deca/"):
            return self._proxy()
        self.send_error(404)

    def do_PUT(self):
        if self.path.startswith("/deca/"):
            return self._proxy()
        self.send_error(404)

    def log_message(self, fmt, *args):
        pass


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--dir", required=True)
    parser.add_argument("--port", type=int, default=8899)
    args = parser.parse_args()
    os.chdir(args.dir)
    socketserver.ThreadingTCPServer.allow_reuse_address = True
    with socketserver.ThreadingTCPServer(("127.0.0.1", args.port), Handler) as httpd:
        print(f"serving {args.dir} on http://127.0.0.1:{args.port}", flush=True)
        httpd.serve_forever()


if __name__ == "__main__":
    main()
