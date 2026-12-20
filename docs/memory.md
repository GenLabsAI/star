# Memory

Star remembers. A session that works something out can store it, and a
later session starts with it already in context, without the user
explaining the repository again.

There are two halves, and both are the agent's:

1. **The `memory` tool** - the agent saves, searches, reads and forgets
   notes during a turn.
2. **Post-turn extraction** - when a turn does consequential work, one
   small-model call distils what was learned and stores it, deduplicated
   against what is already known.

The storage is the existing knowledge store: one markdown file per note,
readable and editable by a person, and the same store the human `star
knowledge` command reads. That command is unchanged and is still the escape
hatch for scripts and people; memory adds no terminal subcommands.

## What is worth remembering

This is the product. A store full of trivia is worse than an empty one,
because it costs tokens on every session and teaches the agent to trust
noise.

A note must pass three tests:

1. **Durable.** Still true next week. A branch name, a failing test, a
   half-finished refactor is not memory.
2. **Non-obvious.** Not readable from the code or the docs. `go build ./...`
   from the Taskfile is not a note; "`go test ./...` freezes this 8 GB
   machine because each package's linker takes 1 GB, run one package at a
   time" is.
3. **Actionable.** It changes what the agent does next time: a flag a
   command needs, a convention with an exception, a service that must be
   started first, a rejected approach and why.

Good notes: how to build, test and lint when it is not obvious; environment
traps; architecture that spans files; what "done" means here.

Rejected: what the session did ("fixed the parser"), todos, restated file
contents, secrets, anything unverified, and a second copy of a note that
already exists.

The rules live where the model reads them: in the tool's description
(`internal/memory/memory.md`) and in the extraction prompt
(`internal/memory/extract.go`). Both say that returning nothing is
the normal case.

## Guardrails

Two rules are enforced in code rather than trusted to the prompt,
because both failures are expensive and both were observed in the
benchmark.

### Credentials are refused at the write path

Memory is a plaintext file that is read into every future prompt, so a
credential there would leak to every provider call. Every write goes
through `Stores.write`, which refuses a body containing:

- a provider-style key (`sk-live-…`, `ghp_…`, `AKIA…`, `AIza…`,
  `glpat-…`, `xoxb-…`);
- a `Bearer` token;
- a `*KEY=`, `*SECRET=`, `*TOKEN=`, `*PASSWORD=` assignment whose value
  looks like a credential rather than a variable or a placeholder;
- a PEM `BEGIN … PRIVATE KEY` block;
- a connection string with an embedded password
  (`postgres://user:pass@host`);
- an opaque high-entropy value on a line that talks about a key, token
  or password.

A refusal stores nothing and names the shape, never the value. The tool
returns it to the agent in the conversation; extraction logs a warning
with the note name and kind. A note that only says **where** the
credential lives survives: "the staging deploy key is in 1Password" is
exactly the note to keep, and so is "deploys read `DEPLOY_KEY` from the
environment".

