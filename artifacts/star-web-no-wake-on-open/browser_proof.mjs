import { chromium } from "../../.paseo-build/node_modules/playwright/index.mjs";
import fs from "node:fs";

const apiKey = process.env.DECA_API_KEY;
if (!apiKey) throw new Error("DECA_API_KEY is not set");
const localThread = "02bbcd5c-e2b1-4c54-876c-3f225e89a098";
const cloudThread = "052ba05e-05a0-466a-a9a9-5d4293715153";
const promptText = "Reply with one word: ok";
const sendPrompt = process.env.SEND_CLOUD_PROMPT === "1";
const base = "http://127.0.0.1:8899";
const live = "https://api.genlabs.dev";
const outDir = new URL(".", import.meta.url).pathname;

async function liveRuns(threadId) {
  const res = await fetch(`${live}/deca/v1/runs`, { headers: { Authorization: `Bearer ${apiKey}` } });
  if (!res.ok) throw new Error(`GET /runs failed: ${res.status}`);
  const data = await res.json();
  return (data.runs || [])
    .filter((r) => r.thread_id === threadId)
    .map((r) => ({ id: r.id, state: r.state, local: r.local, started_at: r.started_at }))
    .sort((a, b) => String(a.started_at).localeCompare(String(b.started_at)));
}

