import { chromium } from "/workspace/chats/9b2a92c07d6ee67d9bf2e1a0/.work/paseo/node_modules/playwright/index.mjs";
const outDir = "/workspace/chats/9b2a92c07d6ee67d9bf2e1a0/artifacts/threads-list-proof/png";
const base = process.argv[2] ?? "http://127.0.0.1:6810/";
const prefix = process.argv[3] ?? "feature";
const browser = await chromium.launch({ headless: true, args: ["--no-sandbox"] });
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
page.on("pageerror", (e) => console.log("pageerror:", e.message));
await page.goto(base, { waitUntil: "networkidle" }).catch((e) => console.log("goto", e.message));
await page.waitForTimeout(2500);
const teams = page.getByText("Teams", { exact: true }).first();
await teams.click();
await page.waitForTimeout(2500);
console.log("LIST-URL", page.url());
await page.screenshot({ path: `${outDir}/${prefix}-list.png`, fullPage: true });
const fixed = page.getByText("Fix login timeout", { exact: false }).first();
if (await fixed.count()) {
  await fixed.click();
  await page.waitForTimeout(3000);
  console.log("THREAD-URL", page.url());
  console.log("THREAD-BODY-START\n" + (await page.locator("body").innerText()).slice(0, 4000) + "\nTHREAD-BODY-END");
  await page.screenshot({ path: `${outDir}/${prefix}-thread.png`, fullPage: true });
  const inputs = await page.locator("input, textarea, [contenteditable=true]").evaluateAll((els) => els.map((e) => ({ tag: e.tagName, ph: e.getAttribute("placeholder"), aria: e.getAttribute("aria-label"), disabled: e.hasAttribute("disabled") })));
  console.log("INPUTS", JSON.stringify(inputs));
} else {
  console.log("No thread row found");
}
await browser.close();
