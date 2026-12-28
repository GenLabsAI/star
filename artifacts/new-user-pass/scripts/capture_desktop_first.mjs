import fs from "node:fs";
import path from "node:path";
import { spawn } from "node:child_process";
import { pathToFileURL } from "node:url";

const appBin = process.env.STAR_APP_BIN;
const paseo = process.env.PASEO_DIR;
const work = process.env.PROOF_WORK;
const outDir = process.env.SHOT_DIR;
const sysroot = process.env.SYSROOT;
const fontconfig = process.env.FONTCONFIG_FILE;
const cdpPort = Number(process.env.CDP_PORT || 9231);
const threadId = process.env.THREAD_ID || "";
const apiBase = process.env.API_BASE_URL || "https://api.genlabs.dev";
if (!appBin || !paseo || !work || !outDir || !sysroot || !fontconfig) {
  throw new Error("Missing STAR_APP_BIN, PASEO_DIR, PROOF_WORK, SHOT_DIR, SYSROOT, or FONTCONFIG_FILE");
}
if (!process.env.DECA_SESSION_ID) throw new Error("DECA_SESSION_ID is required");

const { chromium } = await import(pathToFileURL(path.join(paseo, "node_modules/playwright/index.mjs")).href);
for (const dir of [work, path.join(work, "home"), path.join(work, "xdg-runtime"), path.join(work, "paseo"), path.join(work, "tmp"), outDir]) {
  fs.mkdirSync(dir, { recursive: true });
}
fs.chmodSync(path.join(work, "xdg-runtime"), 0o700);

