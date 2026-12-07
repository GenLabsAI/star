# Local ↔ Cloud Handoff

**Status:** design for review. No feature code. Nothing in `internal/cloud/`
is edited by this document; the interface changes it asks for are listed in
[§12](#12-interfaces-this-designs-against-and-what-it-asks-of-featcloud-previews).

**Revised:** after the Slice 0 bundle spike (`feat/handoff-bundle-spike`,
`48011fa6`). Where this document described a mechanism the spike disproved, the
mechanism follows the proof; [§16](#16-changelog-what-this-revision-changed-and-why)
lists every change and why.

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

> **Export** the transcript snapshot + the working-tree delta (a thin pack of
> the index and working trees, plus untracked files, not gitignored build
> output) → **import** it on the destination → **rehydrate context** from the
> transcript → **rebuild the environment** from the project's setup/resume
> hooks → record where the session now runs.

Four decisions carry the rest of the design:

1. **The working tree moves as a bundle, not as a git branch.** A thin git
   packfile of the index tree and the working tree, plus a tar of untracked
   non-ignored files, addressed by per-file and per-section hashes, over the
   relay Star already has. The pack carries blob, mode and tree identity
   exactly; there is no patch to re-apply and no context to re-match. A scratch
   branch stays available as an explicit fallback, never the default.
2. **Turns do not migrate.** A turn is owned by the machine that started it.
   The other side can *watch* it; taking over requires the turn to end (or the
   user to stop it). Replaying half-applied tool effects on a different
   machine is not a seamless feature, it is silent double-execution.
3. **The current machine owns the transcript; the far side gets a replica.**
   No distributed writes to one session, no shared database. The replica plus
   an append-only tail is enough to continue, and it keeps the data-dir lock
   meaningful.
4. **One writer at a time, enforced by a lease.** A handoff takes an
   ownership lease naming a holder, an epoch and an expiry that covers export,
   transit and rebuild; the origin cannot write the tree while the destination
   holds it, and a stale epoch is refused rather than merged (§5.5). Without
   this, "move the session" produces two forks and calls it seamless.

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
leaves a resumable, explainable state rather than an orphan. The state row is
bookkeeping for the UI; it is not mutual exclusion. Exclusion is the ownership
lease (§5.5).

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

`state='exporting'` or `state='moving'` records what the UI is doing. It does
not stop a tool call on the origin, and it cannot stop a write from another
machine. The lease in §5.5 is the thing that excludes writers; this column is
the thing the status badge reads.

### 4.3 Handoff identity

Two identities, deliberately separate:

- **The bundle id**, `ho_` + the first 16 bytes of SHA-256 over the payload
  view (version, base commit, index tree, worktree tree, sorted tracked and
  untracked entries, dirs, deletions, section digests). It excludes `source`,
  so the same dirty tree produces the same id *and the same bytes* on any
  machine, path, hostname, uid or umask — the spike's determinism check. Any
  change to a file, a mode or a payload changes it.
- **The handoff record**, which binds a bundle id to a session id, a holder, an
  epoch and an expiry (§5.5). Session-scoped identity lives here, not in the
  content hash: two sessions exporting the same tree are the same bytes and
  must not pretend to be different payloads.

The record's id is the anchor for the return trip: "what changed on the far
side since this handoff" is a manifest comparison of `base + handoff_id`
against the far-side tree. Without it, the return trip cannot distinguish the
far side's new work from the local side's new work. And because a manifest
cannot authenticate itself, the id also travels out of band (the handoff
record, a log line, a branch name) and the destination checks it as
`ExpectID`.

---

## 5. Moving the working tree

**Invariants of the format.** Two rules hold for every bundle and every apply.
They are properties of the format, not steps in a procedure, and both are what
the Slice 0 spike demonstrated.

1. **Validate everything, then write.** Hashing, id recomputation, section
   digests, path validation, base and lease checks, and the complete staging
   tree all happen before the first byte of the worktree is touched. The only
   pre-write mutation is importing the pack into the target's object store,
   which adds unreachable objects (the same residue a failed fetch leaves) and
   changes no file. A flipped bit, an edited manifest, a path that escapes the
   tree, a wrong base and a dirty target are all refused with the receiving
   worktree byte-identical; a file edited mid-bundle stops a bundle from being
   produced at all.
2. **Content-addressed identity.** The bundle id is derived from the payload,
   so the same dirty tree gives the same bytes and the same id on any path,
   hostname, uid and umask. This is what makes "has anything changed since the
   handoff?" a hash comparison rather than a heuristic.

### 5.1 Bundle format

One file: an uncompressed tar with three entries, in this order, so `tar tf`
and `tar xf` inspect and unpack it with tools everyone has. No credentials.

```
handoff-<handoff_id>.tar
  tree.pack       git packfile holding the objects behind two trees: the
                  source's index tree (what was staged) and its working tree
                  (tracked files as they are on disk). Thin: delta-compressed
                  against the base commit both machines share.
  untracked.tar   untracked files, symlinks, empty directories and directory
                  modes, stored verbatim; no .git, no .crush
  manifest.json   written last because it describes the first two
```

- **Base commit.** `git rev-parse HEAD` at export (`base_commit`). The
  destination clones `Repo.URL` and checks out that commit if it does not have
  it — the repo brief already carries URL/branch/commit, so this is a small
  extension, not a new discovery path. `full_pack: true` covers a destination
  that cannot have the base; it costs the whole tree and is not the default.
- **The pack.** Built with `git pack-objects --revs <commit> ^<base>`, where
  each tree is wrapped in a deterministic throwaway commit (fixed identity and
  date, parented on the base). That wrapping is not a detail: a bare tree tip
  does not prune objects reachable from the base, and the spike's first cut
  shipped 30% of the repository for a 256 KiB edit; wrapping the trees took it
  to 0.3%. `changes.Diff(dir)` is no longer the transport — it stays useful
  for showing a human what changed.
- **The manifest** is the address of the payload: `version`, `handoff_id`,
  `base_commit`, `full_pack`, `index_tree`, `worktree_tree`, a `tracked` and an
  `untracked` entry per path (`path`, `kind`, `mode`, `size`, `sha256`, and
  `oid` for tracked entries), plus `dirs`, `deleted`, `ignored_skipped`,
  `warnings`, `sections: [{name, size, sha256}]` for the two payloads, an
  `env` block (below), and `stats`. `mode` is the mode actually on disk, not
  git's 100644/100755 approximation: a `0600` secret stays `0600`, a `0700`
  directory stays `0700`.
- **Untracked.** `changes.Collect(dir)` already enumerates every changed path
  including `??` entries, with `Options.Ignore` to exclude paths. The tar is
  built from exactly that list, minus anything `git check-ignore` matches.
- **Excluded, always, and named.** `.git/`, `.crush/`, anything gitignored.
  Those are either machine identity or rebuildable artifacts, and both sides
  must agree on that or a handoff starts copying `node_modules`. Every skipped
  ignored path is listed under `ignored_skipped`, never silently dropped;
  §11.9 is the product decision about the ones that are not rebuildable.
- **Refused, not skipped:** sockets and FIFOs. **Skipped and named** in
  `warnings`: submodule paths. mtimes, ownership, xattrs and hardlink identity
  do not travel — container headers are zeroed, which is what makes two
  bundles of the same tree identical.
- **No `notes.json`.** The env fingerprint that used to be a fourth file lives
  in the manifest's `env` block: toolchain names and versions, lockfile
  hashes, and the *names* of variables the project expects — never values
  (§8.1). Per-section digests and per-file hashes already make the bundle
  self-describing; a separate notes file would be a second source of truth for
  the same facts.

### 5.2 Size policy

The cap measures the **bundle**, not the repository. The spike measured a
269 KiB bundle for a 256 KiB edit in a 100 MB repo, and a 326 KiB bundle in a
1 GB repo: the format moves the edit, so repository size stops being a reason
to refuse anything. What grows a bundle is the payload — untracked data the
session actually touched.

| Bundle size | Behavior |
| --- | --- |
| ≤ 25 MiB (default cap) | send inline over the relay/API in one frame |
| 25–200 MiB | require explicit confirmation listing the largest files; send chunked |
| > 200 MiB | refuse; offer "commit and push a branch" or "exclude these paths" |

The inline cap exists because the current prompt path is a single websocket
frame (`attachments.go` budgets 2 MiB/file, 2.5 MiB/message). A tree bundle is
a different frame and can afford more, but not unbounded. Two measurements
bound the rows above: applying is O(tree), not O(payload) — 8.8 s for a
326 KiB bundle onto a 1 GB repo, because it verifies every tracked path — and
a 1 GiB untracked payload needs roughly 2 GB of scratch on the far side
before the first rename. Transfer, not CPU, is the wall above ~1 GB.

**The > 1 GB case is out of scope by design, not by accident.** v1 chunks at
25–200 MiB, refuses above 200 MiB, and does not resume; a handoff that size
fails visibly and leaves both trees untouched. It becomes a live decision only
if the 200 MiB cap is a v1 convenience rather than a product limit, or if
object storage replaces the relay (§11.6, §11.10) — a resumable, per-chunk
manifest is a different container, not a bigger cap.

### 5.3 Applying on the destination

The format's first invariant (§5) is what this ordering implements: every
check that can fail runs before the first byte of the worktree is touched.

1. Read the container, hashing each section into scratch as it lands.
2. Check `version`; recompute `handoff_id` and compare it with the id the
   handoff record carried out of band; check the lease (§5.5): the recorded
   holder is the sending side, the `epoch` is current, and it has not expired.
3. Compare section sizes and digests with the manifest.
4. Validate every path: relative, clean, no `..`, nothing under `.git`, nothing
   underneath a symlink the bundle itself would create.
5. Open the target: it must be a git worktree at the base commit, containing
   that commit, and **clean**. A dirty destination tree is a refusal, not a
   merge: `ErrTargetDirty` names the paths, writes nothing, and leaves the
   existing edits exactly as they were. No stash, no three-way apply, no
   overwrite — the user's uncommitted work on the destination outranks a
   handoff that was never asked for there.
6. `git index-pack --fix-thin` the pack into the target's object store and
   confirm every `oid` in the manifest resolves. This is the only mutation
   before the worktree, and it adds only unreachable objects.
7. Build the whole tree in a scratch directory inside the target's `.git`,
   hashing every blob and every tar entry against the manifest on the way in.
8. Only now touch the worktree: create directories, install one atomic
   `rename` per path, apply deletions, `git read-tree <index_tree>` so the
   staged/unstaged split survives, then set directory modes.
9. Verify the resulting tree against the manifest; a mismatch is a failure,
   not a warning.
10. Hand the lease to the destination at the same `epoch`, run `.agents/setup`
    (fresh) or `.agents/resume` (warm) — the existing hooks, unchanged — and
    write `session_runtime` = `where_`, `handoff_id`, `state='idle'`.

Steps 1–7 are pure with respect to the worktree. A corrupted bundle, an edited
manifest, a path that escapes the tree, a wrong base, a dirty target and an
expired lease all fail there, before anything is written.

Two cases remain outside the pure phase, and they are the honest ugly ones. A
crash *during* step 8 leaves some paths installed and the rest not: the report
names the counts, and a retry needs the target reverted first (`git checkout --
.`), because a second apply is refused as a dirty target. And step 10's hooks
can fail after a correct tree exists — that is a rebuild failure on a correct
import, not a corrupt bundle, and the UI must say which one it is.

### 5.4 The return trip

1. On the far side, take the lease, then bundle against `base + handoff_id`.
2. On the origin machine:
   - if the local tree is still exactly the exported tree (same base, same
     per-file hashes as the outbound manifest), apply directly;
   - otherwise **apply into a side worktree** `<repo>/.crush/handoffs/<session>/<id>`
     and show the user a diff. Never overwrite, never auto-merge, never stash
     their work without saying so.
3. Either way the transcript is appended with a one-line, attributable note:
   "Picked up work from the cloud machine (handoff `abcd1234`)."

Divergence decides *where* the bundle is checked out, not whether anything is
merged: the bundle is applied to a clean worktree at the base, the local edits
stay where they are, and the user reviews a diff between two real trees. When
the origin's tree matches the outbound manifest, "direct apply" is the same
operation on the session worktree — still validate everything, then write.

The "clean since handoff" check is a manifest comparison, not `git status`:
untracked files the user created locally after the handoff are still a
divergence even if the tree "looks clean".

---

### 5.5 The ownership lease

A bundle is evidence of a tree at a moment; it is not ownership of that tree
afterwards. Without a lease, two machines can each believe they are the
session's writer: the origin keeps taking turns after export, the destination
imports and continues, and the next handoff has to choose between two forks of
the same session. That is not a merge problem, it is data loss with extra
steps. `state='exporting'|'moving'` (§4.2) records what the UI is doing; it
does not stop a tool call.

**The lease** is one row per session, held by exactly one machine at a time:

```sql
CREATE TABLE handoff_lease (
  session_id  TEXT PRIMARY KEY,
  holder      TEXT NOT NULL,            -- machine label + process instance
  epoch       INTEGER NOT NULL,         -- monotonic, bumped on every acquisition
  handoff_id  TEXT NOT NULL,            -- bundle this lease was taken for
  acquired_at INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL,
  released_at INTEGER NOT NULL DEFAULT 0
);
```

`holder` names a machine *and* a process instance, so a restarted Star on the
same laptop cannot resume a lease it did not take. `epoch` fences stale
writers: every path that may write the session's tree (session tool writes,
the dialog's apply, the agent's `move_session`) checks that its epoch is the
current one and refuses otherwise. The row is mirrored on both sides; the
bundle's handoff record carries `(handoff_id, holder, epoch, expires_at)` out
of band, which is also where `ExpectID` comes from (§4.3), so a bundle cannot
rewrite its own ownership.

**Covering the transit window.** The origin takes the lease *before* the first
file is hashed and releases it only when the destination reports its first
successful turn (or when the handoff is abandoned). `expires_at` must exceed
the worst-case export + transfer + rebuild time — derived from the bundle size
and the measured throughput in §5.2, not a fixed minute — and the UI shows the
expiry while exporting. The destination checks it on arrival:

- holder is not me, epoch is current, not expired → accept, and the record
  moves to the destination at the same epoch (a transfer of the lease, not a
  new one, so nothing the origin already sent becomes stale);
- expired, or epoch superseded → **refuse** and leave the tree untouched. The
  origin still owns the session and must re-take the lease and re-export.
  Auto-accepting an expired lease is exactly how both sides end up believing
  they own the tree.

**What the origin does while the lease is out.** It can read, show the
transcript, watch a turn and queue the next prompt; it must not write to the
session's working tree. A write is refused with a message naming the holder
and the expiry — not silently redirected into a side worktree, because a
"local edit" the user believes is in the session but is really in a scratch
directory is the same silent fork in the other direction. If the user wants to
keep editing locally, the honest operation is to **reclaim**: bump `epoch`,
which invalidates the in-flight bundle, and let the destination refuse it on
arrival (§5.3 step 2).

**Why a lease and not just the file lock.** `db.WithDataDirLock(true)` (§2.7)
already guarantees one *process* per project data dir. It says nothing about a
tree the cloud runner also has a copy of, and nothing across two machines. The
lease is the cross-machine half; the data-dir lock is the local half; the two
compose.

**Failure of the holder.** Expiry is the recovery path. An origin that dies
mid-export releases nothing, so the lease expires and the session becomes
locally writable again, with a transcript note. A destination that dies
mid-apply keeps the lease until expiry; the origin does not quietly proceed,
because the fragment it might import is the one that half-applied. Recovery is
"wait for expiry, then inspect and re-export" — slower and correct.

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
`deca-session.json`, not resolved MCP headers, not the model key. The
manifest's `env` block may name *which* variables the project expects (names
only) and record toolchain and lockfile fingerprints for rebuild hints, so the
far side can tell the user what is missing before the first turn — never
values.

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
| 2 | **The trees diverged** (local edits since handoff, or a destination not at the base commit) | "cloud work landed in `.crush/handoffs/<session>/<id>`; review it" | side worktree, never clobber; manifest-based divergence check. The old "patch will not apply" class — CRLF, mode bits, fuzzy context — no longer exists: a pack carries the blob, not a hunk to re-match |
| 3 | **Untracked volume over cap** (datasets, model weights, `evidence/`) | list of largest files + three choices | refuse by default; explicit override or commit-and-push |
| 4 | **Turn running at handoff** | "turn running on laptop — wait or stop and move" | queue at `RunComplete`; refusal is the default (§6.1) |
| 5 | **Origin dies mid-turn** | transcript note + `interrupted`; next prompt continues | journal + settle on read (`ListSettledMessages`) |
| 6 | **Cloud runner restarts mid-turn** | today: "Cloud runner restarted mid-turn; the turn was lost" | keep; journal records it; never auto-retry a turn that may have pushed |
| 7 | **Session worktree** (`enter_worktree`) | tree exported from the worktree, not the main checkout | key the destination worktree by session id so paths do not silently differ |
| 8 | **Submodules / LFS / symlinks / FIFOs** | "not supported yet: &lt;paths&gt;" | submodule paths skipped and named in `warnings`; FIFOs and sockets refused; nothing half-copied |
| 9 | **Large inline attachments in the transcript** | "2 attachments stay on the laptop" | binary parts over a threshold are left behind with a placeholder part; the model is told the file is unavailable, not that it is empty |
| 10 | **Destination already has a live workspace for this project** | "close Star there first" | `crush.lock` / data-dir lock is the source of truth; handoff checks before exporting. That lock is local to one machine — it says nothing about the tree, which is §5.5 |
| 11 | **Both machines think they own the tree** (origin edited after export, or the lease expired in transit) | "this session is held by `<laptop>` until 14:32; reclaim or wait" | the lease (§5.5): holder + epoch + expiry covering export, transfer and rebuild. A stale epoch is refused, never auto-accepted. Without it this is silent data loss, not a display bug |
| 12 | **Crash during the rename phase** | "18 of 23 paths installed; revert the target before retrying" | a second apply on a dirty target is refused (§5.3); the report names the counts. A resume journal is a format change, not a retry flag |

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
8. **What the product does with a dirty destination.** The format's answer is
   fixed: refuse, name the paths, write nothing (§5.3 step 5). The product
   policy is not, and it is ccocks's: refuse-and-list (simplest — the user
   resolves it and the handoff is retried), hand the destination's work back
   as a bundle first (more seamless, two transfers and more states), or offer
   "stash it to `handoff/<id>` and apply anyway" (a mutation the user did not
   ask for unless they explicitly choose it). This document leans to
   refuse-and-list for v1 because it never touches work the user did not send
   here; the other two are additions, not defaults.
