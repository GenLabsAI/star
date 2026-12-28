// Prove the team filter and local read-only row in the real Star Desktop app
// against the local stand-in account API. Usage:
// node drive_stub_proof.mjs <app-bin> <work-dir> <out-dir> <cdp-port>
import fs from "node:fs";
import path from "node:path";
import { spawn } from "node:child_process";
import { pathToFileURL } from "node:url";

const appBin = process.argv[2];
const work = process.argv[3];
const outDir = process.argv[4];
const cdpPort = process.argv[5] || "9553";
const paseo = "/tmp/paseo";
const sysroot = "/tmp/sysroot";
const { chromium } = await import(pathToFileURL(path.join(paseo, "node_modules/playwright/index.mjs")).href);

fs.rmSync(work, { recursive: true, force: true });
for (const dir of [work, path.join(work, "home"), path.join(work, "xdg-runtime"), path.join(work, "tmp"), path.join(work, "paseo", "projects"), path.join(work, "work"), outDir]) {
  fs.mkdirSync(dir, { recursive: true });
}
fs.chmodSync(path.join(work, "xdg-runtime"), 0o700);
fs.writeFileSync(path.join(work, "paseo", "config.json"), JSON.stringify({
  version: 1,
  daemon: { listen: `127.0.0.1:${process.env.DAEMON_PORT || 6873}`, relay: { enabled: false } },
  agents: { providers: { star: { extends: "acp", label: "Star", command: ["node", "/tmp/paseo/node_modules/fake-star-acp.mjs"] } } },
}, null, 2));
const now = new Date().toISOString();
const pid = "prj_" + Date.now();
const wid = "wks_" + Date.now();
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
  STAR_DEVICE_ID: "desktop-candidate-check",
  DECA_AGENT_API_BASE_URL: "http://127.0.0.1:4860",
  DECA_SESSION_ID: "sid-stub",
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

  // Teams screen with stub data.
  await page.locator('[data-testid="sidebar-teams"]').click({ force: true });
  await page.waitForTimeout(6000);
  log(`TEAMS_SECTIONS ${JSON.stringify(await page.locator('[data-testid^="thread-section-"]').evaluateAll((els) => els.map((e) => ({ tid: e.getAttribute("data-testid"), rows: e.querySelectorAll('[data-testid^="account-thread-"]').length }))))}`);
  log(`TEAMS_PERSONAL_MARKER_COUNT ${await page.locator('[data-testid="thread-section-yours"]').getByText("[team-public]", { exact: false }).count()}`);
  log(`TEAMS_TEAM_MARKER_COUNT ${await page.locator('[data-testid="thread-section-team"]').getByText("[team-public]", { exact: false }).count()}`);
  await page.screenshot({ path: path.join(outDir, "stub-01-teams.png") });

  // History: team thread hidden by default, shown by the filter.
  await page.locator('[data-testid="sidebar-sessions"]').click({ force: true });
  await page.waitForTimeout(6000);
  const historyBody = await bodyText(page);
  log(`STUB_HISTORY_AGENT_ROWS ${await page.locator('[data-testid^="agent-row-"]').count()}`);
  log(`STUB_HISTORY_HAS_OWN_CLOUD ${historyBody.includes("Cloud release notes")}`);
  log(`STUB_HISTORY_HAS_LOCAL_ROW ${historyBody.includes("Local run on another device")}`);
  log(`STUB_HISTORY_HAS_LOCAL_READONLY_BADGE ${historyBody.includes("local, read-only")}`);
  log(`STUB_HISTORY_HAS_SHARED_ROW ${historyBody.includes("Shared review notes")}`);
  log(`STUB_HISTORY_TEAM_HIDDEN_BY_DEFAULT ${!historyBody.includes("Team login fix")}`);
  log(`STUB_HISTORY_FILTER_CONTROL ${await page.locator('[data-testid="sessions-team-filter"]').count()}`);
  log(`STUB_HISTORY_FILTER_TEXT ${(await page.locator('[data-testid="sessions-team-filter"]').first().innerText().catch(() => "")).replace(/\s+/g, " ").trim()}`);
  await page.screenshot({ path: path.join(outDir, "stub-02-history-team-hidden.png") });

  await page.locator('[data-testid="sessions-team-filter"]').click({ force: true });
  await page.waitForTimeout(1500);
  const shownBody = await bodyText(page);
  log(`STUB_HISTORY_TEAM_SHOWN_AFTER_FILTER ${shownBody.includes("Team login fix")}`);
  log(`STUB_HISTORY_FILTER_TEXT_AFTER ${(await page.locator('[data-testid="sessions-team-filter"]').first().innerText().catch(() => "")).replace(/\s+/g, " ").trim()}`);
  await page.screenshot({ path: path.join(outDir, "stub-03-history-team-shown.png") });

  // Open the local run from the stub account list. It must be read-only.
  const localRow = page.locator('[data-testid^="agent-row-"]').filter({ hasText: "Local run on another device" }).first();
  if (await localRow.count() > 0) {
    await localRow.scrollIntoViewIfNeeded().catch(() => {});
    await localRow.click({ force: true });
    await page.locator('[data-testid="team-thread-screen"]').waitFor({ timeout: 30000 });
    await page.waitForTimeout(5000);
    const localBody = await bodyText(page);
    log(`STUB_LOCAL_HAS_ANOTHER_DEVICE_MESSAGE ${localBody.includes("This run is local and was started on another device")}`);
    log(`STUB_LOCAL_READONLY_COMPOSER ${await page.locator('[data-testid="team-thread-readonly-composer"]').count()}`);
    await page.screenshot({ path: path.join(outDir, "stub-04-local-readonly.png") });
  }
} catch (e) {
  log(`FAILURE ${e?.stack || e}`);
  if (page) {
    await page.screenshot({ path: path.join(outDir, "stub-failure.png") }).catch(() => {});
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
  fs.writeFileSync(path.join(outDir, "proof-stub.txt"), notes.join("\n") + "\n");
  await browser?.close().catch(() => {});
  out.end(); err.end();
}
process.exit(0);
