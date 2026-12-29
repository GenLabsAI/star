// Browser proof for Star Web teams against the live GenLabs API.
//
// Serves the built packages/app/dist-star-web locally and proxies /deca/v1
// to https://api.genlabs.dev with the session cookie the page holds. This
// keeps the live API and its server rules but avoids cross-origin CORS from
// the local port. Uses real grid accounts; sends no prompts or answers.
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import { chromium } from "/tmp/teamgrid/tools/node_modules/playwright/index.mjs";

const root = path.resolve("artifacts/star-web-teams");
const dist = path.resolve(
  process.env.STAR_WEB_DIST ?? "paseo-work/packages/app/dist-star-web",
);
const PORT = 3002;
const API = "https://api.genlabs.dev";
const MIME = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json",
  ".png": "image/png",
  ".ico": "image/x-icon",
  ".woff2": "font/woff2",
  ".ttf": "font/ttf",
  ".svg": "image/svg+xml",
};

const apiLog = [];
const server = http.createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", `http://127.0.0.1:${PORT}`);
  if (url.pathname.startsWith("/deca/v1/")) {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const body = chunks.length ? Buffer.concat(chunks) : undefined;
    const headers = {};
    for (const name of ["cookie", "authorization", "content-type", "accept", "x-star-device-id"]) {
      if (req.headers[name]) headers[name] = req.headers[name];
    }
    try {
      const upstream = await fetch(API + req.url, {
        method: req.method,
        headers,
        body: req.method === "GET" || req.method === "HEAD" ? undefined : body,
      });
      const text = await upstream.text();
      apiLog.push(`${req.method} ${url.pathname} -> ${upstream.status}`);
      res.writeHead(upstream.status, {
        "content-type": upstream.headers.get("content-type") ?? "application/json",
      });
      res.end(text);
    } catch (error) {
      apiLog.push(`${req.method} ${url.pathname} -> proxy error ${error}`);
      res.writeHead(502, { "content-type": "application/json" });
      res.end(JSON.stringify({ error: "proxy failed" }));
    }
    return;
  }
  let file = path.join(dist, decodeURIComponent(url.pathname));
  if (!file.startsWith(dist)) {
    res.writeHead(403);
    res.end();
    return;
  }
  if (!fs.existsSync(file) || fs.statSync(file).isDirectory()) {
    if (url.pathname.startsWith("/_expo/") || url.pathname.startsWith("/assets/")) {
      res.writeHead(404);
      res.end("not found");
      return;
    }
    file = path.join(dist, "index.html");
  }
  const ext = path.extname(file);
  if (ext === ".html") {
    let html = fs.readFileSync(file, "utf8");
    html = html.replace(
      "<head>",
      `<head><script>window.__STAR_WEB_MODE__="1";window.__STAR_GENLABS_API_URL__="http://127.0.0.1:${PORT}";</script>`,
    );
    res.writeHead(200, { "content-type": MIME[".html"] });
    res.end(html);
    return;
  }
  res.writeHead(200, { "content-type": MIME[ext] ?? "application/octet-stream" });
  fs.createReadStream(file).pipe(res);
});
await new Promise((resolve) => server.listen(PORT, "127.0.0.1", resolve));

const ownerSid = fs.readFileSync("/tmp/owner_sid", "utf8").trim();
const memberSid = fs.readFileSync("/tmp/member_sid", "utf8").trim();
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

const results = {};

async function openContext(sessionId) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 860 } });
  if (sessionId) {
    await ctx.addCookies([
      { name: "sessionid", value: sessionId, domain: "127.0.0.1", path: "/" },
    ]);
  }
  return ctx;
}

// Signed out: the sign-in gate must stay.
{
  const ctx = await openContext("");
  const page = await ctx.newPage();
  await page.goto(`http://127.0.0.1:${PORT}/teams`, { waitUntil: "domcontentloaded" });
  await page.waitForTimeout(5000);
  const text = (await page.locator("body").innerText()).replace(/\n+/g, " | ");
  results.signedOut = text.slice(0, 400);
  await page.screenshot({ path: path.join(root, "01-signed-out-gate.png") });
  await ctx.close();
}

