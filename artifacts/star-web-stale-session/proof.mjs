import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";

const root = process.cwd();
const dist = path.join(root, ".paseo/packages/app/dist-star-web");
const outDir = path.join(root, "artifacts/star-web-stale-session");
const require = createRequire(path.join(root, ".paseo/package.json"));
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

const server = http.createServer((req, res) => {
  const url = new URL(req.url ?? "/", "http://127.0.0.1:3002");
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
await new Promise((resolve) => server.listen(3002, "127.0.0.1", resolve));

const threads = [
  {
    id: "thread-proof-1",
    title: "Proof thread stale row",
    project_key: "star",
    state: "idle",
    role: "owner",
    created_at: "2026-12-23T10:00:00.000Z",
    updated_at: "2026-12-24T09:00:00.000Z",
  },
  {
    id: "thread-proof-2",
    title: "Second proof thread",
    project_key: "star",
    state: "idle",
    role: "owner",
    created_at: "2026-12-22T10:00:00.000Z",
    updated_at: "2026-12-23T09:00:00.000Z",
  },
];
const stopAt = new Date(Date.now() + 19 * 60 * 1000).toISOString();

function fakeBody(url, method) {
  const p = url.pathname;
  if (method === "GET" && p === "/deca/v1/threads") return { status: 200, body: { threads } };
  if (method === "POST" && /\/deca\/v1\/threads\/[^/]+\/wake$/.test(p)) {
    return {
      status: 200,
      body: {
        ...threads[0],
        idle: true,
        last_active_at: "2026-12-24T09:00:00.000Z",
        idle_window_seconds: 1200,
        stops_at: stopAt,
        role: "owner",
      },
    };
  }
  if (method === "GET" && /\/deca\/v1\/threads\/[^/]+\/question$/.test(p)) {
    return { status: 200, body: { pending_question: null } };
  }
  if (method === "GET" && /\/deca\/v1\/threads\/[^/]+\/state$/.test(p)) {
    return { status: 200, body: { state: "idle", live: false, idle: true, stops_at: stopAt } };
  }
  if (method === "GET" && /\/deca\/v1\/threads\/[^/]+\/stream$/.test(p)) {
    return { status: 200, sse: true, body: "" };
  }
  if (method === "GET" && /\/deca\/v1\/threads\/[^/]+$/.test(p)) {
    const id = p.split("/").pop();
    const thread = threads.find((t) => t.id === id) ?? threads[0];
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
              text: "Why does the login test fail?",
            },
            created_at: "2026-12-24T09:00:00.000Z",
          },
          {
            id: 2,
            sequence: 2,
            kind: "message",
            payload: {
              role: "assistant",
              message_id: "m2",
              parts: [{ type: "text", text: "The mock session expires early." }],
            },
            created_at: "2026-12-24T09:00:05.000Z",
          },
        ],
        last_sequence: 2,
        role: "owner",
      },
    };
  }
  return null;
}