fs.writeFileSync(
  path.join(work, "paseo", "config.json"),
  JSON.stringify(
    {
      version: 1,
      daemon: {
        listen: "127.0.0.1:6799",
        cors: { allowedOrigins: ["https://app.paseo.sh", "http://localhost:8081"] },
        relay: { enabled: false },
      },
      app: { baseUrl: "https://app.paseo.sh" },
    },
    null,
    2,
  ),
);
for (const key of ["DECA_API_KEY", "GITHUB_TOKEN", "HF_TOKEN", "LD_PRELOAD"]) delete process.env[key];
const env = {
  PATH: "/usr/local/bin:/usr/bin:/bin",
  HOME: path.join(work, "home"),
  LANG: "C.UTF-8",
  DISPLAY: process.env.DISPLAY || ":199",
  LD_LIBRARY_PATH: `${sysroot}/usr/lib/x86_64-linux-gnu:${sysroot}/lib/x86_64-linux-gnu`,
  FONTCONFIG_FILE: fontconfig,
  XDG_DATA_DIRS: `${sysroot}/usr/share:/usr/share`,
  GSETTINGS_SCHEMA_DIR: `${sysroot}/usr/share/glib-2.0/schemas`,
  XDG_RUNTIME_DIR: path.join(work, "xdg-runtime"),
  TMPDIR: path.join(work, "tmp"),
  PASEO_HOME: path.join(work, "paseo"),
  DECA_AGENT_API_BASE_URL: apiBase,
  DECA_SESSION_ID: process.env.DECA_SESSION_ID,
  PASEO_ELECTRON_FLAGS: `--remote-debugging-port=${cdpPort} --disable-gpu --no-sandbox --disable-dev-shm-usage`,
};
const notes = [];
const log = (line) => { notes.push(line); console.log(line); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const bodyText = async (page) => (await page.locator("body").innerText()).replace(/\s+/g, " ").trim();

const out = fs.createWriteStream(path.join(outDir, "app-stdout.log"));
const err = fs.createWriteStream(path.join(outDir, "app-stderr.log"));
const app = spawn(appBin, [], { cwd: path.dirname(appBin), env, detached: true, stdio: ["ignore", "pipe", "pipe"] });
app.stdout.pipe(out);
app.stderr.pipe(err);
let exited = false;
app.on("exit", (code, signal) => { exited = true; log(`APP_PROCESS_EXIT code=${code} signal=${signal}`); });
log(`APP_SPAWNED pid=${app.pid}`);
let browser = null;
let page = null;
try {
  let version = null;
  for (let i = 0; i < 90; i++) {
    if (exited) break;
    try {
      const res = await fetch(`http://127.0.0.1:${cdpPort}/json/version`);
      if (res.ok) { version = await res.json(); break; }
    } catch {}
    await sleep(1000);
  }
  if (!version) throw new Error("Electron debug port did not open");
  log(`CDP_CONNECTED ${version.Browser || "unknown"}`);
  browser = await chromium.connectOverCDP(`http://127.0.0.1:${cdpPort}`);
  for (let i = 0; i < 60; i++) {
    const pages = browser.contexts().flatMap((c) => c.pages());
    page = pages.find((p) => /star:\/\/app|localhost|paseo/i.test(p.url())) || pages[0];
    if (page) break;
    await sleep(1000);
  }
  if (!page) throw new Error("No renderer page found");
  page.on("pageerror", (e) => log(`PAGEERROR ${e.message}`));
  await page.waitForTimeout(9000);
  for (let i = 0; i < 6; i++) {
    await page.keyboard.press("Escape").catch(() => {});
    const dismiss = page.locator('[aria-label="Dismiss"]').first();
    if (await dismiss.count()) await dismiss.click({ force: true }).catch(() => {});
    await page.waitForTimeout(250);
  }
  let startBody = await bodyText(page);
  for (let i = 0; i < 30 && startBody.length < 20; i++) {
    await page.waitForTimeout(500);
    startBody = await bodyText(page);
  }
  log(`START_URL ${page.url()}`);
  log(`START_BODY ${startBody}`);
  await page.screenshot({ path: path.join(outDir, "00-start.png") });

  const teams = page.getByText("Teams", { exact: true }).first();
  await teams.waitFor({ timeout: 30000 });
  await teams.click({ force: true });
  await page.waitForTimeout(6000);
  log(`TEAMS_URL ${page.url()}`);
  log(`TEAMS_BODY ${await bodyText(page)}`);
  log(`TEAMS_ERROR_COUNT ${await page.locator('[data-testid="teams-error"]').count()}`);
  await page.screenshot({ path: path.join(outDir, "01-teams.png") });

  if (threadId) {
    const row = page.locator(`[data-testid="account-thread-${threadId}"]`).first();
    if (await row.count()) {
      await row.click({ force: true });
      await page.locator('[data-testid="team-thread-screen"]').waitFor({ timeout: 30000 });
      await page.locator('[data-testid="team-thread-identity"]').waitFor({ timeout: 30000 }).catch(() => {});
      await page.waitForTimeout(6000);
      log(`THREAD_URL ${page.url()}`);
      log(`THREAD_BODY ${await bodyText(page)}`);
      await page.screenshot({ path: path.join(outDir, "02-thread.png") });
    } else {
      log(`THREAD_ROW_NOT_FOUND ${threadId}`);
    }
  }
} catch (e) {
  log(`FAILURE ${e && e.stack ? e.stack : String(e)}`);
  if (page) {
    await page.screenshot({ path: path.join(outDir, "failure.png") }).catch(() => {});
    await bodyText(page).then((t) => log(`FAILURE_BODY ${t}`)).catch(() => {});
  }
  if (exited) log(`STDERR_TAIL ${fs.readFileSync(path.join(outDir, "app-stderr.log"), "utf8").slice(-2500).replace(/\s+/g, " ").trim()}`);
} finally {
  let quitMode = "window-close";
  if (!exited) {
    if (page) await page.evaluate(() => window.close()).catch(() => {});
    for (let i = 0; i < 20 && !exited; i++) await sleep(250);
    if (!exited) {
      quitMode = "SIGTERM-process-group";
      try { process.kill(-app.pid, "SIGTERM"); } catch {}
      for (let i = 0; i < 20 && !exited; i++) await sleep(250);
    }
    if (!exited) {
      quitMode = "SIGKILL-process-group";
      try { process.kill(-app.pid, "SIGKILL"); } catch {}
      for (let i = 0; i < 10 && !exited; i++) await sleep(200);
    }
  } else quitMode = "already-exited";
  log(`QUIT_MODE ${quitMode}`);
  log(`QUIT_EXITED ${exited}`);
  fs.writeFileSync(path.join(outDir, "capture.txt"), notes.join("\n") + "\n");
  await browser?.close().catch(() => {});
}
