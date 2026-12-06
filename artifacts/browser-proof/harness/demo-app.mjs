// A tiny app with a real authenticated flow, used as the page the browser
// tool drives. No client-side JavaScript: the login is a plain form post and
// the dashboard is gated on a session cookie, so a successful screenshot
// means the browser really submitted the form and followed the redirect.
import http from "node:http";

const PORT = Number(process.env.PORT || 8799);
const ACCOUNT = { email: "ada@example.com", password: "correct horse battery staple" };
const sessions = new Set();

const PAGE = (body) => `<!doctype html>
<html><head><meta charset="utf-8"><title>Acme Console</title>
<style>
  * { box-sizing: border-box; }
  body { margin:0; font-family: ui-sans-serif, system-ui, -apple-system, "DejaVu Sans", sans-serif;
         background:#0f1117; color:#e8eaf0; min-height:100vh; display:grid; place-items:center; }
  .card { width:380px; background:#181b24; border:1px solid #262b38; border-radius:14px; padding:28px; }
  h1 { margin:0 0 6px; font-size:22px; letter-spacing:-0.2px; }
  p.sub { margin:0 0 22px; color:#98a2b8; font-size:13px; }
  label { display:block; font-size:12px; color:#98a2b8; margin:14px 0 6px; }
  input { width:100%; padding:10px 12px; border-radius:9px; border:1px solid #303646;
          background:#0f1117; color:#e8eaf0; font-size:14px; }
  button { margin-top:22px; width:100%; padding:11px; border:0; border-radius:9px;
           background:#5b8cff; color:#08111f; font-weight:600; font-size:14px; cursor:pointer; }
  .err { margin-top:14px; color:#ff8080; font-size:13px; }
  .row { display:flex; align-items:center; justify-content:space-between; margin-top:18px; }
  .badge { font-size:12px; padding:4px 9px; border-radius:999px; background:#123524; color:#59d18a; }
  .grid { display:grid; grid-template-columns:1fr 1fr; gap:12px; margin-top:20px; }
  .tile { background:#0f1117; border:1px solid #262b38; border-radius:10px; padding:14px; }
  .tile b { display:block; font-size:20px; }
  .tile span { font-size:12px; color:#98a2b8; }
</style></head><body><div class="card">${body}</div></body></html>`;

const loginPage = (error = "") => PAGE(`
  <h1>Acme Console</h1>
  <p class="sub">Sign in to continue</p>
  <form method="post" action="/login">
    <label for="email">Email</label>
    <input id="email" name="email" type="email" autocomplete="username" value="">
    <label for="password">Password</label>
    <input id="password" name="password" type="password" autocomplete="current-password">
    <button id="submit" type="submit">Sign in</button>
  </form>${error ? `<div class="err">${error}</div>` : ""}`);

const dashboardPage = (email) => PAGE(`
  <div class="row"><h1>Signed in</h1><span class="badge">session active</span></div>
  <p class="sub">${email}</p>
  <div class="grid">
    <div class="tile"><b>14</b><span>deploys today</span></div>
    <div class="tile"><b>0</b><span>failed checks</span></div>
  </div>`);

function cookieSession(req) {
  const raw = req.headers.cookie || "";
  for (const part of raw.split(";")) {
    const [k, v] = part.trim().split("=");
    if (k === "sid" && sessions.has(v)) return v;
  }
  return null;
}

function send(res, status, body, headers = {}) {
  res.writeHead(status, { "content-type": "text/html; charset=utf-8", ...headers });
  res.end(body);
}

const server = http.createServer((req, res) => {
  const url = new URL(req.url, `http://127.0.0.1:${PORT}`);

  if (req.method === "GET" && url.pathname === "/") {
    res.writeHead(302, { location: "/dashboard" });
    return res.end();
  }

  if (req.method === "GET" && url.pathname === "/login") {
    return send(res, 200, loginPage());
  }

  if (req.method === "POST" && url.pathname === "/login") {
    let body = "";
    req.on("data", (c) => { body += c; });
    req.on("end", () => {
      const form = new URLSearchParams(body);
      const email = (form.get("email") || "").trim();
      const password = form.get("password") || "";
      if (email !== ACCOUNT.email || password !== ACCOUNT.password) {
        return send(res, 401, loginPage("Wrong email or password."));
      }
      const sid = Math.random().toString(36).slice(2) + Date.now().toString(36);
      sessions.add(sid);
      send(res, 302, "", {
        location: "/dashboard",
        "set-cookie": `sid=${sid}; HttpOnly; Path=/; SameSite=Lax`,
      });
    });
    return;
  }

  if (req.method === "GET" && url.pathname === "/dashboard") {
    if (!cookieSession(req)) {
      res.writeHead(302, { location: "/login" });
      return res.end();
    }
    return send(res, 200, dashboardPage(ACCOUNT.email));
  }

  send(res, 404, "not found");
});

server.listen(PORT, "127.0.0.1", () => {
  console.log(`demo app on http://127.0.0.1:${PORT}/login`);
});
