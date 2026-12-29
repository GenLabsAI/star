#!/usr/bin/env node
// Short launch smoke for a built Star Desktop app.
//
// Starts the packaged executable with an isolated home, waits for the
// `[desktop] app startup` log line, closes the app cleanly and fails if the
// app does not exit. On Linux the caller supplies Xvfb (DISPLAY).

import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const STARTUP_LINE = /\[desktop\] app startup/;
const STARTUP_TIMEOUT_MS = Number(process.env.SMOKE_STARTUP_TIMEOUT_MS || 90_000);
const EXIT_TIMEOUT_MS = Number(process.env.SMOKE_EXIT_TIMEOUT_MS || 30_000);
const POLL_MS = 250;

function readArg(name) {
  const index = process.argv.indexOf(name);
  return index >= 0 ? process.argv[index + 1] : null;
}

const app = readArg("--app");
if (!app) {
  console.error("Usage: node scripts/desktop-launch-smoke.mjs --app <packaged executable>");
  process.exit(2);
}
if (!fs.existsSync(app)) {
  console.error(`Packaged app executable not found: ${app}`);
  process.exit(1);
}

const artifactDir = process.env.SMOKE_ARTIFACT_DIR || path.join(os.tmpdir(), "desktop-launch-smoke");
fs.mkdirSync(artifactDir, { recursive: true });

const root = fs.mkdtempSync(path.join(os.tmpdir(), "star-desktop-smoke-"));
const home = path.join(root, "home");
const userData = path.join(root, "user-data");
const paseoHome = path.join(root, "paseo-home");
const xdgRuntime = path.join(root, "xdg-runtime");
const tmp = path.join(root, "tmp");
for (const dir of [home, userData, paseoHome, xdgRuntime, tmp]) {
  fs.mkdirSync(dir, { recursive: true });
}
fs.chmodSync(xdgRuntime, 0o700);

const env = { ...process.env };
for (const key of Object.keys(env)) {
  if (key.startsWith("PASEO_")) delete env[key];
}
Object.assign(env, {
  HOME: home,
  USERPROFILE: home,
  APPDATA: path.join(home, "AppData", "Roaming"),
  LOCALAPPDATA: path.join(home, "AppData", "Local"),
  XDG_CONFIG_HOME: path.join(home, ".config"),
  XDG_DATA_HOME: path.join(home, ".local", "share"),
  XDG_CACHE_HOME: path.join(home, ".cache"),
  XDG_RUNTIME_DIR: xdgRuntime,
  TMPDIR: tmp,
  TEMP: tmp,
  TMP: tmp,
  PASEO_HOME: paseoHome,
  PASEO_ELECTRON_USER_DATA_DIR: userData,
  PASEO_DISABLE_SINGLE_INSTANCE_LOCK: "1",
});
if (process.platform === "linux") {
  // The CI runner cannot rely on unprivileged user namespaces or a GPU.
  env.PASEO_ELECTRON_FLAGS = "--disable-gpu --no-sandbox --disable-dev-shm-usage";
}

const outDir = path.join(home, "AppData", "Roaming", "Star Desktop", "logs");
const notes = [];
const note = (line) => {
  notes.push(line);
  console.log(line);
};
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

const stdout = [];
const stderr = [];
const child = spawn(app, [], {
  cwd: path.dirname(app),
  env,
  detached: process.platform !== "win32",
  stdio: ["ignore", "pipe", "pipe"],
  windowsHide: false,
});
child.stdout.on("data", (chunk) => stdout.push(chunk.toString()));
child.stderr.on("data", (chunk) => stderr.push(chunk.toString()));
child.on("error", (error) => stderr.push(`spawn error: ${error.message}\n`));

let exited = false;
let exitCode = null;
let exitSignal = null;
const exitPromise = new Promise((resolve) => {
  child.on("exit", (code, signal) => {
    exited = true;
    exitCode = code;
    exitSignal = signal;
    resolve();
  });
});

note(`APP_SPAWNED pid=${child.pid} bin=${app}`);

