import { createServer } from "node:http";
import { readFile } from "node:fs/promises";
import path from "node:path";

const DIST = path.resolve(".paseo-work/packages/app/dist-star-web");
const PORT = Number(process.env.PORT ?? 3015);

let providers = [];
let models = [];
const json = (res, status, value) => {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(JSON.stringify(value));
};

const mime = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json",
  ".png": "image/png",
  ".ico": "image/x-icon",
  ".woff2": "font/woff2",
};

createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://127.0.0.1");
  const pathname = url.pathname;
  let body = "";
  for await (const chunk of req) body += chunk;
  if (pathname === "/deca/v1/threads" && req.method === "GET") {
    return json(res, 200, {
      threads: [
        {
          id: "thread-1",
          title: "Own model check",
          project_key: "github.com/genlabsai/star",
          state: "idle",
          role: "owner",
          created_at: "2026-12-28T10:00:00.000Z",
          updated_at: "2026-12-28T10:05:00.000Z",
        },
      ],
    });
  }
  if (pathname === "/deca/v1/model-providers" && req.method === "GET") {
    return json(res, 200, { providers });
  }
  if (pathname === "/deca/v1/model-providers" && req.method === "POST") {
    const input = body ? JSON.parse(body) : {};
    const saved = { id: "p-1", name: input.name, base_url: input.base_url };
    providers = [saved];
    models = [{ id: "my-own-model", name: "My own model" }];
    return json(res, 201, saved);
  }
  if (pathname === "/deca/v1/model-providers/p-1" && req.method === "PUT") {
    const input = body ? JSON.parse(body) : {};
    const saved = { id: "p-1", name: input.name, base_url: input.base_url };
    providers = [saved];
    return json(res, 200, saved);
  }
  if (pathname === "/deca/v1/model-providers/p-1" && req.method === "DELETE") {
    providers = [];
    models = [];
    return json(res, 200, { ok: true });
  }
  if (pathname === "/deca/v1/models/available" && req.method === "GET") {
    return json(res, 200, { models });
  }
  if (pathname.startsWith("/deca/v1/")) {
    return json(res, 404, { error: "not found" });
  }
  let rel = pathname === "/" ? "/index.html" : pathname;
  if (rel.includes("..")) return json(res, 400, { error: "bad path" });
  const file = path.join(DIST, rel);
  try {
    const data = await readFile(file);
    if (rel === "/index.html") {
      const html = data
        .toString("utf8")
        .replace(
          "<head>",
          '<head><script>window.__STAR_WEB_MODE__="true";window.__STAR_GENLABS_API_URL__=window.location.origin;window.__STAR_GENLABS_SESSION_ID__="sess-proof";</script>',
        );
      res.writeHead(200, { "content-type": mime[".html"] });
      return res.end(html);
    }
    res.writeHead(200, { "content-type": mime[path.extname(rel)] ?? "application/octet-stream" });
    return res.end(data);
  } catch {
    // SPA fallback.
    try {
      const html = await readFile(path.join(DIST, "index.html"));
      const injected = html
        .toString("utf8")
        .replace(
          "<head>",
          '<head><script>window.__STAR_WEB_MODE__="true";window.__STAR_GENLABS_API_URL__=window.location.origin;window.__STAR_GENLABS_SESSION_ID__="sess-proof";</script>',
        );
      res.writeHead(200, { "content-type": mime[".html"] });
      return res.end(injected);
    } catch {
      return json(res, 404, { error: "not found" });
    }
  }
}).listen(PORT, "0.0.0.0", () => console.log(`serving on ${PORT}`));
