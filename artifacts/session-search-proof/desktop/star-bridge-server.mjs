// A stand-in for the Star Desktop main process, for the proof frames only.
//
// The real app runs `star session search --json` from its Electron main
// process and hands the result to the renderer through window.paseoDesktop.
// A browser has no main process, so this small server runs the same command
// and answers over HTTP; the page gets a stub bridge that calls it. The rows
// are real: they come from the same binary and the same store.
//
//   STAR_BIN=/tmp/star-proof/bin/star XDG_DATA_HOME=/tmp/star-proof/xdg \
//     node star-bridge-server.mjs 6799
import { execFile } from "node:child_process";
import { createServer } from "node:http";

const PORT = Number(process.argv[2] ?? 6799);
const STAR = process.env.STAR_BIN ?? "star";

function run(args) {
  return new Promise((resolve) => {
    execFile(
      STAR,
      args,
      { timeout: 20000, maxBuffer: 16 * 1024 * 1024 },
      (error, stdout, stderr) => {
        resolve({ ok: !error, stdout: stdout ?? "", stderr: (stderr ?? "") + (error?.message ?? "") });
      },
    );
  });
}

function toHit(raw) {
  return {
    id: raw.id ?? "",
    uuid: raw.uuid ?? "",
    title: raw.title ?? "",
    time: raw.time ?? "",
    ago: raw.ago ?? "",
    kind: raw.kind ?? "",
    source: raw.source ?? "",
    part: raw.part ?? "",
    partLabel: raw.part_label ?? "",
    role: raw.role,
    project: raw.project,
    excerpt: raw.excerpt ?? "",
    snippet: raw.snippet ?? "",
    score: typeof raw.score === "number" ? raw.score : 0,
  };
}

function emptyResult() {
  return {
    ok: true,
    hits: [],
    sessions: 0,
    total: 0,
    more: 0,
    allCommon: false,
    cloud: { status: "unavailable", detail: "" },
  };
}

async function search(query) {
  	const runResult = await run(["session", "search", query, "--json", "--all", "--limit", "50"]);
  if (!runResult.ok) {
    return { ...emptyResult(), ok: false, message: (runResult.stderr || runResult.stdout).trim() };
  }
  const parsed = JSON.parse(runResult.stdout);
  return {
    ok: true,
    hits: Array.isArray(parsed.hits) ? parsed.hits.map(toHit) : [],
    sessions: parsed.sessions ?? 0,
    total: parsed.total ?? 0,
    more: parsed.more ?? 0,
    allCommon: parsed.all_common === true,
    cloud: {
      status: parsed.cloud?.status ?? "unavailable",
      detail: parsed.cloud?.detail ?? "",
      route: parsed.cloud?.route,
    },
  };
}

async function transcript(sessionId) {
  const runResult = await run(["session", "show", sessionId, "--json"]);
  if (!runResult.ok) {
    return { ok: false, message: (runResult.stderr || runResult.stdout).trim() };
  }
  const parsed = JSON.parse(runResult.stdout);
  const lines = [];
  for (const message of parsed.messages ?? []) {
    const text = (message.parts ?? [])
      .filter((part) => part.type === "text" && typeof part.text === "string")
      .map((part) => part.text)
      .join("\n")
      .trim();
    if (text) lines.push({ role: message.role ?? "message", text });
  }
  return { ok: true, title: parsed.meta?.title ?? "", time: parsed.meta?.created ?? "", lines };
}

createServer(async (req, res) => {
  res.setHeader("Access-Control-Allow-Origin", "*");
  const url = new URL(req.url ?? "/", `http://127.0.0.1:${PORT}`);
  try {
    if (url.pathname === "/search") {
      const query = (url.searchParams.get("q") ?? "").trim();
      const body = query.length === 0 ? emptyResult() : await search(query);
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify(body));
      return;
    }
    if (url.pathname === "/session") {
      const id = url.searchParams.get("id") ?? "";
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify(await transcript(id)));
      return;
    }
    res.statusCode = 404;
    res.end("{}");
  } catch (error) {
    res.statusCode = 500;
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ ok: false, message: String(error) }));
  }
}).listen(PORT, "0.0.0.0", () => {
  console.log(`star bridge on http://0.0.0.0:${PORT} using ${STAR}`);
});
