# Handoff, slice 1: the proof

Two user-visible bugs, both of the "the product lies to you" kind, fixed and
shown here:

1. **A session now says where it runs, and keeps saying it.** The status bar
   reads `LOCAL` or `CLOUD · <machine>` from a per-session record in the
   session database (`session_runtime`), not from a map that dies with the
   process. Restart Star, resume the session, and the badge is the same; a
   cloud session can no longer quietly continue as a local one.
2. **The end-of-turn instruction names a command that exists.** `noteRepoReady`
   told the user to run `/push`, which the composer never handled. It now says
   `/cloud push`, which `handleCloudSubmit` routes.

Nothing else in the handoff design is here: no transport, no bundle, no
`move_session` tool, no dialog. `internal/handoff/`, `internal/preview/` and
`internal/browser/` are untouched.

## Files

| file | what it is |
| --- | --- |
| `handoff-slice1.gif` | the walkthrough: local → `/cloud on` → reload → end of a cloud turn |
| `frames/tui-handoff1-*.json` / `.txt` | the real `UI.View()` grids behind each frame (per-cell colour grids, ANSI-stripped text) |
| `frames/tui-handoff1-*.png` | those grids rendered as images |
| `flow.json` | the frame order and captions |
| `live-restart.txt` | **the binary**, in a pty, across a real process restart |
| `run-live.sh` | how `live-restart.txt` was produced |
| `../../internal/sessionruntime/` | the record: store, migration, tests |
| `../../internal/ui/model/handoff_slice1_test.go` | the behaviour tests and the screenshot test |

Reproduce:

```sh
go test ./internal/sessionruntime -count=1
go test ./internal/ui/model -run 'TestSessionPlace|TestCloudWorkReadyNote' -count=1 -v
go test ./internal/ui/model -run TestHandoffSlice1Screenshots -count=1   # writes frames/
python3 artifacts/render_tui.py --pattern 'tui-handoff1*.json' artifacts/handoff-proof/slice1/frames
python3 artifacts/render_flow.py artifacts/handoff-proof/slice1/flow.json \
  --out artifacts/handoff-proof/slice1/handoff-slice1.gif
```

## What the frames are

Each frame is the production `UI.View()`, rendered headlessly at 140x45 through
the same screenshot harness the repo uses for other TUI proofs — not a mockup
and not a description. The reload frame is built the way a restart builds it: a
**new** UI and a **new** store over the **same** data directory, hydrated only
by `loadSessionRuntime`, which is exactly what `loadSessionMsg` dispatches at
startup.

1. `LOCAL` — a session with no cloud record. The badge is present, not absent:
   "local" and "cloud" are otherwise indistinguishable.
2. `CLOUD · 3f2a1b9c` — after `/cloud on` and a recorded cloud session. The
   suffix is the cloud session id, the only machine identity Star actually
   knows for an ephemeral orb.
3. `CLOUD · 3f2a1b9c` again — after the reload. Same badge, new process state.
4. The closing note of a cloud turn: *Cloud work is ready on the cloud machine.
   Use `/cloud push` to commit and push it, or tell me the branch you want.*
   The frame's text is `cloud.CloudWorkReadyNote` itself, so the picture cannot
   drift from what the runner writes.

## What `live-restart.txt` adds

The GIF is a rendered state machine. `live-restart.txt` is the built
`star-core` binary in a real pty (tmux 140x45), against a throwaway project:

- a session whose stored place is `local` shows `LOCAL`;
- typing `/cloud` in the composer shows `CLOUD` **and** writes
  `where_='cloud'` (with `origin` = this host) to `session_runtime`;
- killing the process and starting a new one shows `CLOUD` again, from the
  database only;
- a row carrying a cloud session id shows `CLOUD · 3f2a1b9c`.

It also shows the migration applied on a real data directory: `session_runtime`
appears in `crush.db` the first time the binary opens it.

## What this proves, and what it does not

**Proves.** The place a session runs is persisted per session, survives a real
process restart, and is what the badge shows; the record is written by `/cloud`
and by a cloud turn starting; a session with no record is honestly local; the
end-of-turn note names a command the composer handles, and the old `/push` is
confirmed dead by test.

**Does not prove.** No cloud turn was run: no orb, relay, or sign-in was
contacted, so `CLOUD` here is the recorded place, not a verified live
attachment, and the machine suffix is a cloud session id from the database
rather than one observed from a runner. The end-of-turn note is proved by the
rendered frame and by test, not by a live cloud turn. In client/server mode the
badge is deliberately blank (`PlaceUnknown`): the record lives with the session
database on the server and carrying it over the wire is a protocol change this
slice does not make. The GIF is a render of real UI views, not a screen
recording.
