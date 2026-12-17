# Stage 4: past Star conversations in Star Desktop

Star Desktop used to open empty. Now, on open, it imports the conversations the
Star CLI already saved on this machine and lists them in History as past
conversations. Star's own files are only ever read.

Patch: `patches/0008-import-past-star-conversations.patch` (applies after
`0001`-`0007`).

## What Star stores, and where

Star keeps one SQLite database per project:

```
<data dir>/crush.db
```

The data directory is `.crush` inside the project, or whatever
`CRUSH_DATA_DIR` / `config.json` `data_directory` says
(`internal/config/load.go`, `defaultDataDirectory`). The list of projects is
`projects.json`, next to the global `crush.json`:

- `$CRUSH_GLOBAL_DATA/projects.json`
- `$XDG_DATA_HOME/crush/projects.json`
- `~/.local/share/crush/projects.json` (Linux and macOS)
- `%LOCALAPPDATA%\crush\projects.json` (Windows)

Each entry is `{ "path": "<project folder>", "data_dir": "<dir>", "last_accessed": "..." }`
(`internal/projects/projects.go`). The database is `<data_dir>/crush.db`.

Tables used (`internal/db/migrations/20250424200609_initial.sql` and later
migrations):

- `sessions(id, title, created_at, updated_at, ...)` — `created_at` and
  `updated_at` are Unix seconds.
- `messages(id, session_id, role, parts, model, provider, is_summary_message, created_at, ...)`
  — `parts` is a JSON array of `{ "type": "text", "data": { "text": "..." } }`.

The importer reads the title, the project folder, the last-used time
(`sessions.updated_at`), the model and the transcript text. If `title` is
empty it uses the first user message, cut to 80 characters.

## The import

`packages/server/src/server/star-import/star-store.ts` finds the databases and
reads them with `node:sqlite` opened **read-only**. Missing files, a database
without the Star tables, or unreadable JSON is reported as `missing` or
`unsupported`; it never throws. Nothing in Star's store is written, moved or
deleted.

`packages/server/src/server/star-import/star-import.ts` runs once per daemon
start, after the workspace registries are ready (`bootstrap.ts`):

1. Read every Star conversation. A conversation's identity is
   `<database path>::<session id>`.
2. Map it to a Paseo agent id derived from a SHA-256 of that identity, so the
   same conversation always gets the same UUID.
3. Write a normal Paseo agent record (`agents/<project>/<uuid>.json`) with:
   - `provider: "star"`, the Star title, `cwd` = the project folder, Star's
     created/updated times;
   - labels `star.past=true`, `star.session-id`, `star.folder`,
     `star.updated-at` (Star's last-used time), and `star.folder-missing=true`
     when the folder is gone;
   - `archivedAt` set to the import time — archived threads are read-only in
     the app: the composer refuses input;
   - `persistence: null` — there is no live provider session to resume.
4. Import the transcript into Paseo's own timeline store as `user_message` and
   `assistant_message` items, with Star's timestamps.
5. Create Paseo project/workspace records for a folder that has no workspace
   yet, so the thread has a place in History. A folder that no longer exists
   still gets a `directory` workspace, with the missing flag set.
6. Record the imported keys in `$PASEO_HOME/star-import.json`:

```json
{
  "version": 1,
  "lastRunAt": "2026-12-09T02:20:23.000Z",
  "imported": {
    "/tmp/star-proof/projects/atlas/.crush/crush.db::sess_atlas_checkout": {
      "agentId": "e6ba3c1d-26cb-4eca-8066-35cc87492a3c",
      "starUpdatedAt": "2026-12-09T02:20:23.000Z"
    }
  }
}
```

A second run imports nothing, because every key is present and every agent id
is stable. A conversation created in Star after the first run has a new key and
is imported on the next open. An unknown marker version is left alone, so a
future format never duplicates threads.

Folder that disappeared: on each run, imported conversations that are no longer
in a readable database are checked on disk; a missing folder sets
`star.folder-missing=true` on the existing record. The thread stays in History
with a "Folder missing" badge, and opening it shows the transcript plus
"Project folder is missing: <path>". No crash.

## In the app

- History lists the thread with Star's title, the project folder, Star's
  last-used time (read from `star.updated-at`; Paseo stamps the import time on
  the record) and a **Past Star conversation** badge.
- The archived callout is replaced for these threads: "Past Star conversation.
  This transcript is read-only." plus the project folder (or that it is
  missing). There is no Unarchive button, because there is no Paseo session to
  resume.
- The timeline renders the imported transcript, read-only.

## Proof

Made from the daemon's web UI with a fresh `PASEO_HOME` and a Star store built
by `proof/make-star-store.mjs` from Star's own migration SQL: three projects
(`atlas`, `reports`, `legacy-app`), four sessions, eleven messages, real
titles, distinct last-used times.

| Frame | What it shows |
| --- | --- |
| `proof/07-past-conversations-list.png` | History after the first import: four past Star conversations with their real titles, project folders and last-used times |
| `proof/08-past-conversation-open.png` | "Fix the flaky checkout test" open: transcript, read-only callout, project folder |
| `proof/09-second-import-no-duplicates.png` | After a second daemon start: still four rows (`imported: 0`), no duplicates |
| `proof/10-folder-missing-list.png` | History after `legacy-app` was deleted: the thread stays, with a Folder missing badge |
| `proof/11-folder-missing-open.png` | The same thread open: transcript visible, "Project folder is missing: /tmp/star-proof/projects/legacy-app", no crash |

Daemon log from the second start:

```
"module":"star-import","state":"ok","stores":3,"imported":0,"updated":0,"present":4
```

After deleting the folder:

```
"module":"star-import","state":"ok","stores":2,"imported":0,"updated":1,"present":3
```

## Checks

- `npx vitest run packages/server/src/server/star-import/star-import.test.ts`
  — 7 tests: reading title/folder/time/transcript, first-message titles, missing
  store and old schema, one-time import, later conversations, missing folder,
  read-only labels and archive.
- `npx tsgo --noEmit` in `packages/app`.
- `npm run build:server` and `npm run build:daemon-web-ui` at the repo root.
- `git apply --check --reverse patches/0008-import-past-star-conversations.patch`
  against the stage 1-7 tree.

## Not done, on purpose

- The frames are the daemon web UI in a browser, not the packaged Electron
  window: this machine has no display server for a real desktop window.
- Only text parts of a Star message are imported. Tool calls, reasoning blocks
  and images from Star's parts array are not shown.
- A past thread cannot be resumed or unarchived from the app; it is a record of
  what Star did, not a Paseo session. Its provider row is `star`, so it has no
  live model to continue.
- An imported thread's Paseo `lastActivityAt` is the import time (the agent
  store rewrites it); the UI uses Star's `star.updated-at` label for the shown
  time.
- The new strings are English in every locale file, as stage 3 did.
