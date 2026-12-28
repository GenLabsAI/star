#!/usr/bin/env node
// Walk the real `star login` browser loopback flow with a local Chromium.
// The auth URL comes from the star process log. Credentials come from env
// only, never from this file.
//
// Required env:
//   AUTH_URL       the URL printed by `star login`
//   STAR_EMAIL     a GenLabs account email
//   STAR_PASSWORD  its password
// Optional:
//   OUT_DIR        where screenshots go (default artifacts/new-user-pass/screens)
//   CHROME         Chromium binary (default .pw/chromium-1148/chrome-linux/chrome)

import path from "node:path";
import { chromium } from "../../../.pw-run/node_modules/playwright-core/index.mjs";

const authUrl = process.env.AUTH_URL;
const email = process.env.STAR_EMAIL;
const password = process.env.STAR_PASSWORD;
const outDir = process.env.OUT_DIR || "artifacts/new-user-pass/screens";
const chrome = process.env.CHROME || ".pw/chromium-1148/chrome-linux/chrome";
if (!authUrl || !email || !password) {
  console.error("AUTH_URL, STAR_EMAIL and STAR_PASSWORD are required");
  process.exit(2);
}

const browser = await chromium.launch({
  executablePath: path.resolve(chrome),
  headless: true,
  args: ["--no-sandbox", "--disable-dev-shm-usage"],
});
const report = { steps: [] };
const note = async (page, name) => {
  const text = (await page.locator("body").innerText().catch(() => "")).slice(0, 2000);
  report.steps.push({ name, url: page.url(), title: await page.title().catch(() => ""), text });
  await page.screenshot({ path: path.join(outDir, name + ".png"), fullPage: true }).catch(() => {});
};

try {
  const context = await browser.newContext({ viewport: { width: 1100, height: 800 } });
  const page = await context.newPage();
  await page.goto(authUrl, { waitUntil: "domcontentloaded", timeout: 30000 });
  await page.waitForTimeout(1200);
  await note(page, "13-terminal-auth-not-signed-in");

  if ((await page.locator("body").innerText()).includes("Sign in to GenLabs")) {
    const popupPromise = context.waitForEvent("page", { timeout: 15000 });
    await page.getByText(/Sign in to GenLabs/i).first().click();
    const popup = await popupPromise;
    await popup.waitForLoadState("domcontentloaded").catch(() => {});
    await popup.waitForTimeout(1500);
    await popup.locator('input[type="email"], input[name="email"], #email').first().fill(email);
    await popup.locator('input[type="password"], input[name="password"], #password').first().fill(password);
    await popup.getByRole("button", { name: /^Enter$/i }).first().click();
    await popup.waitForTimeout(3000);
    report.popupAfterLogin = { url: popup.url(), closed: popup.isClosed() };
    if (!popup.isClosed()) await report.popupAfterLogin.text?.slice?.(0);
    // The auth page polls while the popup finishes sign-in.
    for (let i = 0; i < 20; i++) {
      await page.waitForTimeout(1000);
      const body = await page.locator("body").innerText().catch(() => "");
      if (!/Waiting for you to finish signing in/i.test(body)) break;
    }
    await note(page, "14-terminal-auth-after-popup");
  }

  const bodyNow = await page.locator("body").innerText().catch(() => "");
  if (/Continue as |Continue to Star/i.test(bodyNow) && page.url().startsWith("https://deca.genlabs.dev/")) {
    const continueButton = page.getByRole("button", { name: /Continue as|Continue to Star/i }).first();
    if (await continueButton.count()) {
      await continueButton.click().catch(async () => {
        await page.getByText(/Continue as|Continue to Star/i).first().click();
      });
      await page.waitForTimeout(2000);
      await note(page, "15-terminal-loopback-landing");
    }
  }
  report.final = { url: page.url(), body: (await page.locator("body").innerText().catch(() => "")).slice(0, 1500) };
} catch (error) {
  report.error = String(error);
} finally {
  await browser.close();
}
console.log(JSON.stringify(report, null, 2));
