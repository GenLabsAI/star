import { chromium } from "/workspace/chats/9b2a92c07d6ee67d9bf2e1a0/.work/paseo/node_modules/playwright/index.mjs";

const outDir = "/workspace/chats/9b2a92c07d6ee67d9bf2e1a0/artifacts/threads-list-proof/png";
const browser = await chromium.launch({ headless: true, args: ["--no-sandbox"] });
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
page.on("pageerror", (e) => console.log("pageerror:", e.message));
await page.goto("http://127.0.0.1:6810/", { waitUntil: "networkidle" }).catch((e) => console.log("goto", e.message));
await page.waitForTimeout(2500);
const teams = page.getByText("Teams", { exact: true }).first();
await teams.click();
await page.waitForTimeout(2000);
const body = await page.locator("body").innerText();
console.log("URL", page.url());
console.log("BODY-START\n" + body + "\nBODY-END");
await page.screenshot({ path: `${outDir}/01-web-member-list.png`, fullPage: true });
await browser.close();