The guard is narrow on purpose. A credential with no recognisable shape
is not caught: a password written as prose ("the staging password is
hunter2"), a value under 24 characters with no key context, a secret
split across lines or encoded so the context word is absent, a new
provider prefix, or a credential pasted into some other file. It is a
backstop against the common accident, not a secret scanner.

### Narration is filtered out of extraction

A note that reports what the turn did is not memory. Extraction drops a
candidate when it is first-person action ("I ran the migration"), a
status report ("the tests passed"), or opens with a past-tense action
verb ("Updated the Makefile"). The check is skipped when the note
carries a durable marker (`must`, `needs`, `because`, `never`, `only`,
`fails`, `otherwise`, …), because those words usually mean the note is
stating a rule: "I found that CI needs `-count=1`" is knowledge, and the
filter keeps it.

This filter applies to extraction only. A note the agent saves through
the `memory` tool is an explicit choice, so it is not second-guessed;
the narration filter is there to stop the model's habit, not the
agent's decision.

Both checks run after the model call, so they save storage and future
prompt bytes, not the extraction call itself. The measured effect is in
`artifacts/memory-eval/report.md`: across the 24 original transcripts,
stored narration fell from 6 of 17 to 0 of 10 and the one stored
credential was refused, with no labelled fact lost.

## Scoping

Two scopes, and the scope is where the bytes live:

| Scope | Directory | For |
| --- | --- | --- |
| `repo` (default) | the project's data directory, `.crush/knowledge` by default | this repository: commands, layout, traps, decisions |
| `global` | the user's global data directory, `.../crush/knowledge` | the user and their machine, in every repository: tool preferences, conventions |

There is no third scope. "User" and "global" are the same thing here: a note
that follows the person rather than the repository. Repo notes are
per-project files, so they can be committed with the project if that is what
a team wants; global notes never enter a repository.

Extraction picks the scope: a note the model marks as being about the user,
rather than the repository, goes global. Everything else stays with the
repository.

## How the agent retrieves it

Both, on purpose:

- **Injected at session start.** The system prompt carries a compact index:
  one line per note, name, scope and first line, capped at 16 entries and
  2.5 KB. A fresh model sees what is known before the user's first word,
  which is what makes the second session feel like the same engineer.
- **The tool, for depth.** The index is names and first lines only. When a
  task touches a note, the agent calls `memory` with `get` and reads the
  full text, or `search`es for something the index does not surface.

The index is rebuilt when it changes, not every turn. The coordinator
already rebuilds an agent's system prompt before a turn when the skill
toggles changed (`refreshPrompt`); the memory index joined that
fingerprint. A note saved in one turn is in the prompt from the next turn,
and a new session always starts with the current store. An unchanged store
leaves the prompt alone, so the provider's prompt cache stays warm.

### Within a turn

The index is a snapshot taken between turns. A note saved mid-turn is not
in it until the next turn. That lag is a non-issue, not a gap: the
`memory` tool reads the store from disk on every call, so the agent can
read back anything it just wrote, and it knows what it wrote. Rebuilding
the system prompt mid-turn would invalidate the provider's prompt cache
and pay for a list the agent does not need, without adding a capability.
The only thing the snapshot cannot show is a note some other session saved
while this turn was running; that note is still reachable with `search`.
Use is counted when a note is actually opened, which is why this is a
listing delay rather than a knowledge delay.

## Conflicts and staleness

- Two notes that disagree about the same entry are decided by time, in
  one rule (`memory.ResolveConflict`): the newer write wins, and on equal
  times the account copy wins. The older version is not dropped. It is
  kept as its own entry named `<name>--superseded-<unix time>`, with a
  first line that says what replaced it and when. That entry is listed
  and readable, marked superseded in `/memory` and the memory tool's
  list; it is left out of the session index and of search, so a reader is
  served the newer answer. The rule covers a local replace, a write the
  account refuses, the startup refresh, the first-sign-in upload and a
  queued write retried later.
- `save` on a name that exists is refused, and the refusal shows the
  existing note. The agent has to read it and pass `replace` to supersede
  it. A silent overwrite would let a worse note win.
- Extraction only supersedes when it says `replace: true`, which the prompt
  allows for exactly one case: the turn proved an existing note wrong.
- Deduplication is content-based, not name-based. Two notes whose significant
  words mostly overlap are the same note under two names; the second is
  dropped and logged.
- Every listing and every read carries the last-updated date, so a stale
  note is recognisable. The prompt says to trust the code over a note, and
  to correct the note after.
- `forget` deletes. The TUI's dialog can also forget, so a human can clean
  up without the agent.

A note that is still listed but no longer true is a note the agent will
hit, correct, and replace. Nothing ages out: a note stays exactly as
written until someone replaces or forgets it. There is no expiry, no
scoring and no usage ledger.

## Inspecting and editing

`/memory` in the TUI, or the command palette. It lists both scopes, newest
first, with the first line of each note; `enter` reads one in full, `d`
forgets it. Editing is deliberately not a dialog form: a note is a markdown
file, so a change goes through the agent ("update the note about CI") or
through the file itself. The dialog shows the path in the store for that
reason.

The `star knowledge` command still lists, shows, adds and removes repo
notes; it does not know about global scope, and it does not need to.

## Cost

Extraction is gated before any model call:

- The turn must have made at least three tool calls.
- At least one of them must be `bash`, `edit`, `multiedit` or `write`, and
  must have succeeded. Reading only is not worth a model call.
- A turn that already called `memory` is skipped: the agent chose what to
  keep.
- Failed and cancelled turns are skipped; they established nothing.
- Subagent sessions are skipped; their work is part of the parent turn,
  which is extracted once.
- One completion is extracted once, even if the signal repeats.

Then a single request to the configured small model, 800 output tokens,
no tools, at most three notes. A turn that produces nothing costs one
small call; every other turn costs nothing. When no small model is
configured, extraction is a no-op and the tool still works.

The content guards (credentials and narration, above) run on the
candidates that come back, before anything is written. They cannot
avoid the model call; they stop its output from reaching the store.

The thresholds are measured, not guessed: `artifacts/memory-eval/` holds
labelled transcripts and a harness that scores the gate in precision and
recall, and `artifacts/memory-eval/report.md` records the numbers and why
each threshold sits where it does. The note cap moved from two to three
because the benchmark showed a third real fact being crowded out by a
narration note; the dedupe threshold and the three-step floor were left
alone because the measurements said they were already at the right place.

## Where the code lives

- `internal/memory` - new package: scopes, search, dedupe, the tool, the
  extractor and the credential and narration guard (`content.go`). Unit
  tests plus an
  injectable model call so extraction is testable without a provider,
  and a benchmark that drives the real extractor over labelled
  transcripts (`eval_test.go`).
- `artifacts/memory-eval/` - the transcript set, its schema, the harness
  command and the measured report. It is data, not code: a person can add
  a transcript without touching Go.
- `internal/knowledge` - gained `NewStoreAt`, `All`, `Search` and `Match`;
  the storage format and the CLI are untouched.
- `internal/agent/coordinator.go` - the tool is registered with the other
  built-ins and filtered by the agent's allowed tools, so the coder has it
  and the read-only agents do not; the memory index joined the prompt
  fingerprint.
- `internal/agent/prompt` and `coder.md.tpl` - one option and one template
  block for the injected index.
- `internal/app` - starts the extractor on the authoritative `RunComplete`
  signal, after the coder agent exists, once per app.
- `internal/ui/dialog/memory.go`, `internal/ui/model/memory.go` - the
  dialog and the `/memory` entry.

## Account memory

Memory belongs to the account, per project, when Star is signed in. The
project key is the git remote normalised to `github.com/owner/name`;
a folder with no remote keeps a machine-only key and never syncs.
Signed out, memory stays on disk exactly as before.

The local `knowledge/` folder is a cache. At app start, when signed in,
Star uploads notes that are only on disk with create-only writes the
first time, refreshes the cache from the account export, and retries any
queued writes. A write saves to disk first, then pushes. A network failure
queues the push in `memory-sync.json`. A version conflict is recorded and
shown in the `/memory` dialog, never silently overwritten.

Cloud runs get the same 16-note / 2.5 KB index in a `<project_memory>`
block in their prompt. The cloud session-create response also mints a
short-lived memory token bound to one user and project; Star forwards it
to the runner in the ACP init frame next to the git token.

## Open

- The content guards are pattern rules, so they have both misses and a
  false-positive direction. A credential written as prose or in an
  unrecognised shape gets through; a durable fact whose first word is a
  past-tense verb and that uses none of the durable markers ("Started as
  a fork of Crush") would be dropped as narration. The benchmark tracks
  the second cost as `facts lost` and it is zero on the current set.
- Failed turns are skipped outright. In the benchmark one of 13 keepable
  facts (a deploy key that is not set) only appeared in a failed turn, so
  the rule costs recall. Admitting them needs a filter that separates
  "the command failed and that is the lesson" from "the turn failed",
  which is a semantic change rather than a threshold.
- Usage counts explicit reads only. An agent that acts on the index line
  without opening the note looks unused; the signal is conservative on
  purpose, but it is not the whole truth.
- Global notes are per machine and per user, with no sync.
