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
const cdpPort = Number(process.env.CDP_PORT || 9223);
const localThreadId = process.env.LOCAL_THREAD_ID || "c56bec54-6227-4cec-bd12-587ad43e53c5";
const teamThreadId = process.env.TEAM_THREAD_ID || "ec852140-9120-4abe-a59f-e978c52a21c4";

if (!appBin || !paseo || !work || !outDir || !sysroot || !fontconfig) {
  throw new Error("Missing STAR_APP_BIN, PASEO_DIR, PROOF_WORK, SHOT_DIR, SYSROOT, or FONTCONFIG_FILE");
}
if (!process.env.DECA_SESSION_ID) throw new Error("DECA_SESSION_ID is required");

const importPath = pathToFileURL(path.join(paseo, "node_modules/playwright/index.mjs")).href;
const { chromium } = await import(importPath);

for (const dir of [
  work,
  path.join(work, "home"),
  path.join(work, "xdg-runtime"),
  path.join(work, "paseo"),
  path.join(work, "tmp"),
  outDir,
]) {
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
    2
  )
);

for (const key of ["DECA_API_KEY", "GITHUB_TOKEN", "HF_TOKEN", "LD_PRELOAD"]) {
  delete process.env[key];
}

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
  DECA_AGENT_API_BASE_URL: "https://api.genlabs.dev",
  DECA_SESSION_ID: process.env.DECA_SESSION_ID,
  PASEO_ELECTRON_FLAGS: `--remote-debugging-port=${cdpPort} --disable-gpu --no-sandbox --disable-dev-shm-usage`,
};

const notes = [];
const log = (line) => {
  notes.push(line);
  console.log(line);
};
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const bodyText = async (page) => (await page.locator("body").innerText()).replace(/\s+/g, " ").trim();

const stdoutLog = fs.createWriteStream(path.join(outDir, "app-stdout.log"));
const stderrLog = fs.createWriteStream(path.join(outDir, "app-stderr.log"));
const app = spawn(appBin, [], {
  cwd: path.dirname(appBin),
  env,
  detached: true,
  stdio: ["ignore", "pipe", "pipe"],
});
app.stdout.pipe(stdoutLog);
app.stderr.pipe(stderrLog);
let exited = false;
app.on("exit", (code, signal) => {
  exited = true;
  log(`APP_PROCESS_EXIT code=${code} signal=${signal}`);
});
log(`APP_SPAWNED pid=${app.pid} bin=${appBin}`);

