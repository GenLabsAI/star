#!/usr/bin/env node
// Walk https://genlabs.dev/star signed in against the live API with a local
// Chromium. Credentials come from env only and are never written to disk.
// Required env: STAR_EMAIL, STAR_PASSWORD, OUT_DIR, OUT_PREFIX
// Optional env: THREAD_ID (open this thread after sign-in), SITE_URL
import fs from "node:fs";
import path from "node:path";
import { chromium } from "../../../.pw-run/node_modules/playwright-core/index.mjs";

const email = process.env.STAR_EMAIL;
const password = process.env.STAR_PASSWORD;
const outDir = process.env.OUT_DIR;
const prefix = process.env.OUT_PREFIX || "site";
const threadId = process.env.THREAD_ID || "";
const siteUrl = process.env.SITE_URL || "https://genlabs.dev/star";
const chrome = process.env.CHROME || path.resolve(".pw/chromium-1148/chrome-linux/chrome");
if (!email || !password || !outDir) {
  console.error("STAR_EMAIL, STAR_PASSWORD and OUT_DIR are required");
  process.exit(2);
}
fs.mkdirSync(outDir, { recursive: true });
const notes = [];
const log = (line) => { notes.push(line); console.log(line); };
const clean = (text) => text.replace(/\s+/g, " ").trim();
const bodyText = async (page) => clean(await page.locator("body").innerText().catch(() => ""));
const shot = async (page, name) => {
  await page.screenshot({ path: path.join(outDir, `${prefix}-${name}.png`), fullPage: true }).catch(() => {});
  log(`${name.toUpperCase()}_URL ${page.url().replace(/(session_id|token|state)=[^&]+/g, "$1=REDACTED")}`);
  log(`${name.toUpperCase()}_BODY ${(await bodyText(page)).slice(0, 2500)}`);
};
const browser = await chromium.launch({
  executablePath: chrome,
  headless: true,
  args: ["--no-sandbox", "--disable-dev-shm-usage"],
});
try {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const page = await context.newPage();
  await page.goto(siteUrl, { waitUntil: "domcontentloaded", timeout: 45000 });
  await page.waitForTimeout(3500);
  await shot(page, "entry");

  const signIn = page.getByRole("button", { name: /Sign in with GenLabs/i }).first();
  if (await signIn.count()) {
    const popupPromise = context.waitForEvent("page", { timeout: 15000 }).catch(() => null);
    await signIn.click({ force: true }).catch(async () => signIn.click());
    const popup = await popupPromise;
    const authPage = popup || page;
    await authPage.waitForLoadState("domcontentloaded").catch(() => {});
    await authPage.waitForTimeout(2500);
    await shot(authPage, "login");
    const emailInput = authPage.locator('input[type="email"], input[name="email"], #email').first();
    if (await emailInput.count()) {
      await emailInput.fill(email);
      const passwordInput = authPage.locator('input[type="password"], input[name="password"], #password').first();
      if (await passwordInput.count()) await passwordInput.fill(password);
      const enter = authPage.getByRole("button", { name: /^Enter$/i }).first();
      if (await enter.count()) await enter.click();
      else await authPage.keyboard.press("Enter");
    }
    // Wait for sign-in to reach the site. Some flows need a Continue click.
    for (let i = 0; i < 30; i++) {
      await page.waitForTimeout(1000);
      const body = await bodyText(page);
      if (!/Sign in with your GenLabs account/i.test(body)) break;
      if (popup && !popup.isClosed()) {
        const popupBody = await bodyText(popup);
        if (/Continue as |Continue to Star/i.test(popupBody)) {
          const cont = popup.getByRole("button", { name: /Continue as|Continue to Star/i }).first();
          if (await cont.count()) await cont.click().catch(() => {});
        }
      }
    }
    await page.waitForTimeout(3000);
    for (let i = 0; i < 20; i++) {
      const body = await bodyText(page);
      if (!/Opening this thread|Sign in with your GenLabs account/i.test(body)) break;
      await page.waitForTimeout(1000);
    }
    await page.waitForTimeout(5000);
  }
  await shot(page, "signed-in");

  const teams = page.getByRole("button", { name: /^\s*Teams\s*$/ }).first();
  if (await teams.count()) {
    await teams.click({ force: true }).catch(() => {});
    await page.waitForTimeout(2500);
    await shot(page, "teams");
  }

  if (threadId) {
    await page.goto(`${siteUrl}?thread=${threadId}`, { waitUntil: "domcontentloaded", timeout: 45000 });
    await page.waitForTimeout(8000);
    await shot(page, "thread");
  }
} catch (error) {
  log(`FAILURE ${error && error.stack ? error.stack : String(error)}`);
} finally {
  fs.writeFileSync(path.join(outDir, `${prefix}-walk.txt`), notes.join("\n") + "\n");
  await browser.close();
}
