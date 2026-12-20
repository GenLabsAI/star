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
  ELECTRON_ENABLE_LOGGING: "1",
  PASEO_HOME: `${chat}/.work/desktop-paseo-member`,
  DECA_AGENT_API_BASE_URL: "http://127.0.0.1:8000",
  DECA_SESSION_ID: fs.readFileSync(`${chat}/artifacts/threads-list-proof/scripts/member.sid`, "utf8").trim(),
};
fs.mkdirSync(env.HOME, { recursive: true });
fs.mkdirSync(env.XDG_RUNTIME_DIR, { recursive: true, mode: 0o700 });

const app = await electron.launch({
  executablePath: `${paseo}/node_modules/electron/dist/electron`,
  args: [`${paseo}/packages/desktop`, "--no-sandbox"],
  cwd: paseo,
  env,
  timeout: 120000,
});
app.process().stderr?.on("data", (d) => console.log("stderr:", String(d).slice(0, 1000)));
app.process().stdout?.on("data", (d) => console.log("stdout:", String(d).slice(0, 1000)));
const page = await app.firstWindow({ timeout: 120000 });
page.on("pageerror", (e) => console.log("pageerror:", e.message));
await page.waitForTimeout(8000);
console.log("URL", page.url());
console.log("BODY-START\n" + (await page.locator("body").innerText()).slice(0, 3000) + "\nBODY-END");
await page.screenshot({ path: `${chat}/artifacts/threads-list-proof/logs/explore-electron.png`, fullPage: true });
await app.close();
