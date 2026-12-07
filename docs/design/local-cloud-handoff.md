# Local ↔ Cloud Handoff

**Status:** design for review. No feature code. Nothing in `internal/cloud/`
is edited by this document; the interface changes it asks for are listed in
[§12](#12-interfaces-this-designs-against-and-what-it-asks-of-featcloud-previews).

**Goal (ccocks):** the agent moves from running on the laptop to running in
the cloud and back, seamlessly. Same session, same conversation, same context,
same working repository, in either direction, without a new chat and without
re-explaining the task.

This document is deliberately specific about where Star already is, because
"seamless handoff" is mostly a statement about *what is authoritative*. Today
the answer differs per layer (transcript vs. model context vs. filesystem vs.
processes), and that mismatch is what breaks the illusion.

---

## 1. The recommendation in one page

Treat a session as **three layers with three different transport rules**, and
never pretend they are one thing:

| Layer | What it is | Rule |
| --- | --- | --- |
| **Transcript** | messages, tool calls/results, plan/todos, title, usage | Authoritative in SQLite, portable, moved verbatim |
| **Context** | the message list the model actually sees | Derived from the transcript, **rehydrated** on the far side, never trusted from the far side's memory |
| **Environment** | working tree, processes, ports, LSP, MCP, shell jobs, credentials | Machine-bound, **recreated** on the far side, never moved |

A handoff is then a precise operation:

> **Export** the transcript snapshot + the working-tree delta (tracked patch and
> untracked files, not gitignored build output) → **import** it on the
> destination → **rehydrate context** from the transcript → **rebuild the
> environment** from the project's setup/resume hooks → record where the
> session now runs.

Three decisions carry the rest of the design:

1. **The working tree moves as a bundle, not as a git branch.** A tracked
   `--binary` patch plus a tar of untracked non-ignored files, addressed by a
   manifest of hashes, over the relay Star already has. A scratch branch stays
   available as an explicit fallback, never the default.
2. **Turns do not migrate.** A turn is owned by the machine that started it.
   The other side can *watch* it; taking over requires the turn to end (or the
   user to stop it). Replaying half-applied tool effects on a different
   machine is not a seamless feature, it is silent double-execution.
3. **The current machine owns the transcript; the far side gets a replica.**
   No distributed writes to one session, no shared database. The replica plus
   an append-only tail is enough to continue, and it keeps the data-dir lock
   meaningful.

The worst acceptable outcome of a handoff is: **the environment is rebuilt
(slow) and the far side's changes land in a side worktree you have to look at.**
The unacceptable outcomes are losing uncommitted work and silently
overwriting one side with the other. The design is shaped around those two
invariants.

---

## 2. What exists today (honest inventory)

Everything below is in the repo at the time of writing.

### 2.1 Cloud turns are chat-affine, and the transcript is local

`cloud.RunCloudSession`
(`internal/cloud/runner.go`) takes `starSessionID`, stores the user message in
the **local** message store, then calls
`CreateACPSession(ctx, starSessionID)` (`internal/cloud/client.go`), which sends
the Star session id as `chat_session_id`. That id is also the runner's
`resume_key` in the `acp_init` frame. Every assistant text chunk, tool call and
tool result comes back over the relay and is written into the same local
SQLite store the TUI renders.

So: **conversation identity already survives a cloud turn**, and a cloud turn
produces a transcript indistinguishable from a local one. This is real, shipped,
and the foundation to build on.

### 2.2 What the cloud turn actually receives

From `RunOptions` (`runner.go`) and `AgentRunCloud`
(`internal/workspace/app_workspace_cloud.go`):

- model id, base URL and API key (from the selected session model, else `DECA_*`);
- a GitHub token (env `DECA_GIT_TOKEN`, else discovered from local git/credential helpers);
- a **repo brief**: URL, branch, commit, and a `Dirty` flag (`internal/cloud/repo.go`);
- MCP servers, with `$VAR` templates already resolved locally (`internal/cloud/mcp.go`);
- `.agents/setup` / `.agents/resume` hooks and a setup hash (or a generated
  clone-and-install bootstrap, `internal/cloud/bootstrap.go`);
- the prompt and its attachments (`internal/cloud/attachments.go`).

It does **not** receive: the local transcript, the session's todos/plan,
uncommitted or untracked files, local MCP *process* state, permission state, or
any shell/LSP state.

### 2.3 The dirty tree is knowingly dropped

`RepoBrief` says so to the model verbatim:

> "The user has uncommitted local changes that were not transferred here. Work
> from the committed state and do not assume those edits exist."

That sentence is the current handoff policy. It is honest but it is not
seamless: a session in the middle of a refactor cannot be handed over.

### 2.4 The model's context on the cloud side is not Star's

Each cloud turn opens a fresh relay, sends `acp_init` with `resume_key`, then
`initialize`, then `session/new`, then `session/prompt` with **only the current
prompt plus the repo brief**. Star never sends prior messages. Whatever
continuity the cloud agent has across turns comes from the harness's own stash
keyed by `resume_key` — outside this repo, unverified here, and blind to any
turn you ran locally in between.

That is the single largest "seam" gap: **two half-contexts, one transcript.**
Run three turns locally, then one in the cloud, and the cloud agent will not
have seen the three.

### 2.5 Cloud mode is UI memory

`cloudSessions map[string]bool` lives on the `UI` struct
(`internal/ui/model/ui.go`, `internal/ui/model/cloud.go`), initialized empty at
startup. Restart Star and a "cloud session" silently runs locally next turn.
There is no persisted "where does this session run".

### 2.6 Mid-turn reattachment exists, but only within one process

`relayTurn` keeps `lastSeq`/`epoch` in a goroutine. On a socket drop it
reconnects and sends `{"type":"acp_resume","since":lastSeq}`; the bridge replays
buffered frames, and a gap is recorded in the transcript
(`noteGap`). Cancel sends `session/cancel` + `acp_pause` so the orb winds down
instead of burning time (`internal/cloud/stream.go`).

This is a **broadcast reattachment for the same viewer process**. There is no
"attach to session X's live turn" from a different process or machine: the relay
URL, `lastSeq` and `epoch` are not persisted anywhere.

### 2.7 The other axis: `star server` + remote client

`ClientWorkspace` (`internal/workspace/client_workspace.go`) drives a workspace
over HTTP/SSE with reconnect, per-client presence, permission/question routing,
and pairing tokens/scopes (`internal/server/pairing.go`, `star pair`). The
session DB lives **with the server**.

This is "view and drive a session from another device" — useful, shipped, and
part of the answer — but it is not migration: the session never moves, and the
client must be a client. Note also `internal/backend/backend.go` opens the data
dir with `db.WithDataDirLock(true)`, so a project data dir has exactly one
owning process. That fact kills every shared-volume design (§9.1).

### 2.8 Wakeups already cross the boundary

`schedule_wakeup` with `cloud: true` routes a fired schedule through
`AgentRunCloud` (`internal/workspace/app_workspace_wakeup.go`). A wakeup is
already a "run this turn on the other machine" primitive — same limitations as
a manual cloud turn.

### 2.9 Two small lies in the current seam (fix in Slice 1)

- `noteRepoReady` tells the user to use "the Push Cloud Work command (`/push`)",
  but the composer only intercepts `/cloud push`; the palette entry
  (`ActionPushCloudWork`) works, and there is no `/push` handler to match the
  instruction the transcript gives.
- The cloud badge is per-process and resets on restart (§2.5).

---

## 3. Session state: portable vs. machine-bound

This table is the normative answer to "what defines a session". It is also the
checklist a handoff executes.

### 3.1 Portable — moved verbatim

| State | Where it lives | Notes |
| --- | --- | --- |
| Session row: id (UUID), title, parent, timestamps, tokens, cost, `summary_message_id` | `crush.db` `sessions` | `internal/session/session.go` |
| Todos / plan | `sessions.todos` (JSON) | already in the session row |
| Messages: role, parts (text, reasoning, tool call, tool result, binary content, finish) | `crush.db` `messages` | `internal/message`, `internal/db/sql` |
| Compaction summary pointer | `sessions.summary_message_id` | must move with the messages |
| Channel (where the turn arrived) | `sessions.channel` | moves, but is informational |
| Attachment bytes carried in message parts | `messages.parts` (base64) | large; see §6.6 |
| Selected model intent | config `models` + session model map | portable as *intent*; the far side may not have the provider |

### 3.2 Derived — not moved, rebuilt

| State | How it is rebuilt |
| --- | --- |
| The model's message list | `ListFromSummary(ctx, sessionID, summaryID)` (`internal/agent/agent.go:2061`) — this is already how a local step builds context, so the far side can do the same from the replica |
| System prompt, tool list, skills | from config + repo + skills discovery; must match closely enough, not byte-identically |
| LSP, MCP clients, file tracker warm state | start fresh |

### 3.3 Machine-bound — never moved, explicitly recreated or refused

| State | Why it cannot travel | What the handoff does |
| --- | --- | --- |
| Working tree: modified, staged, untracked, ignored-but-needed files | filesystem bytes; the *only* thing that must be moved deliberately | **bundle** (§5) |
| `.crush/` (this DB, worktrees, images, logs, lock) | machine identity and single-writer lock | never moved; destination has its own |
| Session git worktree (`.crush/worktrees/<sessionID>`) | absolute path, attached to a local repo | recreate at the same session-keyed path |
| Shell background jobs, PTYs, `internal/shell` handles | process handles | not moved; transcript records what was running |
| Listening ports, children (`internal/ports`) | kernel state | not moved; recreated by the resume hook |
| Cloud runner identity: `cloudSessionID`, `relayURL`, `lastSeq`, `epoch` | in-memory goroutine state | new runner on the far side; transcript is the record |
| Permission mode, skip-requests, session always-allow set | in-memory (`internal/permission`) | **reset to normal** on arrival (§8.3) |
| Credentials: model keys, `deca-session.json`, git tokens, MCP secrets | per-machine authority | re-supplied by the destination's own environment |
| Host context (open files in the editor) | host app | not moved |

The asymmetry is the point: **the transcript is data, the environment is a
fact about a machine.** Treating the working tree as data (a bundle) and
everything else about the environment as a fact (rebuild it) is what makes the
transition predictable.

---

## 4. The handoff operation

### 4.1 State machine

```
              ┌──────────── need context rehydration ────────────┐
              │                                                  ▼
 local ──export──► staging ──apply──► rebuilding ──ready──► cloud
   ▲                  │                  │                    │
   │                  └── failure ───────┴─── failure ─────────┘
   │                       (tree untouched,   (session marked
   │                        side worktree)     interrupted)
   └──────────────── import ◄── ready ──────────────────────────┘
```

States are recorded per session (`session_runtime`), so a crash mid-handoff
leaves a resumable, explainable state rather than an orphan.

### 4.2 Session runtime record

New table (migration under `internal/db/migrations`, new package
`internal/sessionruntime` to keep product-ring code out of `internal/cloud`):

```sql
CREATE TABLE session_runtime (
  session_id       TEXT PRIMARY KEY,
  where_           TEXT NOT NULL DEFAULT 'local',  -- local | cloud | peer:<id>
  cloud_session_id TEXT NOT NULL DEFAULT '',
  handoff_id       TEXT NOT NULL DEFAULT '',
  state            TEXT NOT NULL DEFAULT 'idle',   -- idle|exporting|rebuilding|moving|interrupted
  origin           TEXT NOT NULL DEFAULT '',       -- machine label
  updated_at       INTEGER NOT NULL DEFAULT 0
);
```

Why a table and not a column on `sessions`: the row is written on every turn
start and on handoff progress, and it must not bump `sessions.updated_at`
(which the sidebar sorts by). It also keeps `feat/cloud-previews` free to
change cloud session handling without a merge fight over `sessions`.

### 4.3 Handoff identity

`handoff_id` = SHA-256 over the manifest (base commit + sorted file hashes +
session id). It is the anchor for the return trip: "what changed on the far
side since this handoff" is `diff(base + handoff_id, far-side tree)`. Without
it, the return trip cannot distinguish the far side's new work from the local
side's new work.

---

## 5. Moving the working tree

### 5.1 Bundle format

One directory, four files, no credentials:

```
handoff-<handoff_id>/
  manifest.json     schema version, session id, repo URL, base commit, branch,
                    handoff id, file list with mode + size + sha256,
                    counts/sizes of excluded (ignored) paths, env fingerprint
  tracked.patch     git diff --binary HEAD (index + worktree, staged included)
  untracked.tar     untracked, non-ignored files only; stored verbatim
                    (mode bits, symlinks); no .git, no .crush
  notes.json        env fingerprint for rebuild hints: language toolchain
                    versions, lockfile hashes, detected stack names
```

- Base commit: `git rev-parse HEAD` at export. The destination clones `Repo.URL`
  and checks out that commit if it does not already have it — the repo brief
  already carries URL/branch/commit, so this is a small extension, not a new
  discovery path.
- Tracked patch: reuse `changes.Diff(dir)` (`internal/changes/changes.go`), which
  already produces `git diff HEAD --binary` including staged changes, with a
  fallback for an unborn HEAD.
- Untracked: `changes.Collect(dir)` already enumerates every changed path
  including `??` entries, with `Options.Ignore` to exclude paths. The tar is
  built from exactly that list, minus anything `git check-ignore` matches.
- Excluded, always: `.git/`, `.crush/`, anything gitignored. Those are either
  machine identity or rebuildable artifacts, and both sides must agree on that
  or a handoff starts copying `node_modules`.

### 5.2 Size policy

| Bundle size | Behavior |
| --- | --- |
| ≤ 25 MiB (default cap) | send inline over the relay/API in one frame |
| 25–200 MiB | require explicit confirmation listing the largest files; send chunked |
| > 200 MiB | refuse; offer "commit and push a branch" or "exclude these paths" |

The cap exists because the current prompt path is a single websocket frame
(`attachments.go` budgets 2 MiB/file, 2.5 MiB/message). A tree bundle is a
different frame and can afford more, but not unbounded: a 1 GiB dataset moved
"smoothly" is still a 1 GiB transfer the user did not ask for.

### 5.3 Applying on the destination

1. Verify the repo exists and the base commit is reachable (clone/fetch).
2. Create the session worktree at the session-keyed path
   (`.crush/worktrees/<sessionID>` locally; the runner's workspace dir in the
   cloud), checked out at the base commit.
3. `git apply --3way --binary tracked.patch`. A conflict aborts the import
   before any file is written over an existing path.
4. Extract `untracked.tar` with path traversal and symlink escape rejected.
5. Verify every file hash against the manifest. Mismatch = abort.
6. Run `.agents/setup` (fresh) or `.agents/resume` (warm) — the existing hooks,
   unchanged.
7. Write `session_runtime` = `where_`, `handoff_id`, `state='idle'`.

### 5.4 The return trip

1. On the far side, compute the equivalent bundle against `base + handoff_id`.
2. On the origin machine:
   - if the local tree still has **no changes since the handoff** (same base,
     clean relative to the exported manifest), apply directly;
   - otherwise **apply into a side worktree** `<repo>/.crush/handoffs/<session>/<id>`
     and show the user a diff. Never overwrite, never auto-merge, never stash
     their work without saying so.
3. Either way the transcript is appended with a one-line, attributable note:
   "Picked up work from the cloud machine (handoff `abcd1234`)."

The "clean since handoff" check is a manifest comparison, not `git status`:
untracked files the user created locally after the handoff are still a
divergence even if the tree "looks clean".

---

## 6. Mid-turn

### 6.1 Decision

**A turn runs to completion on the machine that started it.** Handoff during a
turn is offered in exactly two ways:

- **Wait** (default): the TUI shows the origin and offers "hand off when this
  turn ends". The handoff is queued and executes at the terminal `RunComplete`.
- **Take over**: the user stops the turn (`esc`, already wired through
  `AgentCancel`, and `pauseRemote` for cloud), the transcript settles
  (`ListSettledMessages` already repairs dead tool calls), then the handoff runs.

Everything else is refused, in the UI and in the agent tool. Reasons, plainly:

- Tool calls are side effects *on a machine*. A partially applied `git push`,
  `npm install`, or file edit cannot be replayed on another machine without
  either duplicating it or reasoning about its effects.
- The model's next step is chosen from the tool result, which is a fact on one
  machine. Moving that step means moving the result and trusting it.
- The existing relay already has the right primitive for the *user's* need
  (watching), and none of the primitives for the wrong one (moving execution).

### 6.2 The user's actual need is "watch it from the other side"

A durable turn journal gives that without moving execution:

```sql
CREATE TABLE turn_journal (
  turn_id     TEXT PRIMARY KEY,
  session_id  TEXT NOT NULL,
  origin      TEXT NOT NULL,          -- machine label + where_
  state       TEXT NOT NULL,          -- running|settling|done|interrupted
  last_seq    INTEGER NOT NULL,
  epoch       TEXT NOT NULL,
  started_at  INTEGER NOT NULL,
  ended_at    INTEGER NOT NULL DEFAULT 0
);
```

On the origin, every applied relay frame advances `last_seq`; the writer is the
same place that already calls `process()` in `relayTurn`, so this is a
persistence change, not a protocol change. The ORIGIN exposes "attach" through
its `star server`; the far side's TUI opens a read-only viewer stream and
replays from `last_seq`. That reuse is deliberate: `star server` already has
SSE, pairing auth, scopes and reconnect semantics.

Consequence: **"I started a turn on my laptop and closed it"** becomes "the turn
is marked `interrupted` with `last_seq`, the far side can see where it stopped,
and the next prompt continues from the transcript". It does not become "the
turn silently continued somewhere else".

### 6.3 Origin death

If the origin dies mid-turn: on the far side the journal shows `running` with a
stale heartbeat. The destination's TUI marks the turn `interrupted`, appends a
note, and offers "continue from here" — which is a *new turn* on the
destination, after a handoff, with rehydrated context. That is honest: the
model re-reads the tool result it never got and re-plans.

---

## 7. What the user sees and presses

### 7.1 Persistent "where it runs" (Slice 1)

The status bar already has a cloud badge (`status.SetCloudMode`). Replace
boolean with location:

```
  ⠈ Star   main   ~/star        │ session 3f2a…   │ ☁ cloud · 12s   │ 18% ctx
  ⠈ Star   main   ~/star        │ session 3f2a…   │ ⌂ local          │ 18% ctx
  ⠈ Star   main   ~/star        │ session 3f2a…   │ ⇄ cloud→laptop   │ 18% ctx
  ⠈ Star   main   ~/star        │ session 3f2a…   │ ☁ reconnecting   │ 18% ctx
```

The location is read from `session_runtime`, so it survives restart. This alone
removes the biggest "it lied to me" moment in today's `/cloud`.

### 7.2 Handoff dialog

Palette entry **Move Session…** (and the existing `ActionPushCloudWork`
neighbor). A modal in `internal/ui/dialog/handoff.go`:

```
┌ Move session 3f2a… ─────────────────────────────────────────┐
│  Destination   ● Cloud (orb)      ○ This laptop             │
│                                                             │
│  Carries      ☑ Transcript (47 messages, 1.2 MB)            │
│               ☑ Uncommitted changes  12 files, 84 KB        │
│               ☑ Untracked            3 files, 6 KB          │
│               ☐ Attachments > 256 KB (2 images stay here)   │
│                                                             │
│  Rebuilds     environment, LSP, MCP, shell, ports           │
│  Does not     move: credentials, permissions, running jobs  │
│                                                             │
│  [ move ]   [ cancel ]                                      │
└─────────────────────────────────────────────────────────────┘
```

During the move, one line replaces the composer:

```
  exporting tree…  12 files 84 KB  ·  cloning GenLabsAI/star  ·  rebuilding env
```

On success, a transcript note (attributable, one line) and the new location
badge. On failure, the tree is untouched and the note says why.

### 7.3 In plain conversation

| User says | What happens |
| --- | --- |
| "do this in the cloud" (turn idle) | Agent calls `move_session`; permission prompt shows the same summary as the dialog; on approve the handoff runs, then the turn is submitted on the destination and the transcript continues in the same session. No new chat. |
| "do this in the cloud" (turn running) | Agent answers: "I'm running this turn here; I'll switch when it finishes." The handoff is queued. It does **not** silently restart the work elsewhere. |
| "pick this up on my laptop" | Reverse direction; the dialog/agent shows what will be applied and chooses direct-apply vs. side worktree based on the divergence check. |
| "move it back" / "keep going here" | Same machinery, either direction, no special case. |

`move_session` is a new tool (`internal/agent/tools/move_session.go` + `.md`),
taking `destination: "cloud" | "local"`, `include_uncommitted: bool`,
`include_untracked: bool`. It goes through the permission engine like any
write operation, because it changes where code executes. It is the only new
tool this design needs; no new `star` subcommand.

`/cloud on|off` keeps working as a shortcut for "where do the *next* turns run",
implemented as a handoff when the trees differ, and as a flag flip when they
don't (nothing to move). `/cloud push <branch>` keeps its current meaning
(publish the far side's work to a branch) and stays the escape hatch described
in §5.2.

---

## 8. Credentials and environment

### 8.1 Transport rule

The bundle contains **no environment**. Not `.env`, not `~/.ssh`, not
`deca-session.json`, not resolved MCP headers, not the model key. The manifest's
`notes.json` may name *which* variables the project expects (names only) so the
far side can tell the user what is missing before the first turn, never values.

### 8.2 What each side keeps

| Thing | Local | Cloud |
| --- | --- | --- |
| Model credentials | config + env, per machine | supplied per turn from the *originating* machine's selected model (today's behavior), or the cloud deployment's own env |
| Git push credential | discovery (`FindGitHubToken`) or pasted, memory only | `DECA_GIT_TOKEN`, else delivered token |
| MCP server env/headers | resolved locally, forwarded per turn | used in memory for that session; not written to disk |
| GenLabs identity | `deca-session.json` (0600) | its own `resume_key`; never the laptop's file |
| Project `.env` | read by tools on the laptop | **not** carried; if the far side needs it the user puts it there (Sites-secrets style), and the UI says so |

The deliberate crossings (model key, git token, resolved MCP values) stay
deliberate: they are per-turn, in memory, never logged, and never part of the
handoff bundle. The design does not add a new crossing.

### 8.3 Permissions do not travel

A session arriving on the cloud starts at `ModeNormal`, no skip-requests, no
always-allow entries. Three reasons: the destination's filesystem is different
(a path-based allow means something else there); an approval granted for
`~/star` does not authorize `/tmp` on an orb; and "seamless" must not mean
"carry YOLO into an environment you have not looked at". The reverse is the same.

This is a product decision worth stating explicitly (see §11.3) — the default
recommendation is **never carry**, with at most an opt-in "carry my tool
allowlist as text for review".

### 8.4 Environment rebuild is the slow part, and should be visible

The setup/resume hooks already exist and are keyed by a content hash for
snapshot reuse. The handoff UI must show "rebuilding environment" with the hook
name, because this is the part that will feel un-seamless the first time (30 s
to 10 min). Pretending it is instant and then hanging is worse than saying it.

---

## 9. Alternatives considered and rejected

### 9.1 Shared volume / move the data dir (rejected)

Mount the same workspace, or sync `.crush/` and the repo with rsync, and let
either machine open it.

- `internal/backend/backend.go` opens the data dir with
  `db.WithDataDirLock(true)`; a project's data dir has exactly one owner. SQLite
  on a network filesystem plus two writers is a corruption class, not a bug.
- The DB contains credentials-adjacent state and machine paths; sharing it
  shares the machine.
- Latency: every streaming delta is a SQL write (`message.Service` debounce), so
  a remote filesystem would put a network round trip inside the token stream.

### 9.2 "Cloud is the only executor; the laptop is always a thin client" (rejected as *the* answer)

This is `star server` + `ClientWorkspace`, and it is genuinely good: one
session, attach from anywhere, no migration. But it makes the laptop useless
offline and moves execution away even for the 30-second edit. The goal is
bidirectional handoff, so this stays as **the substrate for remote viewing**
(§6.2) and for peer handoff (Slice 6), not as the model.

### 9.3 Scratch branch as the only transport (rejected as default)

Push a `star/handoff-<session>` branch, pull it on the other side.

- It cannot carry the state most sessions are actually in: uncommitted edits,
  untracked files, staged-but-not-committed hunks. Committing the user's
  half-finished work as a side effect of "move this to the cloud" is a change to
  their history they did not ask for.
- It needs push credentials on both sides at handoff time, and it pollutes the
  remote with branches nobody asked to publish.
- It cannot represent "include this one gitignored file" without rewriting
  ignore rules.

It stays as the **fallback** for bundles over the cap, chosen by the user, with
a branch name they can see.

### 9.4 "Handoff" as a new thread with a summary (rejected)

Amp's "Handoff and …" creates a fresh thread seeded with the context that
matters. It is a good feature and the wrong one here: ccocks asked for the same
chat, and a summary thread loses the tool history you scroll back through.

### 9.5 Reference: what Amp actually does

Worth being precise, because "like Amp's orbs" is the obvious comparison and it
is not the same shape:

- Amp's thread **is** the unit, and it has a URL; where it runs ("orb", "runner",
  local CLI) is a property of the thread. Orb threads pause when idle and wake
  with files and services intact (that part maps closely onto Star's
  suspend/snapshot/wakeup work).
