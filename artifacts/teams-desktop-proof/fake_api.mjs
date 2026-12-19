import { createServer } from "node:http";
import { appendFileSync, writeFileSync } from "node:fs";

const PORT = Number(process.env.FAKE_PORT || 4777);
const LOG = new URL("./fake_api.log", import.meta.url).pathname;
writeFileSync(LOG, "");

const people = {
  "sid-owner": { email: "owner@acme.test", name: "Maya", role: "owner" },
  "sid-member": { email: "member@acme.test", name: "Sam", role: "member" },
  "sid-viewer": { email: "viewer@acme.test", name: "Lee", role: "viewer" },
  "sid-joiner": { email: "new@acme.test", name: "Noor", role: null },
};

const sessions = {
  owner: new Set(["team-1"]),
  member: new Set(["team-1"]),
  viewer: new Set(["team-1"]),
  joiner: new Set(),
};

const teams = {
  "team-1": { id: "team-1", name: "Acme", owner_id: "owner-1", owner_email: "owner@acme.test", member_count: 3, created_at: "2026-12-18T10:00:00Z" },
};

const projects = [
  { team_id: "team-1", project_key: "github.com/acme/app", name: "acme/app", created_at: "2026-12-18T10:05:00Z" },
  { team_id: "team-1", project_key: "github.com/acme/docs", name: "acme/docs", created_at: "2026-12-18T10:06:00Z" },
];

const threadState = {
  "thread-1": {
    id: "thread-1",
    project_key: "github.com/acme/app",
    source: "star",
    title: "Shared fix",
    state: "open",
    created_at: "2026-12-18T11:00:00Z",
    updated_at: "2026-12-18T15:10:00Z",
    last_event_at: "2026-12-18T15:10:00Z",
  },
  "thread-2": {
    id: "thread-2",
    project_key: "github.com/acme/docs",
    source: "star",
    title: "Release notes draft",
    state: "open",
    created_at: "2026-12-18T12:00:00Z",
    updated_at: "2026-12-18T14:00:00Z",
    last_event_at: "2026-12-18T14:00:00Z",
  },
};

const events = {
  "thread-1": [
    {
      id: 1,
      thread_id: "thread-1",
      sequence: 1,
      kind: "message",
      created_at: "2026-12-18T11:00:00Z",
      payload: {
        message_id: "m1",
        role: "user",
        parts: [{ type: "text", text: "The login page drops the session after one minute. Can we fix it?" }],
      },
    },
    {
      id: 2,
      thread_id: "thread-1",
      sequence: 2,
      kind: "message",
      created_at: "2026-12-18T11:00:30Z",
      payload: {
        message_id: "m2",
        role: "assistant",
        parts: [{ type: "text", text: "The session cookie has a one minute max-age. I will raise it to seven days and add a test." }],
      },
    },
  ],
  "thread-2": [
    {
      id: 1,
      thread_id: "thread-2",
      sequence: 1,
      kind: "message",
      created_at: "2026-12-18T12:00:00Z",
      payload: {
        message_id: "m1",
        role: "user",
        parts: [{ type: "text", text: "Draft the release notes for the teams work." }],
      },
    },
  ],
};

const runs = {
  "thread-1": [
    { id: "run-1", thread_id: "thread-1", machine: "maya-laptop", model: "star", state: "done", started_at: "2026-12-18T11:00:00Z", ended_at: "2026-12-18T11:00:30Z" },
  ],
  "thread-2": [],
};

let seqCounter = { "thread-1": 2, "thread-2": 1 };
let inviteCounter = 0;
const invites = new Map();
const acceptedInvites = new Set();

function send(res, status, payload) {
  res.writeHead(status, { "Content-Type": "application/json" });
  res.end(JSON.stringify(payload));
}

function sessionKey(req) {
  const cookie = req.headers.cookie || "";
  const match = cookie.match(/sessionid=([^;]+)/);
  if (match && people[match[1]]) return match[1].replace(/^sid-/, "");
  const auth = req.headers.authorization || "";
  if (auth === "Bearer fake-owner-key") return "owner";
  if (auth === "Bearer fake-member-key") return "member";
  if (auth === "Bearer fake-viewer-key") return "viewer";
  if (auth === "Bearer fake-joiner-key") return "joiner";
  return "";
}

function teamRole(who, teamId) {
  if (!who || !sessions[who]?.has(teamId)) return null;
  const person = people[`sid-${who}`];
  if (teamId === "team-1" && (who === "owner" || who === "member" || who === "viewer")) return person.role;
  return "member";
}

function readBody(req) {
  return new Promise((resolve) => {
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      try {
        resolve(body ? JSON.parse(body) : {});
      } catch {
        resolve({});
      }
    });
  });
}

