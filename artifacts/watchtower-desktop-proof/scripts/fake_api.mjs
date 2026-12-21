// Fake GenlabsAPI for the Watchtower desktop proof. It serves the same
// routes the real account API serves: threads, runs, thread detail, live
// hub state with a pending question, and the answer route. Nothing goes to
// api.genlabs.dev.
import { appendFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { hostname } from "node:os";

const PORT = Number(process.env.FAKE_PORT || 4780);
const LOG = new URL("../logs/fake-api.log", import.meta.url).pathname;
writeFileSync(LOG, "");
const MACHINE = hostname();
const NOW = Date.now();
const iso = (msAgo) => new Date(NOW - msAgo).toISOString();

function thread(id, title, project, source, state, msAgo, extra = {}) {
  return {
    id,
    title,
    project_key: project,
    source,
    state,
    role: "owner",
    created_at: iso(msAgo + 600_000),
    updated_at: iso(msAgo),
    last_event_at: iso(msAgo),
    ...extra,
  };
}

const specs = [
  {
    id: "thread-wait-refresh",
    title: "Fix the login cookie refresh route",
    project: "github.com/genlabsai/star",
    source: "cloud",
    machine: "deca cloud",
    model: "deca-2.6-mini",
    state: "waiting",
    msAgo: 4 * 60_000,
    prompt: "Fix the login cookie refresh route so the session stays signed in.",
    result: "The refresh route drops the cookie. I need your call before I change the middleware.",
    answer: "Yes, cover refresh too.",
    helpers: [
      { id: "h-test", name: "tests", state: "done" },
      { id: "h-review", name: "review", state: "running" },
    ],
  },
  {
    id: "thread-wait-local",
    title: "Approve the release upload",
    project: "github.com/genlabsai/star",
    source: "local",
    machine: MACHINE,
    model: "deca-2.6-mini",
    state: "waiting",
    msAgo: 3 * 60_000,
    prompt: "Build the release bundle and ask before uploading it.",
    result: "The bundle is built. I need a human to approve the upload.",
  },
  {
    id: "thread-run-endpoint",
    title: "Add Watchtower session list endpoint",
    project: "github.com/genlabsai/star",
    source: "cloud",
    machine: "deca cloud",
    model: "deca-2.6-mini",
    state: "running",
    msAgo: 2 * 60_000,
    prompt: "Add the Watchtower session list endpoint and cover it with tests.",
    result: "Writing tests for the thread list route.",
    helpers: [{ id: "h-go", name: "go-tests", state: "running" }],
  },
  {
    id: "thread-run-notes",
    title: "Rename release notes for v0.4",
    project: "github.com/genlabsai/star",
    source: "local",
    machine: MACHINE,
    model: "deca-2.6-mini",
    state: "running",
    msAgo: 48_000,
    prompt: "Rename release notes for v0.4 and check old names.",
    result: "Reading news/ and docs/ for old names.",
    helpers: [{ id: "h-docs", name: "docs", state: "done" }],
  },
  {
    id: "thread-run-payments",
    title: "Trace the checkout retry double charge",
    project: "github.com/genlabsai/star",
    source: "cloud",
    machine: "deca cloud",
    model: "deca-2.5-pro",
    state: "running",
    msAgo: 95_000,
    prompt: "Trace where the checkout retry schedules a second charge.",
    result: "Reading payment/service.go",
  },
  {
    id: "thread-run-deploy",
    title: "Check the staging deploy log",
    project: "github.com/genlabsai/deploy",
    source: "cloud",
    machine: "deca cloud",
    model: "deca-2.5-mini",
    state: "running",
    msAgo: 130_000,
    prompt: "Check the staging deploy log for the failed migration.",
    result: "Comparing the last two deploy logs.",
  },
  {
    id: "thread-fail-windows",
    title: "Bump Windows installer identity",
    project: "github.com/genlabsai/star",
    source: "local",
    machine: MACHINE,
    model: "deca-2.6-mini",
    state: "failed",
    msAgo: 12 * 60_000,
    prompt: "Bump the Windows installer identity and rebuild.",
    result: "Failed: build tag windows/amd64 not found",
    helpers: [{ id: "h-build", name: "build", state: "failed" }],
  },
  {
    id: "thread-fail-schema",
    title: "Migrate the staging database",
    project: "github.com/genlabsai/deploy",
    source: "cloud",
    machine: "deca cloud",
    model: "deca-2.5-pro",
    state: "failed",
    msAgo: 25 * 60_000,
    prompt: "Run the staging database migration.",
    result: "Migration failed: permission denied on the staging database.",
  },
  {
    id: "thread-done-mockups",
    title: "Watchtower desktop mockups",
    project: "github.com/genlabsai/star",
    source: "cloud",
    machine: "deca cloud",
    model: "deca-2.6-mini",
    state: "done",
    msAgo: 6 * 60_000,
    prompt: "Write the Watchtower desktop mockups and a short plan.",
    result: "Wrote 6 mockup pictures and a short plan.",
    helpers: [
      { id: "h-design", name: "design", state: "done" },
      { id: "h-render", name: "render", state: "done" },
    ],
  },
  {
    id: "thread-done-copy",
    title: "Login page copy",
    project: "github.com/genlabsai/star",
    source: "local",
    machine: MACHINE,
    model: "deca-2.6-mini",
    state: "done",
    msAgo: 8 * 60_000,
    prompt: "Fix the login page wording and run the frontend tests.",
    result: "Copy updated and all 42 tests pass.",
  },
  {
    id: "thread-done-teams",
    title: "Teams invite link copy",
    project: "github.com/genlabsai/star",
    source: "cloud",
    machine: "deca cloud",
    model: "deca-2.5-mini",
    state: "done",
    msAgo: 15 * 60_000,
    prompt: "Make the team invite message say which email can join.",
    result: "Invite message now names the verified email.",
  },
  {
    id: "thread-done-docs",
    title: "Document the star desktop command",
    project: "github.com/genlabsai/star",
    source: "local",
    machine: MACHINE,
    model: "deca-2.6-mini",
    state: "done",
    msAgo: 21 * 60_000,
    prompt: "Document what `star desktop` writes and why.",
    result: "Added the desktop wiring section to the README.",
  },
  {
    id: "thread-stopped-draft",
    title: "Draft release notes for January",
    project: "github.com/genlabsai/star",
    source: "cloud",
    machine: "deca cloud",
    model: "deca-2.5-mini",
    state: "stopped",
    msAgo: 35 * 60_000,
    prompt: "Draft the January release notes.",
    result: "Stopped by the owner.",
  },
  {
    id: "thread-stopped-sweep",
    title: "Sweep old proof folders",
    project: "github.com/genlabsai/star",
    source: "local",
    machine: MACHINE,
    model: "deca-2.6-mini",
    state: "stopped",
    msAgo: 44 * 60_000,
    prompt: "List old proof folders that can be deleted.",
    result: "Stopped by the owner.",
  },
];

const threads = new Map();
const runs = new Map();
const events = new Map();
const pendingQuestions = new Map();

for (const [index, spec] of specs.entries()) {
  const started = iso(spec.msAgo + (spec.state === "running" || spec.state === "waiting" ? 90_000 : 180_000));
  const ended = spec.state === "running" || spec.state === "waiting" ? "" : iso(spec.msAgo);
  threads.set(
    spec.id,
    thread(spec.id, spec.title, spec.project, spec.source, spec.state, spec.msAgo)
  );
  runs.set(spec.id, [
    {
      id: `run-${spec.id}`,
      thread_id: spec.id,
      machine: spec.machine,
      model: spec.model,
      state: spec.state,
      started_at: started,
      ended_at: ended,
    },
  ]);
  const list = [
    {
      id: 1,
      thread_id: spec.id,
      sequence: 1,
      kind: "message",
      created_at: iso(spec.msAgo + 80_000),
      payload: {
        role: "user",
        parts: [{ type: "text", text: spec.prompt }],
      },
    },
  ];
  let seq = 2;
  for (const helper of spec.helpers ?? []) {
    list.push({
      id: seq,
      thread_id: spec.id,
      sequence: seq,
      kind: "helper_run",
      created_at: iso(spec.msAgo + 40_000),
      payload: { helper_id: helper.id, name: helper.name, state: helper.state },
    });
    seq += 1;
  }
  list.push({
    id: seq,
    thread_id: spec.id,
    sequence: seq,
    kind: "message",
    created_at: iso(spec.msAgo),
    payload: {
      role: "assistant",
      parts: [{ type: "text", text: spec.result }],
    },
  });
  events.set(spec.id, list);
  if (spec.id === "thread-wait-refresh") {
    pendingQuestions.set(spec.id, {
      id: "q-wt-refresh",
      question_id: "q-wt-refresh",
      method: "ask",
      prompt: "Should the fix also cover the refresh route?",
      options: [
        { id: "yes", label: "Yes, cover refresh too", kind: "allow_once" },
        { id: "no", label: "No, keep it small", kind: "reject_once" },
      ],
    });
  }
}

function readBody(req) {
  return new Promise((resolve) => {
    let body = "";
    req.on("data", (chunk) => {
      body += chunk;
    });
    req.on("end", () => {
      try {
        resolve(body ? JSON.parse(body) : {});
      } catch {
        resolve({});
      }
    });
  });
}

function send(res, status, payload) {
  res.writeHead(status, { "Content-Type": "application/json" });
  res.end(JSON.stringify(payload));
}

const server = createServer(async (req, res) => {
  const url = new URL(req.url, `http://127.0.0.1:${PORT}`);
  const path = url.pathname;
  const body = await readBody(req);
  appendFileSync(
    LOG,
    `${new Date().toISOString()} ${req.method} ${path}${url.search} body=${JSON.stringify(body)}\n`
  );

  if (req.method === "GET" && path === "/deca/v1/teams") {
    return send(res, 200, { teams: [] });
  }

  if (req.method === "GET" && path === "/deca/v1/threads") {
    return send(res, 200, { threads: [...threads.values()] });
  }

  if (req.method === "GET" && path === "/deca/v1/runs") {
    return send(res, 200, { runs: [...runs.values()].flat() });
  }

  let match = path.match(/^\/deca\/v1\/threads\/([^/]+)\/state$/);
  if (req.method === "GET" && match) {
    const id = decodeURIComponent(match[1]);
    if (!threads.has(id)) return send(res, 404, { error: "Thread not found" });
    const run = runs.get(id)[0];
    const state = threads.get(id).state === "waiting" && !pendingQuestions.has(id) ? run.state : run.state;
    return send(res, 200, {
      thread_id: id,
      run_id: run.id,
      state,
      live: run.state === "running" || run.state === "waiting",
      attached: true,
      pending_question: pendingQuestions.get(id) ?? null,
      queued_prompts: [],
      steering_supported: false,
      role: "owner",
      thread: {
        id,
        title: threads.get(id).title,
        state: threads.get(id).state,
        role: "owner",
        last_event_at: threads.get(id).last_event_at,
      },
    });
  }

  match = path.match(/^\/deca\/v1\/threads\/([^/]+)\/question$/);
  if (req.method === "GET" && match) {
    const id = decodeURIComponent(match[1]);
    if (!threads.has(id)) return send(res, 404, { error: "Thread not found" });
    const pending = pendingQuestions.get(id) ?? null;
    return send(res, 200, {
      thread_id: id,
      run_id: runs.get(id)[0].id,
      state: threads.get(id).state,
      answered: !pending,
      question: pending,
      pending_question: pending,
      last_question: pending,
    });
  }

  match = path.match(/^\/deca\/v1\/threads\/([^/]+)\/answer$/);
  if (req.method === "POST" && match) {
    const id = decodeURIComponent(match[1]);
    const pending = pendingQuestions.get(id);
    if (!pending) return send(res, 409, { error: "that question is no longer waiting" });
    if (body.question_id && body.question_id !== pending.id) {
      return send(res, 409, { error: "that question is no longer waiting" });
    }
    if (body.option_id && !pending.options.some((o) => o.id === body.option_id)) {
      return send(res, 400, { error: "unknown option" });
    }
    pendingQuestions.delete(id);
    const spec = specs.find((s) => s.id === id);
    const run = runs.get(id)[0];
    run.state = "done";
    run.ended_at = new Date().toISOString();
    const record = threads.get(id);
    record.state = "done";
    record.updated_at = run.ended_at;
    record.last_event_at = run.ended_at;
    const list = events.get(id);
    const answerText = body.option_id
      ? pending.options.find((o) => o.id === body.option_id)?.label ?? body.answer
      : body.answer;
    list.push({
      id: list.length + 1,
      thread_id: id,
      sequence: list.length + 1,
      kind: "message",
      created_at: run.ended_at,
      payload: {
        role: "assistant",
        parts: [{ type: "text", text: `Answered: ${answerText}. The refresh route is covered and the tests pass.` }],
      },
    });
    appendFileSync(LOG, `${new Date().toISOString()} ANSWER id=${id} question=${body.question_id} option=${body.option_id || ""} action=${body.action || ""}\n`);
    return send(res, 200, {
      ok: true,
      thread_id: id,
      question_id: pending.id,
      option_id: body.option_id ?? null,
      answer: body.answer ?? null,
      action: body.action ?? "select",
      answered_at: run.ended_at,
    });
  }

  match = path.match(/^\/deca\/v1\/threads\/([^/]+)$/);
  if (req.method === "GET" && match) {
    const id = decodeURIComponent(match[1]);
    const record = threads.get(id);
    if (!record) return send(res, 404, { error: "Thread not found" });
    const pending = pendingQuestions.get(id) ?? null;
    return send(res, 200, {
      thread: { ...record },
      runs: runs.get(id),
      events: events.get(id),
      last_sequence: events.get(id).length,
      role: "owner",
      permissions: ["read", "prompt", "answer", "cancel"],
      pending_question: pending,
      question: pending,
      last_question: pending,
      run_id: runs.get(id)[0].id,
    });
  }

  return send(res, 404, { error: "Not found" });
});

server.listen(PORT, "127.0.0.1", () => {
  console.log(`fake watchtower api on http://127.0.0.1:${PORT}`);
});
