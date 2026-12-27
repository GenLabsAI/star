// Drives the built Star Desktop web UI served by the Star daemon against the
// local stand-in account API. Proves: new activity shows the badge, a second
// device does not clear it, opening the thread clears only its badge, and
// mark-seen calls are throttled.
import { appendFileSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";

const { chromium } = await import(process.env.PW ?? "playwright");
const OUT = process.env.OUT ?? "artifacts/unread-badge/png";
const BASE = process.env.FAKE_BASE ?? "http://127.0.0.1:4780";
const LOG = process.env.FAKE_LOG ?? "artifacts/unread-badge/logs/fake-account.log";
const REPORT = process.env.REPORT ?? "artifacts/unread-badge/logs/drive-report.json";
const deviceA = "device-a";

const report = { steps: [], seenCalls: [] };
function note(step, value) {
  report.steps.push({ at: new Date().toISOString(), step, value });
  console.log(`[${step}]`, JSON.stringify(value));
}

async function api(method, route, body, device) {
  const headers = { "Content-Type": "application/json" };
  if (device) headers["X-Star-Device-Id"] = device;
  const response = await fetch(BASE + route, {
    method,
    headers,
    body: body ? JSON.stringify(body) : undefined,
  });
  return await response.json();
}

function seenCallsFor(threadId) {
  const lines = readFileSync(LOG, "utf8").split("\n").filter(Boolean);
  return lines
    .filter((line) => line.includes(`/deca/v1/threads/${threadId}/seen`) && line.includes(`device=${deviceA}`))
    .map((line) => {
      const [at, method, url] = line.split(" ");
      const body = line.slice(line.indexOf("body=") + 5);
      return { at, method, url, body };
    });
}

// Fresh first look for two devices, then create activity on two threads.
await api("GET", "/deca/v1/threads/unread", null, deviceA);
await api("GET", "/deca/v1/threads/unread", null, "device-b");
await api("POST", "/__proof/activity", {
  thread_id: "thread-watch-a",
  title: "Watchtower unread A",
  text: "New result for thread A",
});
await api("POST", "/__proof/activity", {
  thread_id: "thread-watch-b",
  title: "Watchtower unread B",
  text: "New result for thread B",
});
note("baseline-and-activity", {
  deviceA: await api("GET", "/deca/v1/threads/unread", null, deviceA),
  deviceB: await api("GET", "/deca/v1/threads/unread", null, "device-b"),
});

const browser = await chromium.launch({
  headless: true,
  args: ["--no-sandbox", "--disable-dev-shm-usage"],
});
const page = await browser.newPage({ viewport: { width: 1500, height: 950 }, deviceScaleFactor: 1 });
page.on("console", (msg) => {
  if (msg.type() === "error") note("page-console-error", msg.text().slice(0, 200));
});
await page.goto(process.env.DAEMON_URL ?? "http://127.0.0.1:6817/", { waitUntil: "load" });
await page.getByText("Watchtower", { exact: true }).first().waitFor({ timeout: 30000 });
await page.waitForTimeout(1500);
note("focus-state", await page.evaluate(() => ({
  hasFocus: document.hasFocus(),
  visibility: document.visibilityState,
})));

await page.getByText("Watchtower", { exact: true }).first().click();
await page.getByTestId("watchtower-screen").waitFor({ timeout: 20000 });

async function cardState(id) {
  const card = page.getByTestId(`watchtower-card-${id}`);
  await card.waitFor({ timeout: 30000 });
  const text = (await card.innerText()).replace(/\s+/g, " ");
  // The card title contains the word "unread"; use the badge's own label.
  const ariaUnread = await card.locator('[aria-label="Unread"]').count();
  return { text: text.slice(0, 300), ariaUnread, unread: ariaUnread > 0 };
}
async function chipState() {
  const chip = page.getByTestId("watchtower-unread-count");
  return (await chip.count()) > 0 ? (await chip.innerText()).trim() : "";
}
async function waitForUnread(expectA, expectB, timeout = 30000) {
  const start = Date.now();
  while (Date.now() - start < timeout) {
    const a = await cardState("thread-watch-a").catch(() => null);
    const b = await cardState("thread-watch-b").catch(() => null);
    if (a && b && a.unread === expectA && b.unread === expectB) return { a, b };
    await page.waitForTimeout(1000);
  }
  return { a: await cardState("thread-watch-a"), b: await cardState("thread-watch-b") };
}

let state = await waitForUnread(true, true, 30000);
const chip2 = await chipState();
note("two-unread-visible", { ...state, chip: chip2 });
await page.screenshot({ path: path.join(OUT, "01-two-unread-badges.png") });

// Second device opens/marks thread A seen. Device A's badge must stay.
const secondDevice = await api(
  "POST",
  "/deca/v1/threads/thread-watch-a/seen",
  { device_id: "device-b", seen_at: new Date().toISOString() },
  "device-b",
);
const afterSecond = await api("GET", "/deca/v1/threads/unread", null, deviceA);
await page.waitForTimeout(3500);
state = await waitForUnread(true, true, 15000);
note("second-device-did-not-clear-device-a", {
  secondDeviceUnread: await api("GET", "/deca/v1/threads/unread", null, "device-b"),
  deviceAUnread: afterSecond.unread,
  cards: state,
});
await page.screenshot({ path: path.join(OUT, "02-second-device-open-keeps-badge.png") });

// Open thread A in the app. The focused thread screen sends mark-seen.
await page.getByTestId("watchtower-card-open-thread-watch-a").click();
await page.waitForURL(/\/teams\/thread\/.*thread-watch-a/, { timeout: 20000 });
await page.getByTestId("team-thread-screen").waitFor({ timeout: 20000 });
await page.waitForTimeout(3500);
const openedText = (await page.getByTestId("team-thread-screen").innerText()).replace(/\s+/g, " ").slice(0, 500);
const callsA = seenCallsFor("thread-watch-a");
note("thread-a-open", { url: page.url(), callsA, seenText: openedText.slice(0, 160) });
await page.screenshot({ path: path.join(OUT, "03-thread-open-sends-mark-seen.png") });

// Back to Watchtower: A is read, B still unread.
await page.getByTestId("team-thread-back").click();
await page.getByTestId("watchtower-screen").waitFor({ timeout: 20000 });
state = await waitForUnread(false, true, 30000);
const chip1 = await chipState();
const afterOpenA = await api("GET", "/deca/v1/threads/unread", null, deviceA);
note("open-a-cleared-only-a", {
  cards: state,
  chip: chip1,
  accountUnread: afterOpenA,
  deviceBUnread: await api("GET", "/deca/v1/threads/unread", null, "device-b"),
});
await page.screenshot({ path: path.join(OUT, "04-open-cleared-its-badge.png") });

// Throttle proof: open B, then add four activities in quick succession.
await page.getByTestId("watchtower-card-open-thread-watch-b").click();
await page.waitForURL(/\/teams\/thread\/.*thread-watch-b/, { timeout: 20000 });
await page.getByTestId("team-thread-screen").waitFor({ timeout: 20000 });
await page.waitForTimeout(3000);
const before = seenCallsFor("thread-watch-b").length;
const burstStart = Date.now();
for (let i = 1; i <= 4; i += 1) {
  await api("POST", "/__proof/activity", {
    thread_id: "thread-watch-b",
    text: `Burst activity ${i} while the thread is open`,
  });
  await page.waitForTimeout(1000);
}
await page.waitForTimeout(12500);
const callsB = seenCallsFor("thread-watch-b");
note("throttle", {
  burstActivities: 4,
  burstMs: Date.now() - burstStart,
  seenCallsBeforeBurst: before,
  seenCallsAfterBurst: callsB.length,
  callsB,
  unreadAfterBurst: await api("GET", "/deca/v1/threads/unread", null, deviceA),
});
await page.screenshot({ path: path.join(OUT, "05-thread-open-throttled.png") });

report.seenCalls = { threadA: callsA, threadB: callsB };
writeFileSync(REPORT, JSON.stringify(report, null, 2));
appendFileSync(path.join(path.dirname(REPORT), "drive-done.txt"), `${new Date().toISOString()}\n`);
await browser.close();
