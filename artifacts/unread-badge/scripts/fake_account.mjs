// Local stand-in for the GenlabsAPI thread routes Star uses. It serves the
// existing thread/run/event/state routes and the two routes GenlabsAPI does
// not have yet: GET /deca/v1/threads/unread and POST /deca/v1/threads/<id>/seen.
// Seen points are kept per account and device, with a first-look baseline so
// old threads are not unread. Control routes under /__proof add activity.
import { appendFileSync, writeFileSync } from "node:fs";

const PORT = Number(process.env.FAKE_PORT || 4780);
const LOG = new URL("../logs/fake-account.log", import.meta.url).pathname;
writeFileSync(LOG, "");
const account = "help@genlabs.dev";
const nowIso = () => new Date().toISOString();
const ago = (ms) => new Date(Date.now() - ms).toISOString();

const threads = new Map();
const runs = new Map();
const events = new Map();
const devices = new Map(); // device id -> { baseline_at, seen: { threadId: iso } }

function addThread(id, title, at, state = "done", text = "Old activity.") {
  threads.set(id, {
    id,
    title,
    project_key: "github.com/genlabsai/star",
    source: "cloud",
    state,
    role: "owner",
    created_at: at,
    updated_at: at,
    last_event_at: at,
    last_activity_at: at,
  });
  runs.set(id, [
    {
      id: `run-${id}`,
      thread_id: id,
      machine: "deca cloud",
      model: "deca-2.6-mini",
      state,
      started_at: at,
      ended_at: at,
    },
  ]);
  events.set(id, [
    {
      id: 1,
      thread_id: id,
      sequence: 1,
      kind: "message",
      created_at: at,
      payload: { role: "assistant", parts: [{ type: "text", text }] },
    },
  ]);
}

// Two old finished threads exist before the first look.
addThread("thread-old-one", "Old finished thread one", ago(20 * 60_000));
addThread("thread-old-two", "Old finished thread two", ago(10 * 60_000));

function addActivity(threadId, title, text) {
  const at = nowIso();
  if (!threads.has(threadId)) {
    addThread(threadId, title || threadId, at, "done", text || "New activity.");
    // Second event marks the newest activity.
    const list = events.get(threadId);
    list.push({
      id: 2,
      thread_id: threadId,
      sequence: 2,
      kind: "message",
      created_at: at,
      payload: { role: "assistant", parts: [{ type: "text", text: text || "New activity." }] },
    });
    const run = runs.get(threadId)[0];
    run.started_at = at;
    run.ended_at = at;
    return threads.get(threadId);
  }
  const record = threads.get(threadId);
  record.updated_at = at;
  record.last_event_at = at;
  record.last_activity_at = at;
  record.state = "done";
  const run = runs.get(threadId)[0];
  run.state = "done";
  run.started_at = at;
  run.ended_at = at;
  const list = events.get(threadId);
  const seq = list.length + 1;
  list.push({
    id: seq,
    thread_id: threadId,
    sequence: seq,
    kind: "message",
    created_at: at,
    payload: { role: "assistant", parts: [{ type: "text", text: text || "New activity." }] },
  });
  return record;
}

function unreadFor(deviceId) {
  if (!deviceId) return { count: 0, threads: [] };
  let device = devices.get(deviceId);
  if (!device) {
    // First look baseline: existing threads are read, not unread.
    device = { baseline_at: nowIso(), seen: {} };
    devices.set(deviceId, device);
  }
  const rows = [];
  for (const record of threads.values()) {
    if (record.state === "archived") continue;
    const floor = Math.max(
      Date.parse(device.baseline_at),
      Date.parse(device.seen[record.id] || 0) || 0,
    );
    const activity = Date.parse(record.last_activity_at);
    if (activity > floor) {
      rows.push({
        thread_id: record.id,
        last_activity_at: record.last_activity_at,
        seen_at: device.seen[record.id] || "",
      });
    }
  }
  rows.sort((a, b) => Date.parse(b.last_activity_at) - Date.parse(a.last_activity_at));
  return { count: rows.length, threads: rows };
}

