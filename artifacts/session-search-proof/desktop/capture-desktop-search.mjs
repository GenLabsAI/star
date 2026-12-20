// Captures the Star Desktop web UI (served by the daemon) at 1700x1000 with
// the stub bridge in place, so the Star search half draws.
//
// The app asks its Electron main process for search hits through
// window.paseoDesktop. A browser has no main process, so this stub is added
// with page.evaluate AFTER the app has loaded and connected to the daemon:
// it calls the local bridge server, which runs the real `star session search
// --json` command against the same store.
//
//   PW=/tmp/pw/index.mjs OUT=/tmp/desktop-frames node capture-desktop-search.mjs
import { mkdirSync } from "node:fs";
import path from "node:path";

const { chromium } = await import(process.env.PW ?? "/tmp/pw/index.mjs");
const OUT = process.env.OUT ?? "/tmp/desktop-frames";
mkdirSync(OUT, { recursive: true });

const browser = await chromium.launch({
  executablePath: process.env.SHELL_BIN,
  headless: true,
  args: ["--no-sandbox", "--disable-dev-shm-usage"],
});
const page = await browser.newPage({ viewport: { width: 1700, height: 1000 }, deviceScaleFactor: 1 });
await page.goto("http://127.0.0.1:3030/", { waitUntil: "load" });
await page.getByText("New workspace", { exact: true }).waitFor({ timeout: 30000 });
await page.waitForTimeout(1500);

// History is where the search box lives.
await page.getByText("History", { exact: true }).first().click();
await page.waitForTimeout(2000);

// Add the desktop bridge stub after load, so the app has already chosen its
// browser connection path and only the Star search uses the bridge.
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

async function capture(name, query, waitFor) {
  await field.fill("");
  await page.waitForTimeout(400);
  await field.fill(query);
  await page.waitForTimeout(2500);
  if (waitFor) {
    await page.getByText(waitFor, { exact: false }).first().waitFor({ timeout: 20000 }).catch(() => {});
  }
  await page.waitForTimeout(1200);
  const text = (await page.evaluate(() => document.body.textContent)).replace(/\s+/g, " ");
  const shown = text.slice(text.indexOf("In Star sessions") >= 0 ? text.indexOf("In Star sessions") : text.indexOf("No session matches"), 1600);
  console.log(`--- ${name}: ${query}`);
  console.log(shown.slice(0, 900));
  await page.screenshot({ path: path.join(OUT, name) });
}

await capture("star-search-checkout.png", "checkout", "In Star sessions");
await capture("star-search-health.png", "health", "In Star sessions");
await capture("star-search-none.png", "zzqqxx", "No session matches");
await capture("star-search-common.png", "the and of", "common word");
await browser.close();
