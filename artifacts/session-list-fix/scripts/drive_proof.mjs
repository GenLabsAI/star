// Prove the session list fix in the real Star Desktop app against the live API
// through the recording proxy. Usage:
// node drive_proof.mjs <app-bin> <work-dir> <out-dir> <cdp-port>
import fs from "node:fs";
import path from "node:path";
import { spawn } from "node:child_process";
import { pathToFileURL } from "node:url";

const appBin = process.argv[2];
const work = process.argv[3];
const outDir = process.argv[4];
const cdpPort = process.argv[5] || "9552";
const paseo = "/tmp/paseo";
const sysroot = "/tmp/sysroot";
const { chromium } = await import(pathToFileURL(path.join(paseo, "node_modules/playwright/index.mjs")).href);

fs.rmSync(work, { recursive: true, force: true });
for (const dir of [work, path.join(work, "home"), path.join(work, "xdg-runtime"), path.join(work, "tmp"), path.join(work, "paseo"), outDir]) {
  fs.mkdirSync(dir, { recursive: true });
}
fs.chmodSync(path.join(work, "xdg-runtime"), 0o700);

const listenPort = Number(process.env.DAEMON_PORT || 6872);
fs.writeFileSync(
  path.join(work, "paseo", "config.json"),
  JSON.stringify(
    {
      version: 1,
      daemon: { listen: `127.0.0.1:${listenPort}`, relay: { enabled: false } },
      agents: { providers: { star: { extends: "acp", label: "Star", command: ["node", "/tmp/paseo/node_modules/fake-star-acp.mjs"] } } },
    },
    null,
    2
  )
);
const now = new Date().toISOString();
const pid = "prj_" + Date.now();
const wid = "wks_" + Date.now();
fs.mkdirSync(path.join(work, "paseo", "projects"), { recursive: true });
fs.mkdirSync(path.join(work, "work"), { recursive: true });
fs.writeFileSync(path.join(work, "paseo", "projects", "projects.json"), JSON.stringify([{ projectId: pid, rootPath: path.join(work, "work"), kind: "git", displayName: "work", createdAt: now, updatedAt: now, archivedAt: null }]));
fs.writeFileSync(path.join(work, "paseo", "projects", "workspaces.json"), JSON.stringify([{ workspaceId: wid, projectId: pid, cwd: path.join(work, "work"), kind: "local_checkout", displayName: "work", isPaseoOwnedWorktree: false, createdAt: now, updatedAt: now, archivedAt: null, labels: [], metadata: {}, background: false }]));