- Moving changes is **one-way by design**: `amp sync <thread>` mirrors the orb's
  branch into the local checkout while the agent keeps working; `--apply` copies
  the work once. There is no documented "take my local uncommitted thread
  state and continue it in the orb".
- A CLI-started local thread stays open on the web through remote control
  (their version of `star server`), not by migrating.

So the genuinely new part here is **bidirectional, same-transcript handoff with
uncommitted work**, not "a cloud machine per chat" — Star already has the latter
(§2.1, §2.8).

---

## 10. Failure modes, ranked by what breaks first

| # | Failure | What the user sees | Design response |
| --- | --- | --- | --- |
| 1 | **Ignored build output not moved** (`node_modules`, `.venv`, `target/`, `dist/`) | "rebuilding environment (2–10 min)" | correct by construction; hooks rebuild; UI must say it, and the manifest counts what was excluded |
| 2 | **Patch will not apply** on return (local edits since handoff, CRLF, mode bits) | "cloud work landed in `.crush/handoffs/<session>/<id>`; review it" | side worktree, never clobber; manifest-based divergence check |
| 3 | **Untracked volume over cap** (datasets, model weights, `evidence/`) | list of largest files + three choices | refuse by default; explicit override or commit-and-push |
| 4 | **Turn running at handoff** | "turn running on laptop — wait or stop and move" | queue at `RunComplete`; refusal is the default (§6.1) |
| 5 | **Origin dies mid-turn** | transcript note + `interrupted`; next prompt continues | journal + settle on read (`ListSettledMessages`) |
| 6 | **Cloud runner restarts mid-turn** | today: "Cloud runner restarted mid-turn; the turn was lost" | keep; journal records it; never auto-retry a turn that may have pushed |
| 7 | **Session worktree** (`enter_worktree`) | tree exported from the worktree, not the main checkout | key the destination worktree by session id so paths do not silently differ |
| 8 | **Submodules / LFS / symlinks** | "not supported yet: &lt;paths&gt;" | detect and refuse before copying anything; half-copies are worse than refusals |
| 9 | **Large inline attachments in the transcript** | "2 attachments stay on the laptop" | binary parts over a threshold are left behind with a placeholder part; the model is told the file is unavailable, not that it is empty |
| 10 | **Destination already has a live workspace for this project** | "close Star there first" | `crush.lock` / data-dir lock is the source of truth; handoff checks before exporting |

