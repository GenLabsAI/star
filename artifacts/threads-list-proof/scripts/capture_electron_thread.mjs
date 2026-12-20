import { _electron as electron } from "/workspace/chats/9b2a92c07d6ee67d9bf2e1a0/.work/paseo/node_modules/playwright/index.mjs";
import fs from "node:fs";

const chat = "/workspace/chats/9b2a92c07d6ee67d9bf2e1a0";
const paseo = `${chat}/.work/paseo`;
const env = {
  PATH: "/usr/local/bin:/usr/bin:/bin",
  HOME: `${chat}/.work/desktop-home-member`,
  LANG: "C.UTF-8",
  DISPLAY: ":99",
  LD_LIBRARY_PATH: `${chat}/.work/sysroot/usr/lib/x86_64-linux-gnu:${chat}/.work/sysroot/lib/x86_64-linux-gnu`,
  FONTCONFIG_FILE: `${chat}/.work/fonts.conf`,
  XDG_DATA_DIRS: `${chat}/.work/sysroot/usr/share:/usr/share`,
  GSETTINGS_SCHEMA_DIR: `${chat}/.work/sysroot/usr/share/glib-2.0/schemas`,
  XDG_RUNTIME_DIR: `${chat}/.work/xdg-runtime`,
  PASEO_HOME: `${chat}/.work/desktop-paseo-member`,
  DECA_AGENT_API_BASE_URL: "http://127.0.0.1:8000",
  DECA_SESSION_ID: fs.readFileSync(`${chat}/artifacts/threads-list-proof/scripts/member.sid`, "utf8").trim(),
};
fs.mkdirSync(env.HOME, { recursive: true });
fs.mkdirSync(env.XDG_RUNTIME_DIR, { recursive: true, mode: 0o700 });
fs.mkdirSync(env.PASEO_HOME, { recursive: true });
fs.writeFileSync(`${env.PASEO_HOME}/config.json`, JSON.stringify({
  version: 1,
  daemon: {
    listen: "127.0.0.1:6767",
    cors: { allowedOrigins: ["https://app.paseo.sh", "http://localhost:8081"] },
    relay: { enabled: false },
  },
  app: { baseUrl: "https://app.paseo.sh" },
}, null, 2));

const app = await electron.launch({
  executablePath: `${paseo}/node_modules/electron/dist/electron`,
  args: [`${paseo}/packages/desktop`, "--no-sandbox"],
  cwd: paseo,
  env,
  timeout: 60000,
});
app.process().stderr?.on("data", (d) => process.stderr.write(String(d).slice(0, 800)));
const page = await app.firstWindow({ timeout: 60000 });
page.on("pageerror", (e) => console.log("pageerror:", e.message));
await page.waitForTimeout(8000);
for (let i = 0; i < 3; i++) {
  await page.keyboard.press("Escape");
  const dismiss = page.locator('[aria-label="Dismiss"]').first();
  if (await dismiss.count()) await dismiss.click({ force: true }).catch(() => {});
  await page.waitForTimeout(400);
}
await page.getByText("Teams", { exact: true }).first().click({ force: true });
await page.waitForTimeout(5000);
console.log("LIST-URL", page.url());
console.log("LIST-BODY-START\n" + (await page.locator("body").innerText()) + "\nLIST-BODY-END");
const row = page.getByText("Fix login timeout", { exact: false }).first();
if (!(await row.count())) {
  console.error("No Fix login timeout row found");
  await Promise.race([app.close().catch(() => {}), new Promise((r) => setTimeout(r, 3000))]);
  process.exit(2);
}
await row.click();
await page.waitForTimeout(4000);
console.log("THREAD-URL", page.url());
console.log("THREAD-BODY-START\n" + (await page.locator("body").innerText()) + "\nTHREAD-BODY-END");
await page.screenshot({ path: `${chat}/artifacts/threads-list-proof/png/03-desktop-thread.png`, fullPage: true });
const box = page.getByPlaceholder("Write a prompt").first();
await box.fill("Add a regression test for the cookie max-age.");
await page.getByText("Send", { exact: true }).first().click();
await page.waitForTimeout(5000);
console.log("AFTER-BODY-START\n" + (await page.locator("body").innerText()) + "\nAFTER-BODY-END");
await page.screenshot({ path: `${chat}/artifacts/threads-list-proof/png/04-desktop-after-prompt.png`, fullPage: true });
await Promise.race([app.close().catch(() => {}), new Promise((r) => setTimeout(r, 3000))]);
process.exit(0);
