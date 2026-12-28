// Combined Star Web proof with a local fixture (no live Deca session, no live rows).
// Serves the rebuilt dist-star-web and mocks https://api.genlabs.dev in Playwright.
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const scriptDir = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(scriptDir, "../..");
const paseoDir = process.env.STAR_PASEO_DIR ?? path.join(repoRoot, ".work/paseo-verify-1");
const dist = process.env.STAR_WEB_DIST ?? path.join(paseoDir, "packages/app/dist-star-web");
const require = createRequire(path.join(paseoDir, "package.json"));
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
  const url = new URL(req.url ?? "/", "http://127.0.0.1:3011");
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
await new Promise((resolve) => server.listen(3011, "127.0.0.1", resolve));

const stopAt = new Date(Date.now() + 30 * 60 * 1000).toISOString();
const baseThreads = [
  {
    id: "thread-cloud-1",
    title: "Cloud fixture thread",
    project_key: "github.com/genlabsai/star",
    state: "idle",
    role: "owner",
    created_at: "2026-12-23T10:00:00.000Z",
    updated_at: "2026-12-24T09:00:00.000Z",
  },
  {
    id: "thread-local-1",
    title: "Local fixture thread",
    project_key: "github.com/genlabsai/star",
    state: "idle",
    role: "owner",
    created_at: "2026-12-22T10:00:00.000Z",
    updated_at: "2026-12-23T09:00:00.000Z",
  },
];

function snapshot(thread) {
  const isLocal = thread.id === "thread-local-1";
  return {
    thread,
    run_id: isLocal ? "run-local-1" : null,
    runs: isLocal
      ? [
          {
            id: "run-local-1",
            thread_id: thread.id,
            state: "done",
            local: true,
            device_id: "other-device",
            started_at: "2026-12-23T08:00:00.000Z",
            ended_at: "2026-12-23T08:05:00.000Z",
          },
        ]
      : [],
    events: [
      {
        id: 1,
        sequence: 1,
        kind: "message",
        payload: { role: "user", message_id: "m1", text: "Hello fixture" },
        created_at: "2026-12-24T09:00:00.000Z",
      },
      {
        id: 2,
        sequence: 2,
        kind: "message",
        payload: {
          role: "assistant",
          message_id: "m2",
          parts: [{ type: "text", text: "Fixture answer." }],
        },
        created_at: "2026-12-24T09:00:05.000Z",
      },
    ],
    last_sequence: 2,
    role: "owner",
  };
}

function makeFixture() {
  const threads = baseThreads.map((t) => ({ ...t }));
  const state = { mode: "ok", created: [], calls: [], runs: [] };
  function handle(url, method, body) {
    state.calls.push({ method, path: url.pathname + url.search, body: body || "" });
    if (state.mode === "401") {
      state.lastResponse = { status: 401, body: { error: "not signed in" } };
      return { status: 401, body: { error: "not signed in" } };
    }
    const p = url.pathname;
    if (method === "GET" && p === "/deca/v1/threads") {
      return { status: 200, body: { threads } };
    }
    if (method === "POST" && p === "/deca/v1/threads") {
      const parsed = (() => {
        try {
          return JSON.parse(body || "{}");
        } catch {
          return {};
        }
      })();
      const now = "2026-12-24T10:00:00.000Z";
      const thread = {
        id: "thread-cloud-new",
        title: "New cloud fixture thread",
        project_key: parsed.project_key ?? "github.com/genlabsai/star",
        state: "idle",
        role: "owner",
        created_at: now,
        updated_at: now,
      };
      state.created.push({ requestBody: parsed, thread });
      threads.unshift(thread);
      return { status: 201, body: { thread } };
    }
    if (method === "POST" && /\/deca\/v1\/threads\/[^/]+\/wake$/.test(p)) {
      state.runs.push(p.split("/").at(-2));
      return { status: 200, body: { ...threads[0], idle: true, stops_at: stopAt } };
    }
    if (method === "POST" && /\/deca\/v1\/threads\/[^/]+\/prompt$/.test(p)) {
      return { status: 202, body: { accepted: true } };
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
      return { status: 200, body: snapshot(thread) };
    }
    return null;
  }
  return { state, handle };
}