// Owner: teams list, team detail, own thread list, and one team thread.
{
  const ctx = await openContext(ownerSid);
  const page = await ctx.newPage();
  page.on("pageerror", (error) => apiLog.push(`PAGEERROR ${error.message}`));
  await page.goto(`http://127.0.0.1:${PORT}/teams`, { waitUntil: "domcontentloaded" });
  await page.getByText("TeamGrid 1228").first().waitFor({ timeout: 25000 });
  await page.waitForTimeout(2500);
  const teamsText = (await page.locator("body").innerText()).replace(/\n+/g, " | ");
  results.ownerTeams = teamsText.slice(0, 4000);
  await page.screenshot({ path: path.join(root, "02-owner-teams.png"), fullPage: true });

  await page.locator('[data-testid="team-row-3a67498e-6c5b-46d5-a6e3-3fc939eb0a3f"]:visible').first().click();
  await page.locator('[data-testid="team-threads"]:visible').first().waitFor({ timeout: 15000 });
  await page.waitForTimeout(1000);
  const teamDetailText = (await page.locator("body").innerText()).replace(/\n+/g, " | ");
  results.ownerTeamDetail = teamDetailText.slice(0, 2000);
  await page.screenshot({ path: path.join(root, "03-owner-team-detail.png"), fullPage: true });

  // Open the owner's own cloud thread from the account list.
  await page.goto(`http://127.0.0.1:${PORT}/teams`, { waitUntil: "domcontentloaded" });
  await page.locator('[data-testid="account-thread-01adf8d9-1dfe-4ac3-afd7-b207cb123ae6"]:visible').first().waitFor({ timeout: 25000 });
  await page.locator('[data-testid="account-thread-01adf8d9-1dfe-4ac3-afd7-b207cb123ae6"]:visible').first().click();
  await page.getByTestId("team-thread-screen").waitFor({ timeout: 20000 });
  await page.getByTestId("team-thread-identity").waitFor({ timeout: 30000 });
  await page.waitForTimeout(1500);
  const threadText = (await page.locator("body").innerText()).replace(/\n+/g, " | ");
  results.ownerThread = threadText.slice(0, 1200);
  results.ownerThreadHasComposer = await page.getByTestId("team-thread-prompt-input").count();
  results.ownerThreadHasComposer =
    results.ownerThreadHasComposer || (await page.getByTestId("team-thread-answer-input").count());
  await page.screenshot({ path: path.join(root, "04-owner-team-thread.png") });
  await ctx.close();
}

// Member: team threads show public ones, private owner threads stay hidden.
{
  const ctx = await openContext(memberSid);
  const page = await ctx.newPage();
  page.on("pageerror", (error) => apiLog.push(`PAGEERROR ${error.message}`));
  await page.goto(`http://127.0.0.1:${PORT}/teams`, { waitUntil: "domcontentloaded" });
  await page.getByText("TeamGrid 1228").first().waitFor({ timeout: 25000 });
  await page.waitForTimeout(2500);
  const memberText = (await page.locator("body").innerText()).replace(/\n+/g, " | ");
  results.memberTeams = memberText.slice(0, 4000);
  results.memberSeesPrivate = memberText.includes("Grid private cloud");
  await page.screenshot({ path: path.join(root, "05-member-teams.png"), fullPage: true });

  await page.locator('[data-testid="account-thread-01adf8d9-1dfe-4ac3-afd7-b207cb123ae6"]:visible').first().click();
  await page.getByTestId("team-thread-screen").waitFor({ timeout: 20000 });
  await page.getByTestId("team-thread-identity").waitFor({ timeout: 30000 });
  await page.waitForTimeout(1500);
  const memberThreadText = (await page.locator("body").innerText()).replace(/\n+/g, " | ");
  results.memberThread = memberThreadText.slice(0, 1000);
  results.memberThreadHasPrompt = await page.getByTestId("team-thread-prompt-input").count();
  await page.screenshot({ path: path.join(root, "06-member-team-thread.png") });

  // Opening the owner's private thread directly must be refused.
  await page.goto(
    `http://127.0.0.1:${PORT}/teams/thread/3a67498e-6c5b-46d5-a6e3-3fc939eb0a3f/67bbc1a2-40d4-45ad-a556-3b57b6d609b9`,
    { waitUntil: "domcontentloaded" },
  );
  await page.getByTestId("team-thread-error").waitFor({ timeout: 20000 });
  await page.waitForTimeout(1000);
  const privateText = (await page.locator("body").innerText()).replace(/\n+/g, " | ");
  results.memberPrivateRefusal = privateText.slice(0, 800);
  await page.screenshot({ path: path.join(root, "07-member-private-refused.png") });
  await ctx.close();
}

await browser.close();
server.close();
fs.writeFileSync(path.join(root, "proof-results.json"), JSON.stringify(results, null, 2));
fs.writeFileSync(path.join(root, "proof-api-log.txt"), apiLog.join("\n") + "\n");
console.log(JSON.stringify(results, null, 2));
console.log("API LOG\n" + apiLog.join("\n"));