9. **Ignored files that are not rebuildable.** The bundle excludes every
   gitignored path and names it under `ignored_skipped`. That is right for
   `node_modules` and `dist/`; it is a data-loss case for an ignored file the
   session actually edited — an edited `.env`, a local fixture, a hand-written
   config the build reads. Two defensible policies, ccocks's call: (a) an
   **include-allowlist** with a size cap (`.env*`, `*.local`, or a
   user-maintained list), which moves the file but needs a credential check
   first, because `.env` is exactly the file most likely to hold a secret; or
   (b) **refuse and list** when the session touched an ignored path, so the
   user moves it deliberately or accepts the drop. This document does not pick
   between them: (a) is more seamless and widens the credential boundary, (b)
   is safer and refuses exactly the handoff the user most wants.
10. **Is the 200 MiB cap a v1 convenience or a product limit?** If it is a
    convenience, the > 1 GB case returns as a real decision (§5.2): chunked,
    per-chunk manifest, resumable — a different container and a different
    apply, not a bigger cap. If it is a product limit, §5.2's refusal is final
    and "commit and push a branch" is the supported answer above it. Choosing
    object storage for bundles (§11.6) makes the same question live for a
    different reason.

---

## 12. Interfaces this designs against, and what it asks of `feat/cloud-previews`

