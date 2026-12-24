// Local stand-in for the GenlabsAPI account routes the daemon reads.
// No live account: the daemon gets DECA_AGENT_API_BASE_URL=this server and
// DECA_SESSION_ID=sid-owner. FAKE_MODE=nonteam hides team data; FAKE_MODE=team
// adds team Acme and one team thread.
import { createServer } from "node:http";
import { appendFileSync } from "node:fs";

const PORT = Number(process.env.FAKE_PORT || 4777);
const MODE = process.env.FAKE_MODE || "team";
const LOG = process.env.FAKE_LOG || "";
const team = MODE === "team";
const send = (res, status, payload) => {
  res.writeHead(status, { "Content-Type": "application/json" });
  res.end(JSON.stringify(payload));
};

const threads = [
  {
    id: "thread-yours",
    project_key: "github.com/local/notes",
    source: "star",
    title: "Fix build",
    state: "active",
    role: "owner",
    created_at: "2026-12-22T10:00:00Z",
    updated_at: "2026-12-22T11:00:00Z",
    last_event_at: "2026-12-22T11:00:00Z",
    team_id: null,
    team_name: null,
  },
  {
    id: "thread-shared",
    project_key: "github.com/local/review",
    source: "star",
    title: "Review notes",
    state: "done",
    role: "prompt",
    created_at: "2026-12-22T09:00:00Z",
    updated_at: "2026-12-22T09:30:00Z",
    last_event_at: "2026-12-22T09:30:00Z",
    team_id: null,
    team_name: null,
  },
];
if (team) {
  threads.push({
    id: "thread-team",
    project_key: "github.com/acme/app",
    source: "star",
    title: "Ship login fix",
    state: "waiting",
    role: "member",
    visibility: "team-public",
    created_at: "2026-12-22T08:00:00Z",
    updated_at: "2026-12-22T12:00:00Z",
    last_event_at: "2026-12-22T12:00:00Z",
  });
}

const server = createServer((req, res) => {
  const url = new URL(req.url || "/", `http://127.0.0.1:${PORT}`);
  const path = url.pathname;
  if (LOG) appendFileSync(LOG, `${req.method} ${path}${url.search}\n`);
  if (path === "/deca/v1/teams") {
    return send(res, 200, {
      teams: team
        ? [{ id: "team-1", name: "Acme", owner_id: "owner-1", owner_email: "owner@local.test", member_count: 2, role: "member", created_at: "2026-12-18T10:00:00Z" }]
        : [],
    });
  }
  if (path === "/deca/v1/threads") {
    return send(res, 200, { threads });
  }
  if (path === "/deca/v1/teams/team-1/threads") {
    if (!team) return send(res, 403, { error: "Forbidden" });
    return send(res, 200, {
      threads: [{ id: "thread-team", project_key: "github.com/acme/app", title: "Ship login fix", visibility: "team-public", team_id: "team-1", team_name: "Acme", role: "member", state: "waiting" }],
    });
  }
  if (path === "/deca/v1/teams/team-1/projects") {
    if (!team) return send(res, 403, { error: "Forbidden" });
    return send(res, 200, { projects: [{ team_id: "team-1", project_key: "github.com/acme/app", name: "acme/app" }] });
  }
  if (path === "/deca/v1/teams/team-1/members") {
    if (!team) return send(res, 403, { error: "Forbidden" });
    return send(res, 200, { members: [{ email: "owner@local.test", role: "owner" }, { email: "member@local.test", role: "member" }] });
  }
  if (path === "/deca/v1/threads/thread-yours" || path === "/deca/v1/threads/thread-shared" || path === "/deca/v1/threads/thread-team") {
    const id = path.split("/").pop();
    const t = threads.find((x) => x.id === id);
    if (!t) return send(res, 404, { error: "Thread not found" });
    return send(res, 200, { thread: { ...t, role: t.role === "owner" ? "owner" : t.role, permissions: ["read", "prompt"] }, runs: [], events: [], last_sequence: 0 });
  }
  return send(res, 404, { error: "Not found" });
});
server.listen(PORT, "127.0.0.1", () => console.log(`fake api on ${PORT} mode=${MODE}`));