const env = {
  PATH: "/usr/local/bin:/usr/bin:/bin",
  HOME: path.join(work, "home"),
  LANG: "C.UTF-8",
  DISPLAY: ":99",
  LD_LIBRARY_PATH: `${sysroot}/usr/lib/x86_64-linux-gnu:${sysroot}/lib/x86_64-linux-gnu`,
  FONTCONFIG_FILE: "/tmp/fonts.conf",
  XDG_DATA_DIRS: `${sysroot}/usr/share:/usr/share`,
  GSETTINGS_SCHEMA_DIR: `${sysroot}/usr/share/glib-2.0/schemas`,
  XDG_RUNTIME_DIR: path.join(work, "xdg-runtime"),
  TMPDIR: path.join(work, "tmp"),
  PASEO_HOME: path.join(work, "paseo"),
  PASEO_ELECTRON_FLAGS: `--remote-debugging-port=${cdpPort} --disable-gpu --no-sandbox --disable-dev-shm-usage`,
  DECA_AGENT_API_BASE_URL: process.env.API_BASE || "http://127.0.0.1:4870",
  DECA_SESSION_ID: process.env.DECA_SESSION_ID || "",
  DECA_API_KEY: process.env.DECA_API_KEY || "",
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
    const d = page.locator('[aria-label="Dismiss"]').first();
    if (await d.count()) await d.click({ force: true }).catch(() => {});
    await page.waitForTimeout(300);
  }
  log(`START_URL ${page.url()}`);

  // Teams screen: the account list. Own threads, no marker on personal rows.
  await page.locator('[data-testid="sidebar-teams"]').click({ force: true });
  await page.waitForTimeout(9000);
  log(`TEAMS_SECTIONS ${JSON.stringify(await page.locator('[data-testid^="thread-section-"]').evaluateAll((els) => els.map((e) => ({ tid: e.getAttribute("data-testid"), rows: e.querySelectorAll('[data-testid^="account-thread-"]').length }))))}`);
  log(`TEAMS_YOURS_ROWS ${await page.locator('[data-testid="thread-section-yours"] [data-testid^="account-thread-"]').count()}`);
  log(`TEAMS_PERSONAL_MARKER_COUNT ${await page.locator('[data-testid="thread-section-yours"]').getByText("[team-public]", { exact: false }).count()}`);
  log(`TEAMS_PERSONAL_PRIVATE_MARKER_COUNT ${await page.locator('[data-testid="thread-section-yours"]').getByText("[private]", { exact: false }).count()}`);
  await page.screenshot({ path: path.join(outDir, "live-01-teams.png") });

  // Open one personal cloud thread and check the marker is gone.
  const rows = page.locator('[data-testid="thread-section-yours"] [data-testid^="account-thread-"]');
  const rowCount = await rows.count();
  if (rowCount > 0) {
    let chosen = rows.first();
    for (let i = 0; i < Math.min(rowCount, 12); i++) {
      const text = (await rows.nth(i).innerText()).replace(/\s+/g, " ").trim();
      if (text && !/Untitled/i.test(text)) { chosen = rows.nth(i); break; }
    }
    log(`OPEN_PERSONAL_ROW ${(await chosen.innerText()).replace(/\s+/g, " ").trim().slice(0, 120)}`);
    await chosen.scrollIntoViewIfNeeded().catch(() => {});
    await chosen.click({ force: true });
    await page.locator('[data-testid="team-thread-screen"]').waitFor({ timeout: 30000 });
    await page.waitForTimeout(6000);
    log(`PERSONAL_THREAD_HAS_OWNER ${(await bodyText(page)).includes("Your role: owner")}`);
    log(`PERSONAL_THREAD_MARKER_COUNT ${await page.locator('[data-testid="team-thread-visibility"]').getByText("[team-public]", { exact: false }).count()}`);
    await page.screenshot({ path: path.join(outDir, "live-02-personal-thread.png") });
  }

  // History: the list the person actually uses.
  await page.locator('[data-testid="sidebar-sessions"]').click({ force: true });
  await page.waitForTimeout(9000);
  log(`HISTORY_URL ${page.url()}`);
  log(`HISTORY_EMPTY_COUNT ${await page.locator('[data-testid="sessions-empty"]').count()}`);
  const agentRows = page.locator('[data-testid^="agent-row-"]');
  const rowData = await agentRows.evaluateAll((els) =>
    els
      .filter((e) => {
        const tid = e.getAttribute("data-testid") || "";
        return !/^agent-row-(title|workspace|project|branch)-/.test(tid);
      })
      .map((e) => ({
        tid: e.getAttribute("data-testid") || "",
        text: (e.innerText || "").replace(/\s+/g, " ").trim().slice(0, 160),
      }))
  );
  log(`HISTORY_AGENT_ROWS ${rowData.length}`);
  log(`HISTORY_UNIQUE_IDS ${new Set(rowData.map((r) => r.tid)).size}`);
  log(`HISTORY_FIRST_ROWS ${JSON.stringify(rowData.slice(0, 8).map((r) => r.text))}`);
  const localRowIds = rowData.filter((r) => r.text.includes("local, read-only")).map((r) => r.tid);
  log(`HISTORY_LOCAL_READONLY_ROWS ${localRowIds.length}`);
  log(`HISTORY_TEAM_FILTER_CONTROLS ${await page.locator('[data-testid="sessions-team-filter"]').count()}`);
  await page.screenshot({ path: path.join(outDir, "live-03-history.png") });

  // Open one local run from another device. It must open read-only.
  if (localRowIds.length > 0) {
    const localRow = page.locator(`[data-testid="${localRowIds[0]}"]`).first();
    log(`OPEN_LOCAL_ROW ${(await localRow.innerText()).replace(/\s+/g, " ").trim().slice(0, 160)}`);
    await localRow.scrollIntoViewIfNeeded().catch(() => {});
    await localRow.click({ force: true });
    await page.waitForTimeout(6000);
    const screens = page.locator('[data-testid="team-thread-screen"]');
    const screenCount = await screens.count();
    const activeScreen = screens.nth(screenCount - 1);
    const localBody = (await activeScreen.innerText()).replace(/\s+/g, " ").trim();
    log(`LOCAL_THREAD_SCREENS ${screenCount}`);
    log(`LOCAL_THREAD_HAS_ANOTHER_DEVICE_MESSAGE ${localBody.includes("This run is local and was started on another device")}`);
    log(`LOCAL_THREAD_READONLY_COMPOSER ${await activeScreen.locator('[data-testid="team-thread-readonly-composer"]').count()}`);
    const roInputDisabled = await activeScreen.locator('[data-testid="team-thread-readonly-input"]').first().isDisabled().catch(() => null);
    const roSendDisabled = await activeScreen.locator('[data-testid="team-thread-readonly-send"]').first().isDisabled().catch(() => null);
    log(`LOCAL_THREAD_INPUT_DISABLED ${roInputDisabled} SEND_DISABLED ${roSendDisabled}`);
    log(`LOCAL_THREAD_BODY ${localBody.slice(0, 1200)}`);
    await page.screenshot({ path: path.join(outDir, "live-04-local-readonly.png") });
  }
} catch (e) {
  log(`FAILURE ${e?.stack || e}`);
  if (page) {
    await page.screenshot({ path: path.join(outDir, "live-failure.png") }).catch(() => {});
    log(`FAILURE_BODY ${await bodyText(page).catch(() => "")}`);
  }
} finally {
  if (!exited) {
    if (page) await page.evaluate(() => window.close()).catch(() => {});
    for (let i = 0; i < 24 && !exited; i++) await sleep(250);
    if (!exited) { try { process.kill(-app.pid, "SIGTERM"); } catch {} for (let i = 0; i < 20 && !exited; i++) await sleep(250); }
    if (!exited) { try { process.kill(-app.pid, "SIGKILL"); } catch {} }
  }
  log(`QUIT_EXITED ${exited} EXIT_CODE ${app.exitCode}`);
  fs.writeFileSync(path.join(outDir, "proof.txt"), notes.join("\n") + "\n");
  await browser?.close().catch(() => {});
  out.end(); err.end();
}
process.exit(0);