function logCandidates() {
  return [
    path.join(outDir, "main.log"),
    path.join(home, ".config", "Star Desktop", "logs", "main.log"),
    path.join(home, "Library", "Logs", "Star Desktop", "main.log"),
    path.join(os.homedir(), "Library", "Logs", "Star Desktop", "main.log"),
  ];
}

function scanLogs() {
  if (stdout.join("").match(STARTUP_LINE) || stderr.join("").match(STARTUP_LINE)) {
    return true;
  }
  for (const file of logCandidates()) {
    try {
      if (fs.existsSync(file) && fs.readFileSync(file, "utf8").match(STARTUP_LINE)) {
        return true;
      }
    } catch {
      // The log may be mid-write; try again on the next poll.
    }
  }
  return false;
}

async function waitForExit(timeoutMs) {
  if (exited) return true;
  await Promise.race([exitPromise, sleep(timeoutMs)]);
  return exited;
}

function killTree(force) {
  if (process.platform === "win32") {
    // taskkill without /F only posts WM_CLOSE, which does not stop a GUI
    // Electron process running in the runner session. Always force-close
    // the whole process tree.
    spawnSync("taskkill", ["/PID", String(child.pid), "/T", "/F"], { stdio: "ignore" });
    return;
  }
  if (exited) return;
  try {
    process.kill(-child.pid, force ? "SIGKILL" : "SIGTERM");
  } catch {
    try {
      child.kill(force ? "SIGKILL" : "SIGTERM");
    } catch {
      // Already gone.
    }
  }
}

let failure = null;
let closeMode = "not-started";
const startedAt = Date.now();
try {
  let started = false;
  while (Date.now() - startedAt < STARTUP_TIMEOUT_MS) {
    if (scanLogs()) {
      started = true;
      break;
    }
    if (exited) break;
    await sleep(POLL_MS);
  }
  if (!started) {
    const reason = exited
      ? `app exited before the startup log line (code=${exitCode} signal=${exitSignal})`
      : `timed out after ${STARTUP_TIMEOUT_MS} ms waiting for the startup log line`;
    failure = new Error(reason);
  } else {
    note(`STARTUP_LINE_SEEN after ${Date.now() - startedAt} ms`);
    if (exited) {
      closeMode = "already-exited";
      if (exitCode !== 0) {
        failure = new Error(`app exited after startup with code ${exitCode} signal ${exitSignal}`);
      }
    } else {
      killTree(false);
      if (await waitForExit(EXIT_TIMEOUT_MS)) {
        closeMode = "closed";
      } else {
        killTree(true);
        await waitForExit(10_000);
        closeMode = "forced-kill";
        failure = new Error(`app did not exit within ${EXIT_TIMEOUT_MS} ms after close`);
      }
    }
  }
} finally {
  // Stop leftover daemon/helper processes in the app's process group/tree.
  killTree(true);
  if (!exited) await waitForExit(5_000);
}

const summary = [
  ...notes,
  `CLOSE_MODE ${closeMode}`,
  `EXIT code=${exitCode} signal=${exitSignal}`,
  failure ? `FAILURE ${failure.message}` : "RESULT pass",
].join("\n");
fs.writeFileSync(path.join(artifactDir, "smoke.txt"), `${summary}\n`);
fs.writeFileSync(path.join(artifactDir, "stdout.log"), stdout.join(""));
fs.writeFileSync(path.join(artifactDir, "stderr.log"), stderr.join(""));
for (const file of logCandidates().slice(0, 3)) {
  try {
    if (fs.existsSync(file)) {
      fs.copyFileSync(file, path.join(artifactDir, `${path.basename(path.dirname(file))}-main.log`));
    }
  } catch {
    // Diagnostics only.
  }
}
console.log(summary.split("\n").slice(notes.length).join("\n"));
if (failure) {
  console.error(`Desktop launch smoke failed: ${failure.message}`);
  console.error(`stderr tail:\n${stderr.join("").slice(-2000)}`);
}
fs.rmSync(root, { recursive: true, force: true });
process.exit(failure ? 1 : 0);