function markSeen(deviceId, threadId, seenAt) {
  if (!deviceId) return false;
  if (!devices.has(deviceId)) devices.set(deviceId, { baseline_at: nowIso(), seen: {} });
  const device = devices.get(deviceId);
  const at = seenAt && !Number.isNaN(Date.parse(seenAt)) ? seenAt : nowIso();
  const prev = device.seen[threadId];
  if (!prev || Date.parse(at) > Date.parse(prev)) device.seen[threadId] = at;
  return true;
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

const server = (await import("node:http")).createServer(async (req, res) => {
  const url = new URL(req.url, `http://127.0.0.1:${PORT}`);
  const path = url.pathname;
  const body = await readBody(req);
  const device = String(req.headers["x-star-device-id"] || body.device_id || "").trim();
  appendFileSync(
    LOG,
    `${nowIso()} ${req.method} ${path}${url.search} device=${device} body=${JSON.stringify(body)}\n`,
  );

  if (req.method === "POST" && path === "/__proof/baseline") {
    // Establish a device baseline before new activity arrives.
    const unread = unreadFor(device);
    return send(res, 200, unread);
  }
  if (req.method === "POST" && path === "/__proof/activity") {
    const record = addActivity(String(body.thread_id || "thread-new"), body.title, body.text);
    return send(res, 200, { ok: true, thread: record });
  }
  if (req.method === "POST" && path === "/__proof/seen") {
    markSeen(device, String(body.thread_id || ""), body.seen_at);
    return send(res, 200, { ok: true, unread: unreadFor(device) });
  }
  if (req.method === "GET" && path === "/__proof/unread") {
    return send(res, 200, { device, unread: unreadFor(device), devices: Object.fromEntries(devices) });
  }
  if (req.method === "GET" && path === "/__proof/state") {
    return send(res, 200, {
      threads: [...threads.values()],
      runs: [...runs.values()].flat(),
      devices: Object.fromEntries(devices),
    });
  }

  // Static unread route must come before the /threads/<id> route.
  if (req.method === "GET" && path === "/deca/v1/threads/unread") {
    return send(res, 200, unreadFor(device));
  }
  let match = path.match(/^\/deca\/v1\/threads\/([^/]+)\/seen$/);
  if (req.method === "POST" && match) {
    const id = decodeURIComponent(match[1]);
    if (!threads.has(id)) return send(res, 404, { error: "Thread not found" });
    if (!device) return send(res, 400, { error: "X-Star-Device-Id is needed" });
    if (body.device_id && body.device_id !== device) {
      return send(res, 400, { error: "device_id does not match X-Star-Device-Id" });
    }
    markSeen(device, id, body.seen_at);
    return send(res, 200, { ok: true, thread_id: id, seen_at: body.seen_at || nowIso() });
  }
  match = path.match(/^\/deca\/v1\/threads\/([^/]+)\/state$/);
  if (req.method === "GET" && match) {
    const id = decodeURIComponent(match[1]);
    if (!threads.has(id)) return send(res, 404, { error: "Thread not found" });
    const record = threads.get(id);
    const run = runs.get(id)[0];
    return send(res, 200, {
      thread_id: id,
      run_id: run.id,
      state: record.state,
      live: false,
      attached: true,
      pending_question: null,
      queued_prompts: [],
      steering_supported: false,
      role: "owner",
      thread: {
        id,
        title: record.title,
        state: record.state,
        role: "owner",
        last_event_at: record.last_event_at,
      },
    });
  }
  match = path.match(/^\/deca\/v1\/threads\/([^/]+)\/question$/);
  if (req.method === "GET" && match) {
    const id = decodeURIComponent(match[1]);
    if (!threads.has(id)) return send(res, 404, { error: "Thread not found" });
    return send(res, 200, {
      thread_id: id,
      run_id: runs.get(id)[0].id,
      state: threads.get(id).state,
      answered: true,
      question: null,
      pending_question: null,
      last_question: null,
    });
  }
  match = path.match(/^\/deca\/v1\/threads\/([^/]+)$/);
  if (req.method === "GET" && match) {
    const id = decodeURIComponent(match[1]);
    const record = threads.get(id);
    if (!record) return send(res, 404, { error: "Thread not found" });
    return send(res, 200, {
      thread: { ...record },
      runs: runs.get(id),
      events: events.get(id),
      last_sequence: events.get(id).length,
      role: "owner",
      permissions: ["read", "prompt", "answer", "cancel"],
      pending_question: null,
      question: null,
      last_question: null,
      run_id: runs.get(id)[0].id,
    });
  }
  if (req.method === "GET" && path === "/deca/v1/teams") {
    return send(res, 200, { teams: [] });
  }
  if (req.method === "GET" && path === "/deca/v1/threads") {
    return send(res, 200, { threads: [...threads.values()] });
  }
  if (req.method === "GET" && path === "/deca/v1/runs") {
    return send(res, 200, { runs: [...runs.values()].flat() });
  }
  return send(res, 404, { error: "Not found" });
});

server.listen(PORT, "127.0.0.1", () => {
  console.log(`fake account API on http://127.0.0.1:${PORT}`);
});
