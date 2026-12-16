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
await page.getByText("New workspace", { exact: true }).waitFor({ timeout: 30000 });
await page.waitForTimeout(1500);

await page.getByText("History", { exact: true }).first().click();
await page.waitForTimeout(2000);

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

await field.fill("");
await field.click();
await field.fill("CLOUD-STEP-TWO");
await page.getByText("In Star sessions", { exact: false }).first().waitFor({ timeout: 30000 });
await page.waitForTimeout(4000);
await page.screenshot({ path: path.join(OUT, "desktop-search-cloud.png") });
const searchText = await bodyText();
writeFileSync(path.join(OUT, "desktop-search-cloud.txt"), searchText.slice(Math.max(0, searchText.indexOf("In Star sessions") - 120), 1400) + "\n");

// Open the first cloud result (a thread that exists only in the cloud).
const cloudRow = page.getByTestId("star-session-hit-c8804044-9132-46c7-bf5f-bfd4fcdebd21");
await cloudRow.click();
await page.getByTestId("star-session-sheet").waitFor({ timeout: 20000 });
await page.waitForTimeout(1500);
await page.screenshot({ path: path.join(OUT, "desktop-cloud-open.png") });
const sheetText = await bodyText();
writeFileSync(path.join(OUT, "desktop-cloud-open.txt"), sheetText.slice(Math.max(0, sheetText.indexOf("Cloud session") - 100), 1200) + "\n");
console.log("search:", searchText.slice(Math.max(0, searchText.indexOf("In Star sessions") - 60), 900));
console.log("sheet:", sheetText.slice(Math.max(0, sheetText.indexOf("Cloud session") - 100), 900));
await browser.close();