**The single acceptable-bad outcome:** environment rebuilt from scratch, and/or
the far side's work sitting in a side worktree for review. **Never:** lost
uncommitted work, silent overwrite, duplicated tool side effects.

---

## 11. Open decisions that are genuinely ccocks's

1. **Who owns the transcript.** Recommended: the machine that started the
   session owns it; the other side holds a replica plus an append-only tail
   (§1, §4.2). The alternative is a hosted session store both machines write to
   — more "seamless" for simultaneous use, but it is a service, a migration, and
   a new trust boundary for the whole transcript. This is the biggest fork in
   the design.
2. **Does uncommitted work travel by default?** Recommended yes, with a file
   preview and a cap. The alternative is commit-only, which is simpler and
   safer and fails exactly the moment the feature is most wanted.
3. **Do permissions/YOLO travel?** Recommended never. If you want an opt-in,
   it should be "review the far side's allowlist as text", not a silent copy.
4. **Mid-turn:** block-until-turn-ends (recommended) vs. allow cancel-and-move
   as a first-class button. The second is a small UI addition, not a change to
   the model, but it should be a deliberate choice.
5. **What counts as "cloud"?** The Deca orb only (recommended for v1) vs. also
   any `star server` peer (a desktop tower, a home lab). The bundle protocol is
   the same; only transport and auth differ.