const server = createServer(async (req, res) => {
  const url = new URL(req.url || "/", `http://127.0.0.1:${PORT}`);
  const path = url.pathname;
  const body = await readBody(req);
  const who = sessionKey(req);
  appendFileSync(LOG, `${new Date().toISOString()} ${req.method} ${path}${url.search} who=${who || "-"} body=${JSON.stringify(body)}\n`);

  if (!who) return send(res, 401, { error: "Sign in first." });

  if (req.method === "GET" && path === "/deca/v1/teams") {
    const list = [...sessions[who]].map((id) => ({
      ...teams[id],
      role: teamRole(who, id),
    }));
    return send(res, 200, { teams: list });
  }

  if (req.method === "POST" && path === "/deca/v1/teams") {
    const name = typeof body.name === "string" ? body.name.trim() : "";
    if (!name) return send(res, 400, { error: "A team needs a name." });
    const id = `team-${Object.keys(teams).length + 1}`;
    teams[id] = { id, name, owner_id: who, owner_email: people[`sid-${who}`].email, member_count: 1, created_at: new Date().toISOString() };
    sessions[who].add(id);
    return send(res, 201, { team: teams[id] });
  }

  let match = path.match(/^\/deca\/v1\/teams\/([^/]+)\/projects$/);
  if (req.method === "GET" && match) {
    const teamId = decodeURIComponent(match[1]);
    if (!teamRole(who, teamId)) return send(res, 403, { error: "Forbidden" });
    return send(res, 200, { projects: projects.filter((p) => p.team_id === teamId) });
  }

  match = path.match(/^\/deca\/v1\/teams\/([^/]+)\/threads$/);
  if (req.method === "GET" && match) {
    const teamId = decodeURIComponent(match[1]);
    const role = teamRole(who, teamId);
    if (!role) return send(res, 403, { error: "Forbidden" });
    const list = Object.values(threadState).map((t) => ({ ...t, team_id: teamId, team_name: teams[teamId].name, role }));
    return send(res, 200, { threads: list });
  }

  match = path.match(/^\/deca\/v1\/teams\/([^/]+)\/invites$/);
  if (req.method === "POST" && match) {
    const teamId = decodeURIComponent(match[1]);
    const role = teamRole(who, teamId);
    if (role !== "owner" && role !== "admin") return send(res, 403, { error: "Forbidden" });
    if (teamId !== "team-1") return send(res, 404, { error: "Team not found" });
    inviteCounter += 1;
    const token = `tok-acme-${inviteCounter}7f3a9c`;
    const invite = {
      id: `inv-${inviteCounter}`,
      team_id: teamId,
      role: body.role === "admin" ? "admin" : "member",
      token,
      accept_path: `/teams/invite/accept?token=${token}`,
      expires_at: "2026-12-26T02:00:00Z",
    };
    invites.set(token, invite);
    return send(res, 201, { invite });
  }

  match = path.match(/^\/deca\/v1\/teams\/invites\/([^/]+)\/accept$/);
  if (req.method === "POST" && match) {
    const token = decodeURIComponent(match[1]);
    const invite = invites.get(token);
    if (!invite) return send(res, 404, { error: "Invite link is not valid or has expired." });
    if (acceptedInvites.has(token) && !sessions[who].has(invite.team_id)) {
      return send(res, 409, { error: "This invite link was already used." });
    }
    if (!sessions[who].has(invite.team_id)) {
      sessions[who].add(invite.team_id);
      acceptedInvites.add(token);
      teams[invite.team_id].member_count += 1;
      return send(res, 200, { team: { ...teams[invite.team_id], role: invite.role }, role: invite.role });
    }
    const current = teamRole(who, invite.team_id);
    return send(res, 200, { team: { ...teams[invite.team_id], role: current }, role: current });
  }

  match = path.match(/^\/deca\/v1\/threads\/([^/]+)$/);
  if (req.method === "GET" && match) {
    const threadId = decodeURIComponent(match[1]);
    const thread = threadState[threadId];
    if (!thread) return send(res, 404, { error: "Thread not found" });
    if (!sessions[who].has("team-1")) return send(res, 403, { error: "Forbidden" });
    const role = who === "viewer" ? "viewer" : teamRole(who, "team-1");
    const permissions = role === "viewer" ? ["read"] : ["read", "prompt", "answer", "cancel"];
    return send(res, 200, {
      thread: { ...thread, team_id: "team-1", team_name: "Acme", role, permissions },
      runs: runs[threadId] || [],
      events: events[threadId] || [],
      last_sequence: seqCounter[threadId] || 0,
      role,
      permissions,
      team_id: "team-1",
      team_name: "Acme",
    });
  }

  match = path.match(/^\/deca\/v1\/threads\/([^/]+)\/events$/);
  if (req.method === "POST" && match) {
    const threadId = decodeURIComponent(match[1]);
    if (!threadState[threadId]) return send(res, 404, { error: "Thread not found" });
    if (!sessions[who].has("team-1")) return send(res, 403, { error: "Forbidden" });
    const role = teamRole(who, "team-1");
    if (role === "viewer") return send(res, 403, { error: "Forbidden" });
    const incoming = Array.isArray(body.events) ? body.events : [];
    const current = seqCounter[threadId] || 0;
    const last = incoming.length ? incoming[incoming.length - 1].sequence : 0;
    if (typeof last === "number" && last <= current) {
      return send(res, 409, { error: "stale_sequence", last_sequence: current });
    }
    for (const event of incoming) {
      seqCounter[threadId] = Math.max(seqCounter[threadId] || 0, event.sequence);
      const text = event.payload?.parts?.[0]?.text || "";
      events[threadId].push({
        id: events[threadId].length + 1,
        thread_id: threadId,
        sequence: event.sequence,
        kind: event.kind,
        created_at: event.payload?.created_at || new Date().toISOString(),
        payload: {
          ...event.payload,
        },
      });
      events[threadId].push({
        id: events[threadId].length + 1,
        thread_id: threadId,
        sequence: event.sequence + 0.5,
        kind: "message",
        created_at: new Date().toISOString(),
        payload: {
          message_id: `reply-${event.sequence}`,
          role: "assistant",
          parts: [{ type: "text", text: `Got it. I will take a look at: ${text}` }],
        },
      });
      seqCounter[threadId] = event.sequence + 1;
    }
    threadState[threadId].updated_at = new Date().toISOString();
    threadState[threadId].last_event_at = threadState[threadId].updated_at;
    return send(res, 200, { appended: incoming.length, last_sequence: seqCounter[threadId] });
  }

  return send(res, 404, { error: "Not found" });
});

server.listen(PORT, "127.0.0.1", () => {
  console.log(`fake api on http://127.0.0.1:${PORT}`);
});
