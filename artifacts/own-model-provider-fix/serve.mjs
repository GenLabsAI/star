// Serves the local Star Web build under /star for the own-model provider check.
import { createServer } from "node:http";
import { request as httpRequest } from "node:https";
import { readFile } from "node:fs/promises";
import path from "node:path";

const DIST = path.resolve(
  process.env.STAR_WEB_DIST ??
    "/workspace/homes/784a8fe12f003da0bdc036a6/paseo/packages/app/dist-star-web",
);
const PORT = Number(process.env.PORT ?? 3026);
const BASE = "/star";

const mime = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json",
  ".png": "image/png",
  ".ico": "image/x-icon",
  ".woff2": "font/woff2",
  ".ttf": "font/ttf",
  ".svg": "image/svg+xml",
};

createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://127.0.0.1");
  const pathname = url.pathname;
  if (pathname.startsWith("/deca/")) {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const upstream = httpRequest(
      {
        hostname: "api.genlabs.dev",
        path: req.url,
        method: req.method,
        headers: {
          host: "api.genlabs.dev",
          origin: "https://deca.genlabs.dev",
          referer: "https://deca.genlabs.dev/star/",
          "user-agent": "Star-Web-Local-Proof",
          "accept-encoding": "identity",
          accept: req.headers.accept ?? "application/json",
          ...(req.headers["content-type"] ? { "content-type": req.headers["content-type"] } : {}),
          ...(req.headers.authorization ? { authorization: req.headers.authorization } : {}),
          ...(req.headers.cookie ? { cookie: req.headers.cookie } : {}),
        },
      },
      (upstreamRes) => {
        res.writeHead(upstreamRes.statusCode ?? 502, upstreamRes.headers);
        upstreamRes.pipe(res);
      },
    );
    upstream.on("error", () => {
      res.writeHead(502, { "content-type": "application/json" });
      res.end(JSON.stringify({ error: "upstream failed" }));
    });
    upstream.end(chunks.length ? Buffer.concat(chunks) : undefined);
    return;
  }
  if (pathname === "/" || pathname === BASE) {
    res.writeHead(302, { location: `${BASE}/` });
    return res.end();
  }
  if (!pathname.startsWith(`${BASE}/`)) {
    res.writeHead(404, { "content-type": "text/plain" });
    return res.end("not found");
  }
  const rel = pathname.slice(BASE.length);
  if (rel.includes("..")) {
    res.writeHead(400, { "content-type": "text/plain" });
    return res.end("bad path");
  }
  const send = async (file) => {
    let data = await readFile(file);
    if (path.extname(file) === ".html") {
      data = Buffer.from(
        data
          .toString("utf8")
          .replace(
            "<head>",
            '<head><script>window.__STAR_WEB_MODE__="true";window.__STAR_GENLABS_API_URL__=window.location.origin;</script>',
          ),
      );
    }
    res.writeHead(200, { "content-type": mime[path.extname(file)] ?? "application/octet-stream" });
    res.end(data);
  };
  try {
    await send(path.join(DIST, rel === "/" ? "/index.html" : rel));
  } catch {
    try {
      await send(path.join(DIST, "index.html"));
    } catch {
      res.writeHead(404, { "content-type": "text/plain" });
      res.end("not found");
    }
  }
}).listen(PORT, "0.0.0.0", () => console.log(`serving ${DIST} at ${BASE} on ${PORT}`));