6. **Bundle transport for large trees.** Relay/API frame with a cap
   (recommended v1) vs. object storage with a signed URL (needs a bucket and
   lifecycle rules).
7. **Can the laptop be a destination while it is asleep or offline?** Recommended
   yes, as a *pending* handoff applied on next launch — "moved to your laptop"
   with a queued state, rather than refusing because the lid is closed.

---

## 12. Interfaces this designs against, and what it asks of `feat/cloud-previews`

The design lives in **new packages**, not in `internal/cloud`:

```
internal/handoff/            product logic: Export, Import, Plan, Apply, Verify
internal/handoff/bundle.go   manifest + patch + tar, hashing, size policy
internal/handoff/transport.go Transport interface: Send/Recv a bundle
internal/handoff/cloud.go    Transport over the existing cloud client (adapter)
internal/handoff/peer.go     Transport over star server + pairing (Slice 6)
internal/sessionruntime/     the where_/handoff_id/state record
internal/ui/dialog/handoff.go  the dialog (UI convention: dialogs live here)
internal/agent/tools/move_session.{go,md}  the agent-facing tool
```

It treats the existing cloud path as a black box with this contract:

- `cloud.CreateACPSession(ctx, starSessionID)` keys the remote session by Star
  session id (already true).
- `cloud.RunOptions` is the carrier for everything that travels with a turn
  (model, git token, repo, MCP, hooks). The handoff needs **one additive field**
  — a tree bundle reference — and **one behavioral change**: when a bundle is
  present, the remote side must start from the imported tree instead of the
  repo brief's "work from the committed state".

