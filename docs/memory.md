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
(`internal/memory/extract.go`). Both say that returning nothing is the
normal case.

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

## Conflicts and staleness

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

There is no automatic expiry. A note that is still listed but no longer
true is a note the agent will hit, correct, and replace.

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
no tools, at most two notes. A turn that produces nothing costs one small
call; every other turn costs nothing. When no small model is configured,
extraction is a no-op and the tool still works.

## Where the code lives

- `internal/memory` - new package: scopes, search, dedupe, the tool, the
  extractor. Unit tests plus an injectable model call so extraction is
  testable without a provider.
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

## Open

- Notes are not ranked by use. A note nothing ever reads still costs a line
  in every prompt; a hit counter would let it age out.
- The index is per-agent-build, so a long session with many saves refreshes
  between turns but not within one.
- Extraction has no evaluation set yet. The gate is a heuristic; the
  quality of what a real model keeps should be measured before the
  thresholds are tuned.
- Global notes are per machine and per user, with no sync.
