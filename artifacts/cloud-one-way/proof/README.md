# /cloud one-way: live proof (issue #34)

Branch: `feat/cloud-one-way`
Commit: `a139e3d2c` (the binary and the cloned tree both came from this
commit)

A real Star TUI on a laptop checkout: three local turns, an uncommitted edit,
two untracked files and one deleted tracked file, then `/cloud`, then a cloud
prompt in the same thread. The live GenLabs API (`https://api.genlabs.dev`)
and a real cloud runner did the cloud turn. Nothing was mocked.

## What the user did

1. The local thread had unsaved work:
   ```
    M README.md
    D news/less-noise.md
   ?? proof-cloud/codeword.txt
   ?? proof-cloud/notes.md
   ```
2. Three local turns ran and were answered: the secret code `MANGO-34`, a
   bash tool call printing `LOCAL-TOOL-34`, and the favorite color `cobalt`.
3. Typed `/cloud` and pressed Enter. No other command, no dialog.
4. Kept typing in the same thread and asked the cloud agent to recall the
   three earlier facts and read the dirty tree.

## Frames

- `frame-01-laptop-tree.png` — the thread before the move, dirty tree.
- `frame-02-local-turn-1.png` — local turn 1 answered.
- `frame-03-local-turn-2.png` — local turn 2 ran the bash tool.
- `frame-04-local-turn-3.png` — local turn 3 answered.
- `frame-05-moved-to-cloud.png` — `/cloud` answered:
  `OKAY!  This thread moved to the cloud: 2 changed, 2 new, 1 deleted. Keep typing here.`
  and the badge is `CLOUD`.
- `frame-06-cloud-answer.png` — the cloud answer in the same thread:
  `MANGO-34`, `LOCAL-TOOL-34`, `cobalt`, `PLUMERIA-9F3C` from
  `proof-cloud/codeword.txt`, and `news/less-noise.md`, then `RECALLED`.
  The badge is `CLOUD · 11869148`.

The raw text frames, `run.txt`, `messages.txt` and `handoff-branches.txt` are
next to the PNGs. `messages.txt` shows one session row with all local and
cloud messages, and `session_runtime` with `where_=cloud`.

## What made the cloud turn start

The move itself worked before, but the first cloud turn after it never
started because Star waited up to 12 minutes for a readiness frame before
sending the runner config, and then only waited 45 seconds for the
`initialize` reply after the config started the handoff setup. The runner
runs the clone and handoff apply before it answers `initialize`, so that
reply took longer than 45 seconds.

`internal/cloud/runner.go` now uses the normal 3-second readiness grace and
waits up to 12 minutes for `initialize` when the turn carries a handoff.
`/cloud` also runs directly on Enter after typing it: the command palette
picks the exact `cloud` command instead of a longer fuzzy match.

## What did not change

The move is one way. The return path is removed; there is no Bring Back to
Laptop, no return branch and no cloud-to-laptop download.

## Reproduce

```
go build -o bin/star-core .
python3 artifacts/cloud-one-way/run_proof.py bin/star-core artifacts/cloud-one-way/proof
```