Because `internal/cloud` is being touched by `feat/cloud-previews`, this
document proposes those two changes as an **interface request** rather than an
edit:

```
// requested, for the branch that owns internal/cloud
type RunOptions struct {
    ...
    // Handoff, when set, names a tree bundle that was applied on the runner
    // before the first model step. When set, the repo brief must not claim
    // the local tree was dropped.
    Handoff *HandoffRef
}
```

Everything else (the export/import, the journal, the dialog, the tool, the
runtime record) is additive and lands without touching their files.

The TUI probes optional capabilities by type assertion today
(`cloudRunner`, `cloudTokenChecker` in `internal/ui/model/cloud.go`); the
handoff capability follows the same pattern (`handoffRunner`), so
`ClientWorkspace` simply does not implement it until Slice 6.

---

## 13. Vertical slices

Each slice is independently shippable, verifiable, and leaves the product
honest at every point. Ordered by risk retired per unit of work.

| # | Slice | Ships | Proof |
| --- | --- | --- | --- |
| **0** | **Bundle round-trip spike** (no product surface) | `internal/handoff` Export/Import over a dirty temp repo: tracked patch, untracked tar, hashes, conflict abort | test: round trip is byte-identical; forced conflict leaves the target untouched |
| **1** | **Persistent where-it-runs** | `session_runtime` + status badge + `/cloud` writes it; restart keeps it; fix the `/push` note | released binary: badge survives restart; a cloud session does not silently run locally |
| **2** | **Dirty tree to cloud** | bundle in `RunOptions`, applied by the runner before the first step; repo brief stops saying changes were dropped | released binary + orb: a session with modified/untracked files continues on the orb and sees them |
| **3** | **Return trip** | bundle from orb → direct apply or side worktree; transcript note; divergence check | released binary: cloud work appears locally; conflicting case lands in `.crush/handoffs/…` |
| **4** | **Dialog + agent tool** | Move Session… dialog, `move_session` tool with permission, queue-at-end-of-turn | released binary: "do this in the cloud" moves and continues the same session |
| **5** | **Mid-turn attach** | turn journal, read-only viewer over `star server`, interrupted state | two released binaries: watch a turn from the other side; origin death marks interrupted, no duplicate work |
| **6** | **Peer handoff** | same bundle over `star server` + pairing scopes; laptop↔desktop | two released binaries: handoff both directions with no cloud account |