The design lives in **new packages**, not in `internal/cloud`:

```
internal/handoff/            product logic: Export, Import, Plan, Apply, Verify
internal/handoff/bundle.go   manifest + thin pack + untracked tar, hashing, size policy
internal/handoff/lease.go    the ownership lease (§5.5)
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
| **0** | **Bundle round-trip spike** (no product surface) — **landed** on `feat/handoff-bundle-spike` (`48011fa6`) | `internal/handoff` Export/Import over a dirty temp repo: thin pack of the index and working trees, untracked tar, per-file and per-section hashes, validate-then-write apply | done: 25 paths, 0 differences under a different path, hostname, uid and umask; corrupt pack, dirty target and mid-bundle edit all refused with the target untouched. No transport, no lease, no product surface |
| **1** | **Persistent where-it-runs** | `session_runtime` + status badge + `/cloud` writes it; restart keeps it; fix the `/push` note | released binary: badge survives restart; a cloud session does not silently run locally |
| **2** | **Dirty tree to cloud** | bundle in `RunOptions`, applied by the runner before the first step; repo brief stops saying changes were dropped | released binary + orb: a session with modified/untracked files continues on the orb and sees them |
| **3** | **Return trip** | bundle from orb → direct apply or side worktree; transcript note; divergence check | released binary: cloud work appears locally; the diverged case lands in `.crush/handoffs/…` |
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
3. A dirty tree (modified, staged, unstaged, binary, mode-changed, deleted and
   untracked) round-trips with identical per-file hashes, modes and
   `git status`.
4. The bundle contains no known credential string; a grep of the bundle for the
   session's model key and git token finds nothing.
5. A damaged bundle, a dirty destination or a diverged origin leaves the
   receiving worktree byte-identical and produces no side effects; on the
   return trip, divergence lands in a side worktree with a readable diff.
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

---

## 16. Changelog: what this revision changed and why

This revision follows the Slice 0 spike (`feat/handoff-bundle-spike`,
`48011fa6`) and `internal/handoff/FORMAT.md`. The spike proved the round trip;
where this document described a different mechanism, the mechanism changed,
not the goal.

| Section | Change | Why |
| --- | --- | --- |
| §1, §4.3 | The tree moves as a thin packfile of the index and working trees plus an untracked tar, addressed by a content-derived `ho_…` id; session identity moves into the handoff record | Exact blob, mode and tree identity instead of a patch to re-apply; the same tree gives the same bytes on any machine, path, uid or umask |
| §5.1 | `tracked.patch` and `notes.json` are gone; the bundle is a three-entry tar (`tree.pack`, `untracked.tar`, `manifest.json`), and the env fingerprint is a manifest block | Per-section digests and per-file hashes make a separate notes file a second source of truth. The pack also exposed the bare-tree mistake: packing tree tips shipped 30% of the repo for a 256 KiB edit, wrapping them in throwaway commits took it to 0.3% |
| §5.2 | Cap restated as a bundle cap with the spike's measurements; the > 1 GB case recorded as out of scope by design | A 1 GB repo with a small edit is a 326 KiB bundle. The old text implied the cap was about repository size, which it is not |
| §5, §5.3 | "Validate everything, then write" is an invariant of the format, not just an ordering; apply is the spike's sequence (`index-pack`, staging tree, atomic renames) with no `git apply --3way` | This is what the spike demonstrated: corruption, a dirty target and a mid-bundle edit are refused before any write |
| §5.3, §5.4, §10 | The dirty destination is stated as a refusal, never a merge | It was implied in three places and written in none |
| §5.5 (new), §1 | The ownership lease: holder, epoch and expiry covering the transit window; §1 now names it as the fourth structural decision | The `state` values `exporting`/`moving` are bookkeeping, not exclusion. Without a lease the origin keeps writing after export and the destination holds a silent fork — data loss |
| §10 | Row 2 rewritten (the patch-failure class is gone), row 8 aligned with the format's submodule and FIFO handling, rows 10–12 extended for the lease and the rename crash | Keep the failure table matching the mechanism |
| §11 | New open decisions 8–10: dirty-destination product policy, ignored-file policy, and whether the 200 MiB cap is a product limit | The spike named these; they are product calls, not format calls, and none is picked here |
| §12, §13 | `bundle.go` description updated; Slice 0 marked as landed with what it proved | The slice table should not read as work still to do |
| §14 | Acceptance criteria updated to per-file hashes, modes and `git status`, and to refusals rather than conflicts | Match the format |

Unchanged: the three-layer split (§1, §3), the transcript/context/environment
rules, mid-turn policy (§6), credentials and permissions (§8), the rejected
alternatives (§9), and the slice plan after Slice 0. The spike moved the tree
transport and added the ownership rule; it did not change what a session is.
