// Fills the Star search index (messages_fts) for a proof store, with the same
// rows the Star app writes when it indexes a message. The store maker writes
// sessions and messages only, so search would find nothing without this.
//
//   STAR_PROOF_ROOT=/tmp/star-proof node index-star-store.mjs
import { DatabaseSync } from "node:sqlite";
import { readdirSync, statSync } from "node:fs";
import path from "node:path";

const ROOT = process.env.STAR_PROOF_ROOT ?? "/tmp/star-proof";

function databases(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const full = path.join(dir, name);
    if (statSync(full).isDirectory()) databases(full, out);
    else if (name === "crush.db") out.push(full);
  }
  return out;
}

function segments(role, parts) {
  const out = [];
  for (const part of parts) {
    const data = part.data ?? {};
    switch (part.type) {
      case "text":
        if (data.text) out.push({ part: role === "user" ? "message" : "answer", text: data.text });
        break;
      case "reasoning":
        if (data.thinking) out.push({ part: "reasoning", text: data.thinking });
        break;
      case "tool_call":
        out.push({ part: "command", text: `${data.name ?? ""} ${data.input ?? ""}`.trim() });
        break;
      case "tool_result":
        if (data.content) out.push({ part: "output", text: data.content });
        break;
    }
  }
  return out;
}

for (const file of databases(ROOT)) {
  const db = new DatabaseSync(file);
  db.exec("DELETE FROM messages_fts");
  const insert = db.prepare(
    "INSERT INTO messages_fts (message_id, session_id, role, part, content) VALUES (?, ?, ?, ?, ?)",
  );
  let rows = 0;
  for (const msg of db.prepare("SELECT id, session_id, role, parts FROM messages").all()) {
    let parts = [];
    try {
      parts = JSON.parse(msg.parts ?? "[]");
    } catch {
      continue;
    }
    for (const seg of segments(msg.role, parts)) {
      if (!seg.text.trim()) continue;
      insert.run(msg.id, msg.session_id, msg.role, seg.part, seg.text);
      rows++;
    }
  }
  console.log(`${file}: ${rows} indexed rows`);
  db.close();
}