Dependencies worth naming now:

- **Slice 2/3 need a harness change** (apply a bundle before the agent's first
  step). That is `opencode-action-harness`, not this repo — the same blocker
  class as several items in `docs/orbs.md`. Until it lands, Slice 2 can be
  proved against the local relay mock in `artifacts/cloud-parity-proof/`, and
  Slice 1 can ship regardless.
- **Slice 5 depends on `star server`** being able to attach a viewer to a
  session's live turn; pairing and SSE exist, the turn-attach endpoint does not.
- **Slice 6 depends on Slice 0's bundle** being transport-agnostic, which is why
  the `Transport` interface is in the spike rather than added later.

---

## 14. Acceptance criteria for "seamless"

1. Same session id before and after a round trip; message count and ids match
   exactly once each, with no duplicates and no gaps.
2. The far side answers a question about an earlier turn correctly, without the
   user restating it — i.e. context was rehydrated, not assumed.
3. A dirty tree (modified + staged + untracked) round-trips with identical
   manifest hashes.
4. The bundle contains no known credential string; a grep of the bundle for the
   session's model key and git token finds nothing.
5. A forced conflict leaves the local tree byte-identical and produces a side
   worktree with a readable diff.
6. Handoff during a running turn never changes which machine executes that turn.
7. Restarting Star does not change where a session runs.

## 15. Non-goals (v1)

- Two machines driving one session simultaneously (that is the hosted-store
  decision in §11.1, and it is a bigger product than this).
- Migrating processes, ports, PTYs, or shell history.
- Carrying permission state, credentials, or env values.
- Submodules, LFS pointers with unfetched objects, and symlinks outside the tree.
- Automatic conflict resolution; automatic retry of a turn that may have
  produced side effects.