const browser = await chromium.launch({ headless: true, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
await context.addInitScript(({ key, apiBase }) => {
  globalThis.__STAR_WEB_MODE__ = "true";
  globalThis.__STAR_GENLABS_API_URL__ = apiBase;
  localStorage.setItem("star.genlabs.api_key", key);
}, { key: apiKey, apiBase: base });
const page = await context.newPage();
let events = [];
page.on("request", (r) => {
  if (!r.url().includes("/deca/")) return;
  const u = new URL(r.url());
  events.push({ kind: "request", method: r.method(), path: u.pathname + u.search, body: r.postData() || "" });
});
page.on("response", (r) => {
  if (!r.url().includes("/deca/")) return;
  const u = new URL(r.url());
  if (r.request().method() === "POST" || u.pathname.endsWith("/state")) {
    events.push({ kind: "response", status: r.status(), method: r.request().method(), path: u.pathname + u.search });
  }
});
page.on("requestfailed", (r) => {
  if (r.url().includes("/deca/")) {
    events.push({ kind: "failed", method: r.method(), path: new URL(r.url()).pathname, error: r.failure()?.errorText });
  }
});
const report = { base, live, localThread, cloudThread, steps: [] };

function postEvents(threadId, method) {
  return events.filter((e) => e.kind === "request" && e.method === method && e.path.startsWith(`/deca/v1/threads/${threadId}/`));
}
function stepSummary(name, threadId, extra) {
  const reqs = events.filter((e) => e.kind === "request");
  const res = events.filter((e) => e.kind === "response");
  return {
    name,
    threadId,
    requests: reqs,
    responses: res,
    wakePosts: postEvents(threadId, "POST").filter((e) => e.path.endsWith("/wake")),
    promptPosts: postEvents(threadId, "POST").filter((e) => e.path.endsWith("/prompt")),
    ...extra,
  };
}

try {
  await page.goto(`${base}/`, { waitUntil: "domcontentloaded" });
  await page.waitForTimeout(5000);
  await page.getByTestId("sidebar-workspace-row-genlabs-star:workspace:github.com/genlabsai/star").click();
  await page.waitForTimeout(3000);
  report.steps.push({ name: "open-workspace", note: "workspace row opens the default thread", requests: events.filter((e) => e.kind === "request"), responses: events.filter((e) => e.kind === "response") });

  // 1. Local-started thread: open only, no wake, read-only UI.
  const localRunsBefore = await liveRuns(localThread);
  events = [];
  await page.getByTestId(`workspace-tab-agent_${localThread}`).click();
  await page.waitForTimeout(5000);
  const localNotice = page.locator('[data-testid="genlabs-local-read-only"]:visible');
  const localNoticeCount = await localNotice.count();
  const localNoticeText = localNoticeCount ? (await localNotice.first().textContent()).trim() : "";
  const localPromptInputs = await page.locator('textarea[aria-label="Message agent..."]:visible').count();
  const localRunsAfter = await liveRuns(localThread);
  await page.screenshot({ path: `${outDir}01-local-thread-read-only.png`, fullPage: true });
  report.steps.push(stepSummary("open-local-thread", localThread, {
    runsBefore: localRunsBefore,
    runsAfter: localRunsAfter,
    runsUnchanged: JSON.stringify(localRunsBefore) === JSON.stringify(localRunsAfter),
    readOnlyNoticeVisible: localNoticeCount === 1,
    readOnlyNoticeText: localNoticeText,
    promptInputsVisible: localPromptInputs,
  }));
  if (localRunsBefore.length === 0) throw new Error("local test thread has no run; cannot prove local run read-only");
  if (postEvents(localThread, "POST").length !== 0) throw new Error("opening the local thread sent a POST request");
  if (JSON.stringify(localRunsBefore) !== JSON.stringify(localRunsAfter)) throw new Error("opening the local thread changed its runs");
  if (localNoticeCount !== 1 || !localNoticeText.includes("Read-only here.")) throw new Error("local read-only notice is missing");
  if (localPromptInputs !== 0) throw new Error("local read-only thread still shows the prompt input");

  // 2. Cloud thread: open only, no wake; composer is present.
  const cloudRunsBefore = await liveRuns(cloudThread);
  events = [];
  await page.getByTestId(`workspace-tab-agent_${cloudThread}`).click();
  await page.waitForTimeout(5000);
  const cloudReadOnlyCount = await page.locator('[data-testid="genlabs-local-read-only"]:visible').count();
  const cloudComposerCount = await page.locator('textarea[aria-label="Message agent..."]:visible').count();
  const cloudRunsAfterOpen = await liveRuns(cloudThread);
  await page.screenshot({ path: `${outDir}02-cloud-thread-open.png`, fullPage: true });
  report.steps.push(stepSummary("open-cloud-thread", cloudThread, {
    runsBefore: cloudRunsBefore,
    runsAfter: cloudRunsAfterOpen,
    runsUnchanged: JSON.stringify(cloudRunsBefore) === JSON.stringify(cloudRunsAfterOpen),
    readOnlyNoticeVisible: cloudReadOnlyCount > 0,
    composerVisible: cloudComposerCount > 0,
  }));
  if (postEvents(cloudThread, "POST").length !== 0) throw new Error("opening the cloud thread sent a POST request");
  if (JSON.stringify(cloudRunsBefore) !== JSON.stringify(cloudRunsAfterOpen)) throw new Error("opening the cloud thread changed its runs");
  if (cloudReadOnlyCount !== 0) throw new Error("cloud thread is unexpectedly marked read-only");
  if (cloudComposerCount !== 1) throw new Error("cloud thread composer is missing");

  // 3. Optional cloud prompt: off by default because the prompt proof was already
  // captured once against the live API (wake 200, prompt 202). Set
  // SEND_CLOUD_PROMPT=1 to repeat and send a live prompt.
  if (sendPrompt) {
    events = [];
    const box = page.locator('textarea[aria-label="Message agent..."]:visible').first();
    await box.fill(promptText);
    await page.waitForTimeout(400);
    await page.getByRole("button", { name: "Send message" }).click();
    const deadline = Date.now() + 120000;
    while (Date.now() < deadline) {
      await page.waitForTimeout(2000);
      if (events.some((e) => e.kind === "response" && e.method === "POST" && e.path.endsWith("/prompt"))) break;
    }
    await page.waitForTimeout(1500);
    const cloudRunsAfterPrompt = await liveRuns(cloudThread);
    await page.screenshot({ path: `${outDir}03-cloud-thread-prompted.png`, fullPage: true });
    report.steps.push(stepSummary("prompt-cloud-thread", cloudThread, {
      promptText,
      runsAfter: cloudRunsAfterPrompt,
    }));
  } else {
    report.steps.push({ name: "prompt-cloud-thread", skipped: true, reason: "SEND_CLOUD_PROMPT is not 1; live prompt proof recorded separately" });
  }
} finally {
  await browser.close();
}

fs.writeFileSync(`${outDir}browser-proof.json`, JSON.stringify(report, null, 2));
for (const s of report.steps) {
  console.log(`\n== ${s.name} ==`);
  if (s.requests) for (const r of s.requests) console.log(`${r.method} ${r.path}${r.body ? " " + r.body.slice(0, 80) : ""}`);
  if (s.responses) for (const r of s.responses) console.log(`-> ${r.status} ${r.method} ${r.path}`);
  for (const k of ["runsBefore", "runsAfter", "runsUnchanged", "readOnlyNoticeVisible", "readOnlyNoticeText", "promptInputsVisible", "composerVisible", "skipped", "reason"]) {
    if (s[k] !== undefined) console.log(`${k}: ${JSON.stringify(s[k])}`);
  }
}
console.log("\nPROOF ASSERTIONS PASSED");
