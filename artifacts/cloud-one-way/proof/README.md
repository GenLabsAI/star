# /cloud one-way: proof run

Branch: `feat/cloud-one-way`
Commit: `d3c3601ff` (base of the run: `7589d60c9`, which the moved tree records)

A real Star TUI on a laptop tree: one local turn, an uncommitted edit, two
untracked files and one deleted tracked file, then `/cloud`, then a prompt
typed in the same thread.

## Frames

- `frame-01-laptop-tree.png` — before anything: the tree is dirty
  (`M README.md`, `D news/less-noise.md`, `?? proof-cloud/`).
- `frame-02-local-turn-done.png` — the local turn answered in 7 s.
- `frame-03-moved-to-cloud.png` — `/cloud move`, no dialog:
  `OKAY! This thread moved to the cloud: 2 changed, 2 new, 1 deleted. Keep
  typing here.` and the badge is `CLOUD`. The session is the same row in
  the store; `session_runtime` has `where=cloud`, `handoff_id=ho_a62bfc1e68c243efaaa6dd8c0f818fa1`.
- `frame-04-applied-on-clean-machine.png` — the setup script the moved
  tree sends, run on a clean machine with a fresh home: clone in 5 s,
  apply in 34 s, and the worktree ends at exactly
  `M README.md`, `D news/less-noise.md`, `?? proof-cloud/`, with
  `PLUMERIA-9F3C` in `proof-cloud/codeword.txt`.

## Transport

The published handoff branch is
`star/handoff/ho_a62bfc1e68c243efaaa6dd8c0f818fa1` (commit `0167ff818`).
Its sidecars record the exact tree:

```
 M README.md
 D news/less-noise.md
?? proof-cloud/codeword.txt
?? proof-cloud/notes.md
```

with sha256 for both untracked files and `news/less-noise.md` in
`deleted.txt`.

## What did not happen

The cloud turn that follows the move never started. Three cloud runs sat
in `Run ACP bridge` for 15+ minutes and no frame reached the viewer:

- `48906252626` (proof run, 3 s readiness grace)
- `48908928051` (same run after the readiness fix, 12 min grace)
- `48910721773` (rerun of the same run)

The same setup script takes 39 s on a clean machine (frame 04), so the
setup is not the blocker. Star's log for each run ends at
`Cloud relay stream open`; no readiness frame, no error, no reconnect.
