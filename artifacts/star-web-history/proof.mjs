// Serves a Star Web build and a local fake GenLabs API, opens History, and
// records the requests and what History shows. Usage:
//   TAG=before DIST=.paseo-build/packages/app/dist-star-web node artifacts/star-web-history/proof.mjs
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";

const root = process.cwd();
const dist = path.resolve(root, process.env.DIST ?? ".paseo-build/packages/app/dist-star-web");
const outDir = path.join(root, "artifacts/star-web-history");
const tag = process.env.TAG ?? "before";
const require = createRequire(path.join(root, ".paseo-build/package.json"));
const { chromium } = require("playwright");

const MIME = {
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

// Two threads from the past: one cloud run, one project thread.
const threads = [
  {
    id: "thread-cloud-1",
    title: "Cloud run: fix the login test",
    project_key: "star",
    source: "cloud",
    state: "done",
    role: "owner",
    created_at: "2026-12-18T08:00:00.000Z",
    updated_at: "2026-12-19T09:15:00.000Z",
    last_event_at: "2026-12-19T09:15:00.000Z",
  },
  {
    id: "thread-project-2",
    title: "Project thread: deploy notes",
    project_key: "star-docs",
    source: "local",
    state: "done",
    role: "owner",
    created_at: "2026-12-12T08:00:00.000Z",
    updated_at: "2026-12-13T10:30:00.000Z",
    last_event_at: "2026-12-13T10:30:00.000Z",
  },
];
const stopAt = "2026-12-19T10:15:00.000Z";
const apiCalls = [];

function fakeApi(url, method) {
  const p = url.pathname;
  if (method === "GET" && p === "/deca/v1/threads") return { status: 200, body: { threads } };
  if (method === "GET" && p === "/deca/v1/teams") return { status: 200, body: { teams: [] } };
  if (method === "POST" && /^\/deca\/v1\/threads\/[^/]+\/wake$/.test(p)) {
    const id = p.split("/")[4];
    const thread = threads.find((item) => item.id === id) ?? threads[0];
    return {
      status: 200,
      body: {
        ...thread,
        idle: true,
        last_active_at: thread.updated_at,
        idle_window_seconds: 1200,
        stops_at: stopAt,
        role: "owner",
      },
    };
  }
  if (method === "GET" && /^\/deca\/v1\/threads\/[^/]+\/question$/.test(p)) {
    return { status: 200, body: { pending_question: null } };
  }
  if (method === "GET" && /^\/deca\/v1\/threads\/[^/]+\/state$/.test(p)) {
    return { status: 200, body: { state: "done", live: false, idle: true, stops_at: stopAt } };
  }
  if (method === "GET" && /^\/deca\/v1\/threads\/[^/]+\/stream$/.test(p)) {
    return { status: 200, sse: true };
  }
  if (method === "GET" && /^\/deca\/v1\/threads\/[^/]+$/.test(p)) {
    const id = p.split("/").pop();
    const thread = threads.find((item) => item.id === id) ?? threads[0];
    return {
      status: 200,
      body: {
        thread,
        runs: [],
        events: [
          {
            id: 1,
            sequence: 1,
            kind: "message",
            payload: {
              role: "user",
              message_id: "m1",
              text: `Opened ${thread.title}`,
            },
            created_at: thread.updated_at,
          },
        ],
        last_sequence: 1,
        role: "owner",
      },
    };
  }
  return null;
}

const apiServer = http.createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://127.0.0.1");
  const origin = req.headers.origin ?? "*";
  const cors = {
    "access-control-allow-origin": origin,
    "access-control-allow-credentials": "true",
    "access-control-allow-headers": "content-type, accept, authorization",
    "access-control-allow-methods": "GET, POST, PUT, DELETE, OPTIONS",
  };
  if (req.method === "OPTIONS") {
    res.writeHead(204, cors);
    res.end();
    return;
  }
  const chunks = [];
  for await (const chunk of req) chunks.push(Buffer.from(chunk));
  apiCalls.push({
    method: req.method,
    path: `${url.pathname}${url.search}`,
    cookie: req.headers.cookie ?? null,
  });
  const fake = fakeApi(url, req.method ?? "GET");
  if (!fake) {
    res.writeHead(404, { ...cors, "content-type": "application/json" });
    res.end(JSON.stringify({ error: `unhandled ${req.method} ${url.pathname}` }));
    return;
  }
  if (fake.sse) {
    res.writeHead(200, {
      ...cors,
      "content-type": "text/event-stream",
      "cache-control": "no-cache",
      connection: "keep-alive",
    });
    res.end();
    return;
  }
  res.writeHead(fake.status, { ...cors, "content-type": "application/json" });
  res.end(JSON.stringify(fake.body));
});
await new Promise((resolve) => apiServer.listen(0, "127.0.0.1", resolve));
const apiPort = apiServer.address().port;

