// Recording pass-through proxy to the live API. Logs every request and a
// short summary of every response so a run shows exactly what the app asked
// and what came back. Usage: live_proxy.mjs <port> <log-file>
import fs from "node:fs";
import http from "node:http";
import https from "node:https";
import zlib from "node:zlib";

const port = Number(process.argv[2] || 4870);
const logFile = process.argv[3] || "/tmp/live-proxy.log";
const out = fs.createWriteStream(logFile, { flags: "a" });

function summarize(path, bodyText) {
  try {
    const data = JSON.parse(bodyText);
    if (path === "/deca/v1/threads") {
      const threads = Array.isArray(data.threads) ? data.threads : [];
      const roles = {};
      const sources = {};
      const vis = {};
      for (const t of threads) {
        roles[t.role || "none"] = (roles[t.role || "none"] || 0) + 1;
        sources[t.source || "none"] = (sources[t.source || "none"] || 0) + 1;
        vis[t.visibility || "none"] = (vis[t.visibility || "none"] || 0) + 1;
      }
      return JSON.stringify({ count: threads.length, roles, sources, visibility: vis });
    }
    if (path === "/deca/v1/teams") {
      const teams = Array.isArray(data.teams) ? data.teams : [];
      return JSON.stringify({ count: teams.length, names: teams.map((t) => t.name) });
    }
    if (/^\/deca\/v1\/threads\/[^/]+$/.test(path)) {
      const t = data.thread || {};
      return JSON.stringify({
        id: t.id,
        title: t.title,
        source: t.source,
        visibility: t.visibility,
        team_id: t.team_id || t.team_name || "",
        role: data.role || t.role || "",
        runs: Array.isArray(data.runs) ? data.runs.map((r) => ({ local: r.local, state: r.state })) : [],
      });
    }
    if (Array.isArray(data.threads)) return JSON.stringify({ count: data.threads.length });
    return JSON.stringify(data).slice(0, 200);
  } catch {
    return bodyText.slice(0, 200).replace(/\s+/g, " ");
  }
}

const server = http.createServer((req, res) => {
  const chunks = [];
  req.on("data", (c) => chunks.push(c));
  req.on("end", () => {
    const reqBody = Buffer.concat(chunks);
    const path = (req.url || "/").split("?")[0];
    const started = Date.now();
    const headers = { ...req.headers, host: "api.genlabs.dev" };
    delete headers["content-length"];
    if (reqBody.length > 0) headers["content-length"] = String(reqBody.length);
    const upstream = https.request(
      {
        host: "api.genlabs.dev",
        port: 443,
        method: req.method,
        path: req.url,
        headers,
      },
      (up) => {
        const parts = [];
        up.on("data", (c) => parts.push(c));
        up.on("end", () => {
          const body = Buffer.concat(parts);
          let text = body.toString("utf8");
          if (String(up.headers["content-encoding"] || "").includes("gzip")) {
            try { text = zlib.gunzipSync(body).toString("utf8"); } catch {}
          }
          out.write(
            `${new Date().toISOString()} REQ ${req.method} ${req.url} (${reqBody.length}b) -> ${up.statusCode} ${Date.now() - started}ms ${summarize(path, text)}\n`
          );
          res.writeHead(up.statusCode || 502, up.headers);
          res.end(body);
        });
      }
    );
    upstream.on("error", (error) => {
      out.write(`${new Date().toISOString()} REQ ${req.method} ${req.url} -> ERROR ${error.message}\n`);
      res.writeHead(502, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ error: "proxy failed" }));
    });
    if (reqBody.length > 0) upstream.write(reqBody);
    upstream.end();
  });
});

server.listen(port, "127.0.0.1", () => {
  out.write(`${new Date().toISOString()} PROXY listening on ${port}\n`);
  console.log(`proxy on ${port}`);
});
