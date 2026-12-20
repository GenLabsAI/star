// Captures the Star Desktop web UI (served by the daemon at 127.0.0.1:3030
// through preview-proxy.mjs) searching the live cloud route and opening a
// cloud result read-only.
//
// The page talks to its Electron main process through window.paseoDesktop.
// A browser has no main process, so a stub is added after load. The stub calls
// the local bridge server, which runs the real `star session search --json
// --all --limit 50` and `star session show <id> --json` commands against the
// same Star store with the test account's session cookie.
import { mkdirSync, writeFileSync } from "node:fs";
import path from "node:path";

const { chromium } = await import(process.env.PW);
const OUT = process.env.OUT;
const EXE = process.env.SHELL_BIN;
mkdirSync(OUT, { recursive: true });

const browser = await chromium.launch({
  executablePath: EXE,
  headless: true,
  args: ["--no-sandbox", "--disable-dev-shm-usage"],
});
const page = await browser.newPage({ viewport: { width: 1700, height: 1000 }, deviceScaleFactor: 1 });
await page.goto("http://127.0.0.1:3030/", { waitUntil: "load" });
await page.waitForTimeout(5000);

// The app starts on its welcome page. History is where the search box lives.
await page.evaluate(() => {
  const link = [...document.querySelectorAll("*")].find(
    (el) => el.children.length === 0 && el.textContent.trim() === "History",
  );
  if (link) link.click();
});
await page.waitForTimeout(2000);
await page.getByTestId("sessions-search-input").waitFor({ timeout: 20000 });

// A browser has no Electron main process, so the bridge stub is added after
// the app has connected to the daemon. Only the Star search uses it.
await page.evaluate(() => {
  window.paseoDesktop = {
    platform: "linux",
    deviceName: "proof",
    searchStarSessions: async (input) => {
      const response = await fetch(`/bridge/search?q=${encodeURIComponent(input.query)}`);
      return await response.json();
    },
    readStarSession: async (id) => {
      const response = await fetch(`/bridge/session?id=${encodeURIComponent(id)}`);
      return await response.json();
    },
  };
});

const field = page.getByTestId("sessions-search-input");

async function bodyText() {
  return (await page.evaluate(() => document.body.textContent)).replace(/\s+/g, " ");
}

function section(text, marker, before, length) {
  const at = text.indexOf(marker);
  return at < 0 ? text.slice(0, length) : text.slice(Math.max(0, at - before), at + length);
}

await field.fill("CLOUD-STEP-TWO");
await page.getByText("In Star sessions", { exact: false }).first().waitFor({ timeout: 30000 });
await page.waitForTimeout(4000);
await page.screenshot({ path: path.join(OUT, "desktop-search-cloud.png") });
const searchText = await bodyText();
writeFileSync(
  path.join(OUT, "desktop-search-cloud.txt"),
  section(searchText, "In Star sessions", 120, 1400) + "\n",
);

// Open the first cloud result (a thread that exists only in the cloud).
await page.getByTestId("star-session-hit-c8804044-9132-46c7-bf5f-bfd4fcdebd21").click();
const sheet = page.getByTestId("star-session-sheet");
await sheet.waitFor({ timeout: 20000 });
await sheet.getByText("CLOUD-STEP-ONE", { exact: false }).first().waitFor({ timeout: 30000 });
await page.waitForTimeout(800);
await page.screenshot({ path: path.join(OUT, "desktop-cloud-open.png") });
const sheetText = await sheet.innerText();
writeFileSync(path.join(OUT, "desktop-cloud-open.txt"), sheetText + "\n");

// A wider query returns 9 real cloud hits, more than the old 8-hit limit.
await page.reload({ waitUntil: "load" });
await page.waitForTimeout(5000);
await page.evaluate(() => {
  const link = [...document.querySelectorAll("*")].find(
    (el) => el.children.length === 0 && el.textContent.trim() === "History",
  );
  if (link) link.click();
});
await page.waitForTimeout(2000);
await page.getByTestId("sessions-search-input").waitFor({ timeout: 20000 });
await page.evaluate(() => {
  window.paseoDesktop = {
    platform: "linux",
    deviceName: "proof",
    searchStarSessions: async (input) => {
      const response = await fetch(`/bridge/search?q=${encodeURIComponent(input.query)}`);
      return await response.json();
    },
    readStarSession: async (id) => {
      const response = await fetch(`/bridge/session?id=${encodeURIComponent(id)}`);
      return await response.json();
    },
  };
});
await field.fill("CLOUD");
await page.getByText("In Star sessions", { exact: false }).first().waitFor({ timeout: 30000 });
await page.waitForTimeout(4000);
await page.screenshot({ path: path.join(OUT, "desktop-search-cloud-nine.png") });
const nineText = await bodyText();
writeFileSync(
  path.join(OUT, "desktop-search-cloud-nine.txt"),
  section(nineText, "In Star sessions", 120, 1200) + "\n",
);

console.log("search:", section(searchText, "In Star sessions", 40, 800));
console.log("sheet:", sheetText.slice(0, 700));
console.log("nine:", section(nineText, "In Star sessions", 40, 400));
await browser.close();
