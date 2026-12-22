import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";

const root = "/workspace/chats/80f26c1e95b82beaf412269e";
const paseo = path.join(root, ".desktop-build/paseo");
const outDir = path.join(root, "artifacts/teams-live-check-105/png");
const work = "/tmp/desktop-work";
const { _electron: electron } = await import(pathToFileURL(path.join(paseo, "node_modules/playwright/index.mjs")).href);

for (const key of ["TEST_SESSION_ID", "GITHUB_TOKEN", "HF_TOKEN", "SEAL_KEY"]) delete process.env[key];
if (!process.env.DECA_API_KEY) throw new Error("DECA_API_KEY missing");

const env = {
  PATH: "/usr/local/bin:/usr/bin:/bin",
  HOME: path.join(work, "home"),
  LANG: "C.UTF-8",
  DISPLAY: ":99",
  LD_LIBRARY_PATH: "/tmp/sysroot/usr/lib/x86_64-linux-gnu:/tmp/sysroot/lib/x86_64-linux-gnu",
  FONTCONFIG_FILE: "/tmp/fonts.conf",
  XDG_DATA_DIRS: "/tmp/sysroot/usr/share:/usr/share",
  GSETTINGS_SCHEMA_DIR: "/tmp/sysroot/usr/share/glib-2.0/schemas",
  XDG_RUNTIME_DIR: path.join(work, "xdg-runtime"),
  TMPDIR: "/tmp",
  PASEO_HOME: path.join(work, "paseo-home"),
  DECA_API_KEY: process.env.DECA_API_KEY,
};
for (const dir of [env.HOME, env.XDG_RUNTIME_DIR, env.PASEO_HOME, outDir]) fs.mkdirSync(dir, { recursive: true });
fs.chmodSync(env.XDG_RUNTIME_DIR, 0o700);
fs.writeFileSync(path.join(env.PASEO_HOME, "config.json"), JSON.stringify({
  version: 1,
  daemon: {
    listen: "127.0.0.1:6799",
    cors: { allowedOrigins: ["https://app.paseo.sh", "http://localhost:8081"] },
    relay: { enabled: false },
  },
  app: { baseUrl: "https://app.paseo.sh" },
}, null, 2));

const notes = [];
const log = (s) => { notes.push(s); console.log(s); };
const text = async (page) => (await page.locator("body").innerText()).replace(/\s+/g, " ").trim();
const buttons = async (page) => await page.locator('[role="button"], button').allInnerTexts().catch(() => []);

const app = await electron.launch({
  executablePath: path.join(paseo, "node_modules/electron/dist/electron"),
  args: [path.join(paseo, "packages/desktop"), "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage"],
  cwd: paseo,
  env,
  timeout: 120000,
});
app.process().stderr?.on("data", (d) => process.stderr.write(String(d).slice(0, 800)));
try {
  const page = await app.firstWindow({ timeout: 120000 });
  page.on("pageerror", (e) => log("pageerror: " + e.message));
  await page.waitForTimeout(9000);
  for (let i = 0; i < 4; i++) {
    await page.keyboard.press("Escape").catch(() => {});
    const dismiss = page.locator('[aria-label="Dismiss"]').first();
    if (await dismiss.count()) await dismiss.click({ force: true }).catch(() => {});
    await page.waitForTimeout(350);
  }
  await page.getByText("Teams", { exact: true }).first().click({ force: true });
  await page.locator('[data-testid="teams-screen"]').waitFor({ timeout: 30000 });
  await page.locator('[data-testid="teams-list"]').waitFor({ timeout: 60000 });
  await page.waitForTimeout(1000);
  log("ROOT_URL " + page.url());
  log("ROOT_BODY " + await text(page));
  log("ROOT_BUTTONS " + JSON.stringify(await buttons(page)));
  await page.screenshot({ path: path.join(outDir, "01-teams-root.png") });

  const teamRow = page.locator('[data-testid^="team-row-"]').filter({ hasText: "zz-live-test-105-probe" }).first();
  await teamRow.waitFor({ timeout: 20000 });
  await teamRow.click();
  await page.locator('[data-testid="team-threads"]').waitFor({ timeout: 20000 });
  await page.waitForTimeout(1200);
  log("TEAM_URL " + page.url());
  log("TEAM_BODY " + await text(page));
  log("TEAM_BUTTONS " + JSON.stringify(await buttons(page)));
  await page.screenshot({ path: path.join(outDir, "02-team-thread-list.png") });

  const threadRow = page.getByText("Team check: login fix", { exact: false }).first();
  await threadRow.waitFor({ timeout: 20000 });
  await threadRow.click();
  const promptInput = page.locator('[data-testid="team-thread-prompt-input"]');
  await promptInput.waitFor({ timeout: 20000 });
  await page.waitForTimeout(2000);
  log("THREAD_URL " + page.url());
  log("THREAD_BODY " + await text(page));
  log("THREAD_BUTTONS " + JSON.stringify(await buttons(page)));
  await page.screenshot({ path: path.join(outDir, "03-team-thread-open.png") });

  const prompt = "Please add a regression test for the cookie path fix.";
  await promptInput.fill(prompt);
  await page.locator('[data-testid="team-thread-prompt-send"]').click();
  await page.waitForFunction(() => {
    const b = document.querySelector('[data-testid="team-thread-prompt-send"]');
    return b && !(b.textContent || "").includes("Sending");
  }, null, { timeout: 90000 }).catch(() => log("SEND_WAIT_TIMEOUT"));
  await page.waitForTimeout(2500);
  log("AFTER_BODY " + await text(page));
  log("AFTER_BUTTONS " + JSON.stringify(await buttons(page)));
  await page.screenshot({ path: path.join(outDir, "04-team-thread-after-prompt.png") });
  fs.writeFileSync(path.join(root, "artifacts/teams-live-check-105/scripts/run-log.txt"), notes.join("\n") + "\n");
} finally {
  await Promise.race([app.close().catch(() => {}), new Promise((r) => setTimeout(r, 5000))]);
}
process.exit(0);