let browser = null;
let page = null;
let hardFailure = null;
try {
  let version = null;
  for (let i = 0; i < 90; i++) {
    if (exited) break;
    try {
      const res = await fetch(`http://127.0.0.1:${cdpPort}/json/version`);
      if (res.ok) {
        version = await res.json();
        break;
      }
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
  await page.waitForTimeout(12000);
  for (let i = 0; i < 6; i++) {
    await page.keyboard.press("Escape").catch(() => {});
    const dismiss = page.locator('[aria-label="Dismiss"]').first();
    if (await dismiss.count()) await dismiss.click({ force: true }).catch(() => {});
    await page.waitForTimeout(300);
  }
  log(`APP_URL ${page.url()}`);
  log(`START_BODY ${await bodyText(page)}`);
  await page.screenshot({ path: path.join(outDir, "00-start.png") });

  // Signed-in check: the Teams screen reads the live account through the session.
  const teamsLink = page.getByText("Teams", { exact: true }).first();
  await teamsLink.waitFor({ timeout: 30000 });
  await teamsLink.click({ force: true });
  await page.waitForTimeout(5000);
  log(`TEAMS_URL ${page.url()}`);
  log(`TEAMS_BODY ${await bodyText(page)}`);
  const teamsError = await page.locator('[data-testid="teams-error"]').count();
  log(`TEAMS_ERROR_COUNT ${teamsError}`);
  await page.screenshot({ path: path.join(outDir, "01-teams-list.png") });

  // Open a team thread.
  const directTeamThread = page.locator(`[data-testid="account-thread-${teamThreadId}"]`);
  let openedTeam = false;
  if ((await directTeamThread.count()) > 0) {
    await directTeamThread.first().click({ force: true });
    openedTeam = true;
  } else {
    const teamSectionRow = page.locator('[data-testid="thread-section-team"] [data-testid^="account-thread-"]').first();
    if ((await teamSectionRow.count()) > 0) {
      await teamSectionRow.click({ force: true });
      openedTeam = true;
    } else {
      const teamRow = page.locator('[data-testid^="team-row-"]').first();
      if ((await teamRow.count()) > 0) {
        await teamRow.click({ force: true });
        await page.waitForTimeout(2000);
        const teamThreadRow = page.locator('[data-testid^="team-thread-"]').first();
        if ((await teamThreadRow.count()) > 0) {
          await teamThreadRow.click({ force: true });
          openedTeam = true;
        }
      }
    }
  }
  log(`TEAM_THREAD_CLICKED ${openedTeam}`);
  if (openedTeam) {
    await page.locator('[data-testid="team-thread-screen"]').waitFor({ timeout: 30000 });
    await page.locator('[data-testid="team-thread-identity"]').waitFor({ timeout: 30000 });
    await page.waitForTimeout(1000);
    log(`TEAM_THREAD_URL ${page.url()}`);
    log(`TEAM_THREAD_IDENTITY ${(await page.locator('[data-testid="team-thread-identity"]').first().innerText()).replace(/\s+/g, " ").trim()}`);
    log(`TEAM_THREAD_BODY ${await bodyText(page)}`);
    await page.screenshot({ path: path.join(outDir, "02-team-thread.png") });
  }

  // Return to Teams and open the local run that started on another device.
  const back = page.locator('[data-testid="team-thread-back"]').first();
  if ((await back.count()) > 0) {
    await back.click({ force: true });
    await page.waitForTimeout(1500);
  } else {
    const teamsNav = page.getByText("Teams", { exact: true }).first();
    if ((await teamsNav.count()) > 0) await teamsNav.click({ force: true });
  }
  const teamsLink2 = page.getByText("Teams", { exact: true }).first();
  if ((await page.locator(`[data-testid="account-thread-${localThreadId}"]`).count()) === 0) {
    if ((await teamsLink2.count()) > 0) await teamsLink2.click({ force: true });
    await page.waitForTimeout(2500);
  }
  const localRow = page.locator(`[data-testid="account-thread-${localThreadId}"]`).first();
  await localRow.waitFor({ timeout: 30000 });
  await localRow.scrollIntoViewIfNeeded().catch(() => {});
  await page.waitForTimeout(500);
  await page.screenshot({ path: path.join(outDir, "02b-local-row.png") });
  await localRow.click({ force: true });
  await page.locator('[data-testid="team-thread-screen"]').waitFor({ timeout: 30000 });
  const readOnlyBox = page.locator('[data-testid="team-thread-read-only"]').first();
  await readOnlyBox.waitFor({ timeout: 30000 });
  await page.waitForTimeout(1500);
  const readOnlyText = (await readOnlyBox.innerText()).replace(/\s+/g, " ").trim();
  const promptInputCount = await page.locator('[data-testid="team-thread-prompt-input"]').count();
  const readonlyComposerCount = await page.locator('[data-testid="team-thread-readonly-composer"]').count();
  const readonlySendDisabled = await page.locator('[data-testid="team-thread-readonly-send"]').first().isDisabled().catch(() => null);
  log(`LOCAL_THREAD_URL ${page.url()}`);
  log(`LOCAL_READONLY_TEXT ${readOnlyText}`);
  log(`LOCAL_READONLY_VISIBLE ${await readOnlyBox.isVisible()}`);
  log(`LOCAL_READONLY_CONTAINS_ANOTHER_DEVICE ${readOnlyText.includes("another device")}`);
  log(`LOCAL_READONLY_CONTAINS_ONLY_DEVICE ${readOnlyText.includes("only the device that started it")}`);
  log(`LOCAL_PROMPT_INPUT_COUNT ${promptInputCount}`);
  log(`LOCAL_READONLY_COMPOSER_COUNT ${readonlyComposerCount}`);
  log(`LOCAL_READONLY_SEND_DISABLED ${readonlySendDisabled}`);
  log(`LOCAL_THREAD_BODY ${await bodyText(page)}`);
  await page.screenshot({ path: path.join(outDir, "03-local-run-readonly.png") });
} catch (err) {
  hardFailure = err;
  log(`FAILURE ${err && err.stack ? err.stack : String(err)}`);
  if (page) {
    await page.screenshot({ path: path.join(outDir, "failure.png") }).catch(() => {});
    await bodyText(page)
      .then((text) => log(`FAILURE_BODY ${text}`))
      .catch(() => {});
  }
  if (exited) {
    log(`STDERR_TAIL ${fs.readFileSync(path.join(outDir, "app-stderr.log"), "utf8").slice(-2500).replace(/\s+/g, " ").trim()}`);
  }
} finally {
  let quitMode = "window-close";
  let exitCode = null;
  if (!exited) {
    if (page) await page.evaluate(() => window.close()).catch(() => {});
    for (let i = 0; i < 20 && !exited; i++) await sleep(250);
    if (!exited) {
      quitMode = "SIGTERM-process-group";
      try {
        process.kill(-app.pid, "SIGTERM");
      } catch {}
      for (let i = 0; i < 20 && !exited; i++) await sleep(250);
    }
    if (!exited) {
      quitMode = "SIGKILL-process-group";
      try {
        process.kill(-app.pid, "SIGKILL");
      } catch {}
      for (let i = 0; i < 10 && !exited; i++) await sleep(200);
    }
  } else {
    quitMode = "already-exited";
  }
  log(`QUIT_MODE ${quitMode}`);
  log(`QUIT_EXITED ${exited}`);
  if (app.exitCode !== null) exitCode = app.exitCode;
  log(`QUIT_EXIT_CODE ${exitCode}`);
  if (browser) await browser.close().catch(() => {});
  fs.writeFileSync(path.join(outDir, "capture.txt"), notes.join("\n") + "\n");
  stdoutLog.end();
  stderrLog.end();
}
process.exit(hardFailure ? 1 : 0);