const webServer = http.createServer((req, res) => {
  const url = new URL(req.url ?? "/", "http://127.0.0.1");
  let file = path.join(dist, decodeURIComponent(url.pathname));
  if (!file.startsWith(dist)) {
    res.writeHead(403);
    res.end();
    return;
  }
  if (!fs.existsSync(file) || fs.statSync(file).isDirectory()) {
    if (url.pathname.startsWith("/_expo/") || url.pathname.startsWith("/assets/")) {
      res.writeHead(404);
      res.end("not found");
      return;
    }
    file = path.join(dist, "index.html");
  }
  const ext = path.extname(file);
  res.writeHead(200, { "content-type": MIME[ext] ?? "application/octet-stream" });
  fs.createReadStream(file).pipe(res);
});
await new Promise((resolve) => webServer.listen(0, "127.0.0.1", resolve));
const webPort = webServer.address().port;

const browser = await chromium.launch({
  args: ["--no-sandbox", "--disable-gpu"],
  ...(process.env.CHROME_PATH ? { executablePath: process.env.CHROME_PATH } : {}),
  ...(process.env.PW_LD_LIBRARY_PATH
    ? {
        env: {
          ...process.env,
          LD_LIBRARY_PATH: process.env.PW_LD_LIBRARY_PATH,
          ...(process.env.PW_FONTCONFIG_FILE
            ? { FONTCONFIG_FILE: process.env.PW_FONTCONFIG_FILE }
            : {}),
        },
      }
    : {}),
});
const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
await context.addInitScript(
  ({ apiUrl }) => {
    globalThis.__STAR_WEB_MODE__ = "true";
    globalThis.__STAR_GENLABS_API_URL__ = apiUrl;
    localStorage.setItem("star.genlabs.session_id", "fake-session");
  },
  { apiUrl: `http://127.0.0.1:${apiPort}` },
);
const page = await context.newPage();
const consoleErrors = [];
page.on("pageerror", (error) => consoleErrors.push(String(error)));
const result = { tag, threads: threads.map((thread) => ({ id: thread.id, title: thread.title })) };
try {
  await page.goto(`http://127.0.0.1:${webPort}/`, { waitUntil: "domcontentloaded" });
  await page.waitForSelector('[data-testid="sidebar-sessions"]', { timeout: 30000 });
  // The sidebar lists the account's cloud thread.
  await page
    .locator('[data-testid="sidebar-workspace-row-genlabs-star:workspace:star"]')
    .first()
    .waitFor({ timeout: 20000 })
    .catch(() => undefined);
  result.sidebarText = await page.locator("body").innerText();
  await page.locator('[data-testid="sidebar-sessions"]').click();
  await page.waitForTimeout(2500);
  result.historyText = await page.locator("body").innerText();
  result.emptyShown = (await page.locator('[data-testid="sessions-empty"]').count()) > 0;
  result.rows = await page.locator('[data-testid^="agent-row-genlabs-star-"]').count();
  await page.screenshot({ path: path.join(outDir, `${tag}-history.png`) });
  if (result.rows > 0) {
    const firstTitle = threads[0].title;
    await page.getByText(firstTitle, { exact: true }).first().click();
    await page.waitForTimeout(1800);
    result.openedUrl = page.url();
    result.openedText = await page.locator("body").innerText();
    await page.screenshot({ path: path.join(outDir, `${tag}-opened.png`) });
  }
  result.apiCalls = apiCalls;
  result.consoleErrors = consoleErrors;
  fs.writeFileSync(path.join(outDir, `${tag}-result.json`), JSON.stringify(result, null, 2));
  console.log(JSON.stringify(result, null, 2));
} finally {
  await browser.close();
  webServer.close();
  apiServer.close();
}
