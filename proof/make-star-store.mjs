import { mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";
import { DatabaseSync } from "node:sqlite";

const REPO = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..");
const MIGRATIONS = path.join(REPO, "internal/db/migrations");
const ROOT = process.env.STAR_PROOF_ROOT ?? "/tmp/star-proof";
const XDG = path.join(ROOT, "xdg");
const PROJECTS = path.join(ROOT, "projects");

rmSync(ROOT, { recursive: true, force: true });
mkdirSync(path.join(XDG, "crush"), { recursive: true });
mkdirSync(PROJECTS, { recursive: true });

function upStatements() {
  const files = readdirSync(MIGRATIONS).filter((name) => name.endsWith(".sql")).sort();
  return files
    .map((name) => {
      const sql = readFileSync(path.join(MIGRATIONS, name), "utf8");
      const up = sql.split(/-- \+goose Down/)[0] ?? sql;
      return up
        .split("\n")
        .filter((line) => !line.trimStart().startsWith("-- +goose"))
        .join("\n");
    })
    .join("\n");
}

const now = Math.floor(Date.now() / 1000);
const hour = 3600;
const day = 24 * hour;

const projects = [
  {
    name: "atlas",
    sessions: [
      {
        id: "sess_atlas_checkout",
        title: "Fix the flaky checkout test",
        created: now - 4 * day - 2 * hour,
        updated: now - 2 * hour,
        messages: [
          {
            role: "user",
            text: "The checkout test fails about one run in five. Can you find out why?",
            at: now - 4 * day - 2 * hour,
          },
          {
            role: "assistant",
            text: "The test waits for a fixed 200 ms timeout after clicking Pay. Under load the payment confirmation arrives later, so the assertion races the fetch. I replaced the timeout with a wait for the confirmation text.",
            at: now - 4 * day - hour,
          },
          {
            role: "user",
            text: "Good. Does it still pass when the network is slow?",
            at: now - 3 * hour,
          },
          {
            role: "assistant",
            text: "Yes. I ran it against the throttled network profile ten times and it passed every run. The change is only in checkout.test.ts.",
            at: now - 2 * hour,
          },
        ],
      },
      {
        id: "sess_atlas_health",
        title: "Add a health check endpoint",
        created: now - 3 * day,
        updated: now - 3 * day + 40 * 60,
        messages: [
          {
            role: "user",
            text: "Add a /health endpoint that reports the database connection.",
            at: now - 3 * day,
          },
          {
            role: "assistant",
            text: "Added GET /health. It returns 200 with { ok: true, database: \"up\" }, and 503 when the ping fails. There is a test for both paths.",
            at: now - 3 * day + 40 * 60,
          },
        ],
      },
    ],
  },
  {
    name: "reports",
    sessions: [
      {
        id: "sess_reports_metrics",
        title: "Summarize the weekly metrics",
        created: now - day - 3 * hour,
        updated: now - day,
        messages: [
          {
            role: "user",
            text: "Pull this week's signups and churn from the warehouse and give me the short version.",
            at: now - day - 3 * hour,
          },
          {
            role: "assistant",
            text: "Signups are up 8% week over week (412 vs 381). Churn is flat at 1.9%. The growth is mostly the docs campaign; organic is unchanged.",
            at: now - day,
          },
        ],
      },
    ],
  },
  {
    name: "legacy-app",
    sessions: [
      {
        id: "sess_legacy_importer",
        title: "Port the importer to the new API",
        created: now - 9 * day,
        updated: now - 5 * day,
        messages: [
          {
            role: "user",
            text: "The importer still calls the old batch endpoint. Move it to the new paginated API.",
            at: now - 9 * day,
          },
          {
            role: "assistant",
            text: "Moved importer.ts to the paginated endpoint. It now follows next_cursor until it is null, and keeps the dedupe on external_id.",
            at: now - 5 * day,
          },
        ],
      },
    ],
  },
];

const sql = upStatements();
const projectEntries = [];
for (const project of projects) {
  const folder = path.join(PROJECTS, project.name);
  const dataDir = path.join(folder, ".crush");
  mkdirSync(dataDir, { recursive: true });
  const db = new DatabaseSync(path.join(dataDir, "crush.db"));
  db.exec(sql);
  const insertSession = db.prepare(
    "INSERT INTO sessions (id, title, message_count, updated_at, created_at) VALUES (?, ?, ?, ?, ?)",
  );
  const insertMessage = db.prepare(
    "INSERT INTO messages (id, session_id, role, parts, model, provider, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
  );
  // Star's updated_at trigger stamps the current time on any session update,
  // and its message-count trigger updates the session on every insert. Park
  // the trigger until the fixture is written, then put it back exactly.
  const updatedAtTrigger = db
    .prepare("SELECT sql FROM sqlite_master WHERE type = 'trigger' AND name = 'update_sessions_updated_at'")
    .get().sql;
  db.exec("DROP TRIGGER update_sessions_updated_at");
  for (const session of project.sessions) {
    insertSession.run(
      session.id,
      session.title,
      session.messages.length,
      session.updated,
      session.created,
    );
    session.messages.forEach((message, index) => {
      insertMessage.run(
        `${session.id}_m${index}`,
        session.id,
        message.role,
        JSON.stringify([{ type: "text", data: { text: message.text } }]),
        "claude-sonnet-4-5",
        "anthropic",
        message.at,
        message.at,
      );
    });
  }
  db.exec(updatedAtTrigger);
  db.close();
  projectEntries.push({ path: folder, data_dir: dataDir, last_accessed: new Date().toISOString() });
  console.log("star project", folder);
}

writeFileSync(
  path.join(XDG, "crush", "projects.json"),
  `${JSON.stringify({ projects: projectEntries }, null, 2)}\n`,
);
console.log("projects.json", path.join(XDG, "crush", "projects.json"));
