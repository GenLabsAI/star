// Local stand-in for the GenlabsAPI account routes used by this check.
// It serves teams, threads (yours, shared, team, local-from-another-device),
// thread detail, unread and seen routes. Stub only; nothing here hits the network.
import { createServer } from "node:http";
const PORT = Number(process.env.FAKE_PORT || 4860);
const now = new Date().toISOString();
const ago = (m) => new Date(Date.now() - m * 60000).toISOString();
const threads = [
  { id: "thread-cloud-yours", title: "Cloud release notes", project_key: "github.com/genlabsai/star", source: "cloud", state: "done", role: "owner", visibility: "public", created_at: ago(90), updated_at: ago(10), last_event_at: ago(10), permissions: { can_prompt: true, can_answer: true, can_cancel: true, can_view: true } },
  { id: "thread-local-remote", title: "Local run on another device", project_key: "github.com/genlabsai/star", source: "local", state: "done", role: "owner", visibility: "public", created_at: ago(60), updated_at: ago(5), last_event_at: ago(5), permissions: { can_prompt: true, can_answer: true, can_cancel: true, can_view: true } },
  { id: "thread-shared", title: "Shared review notes", project_key: "github.com/local/review", source: "cloud", state: "active", role: "prompt", visibility: "public", created_at: ago(50), updated_at: ago(8), last_event_at: ago(8) },
  { id: "thread-team", title: "Team login fix", project_key: "github.com/acme/app", source: "cloud", state: "waiting", role: "member", visibility: "team-public", team_id: "team-1", team_name: "Acme", created_at: ago(40), updated_at: ago(2), last_event_at: ago(2) },
];
const teams = [{ id: "team-1", name: "Acme", owner_id: "owner-1", owner_email: "owner@local.test", member_count: 2, role: "member", created_at: ago(500) }];
const details = {
  "thread-cloud-yours": {
    thread: { ...threads[0], permissions: undefined },
    runs: [{ id: "run-cloud-1", thread_id: "thread-cloud-yours", machine: "deca cloud", model: "deca-2.6-mini", state: "done", started_at: ago(90), ended_at: ago(10), local: false }],
    events: [
      { id: 1, thread_id: "thread-cloud-yours", sequence: 1, kind: "message", created_at: ago(90), payload: { role: "user", parts: [{ type: "text", text: "Write the cloud release notes." }] } },
      { id: 2, thread_id: "thread-cloud-yours", sequence: 2, kind: "message", created_at: ago(10), payload: { role: "assistant", parts: [{ type: "text", text: "The cloud release notes are ready for review." }] } },
    ],
    last_sequence: 2, role: "owner", permissions: ["read", "prompt", "answer", "cancel"], pending_question: null, question: null, last_question: null, run_id: "run-cloud-1",
  },
  "thread-local-remote": {
    thread: { ...threads[1], permissions: undefined },
    runs: [{ id: "run-local-1", thread_id: "thread-local-remote", machine: "other-laptop", model: "deca-2.6-mini", state: "done", started_at: ago(60), ended_at: ago(5), local: true, device_id: "dev-other" }],
    events: [
      { id: 1, thread_id: "thread-local-remote", sequence: 1, kind: "message", created_at: ago(60), payload: { role: "user", parts: [{ type: "text", text: "Reply with READY and stop." }] } },
      { id: 2, thread_id: "thread-local-remote", sequence: 2, kind: "message", created_at: ago(5), payload: { role: "assistant", parts: [{ type: "text", text: "Local mock reply READY." }] } },
    ],
    last_sequence: 2, role: "owner", permissions: ["read", "prompt", "answer", "cancel"], pending_question: null, question: null, last_question: null, run_id: "run-local-1",
  },
  "thread-shared": {
    thread: { ...threads[2], permissions: undefined },
    runs: [{ id: "run-shared-1", thread_id: "thread-shared", machine: "deca cloud", model: "deca-2.6-mini", state: "running", started_at: ago(50), ended_at: "", local: false }],
    events: [{ id: 1, thread_id: "thread-shared", sequence: 1, kind: "message", created_at: ago(50), payload: { role: "user", parts: [{ type: "text", text: "Review the notes." }] } }],
    last_sequence: 1, role: "prompt", permissions: ["read", "prompt"], pending_question: null, question: null, last_question: null, run_id: "run-shared-1",
  },
  "thread-team": {
    thread: { ...threads[3], permissions: undefined },
    runs: [{ id: "run-team-1", thread_id: "thread-team", machine: "deca cloud", model: "deca-2.6-mini", state: "waiting", started_at: ago(40), ended_at: "", local: false }],
    events: [{ id: 1, thread_id: "thread-team", sequence: 1, kind: "message", created_at: ago(40), payload: { role: "user", parts: [{ type: "text", text: "Fix the login timeout." }] } }],
    last_sequence: 1, role: "member", permissions: ["read", "prompt"], pending_question: null, question: null, last_question: null, run_id: "run-team-1",
  },
};
function send(res, status, payload) { res.writeHead(status, { "Content-Type": "application/json" }); res.end(JSON.stringify(payload)); }
const server = createServer((req, res) => {
  const url = new URL(req.url || "/", `http://127.0.0.1:${PORT}`);
  const p = url.pathname;
  if (req.method === "GET" && p === "/deca/v1/teams") return send(res, 200, { teams });
  if (req.method === "GET" && p === "/deca/v1/threads") return send(res, 200, { threads });
  if (req.method === "GET" && p === "/deca/v1/threads/unread") return send(res, 200, { count: 2, threads: [{ thread_id: "thread-cloud-yours", last_activity_at: ago(10) }, { thread_id: "thread-team", last_activity_at: ago(2) }] });
  if (req.method === "POST" && /^\/deca\/v1\/threads\/[^/]+\/seen$/.test(p)) return send(res, 200, { ok: true });
  if (req.method === "GET" && p === "/deca/v1/teams/team-1/threads") return send(res, 200, { threads: [threads[3]] });
  if (req.method === "GET" && p === "/deca/v1/teams/team-1/projects") return send(res, 200, { projects: [{ team_id: "team-1", project_key: "github.com/acme/app", name: "acme/app" }] });
  if (req.method === "GET" && p === "/deca/v1/teams/team-1/members") return send(res, 200, { members: [{ email: "owner@local.test", role: "owner" }, { email: "member@local.test", role: "member" }] });
  const m = p.match(/^\/deca\/v1\/threads\/([^/]+)$/);
  if (req.method === "GET" && m) {
    const id = decodeURIComponent(m[1]);
    if (details[id]) return send(res, 200, details[id]);
    const t = threads.find((x) => x.id === id);
    if (t) return send(res, 200, { ...details["thread-cloud-yours"], thread: t });
    return send(res, 404, { error: "Thread not found" });
  }
  return send(res, 404, { error: "Not found" });
});
server.listen(PORT, "127.0.0.1", () => console.log(`fake account on ${PORT}`));