async function cacheRowCount(page) {
  return page.evaluate(async () => {
    const db = await new Promise((resolve, reject) => {
      const request = indexedDB.open("paseo-replica-row-store");
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    if (!db.objectStoreNames.contains("rows")) {
      db.close();
      return 0;
    }
    const count = await new Promise((resolve, reject) => {
      const transaction = db.transaction("rows", "readonly");
      const request = transaction.objectStore("rows").count();
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    db.close();
    return count;
  });
}

async function waitForCacheCount(page, expected) {
  const started = Date.now();
  while (Date.now() - started < 15000) {
    if ((await cacheRowCount(page)) === expected) return;
    await page.waitForTimeout(200);
  }
  throw new Error(`cache row count did not reach ${expected}`);
}

function attachLiveLog(page, live) {
  page.on("request", (request) => {
    if (request.url().startsWith("https://api.genlabs.dev/")) {
      const entry = {
        phase: "request",
        method: request.method(),
        path: new URL(request.url()).pathname,
        hasCookie: false,
        cookie: null,
      };
      live.push(entry);
      void request
        .allHeaders()
        .then((headers) => {
          entry.cookie = headers["cookie"] ?? null;
          entry.hasCookie = Boolean(entry.cookie);
        })
        .catch(() => undefined);
    }
  });
  page.on("response", (response) => {
    if (response.url().startsWith("https://api.genlabs.dev/")) {
      live.push({
        phase: "response",
        method: response.request().method(),
        path: new URL(response.url()).pathname,
        status: response.status(),
      });
    }
  });
}

async function createWarmContext(browser, { cookieValue, localStorageSession = "stale-session" }) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await context.addInitScript(
    ({ session }) => {
      globalThis.__STAR_WEB_MODE__ = "true";
      if (!sessionStorage.getItem("proof-seeded")) {
        sessionStorage.setItem("proof-seeded", "1");
        if (session) localStorage.setItem("star.genlabs.session_id", session);
      }
    },
    { session: localStorageSession },
  );
  if (cookieValue !== null) {
    await context.addCookies([
      {
        name: "sessionid",
        value: cookieValue,
        domain: "api.genlabs.dev",
        path: "/",
        httpOnly: true,
        secure: true,
        sameSite: "None",
      },
    ]);
  }
  const page = await context.newPage();
  const live = [];
  attachLiveLog(page, live);
  let intercept = true;
  await page.route("https://api.genlabs.dev/**", async (route) => {
    if (!intercept) {
      await route.continue();
      return;
    }
    const request = route.request();
    const url = new URL(request.url());
    const fake = fakeBody(url, request.method());
    if (!fake) {
      await route.fulfill({
        status: 404,
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ error: "not mocked" }),
      });
      return;
    }
    if (fake.sse) {
      await route.fulfill({
        status: 200,
        headers: { "content-type": "text/event-stream" },
        body: "",
      });
      return;
    }
    await route.fulfill({
      status: fake.status,
      headers: { "content-type": "application/json" },
      body: JSON.stringify(fake.body),
    });
  });
  return {
    context,
    page,
    live,
    stopIntercept: async () => {
      intercept = false;
      await page.unroute("https://api.genlabs.dev/**");
    },
  };
}

async function warmSignedInState(page, { typeDraft = false } = {}) {
  await page.goto("http://127.0.0.1:3002/", { waitUntil: "domcontentloaded" });
  await page.waitForSelector('[data-testid="sidebar-workspace-row-genlabs-star:workspace:star"]', {
    timeout: 20000,
  });
  await page.locator('[data-testid="sidebar-workspace-row-genlabs-star:workspace:star"]').click();
  await page.getByText("Proof thread stale row", { exact: true }).first().waitFor({ timeout: 15000 });
  await page.getByText("Why does the login test fail?", { exact: true }).first().waitFor({ timeout: 15000 });
  if (typeDraft) {
    await page
      .locator('textarea[placeholder*="Message the agent"]')
      .first()
      .fill("unsent proof message");
    await page.waitForTimeout(700);
  }
  await page.waitForTimeout(1600);
  const before = {
    body: await page.locator("body").innerText(),
    cacheRows: await cacheRowCount(page),
    localStorageKeys: await page.evaluate(() => Object.keys(localStorage).sort()),
  };
  if (!before.body.includes("Proof thread stale row")) throw new Error("warm state missing thread row");
  if (!before.body.includes("Why does the login test fail?")) {
    throw new Error("warm state missing transcript");
  }
  if (before.cacheRows <= 0) throw new Error("warm state missing IndexedDB cache rows");
  return before;
}

async function assertGateCleared(page, { expectExpired, expectDraft, label }) {
  await page.waitForSelector('[data-testid="star-web-sign-in"]', { timeout: 20000 });
  await waitForCacheCount(page, 0);
  const state = await page.evaluate(() => ({
    body: document.body.innerText,
    signIn: Boolean(document.querySelector('[data-testid="star-web-sign-in"]')),
    expiredWording:
      document.querySelector('[data-testid="star-web-session-expired"]')?.textContent ?? null,
    draftWording: document.querySelector('[data-testid="star-web-unsent-draft"]')?.textContent ?? null,
    appContent: Boolean(document.querySelector('[data-testid="wide-shell"]')),
    staleThreadRows: document.querySelectorAll('[data-testid^="sidebar-workspace-row-"]').length,
    localStorageKeys: Object.keys(localStorage).sort(),
    sessionStored: localStorage.getItem("star.genlabs.session_id"),
    drafts: localStorage.getItem("paseo-drafts"),
  }));
  if (!state.signIn) throw new Error(`${label}: gate missing`);
  if (state.appContent || state.staleThreadRows > 0) throw new Error(`${label}: stale app rows remain`);
  for (const needle of [
    "Proof thread stale row",
    "Second proof thread",
    "Why does the login test fail?",
    "The mock session expires early.",
  ]) {
    if (state.body.includes(needle)) throw new Error(`${label}: stale text remains: ${needle}`);
  }
  if (state.sessionStored !== null) throw new Error(`${label}: stored session not cleared`);
  if (state.localStorageKeys.includes("workspace-layout-state")) {
    throw new Error(`${label}: workspace layout cache not cleared`);
  }
  if (expectExpired) {
    if (!state.expiredWording?.includes("Your session expired.")) {
      throw new Error(`${label}: expired wording missing`);
    }
  } else if (state.expiredWording !== null) {
    throw new Error(`${label}: expired wording shown for a gone sign-in state`);
  }
  if (expectDraft) {
    if (!state.draftWording?.includes("Your unsent message was kept.")) {
      throw new Error(`${label}: unsent draft notice missing`);
    }
    if (!state.drafts?.includes("unsent proof message")) {
      throw new Error(`${label}: unsent draft text was lost`);
    }
  }
  return state;
}

const browser = await chromium.launch({ args: ["--no-sandbox", "--disable-web-security"] });
const results = [];
const scenarios = [
  "open-thread-after-signout",
  "reload-after-signout",
  "stale-cookie-401",
  "signin-state-gone",
];
try {
  for (const scenario of scenarios) {
    const warm = await createWarmContext(browser, {
      cookieValue: scenario === "signin-state-gone" ? null : "stale-session",
    });
    const { context, page, live, stopIntercept } = warm;
    try {
      const before = await warmSignedInState(page, {
        typeDraft: scenario === "open-thread-after-signout",
      });
      if (scenario === "open-thread-after-signout") {
        await page.screenshot({ path: path.join(outDir, "01-signed-in-cached.png") });
      }
      await stopIntercept();
      live.length = 0;
      if (scenario === "open-thread-after-signout") {
        await context.clearCookies();
        await page.getByText("Proof thread stale row", { exact: true }).last().click({ force: true });
        await assertGateCleared(page, {
          expectExpired: true,
          expectDraft: true,
          label: scenario,
        });
        await page.screenshot({ path: path.join(outDir, "02-signout-open-thread-gate.png") });
      } else if (scenario === "reload-after-signout") {
        await context.clearCookies();
        await page.reload({ waitUntil: "domcontentloaded" });
        await assertGateCleared(page, { expectExpired: true, label: scenario });
        await page.screenshot({ path: path.join(outDir, "03-signout-reload-gate.png") });
      } else if (scenario === "stale-cookie-401") {
        await page.reload({ waitUntil: "domcontentloaded" });
        await assertGateCleared(page, { expectExpired: true, label: scenario });
        await page.screenshot({ path: path.join(outDir, "04-stale-cookie-gate.png") });
      } else {
        await context.clearCookies();
        await page.evaluate(() => localStorage.removeItem("star.genlabs.session_id"));
        await page.reload({ waitUntil: "domcontentloaded" });
        await assertGateCleared(page, { expectExpired: false, label: scenario });
        await page.screenshot({ path: path.join(outDir, "05-signin-state-gone-gate.png") });
      }
      const responses = live.filter((entry) => entry.phase === "response");
      const requests = live.filter((entry) => entry.phase === "request");
      if (scenario === "signin-state-gone") {
        if (responses.length !== 0) {
          throw new Error(`${scenario}: account request sent without a sign-in: ${JSON.stringify(responses)}`);
        }
      } else {
        if (responses.length === 0) throw new Error(`${scenario}: no live API request`);
        if (!responses.every((entry) => entry.status === 401)) {
          throw new Error(`${scenario}: expected only 401 from live API: ${JSON.stringify(responses)}`);
        }
      }
      if (scenario === "stale-cookie-401") {
        await page.waitForTimeout(200);
        const cookies = await context.cookies("https://api.genlabs.dev");
        if (!cookies.some((cookie) => cookie.name === "sessionid" && cookie.value === "stale-session")) {
          throw new Error(`${scenario}: stale cookie was not kept in the browser`);
        }
        if (!requests.some((entry) => entry.cookie?.includes("sessionid=stale-session"))) {
          throw new Error(
            `${scenario}: stale cookie was not sent to live API: ${JSON.stringify(requests)}`,
          );
        }
      }
      if (scenario === "open-thread-after-signout") {
        const wakeResponses = responses.filter((entry) => entry.path.endsWith("/wake"));
        if (wakeResponses.length !== 1) {
          throw new Error(`${scenario}: expected one wake 401, got ${wakeResponses.length}`);
        }
      }
      results.push({
        scenario,
        pass: true,
        warmCacheRows: before.cacheRows,
        warmLocalStorageKeys: before.localStorageKeys,
        liveRequests: requests.map((entry) => ({
          method: entry.method,
          path: entry.path,
          hasCookie: entry.hasCookie,
        })),
        liveResponses: responses.map((entry) => ({
          method: entry.method,
          path: entry.path,
          status: entry.status,
        })),
      });
      console.log(`PASS ${scenario}`);
    } finally {
      await context.close();
    }
  }
} finally {
  await browser.close();
  server.close();
}

fs.writeFileSync(path.join(outDir, "proof-results.json"), JSON.stringify(results, null, 2));
console.log(JSON.stringify(results, null, 2));
