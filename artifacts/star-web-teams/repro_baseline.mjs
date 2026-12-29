// Reproduce team data loading in the hosted Star Web app with a real session.
import { chromium } from "/tmp/teamgrid/tools/node_modules/playwright/index.mjs";
import fs from "node:fs";

const who = process.argv[2] || "owner";
const sidFile = who === "member" ? "/tmp/member_sid" : "/tmp/owner_sid";
const sessionId = fs.readFileSync(sidFile, "utf8").trim();
const browser = await chromium.launch({
  headless: true,
  executablePath: "/tmp/teamgrid/pw/chromium-1148/chrome-linux/chrome",
  env: {
    ...process.env,
    LD_LIBRARY_PATH:
      "/tmp/teamgrid/sysroot/usr/lib/x86_64-linux-gnu:/tmp/teamgrid/sysroot/lib/x86_64-linux-gnu",
    FONTCONFIG_FILE: "/tmp/teamgrid/fonts.conf",
  },
});
const ctx = await browser.newContext({ viewport: { width: 1280, height: 860 } });
await ctx.addCookies([
  { name: "sessionid", value: sessionId, domain: ".genlabs.dev", path: "/" },
]);
const page = await ctx.newPage();
const requests = [];
page.on("request", (req) => {
  if (req.url().includes("/deca/v1/")) requests.push(`${req.method()} ${req.url()}`);
});
page.on("response", (res) => {
  if (res.url().includes("/deca/v1/")) requests.push(`  -> ${res.status()} ${res.url()}`);
});
await page.goto("https://deca.genlabs.dev/star/teams", { waitUntil: "domcontentloaded", timeout: 60000 });
await page.waitForTimeout(12000);
const body = (await page.locator("body").innerText()).replace(/\n+/g, " | ");
console.log("URL", page.url());
console.log("BODY:", body.slice(0, 1200));
console.log("API REQUESTS:");
console.log(requests.filter((r) => !r.includes("/stream")).join("\n"));
await page.screenshot({ path: `artifacts/star-web-teams/00-baseline-hosted-${who}.png` });
await browser.close();