async function newPage(browser, fixture) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
  await context.addInitScript(() => {
    globalThis.__STAR_WEB_MODE__ = "true";
    if (!sessionStorage.getItem("proof-seeded")) {
      sessionStorage.setItem("proof-seeded", "1");
      localStorage.setItem("star.genlabs.session_id", "fixture-session");
    }
  });
  const page = await context.newPage();
  await page.route("https://api.genlabs.dev/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const fake = fixture.handle(url, req.method(), req.postData());
    if (!fake) {
      await route.fulfill({
        status: 404,
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ error: "not mocked", path: url.pathname }),
      });
      return;
    }
    if (fake.sse) {
      await route.fulfill({ status: 200, headers: { "content-type": "text/event-stream" }, body: "" });
      return;
    }
    await route.fulfill({
      status: fake.status,
      headers: { "content-type": "application/json" },
      body: JSON.stringify(fake.body),
    });
  });
  return { context, page };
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

const results = {};
const browser = await chromium.launch({
  headless: true,
  args: ["--no-sandbox", "--disable-dev-shm-usage", "--disable-web-security"],
});

try {
  // --- 1. Provider list is populated, and cloud thread create works. ---
  {
    const fixture = makeFixture();
    const { context, page } = await newPage(browser, fixture);
    try {
      await page.goto("http://127.0.0.1:3011/", { waitUntil: "domcontentloaded" });
      await page.waitForTimeout(3500);
      await page.getByTestId("sidebar-global-new-workspace").click();
      await page.waitForTimeout(1200);
      await page.getByTestId("combined-model-selector").click();
      await page.waitForSelector('[data-testid="model-picker"]', { timeout: 10000 });
      const providerHeader = (await page.getByTestId("model-picker").textContent()).trim();
      const gpt = (await page.getByTestId("model-row-star-gpt-5.2").textContent()).trim();
      const gemini = (await page.getByTestId("model-row-star-gemini-3.1-flash-lite").textContent()).trim();
      await page.screenshot({ path: path.join(scriptDir, "01-provider-list.png"), fullPage: true });
      if (!providerHeader.includes("Star")) throw new Error("Star provider label missing");
      if (!gpt.includes("GPT-5.2")) throw new Error("GPT-5.2 model row missing");
      if (!gemini.includes("Gemini 3.1 Flash Lite")) throw new Error("Gemini 3.1 Flash Lite model row missing");

      await page.getByTestId("model-row-star-gpt-5.2").click();
      await page.waitForTimeout(400);
      await page.getByTestId("workspace-create-submit").click();
      await page.waitForTimeout(2500);
      const createCall = fixture.state.calls.find(
        (c) => c.method === "POST" && c.path === "/deca/v1/threads",
      );
      if (!createCall) throw new Error("POST /deca/v1/threads was not sent");
      const body = JSON.parse(createCall.body);
      if (body.source !== "cloud") throw new Error(`create source is not cloud: ${createCall.body}`);
      if (!body.project_key) throw new Error(`create project_key missing: ${createCall.body}`);
      if (fixture.state.created.length !== 1) throw new Error("cloud thread fixture was not created");
      await page.waitForTimeout(1500);
      const postCreateCalls = fixture.state.calls.map((c) => `${c.method} ${c.path}`);
      const postCreatePosts = fixture.state.calls.filter(
        (c) =>
          c.method === "POST" &&
          !(c.path === "/deca/v1/threads") &&
          (c.path.endsWith("/wake") || c.path.endsWith("/prompt")),
      );
      await page.screenshot({ path: path.join(scriptDir, "02-cloud-created.png"), fullPage: true });
      results.providers = {
        providerPickerText: providerHeader.replace(/\s+/g, " "),
        models: [gpt.replace(/\s+/g, " "), gemini.replace(/\s+/g, " ")],
        createRequest: { method: createCall.method, path: createCall.path, body },
        createdThreadId: fixture.state.created[0].thread.id,
        postCreateCalls,
        postWakeOrPromptAfterCreate: postCreatePosts.length,
      };
      if (postCreatePosts.length !== 0) {
        throw new Error("creating the cloud thread woke a run");
      }
    } finally {
      await context.close();
    }
  }

  // --- 2. Opening threads never wakes a run; local run is read-only. ---
  {
    const fixture = makeFixture();
    const { context, page } = await newPage(browser, fixture);
    try {
      await page.goto("http://127.0.0.1:3011/", { waitUntil: "domcontentloaded" });
      await page.waitForTimeout(3500);
      // Opening the workspace opens its thread (the local fixture thread here).
      fixture.state.calls.length = 0;
      await page.getByTestId("sidebar-workspace-row-genlabs-star:workspace:github.com/genlabsai/star").click();
      await page.waitForTimeout(3000);
      const localOpenCalls = fixture.state.calls.map((c) => `${c.method} ${c.path}`);
      const localOpenPosts = fixture.state.calls.filter((c) => c.method === "POST");
      if (localOpenPosts.length !== 0) {
        throw new Error(`opening the workspace/local thread sent POST: ${JSON.stringify(localOpenPosts)}`);
      }
      if (!localOpenCalls.some((c) => c.startsWith("GET /deca/v1/threads/thread-local-1"))) {
        throw new Error("local thread snapshot was not read on open");
      }

      // Open the cloud thread: reads only, no wake or prompt.
      fixture.state.calls.length = 0;
      await page.getByTestId("workspace-tab-agent_thread-cloud-1").click();
      await page.waitForTimeout(3000);
      const cloudCalls = fixture.state.calls.map((c) => `${c.method} ${c.path}`);
      const cloudWakes = fixture.state.calls.filter(
        (c) => c.method === "POST" && (c.path.endsWith("/wake") || c.path.endsWith("/prompt")),
      );
      await page.screenshot({ path: path.join(scriptDir, "03-cloud-thread-open.png"), fullPage: true });
      if (cloudWakes.length !== 0) throw new Error(`opening cloud thread sent POST: ${JSON.stringify(cloudWakes)}`);
      if (!cloudCalls.some((c) => c.startsWith("GET /deca/v1/threads/thread-cloud-1"))) {
        throw new Error("cloud thread snapshot was not read");
      }

      // Return to the local-run thread: reads only, read-only notice, no composer.
      fixture.state.calls.length = 0;
      await page.getByTestId("workspace-tab-agent_thread-local-1").click();
      await page.waitForTimeout(3000);
      const localCalls = fixture.state.calls.map((c) => `${c.method} ${c.path}`);
      const localWakes = fixture.state.calls.filter(
        (c) => c.method === "POST" && (c.path.endsWith("/wake") || c.path.endsWith("/prompt")),
      );
      const notice = page.locator('[data-testid="genlabs-local-read-only"]:visible');
      const noticeCount = await notice.count();
      const noticeText = noticeCount ? (await notice.first().textContent()).trim() : "";
      const promptInputs = await page.locator('textarea[aria-label="Message agent..."]:visible').count();
      await page.screenshot({ path: path.join(scriptDir, "04-local-thread-readonly.png"), fullPage: true });
      if (localWakes.length !== 0) throw new Error(`returning to local thread sent POST: ${JSON.stringify(localWakes)}`);
      if (noticeCount !== 1) throw new Error("local read-only notice is missing");
      if (!noticeText.includes("Read-only here.")) throw new Error("local read-only text is wrong");
      if (promptInputs !== 0) throw new Error("local read-only thread shows the prompt composer");
      results.noWake = {
        localOpenCalls,
        localOpenPostRequests: localOpenPosts.length,
        cloudThreadCalls: cloudCalls,
        cloudPostWakeOrPrompt: cloudWakes.length,
        localThreadCalls: localCalls,
        localPostWakeOrPrompt: localWakes.length,
        localReadOnlyNotice: noticeText.replace(/\s+/g, " "),
        localPromptInputs: promptInputs,
        fixtureWakesCreated: fixture.state.runs.length,
      };
      if (fixture.state.runs.length !== 0) throw new Error("fixture recorded a wake during thread opens");
    } finally {
      await context.close();
    }
  }

  // --- 3. A 401 clears cached account state and shows the sign-in gate. ---
  {
    const fixture = makeFixture();
    const { context, page } = await newPage(browser, fixture);
    try {
      await page.goto("http://127.0.0.1:3011/", { waitUntil: "domcontentloaded" });
      await page.waitForTimeout(3500);
      await page.getByTestId("sidebar-workspace-row-genlabs-star:workspace:github.com/genlabsai/star").click();
      await page.waitForTimeout(2000);
      // Open the cloud fixture thread so the composer is present for the draft.
      await page.getByTestId("workspace-tab-agent_thread-cloud-1").click();
      const composer = page.locator('textarea[placeholder*="Message the agent"]:visible').first();
      await composer.waitFor({ timeout: 15000 });
      await page.waitForTimeout(1600);
      // Type an unsent draft so the gate can prove it was kept.
      await composer.fill("unsent proof message");
      await page.waitForTimeout(900);
      const warmCacheRows = await cacheRowCount(page);
      await page.screenshot({ path: path.join(scriptDir, "05-signed-in-cached.png"), fullPage: true });
      if (warmCacheRows <= 0) throw new Error("warm state missing IndexedDB cache rows");

      // Flip the fixture to 401 and trigger account reads with a reload.
      fixture.state.mode = "401";
      fixture.state.calls.length = 0;
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.waitForSelector('[data-testid="star-web-sign-in"]', { timeout: 20000 });
      await page.waitForTimeout(1200);
      const cacheRows = await cacheRowCount(page);
      const state = await page.evaluate(() => ({
        body: document.body.innerText,
        signIn: Boolean(document.querySelector('[data-testid="star-web-sign-in"]')),
        expiredWording:
          document.querySelector('[data-testid="star-web-session-expired"]')?.textContent ?? null,
        draftWording: document.querySelector('[data-testid="star-web-unsent-draft"]')?.textContent ?? null,
        staleThreadRows: document.querySelectorAll('[data-testid^="sidebar-workspace-row-"]').length,
        localStorageKeys: Object.keys(localStorage).sort(),
        sessionStored: localStorage.getItem("star.genlabs.session_id"),
        drafts: localStorage.getItem("paseo-drafts"),
      }));
      const calls = fixture.state.calls.map((c) => `${c.method} ${c.path}`);
      await page.screenshot({ path: path.join(scriptDir, "06-401-sign-in-gate.png"), fullPage: true });
      if (!state.signIn) throw new Error("sign-in gate missing after 401");
      if (!state.expiredWording?.includes("Your session expired.")) throw new Error("expired wording missing");
      if (state.staleThreadRows > 0) throw new Error("stale workspace rows remain after 401");
      for (const needle of ["Cloud fixture thread", "Hello fixture", "Fixture answer."]) {
        if (state.body.includes(needle)) throw new Error(`stale text remains after 401: ${needle}`);
      }
      if (state.sessionStored !== null) throw new Error("stored session was not cleared");
      if (state.localStorageKeys.includes("workspace-layout-state")) {
        throw new Error("workspace layout cache was not cleared");
      }
      if (cacheRows !== 0) throw new Error(`IndexedDB cache not cleared: ${cacheRows} rows`);
      if (!state.draftWording?.includes("Your unsent message was kept.")) {
        throw new Error("unsent draft notice missing on the gate");
      }
      if (!state.drafts?.includes("unsent proof message")) throw new Error("unsent draft text was lost");
      if (!calls.some((c) => c.startsWith("GET /deca/v1/threads"))) {
        throw new Error("no account request was sent before the gate");
      }
      results.sessionExpired = {
        warmCacheRows,
        cacheRowsAfter401: cacheRows,
        signInGateVisible: state.signIn,
        expiredWording: state.expiredWording.trim(),
        draftWording: state.draftWording?.trim() ?? null,
        draftKept: state.drafts?.includes("unsent proof message") ?? false,
        sessionStored: state.sessionStored,
        localStorageKeys: state.localStorageKeys,
        accountCallsAfter401: calls,
        retriedThreadsRead: calls.filter((c) => c === "GET /deca/v1/threads?limit=100").length,
      };
    } finally {
      await context.close();
    }
  }
} finally {
  await browser.close();
  server.close();
}

fs.writeFileSync(path.join(scriptDir, "proof-results.json"), JSON.stringify(results, null, 2));
console.log(JSON.stringify(results, null, 2));
console.log("COMBINED STAR WEB PROOF PASSED");
