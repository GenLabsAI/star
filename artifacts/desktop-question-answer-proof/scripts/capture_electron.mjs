import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";

const root = process.env.PROOF_ROOT;
const paseo = process.env.PASEO_DIR;
const work = process.env.PROOF_WORK;
const outDir = process.env.SHOT_DIR;
const apiBase = process.env.DECA_AGENT_API_BASE_URL || "http://127.0.0.1:18000";
const importPath = pathToFileURL(path.join(paseo, "node_modules/playwright/index.mjs")).href;
const { _electron: electron } = await import(importPath);

for (const key of ["DECA_API_KEY", "GITHUB_TOKEN", "HF_TOKEN"]) delete process.env[key];

const sysroot = path.join(root, ".scratch/sysroot");
const env = {
  PATH: "/usr/local/bin:/usr/bin:/bin",
  HOME: path.join(work, "desktop-home"),
  LANG: "C.UTF-8",
  DISPLAY: ":199",
  LD_LIBRARY_PATH: `${sysroot}/usr/lib/x86_64-linux-gnu:${sysroot}/lib/x86_64-linux-gnu`,
  FONTCONFIG_FILE: path.join(root, ".scratch/fonts.conf"),
  XDG_DATA_DIRS: `${sysroot}/usr/share:/usr/share`,
  GSETTINGS_SCHEMA_DIR: `${sysroot}/usr/share/glib-2.0/schemas`,
  XDG_RUNTIME_DIR: path.join(work, "xdg-runtime"),
  TMPDIR: path.join(root, ".scratch/tmp"),
  PASEO_HOME: path.join(work, "desktop-paseo"),
  DECA_AGENT_API_BASE_URL: apiBase,
  DECA_SESSION_ID: fs.readFileSync(path.join(work, "member.sid"), "utf8").trim(),
};
for (const dir of [env.HOME, env.XDG_RUNTIME_DIR, env.PASEO_HOME, outDir]) {
  fs.mkdirSync(dir, { recursive: true });
}
fs.chmodSync(env.XDG_RUNTIME_DIR, 0o700);
fs.writeFileSync(
  path.join(env.PASEO_HOME, "config.json"),
  JSON.stringify(
    {
      version: 1,
      daemon: {
        listen: "127.0.0.1:6768",
        cors: { allowedOrigins: ["https://app.paseo.sh", "http://localhost:8081"] },
        relay: { enabled: false },
      },
      app: { baseUrl: "https://app.paseo.sh" },
    },
    null,
    2
  )
);

const notes = [];
const log = (line) => {
  notes.push(line);
  console.log(line);
};
const bodyText = async (page) => (await page.locator("body").innerText()).replace(/\s+/g, " ").trim();

const app = await electron.launch({
  executablePath: path.join(paseo, "node_modules/electron/dist/electron"),
  args: [path.join(paseo, "packages/desktop"), "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage"],
  cwd: paseo,
  env,
  timeout: 120000,
});
app.process().stderr?.on("data", (d) => process.stderr.write(String(d).slice(0, 1200)));
let closed = false;
const closeApp = async () => {
  if (closed) return;
  closed = true;
  await Promise.race([app.close().catch(() => {}), new Promise((r) => setTimeout(r, 4000))]);
};

try {
  const page = await app.firstWindow({ timeout: 120000 });
  page.on("pageerror", (e) => log(`pageerror: ${e.message}`));
  await page.waitForTimeout(8000);
  for (let i = 0; i < 4; i++) {
    await page.keyboard.press("Escape").catch(() => {});
    const dismiss = page.locator('[aria-label="Dismiss"]').first();
    if (await dismiss.count()) await dismiss.click({ force: true }).catch(() => {});
    await page.waitForTimeout(350);
  }

  await page.getByText("Teams", { exact: true }).first().click({ force: true });
  await page.waitForTimeout(4000);
  log(`LIST_URL ${page.url()}`);
  log(`LIST_BODY ${await bodyText(page)}`);
  await page.screenshot({ path: path.join(outDir, "01-teams-list.png") });

  const row = page.getByText("Fix login timeout", { exact: false }).first();
  await row.waitFor({ timeout: 20000 });
  await row.click();
  const promptInput = page.locator('[data-testid="team-thread-prompt-input"]');
  await promptInput.waitFor({ timeout: 20000 });
  await page.waitForTimeout(1500);
  log(`THREAD_OPEN_URL ${page.url()}`);
  log(`THREAD_OPEN_BODY ${await bodyText(page)}`);
  await page.screenshot({ path: path.join(outDir, "02-thread-open.png") });

  const prompt = "Fix the login timeout and add a regression test.";
  await promptInput.fill(prompt);
  await page.locator('[data-testid="team-thread-prompt-send"]').click();
  await page.waitForTimeout(1500);
  log(`AFTER_PROMPT_BODY ${await bodyText(page)}`);
  await page.screenshot({ path: path.join(outDir, "03-prompt-sent.png") });

  const question = page.locator('[data-testid="team-thread-question-text"]');
  await question.waitFor({ timeout: 45000 });
  log(`QUESTION_TEXT ${(await question.innerText()).trim()}`);
  const options = page.locator('[data-testid^="team-thread-option-"]');
  log(`OPTION_COUNT ${await options.count()}`);
  for (let i = 0; i < (await options.count()); i++) {
    log(`OPTION ${i} testid=${await options.nth(i).getAttribute("data-testid")} text=${(await options.nth(i).innerText()).trim()}`);
  }
  await page.waitForTimeout(700);
  log(`WAITING_BODY ${await bodyText(page)}`);
  await page.screenshot({ path: path.join(outDir, "04-waiting-question.png") });

  const yes = page.getByText("Yes, cover refresh too", { exact: true }).last();
  await yes.click();
  log("CLICKED_YES");
  const expected = "Thanks, I have the answer: Yes, cover refresh too. Patching the login form and its refresh route now.";
  await page.waitForFunction(
    (text) => document.body.innerText.includes(text),
    expected,
    { timeout: 45000 }
  );
  await page.waitForTimeout(1200);
  const after = await bodyText(page);
  log(`ANSWERED_BODY ${after}`);
  log(`ANSWERED_HAS_REPLY ${after.includes(expected)}`);
  log(`ANSWERED_QUESTION_GONE ${(await question.count()) === 0}`);
  await page.screenshot({ path: path.join(outDir, "05-answered.png") });
  fs.writeFileSync(path.join(work, "electron-capture.txt"), notes.join("\n") + "\n");
} finally {
  await closeApp();
}
process.exit(0);
