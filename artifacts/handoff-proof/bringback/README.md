# Bring Back, driven through the real TUI

`Bring Back to Laptop` used to wake a fresh, clean cloud workspace instead of the
machine that held the handoff tree. The cloud machine never applied the bundle,
never installed the return snapshotter, and the palette then sat on
"Bringing this session's working tree back from the cloud…" with no error, no
progress and no timeout. This directory is the proof that the fix works through
the same path the bug was found on: the real `star-core` TUI in a real pty,
palette clicks, a real Deca runner.

* Branch: `fix/handoff-bringback-target` (never main)
* Commits:
  * `516f28372` fix(handoff): pin Bring Back to the cloud session that holds the tree
  * `9925ab7b3` fix(handoff): never publish a fresh wake as this session's work
  * `7f2c0a8bb` fix(cloud): give a cold runner time to boot before it answers initialize
* Binary: `bin/star-core` built from `7f2c0a8bb` with Go 1.27.4
* Model: `deca-2.6-mini` via Deca (`https://api.genlabs.dev/deca/v1`) only
* Recorded: 2026-12-07, against the real Agent Jobs API and the real handoff
  branches on `GenLabsAI/star`

## What was wrong

1. **The cloud machine never held the tree.** The generated setup script ran the
   project's `.agents/setup` inline in the same `set -eu` shell. The proving
   checkout's stub `.agents/setup` (`#!/bin/sh` + `exit 0`) ended the generated
   script before the handoff apply block, so nothing was applied and
   `.git/star-handoff/return.sh` was never installed. The wake turn reported a
   clean checkout at `22f9967`, and `star/return/<id>` was never created.
   The project hook is now composed in a subshell, so the Star steps always run.
2. **Nothing pinned the wake to the recorded machine.** The wake path never
   checked `session_runtime.cloud_session_id`, so a chat-affine session whose orb
   was reaped came back as a fresh sandbox and looked healthy. `RunOptions
   .ExpectCloudSession` plus `cloud.ErrCloudSessionGone` are now checked on the
   turn, on a recreate and on the promptless settle, and
   `AgentHandoffToLocal` pins the target from `session_runtime`.
3. **The trip had no end.** It is now bounded (3 minutes for the trip, 60
   seconds for the settle), cancellable with esc, and a second click while one
   is in flight is refused.
4. **Safety did not regress.** The lease and epoch guard are untouched; the
   laptop additionally refuses a snapshot whose handoff id is not the one its
   lease names, and the return snapshotter refuses a checkout with no
   `.git/star-handoff-applied` marker (a fresh wake cannot be published as this
   session's work).
5. **A cold runner lost the first turn.** It answers `initialize` only after it
   has booted, cloned and applied the handoff, which took more than the 45s
   bound that fits a resumed runner; the first cloud turn of a handoff ended
   with no frames at all (see `return-partial-run3`). A cold turn now gets four
   minutes and a resumed one keeps 45 seconds.

## The recordings

Both runs are the real program: `record_bringback.py` forks `bin/star-core` into
a pty, writes real key bytes, and keeps every byte the program emitted
(`capture.cast`), a labelled still per step (`frames/`), and a timestamped
`timeline.json`. The cloud side is a real Deca runner doing real work on the
real handoff git branches. Secrets come from the environment only; `meta.json`
records the variable names, never their values.

### `return/` — the return trip works

238.7s, 24 frames, 1.1 MB of pty output.

| t | what happened |
| --- | --- |
| 11.0 | `Hand Off to Cloud` from the palette — "Bundling this session's working tree…" |
| 12.5 | "Working tree published: 2200 tracked, 2 untracked" (`ho_c7b4dda7a`) |
| 18.5 | the session's own CLOUD badge (`CLOUD · a849c523`) |
| 48.1 | the cloud turn is prompted; the cold orb applies the handoff (`2200 tracked, 2 untracked entries`) |
| 158.5 | the cloud turn ends in 1m42s with `DONE` and "Cloud work is ready on the cloud machine" |
| 170.4 | palette → `Bring Back to Laptop` |
| 171.6 | "Bringing this session's working tree back from the cloud…" |
| 222.4 | **"Working tree brought back: 2200 tracked, 3 untracked, 0 deleted (handoff ho_2409659cc)"**, badge `LOCAL` |

The two ids are different on purpose: `ho_c7b4dda7a` is the outbound handoff
that travelled to the cloud, and `ho_2409659cc` is the *rebuilt* bundle
`BuildReturnBundle` mints from the return snapshot, so the final toast names
the return bundle. An earlier version of this table printed the outbound id
twice, which hid that the round trip renames the handoff.

`laptop-tree.txt` is the laptop's own git afterwards, not the screen:

```
 M NOTES.md
 M README.md
?? .agents/setup
?? cloud-note.txt
?? laptop-note.txt
```

`NOTES.md` carries the line the cloud agent wrote
(`cloud edit: this line was written on the cloud machine.`) and
`cloud-note.txt` is the file it created there. The trip took 51 seconds.

### `gone/` — a machine that is gone is a named failure

120.1s, 18 frames.

| t | what happened |
| --- | --- |
| 12.0 | tree published (`ho_c7b4dda…`), CLOUD badge |
| 97.8 | the cloud turn ends in 48s with `DONE` and "Cloud work is ready" |
| 101.6 | the cloud session Star recorded (`fee76481-…`) is deleted through the API (HTTP 200) |
| 103.5 | palette → `Bring Back to Laptop` |
| 104.7 | "Bringing this session's working tree back from the cloud…" |
| 110.9 | **`ERROR  Bring Back could not attach to the cloud session that holds handoff ho_c7b4dda…`** |

The status row truncates it; the full message, from `returnTargetError`
wrapping `cloud.ErrCloudSessionGone`, is:

> Bring Back could not attach to the cloud session that holds handoff
> `ho_c7b4dda7a`: the cloud machine that held this session is gone: expected
> session `fee76481`, the platform offered `afaeb33a`. The tree is still on its
> handoff branch, but nothing can be snapshotted from a fresh workspace. Run
> Hand Off to Cloud to publish this laptop's tree to a new cloud machine, or
> Reclaim to keep editing here; nothing was applied

That "the platform offered `afaeb33a`" is the bug itself: after the delete the
API handed back a different, fresh machine, and Bring Back refused it instead of
prompting it and waiting forever.

It ended in 6.2 seconds instead of hanging. The laptop tree is untouched (no
`NOTES.md` change, no `cloud-note.txt`), and `session-runtime.json` shows the
session still `where: cloud`, `state: moving` — nothing was silently claimed.

### What the stale-snapshot frame actually shows

Both `gone/` runs start from a cache that holds the *older* epoch-1 outbound
bundle while the handoff has moved to epoch 2 with a return snapshot. The
cloud setup refuses the outbound bundle and restores the newer snapshot:

> the outbound tree is stale (this bundle is epoch 1, the handoff reached epoch 2
> with snapshot `5cd50959…`), refusing to replay it. Restoring the newer snapshot
> instead.

An earlier version of this README captioned that as "the epoch guard doing
its job". It is the opposite: the only way an epoch-2 snapshot existed on the
branch for a handoff this run had just published was that the publish-time
clear never ran (the delete push had no credential). The frame is evidence of
the bug the review filed as S2, and of an epoch-2 snapshot being accepted for
a hold that did not produce it (S1, S4). It is kept because it is the clearest
recording of the problem; it is not evidence that the guard worked.
(`gone/frames/17-bring-back-gone-gone.txt`.)

### The short terminals

`return/frames/21-short-palette-100x24.txt` and
`return/frames/24-short-palette-80x20.txt` are the palette at the two sizes the
click-through complained about. The modal now stops above the status row (the
`LOCAL · hints` row is fully readable) and the backdrop is blank, so no chat text
shows beside it.

## What this does not show

* The "session gone" case is a deleted cloud session (the same state from Star's
  side: the recorded id no longer resolves), not an orb that expired on its own.
* The read-only-git-token path — "the cloud machine's git credential cannot
  push" — is not recorded; only the code path that reports it.
* Cancelling mid-trip with esc is covered by the model tests, not recorded here.
* At 80x20 the palette body still clips the last commands (`Bring Back` sits below
  the fold on that height); the footer and the status row stay visible. That
  clipping predates this change and was not fixed.
* The stills are pyte text frames, not pixel screenshots.

## Reproducing

```sh
# build the TUI
go build -o bin/star-core .

# a throwaway clone with the dirty laptop tree the proof uses
git clone --depth=1 -b fix/handoff-bringback-target <origin> tui-laptop
cd tui-laptop
printf '\nlaptop edit: this line was written on the laptop before the handoff.\n' >> README.md
printf 'untracked note from the laptop\n' > laptop-note.txt
printf '#!/bin/sh\nexit 0\n' > .agents/setup
cd ..

set -a; . ./.env.local; set +a
export DECA_SESSION_ID=<deca session id>
python3 artifacts/handoff-proof/bringback/record_bringback.py \
  --binary bin/star-core --workdir tui-laptop --run return \
  --out artifacts/handoff-proof/bringback/return
```

`--run gone` does the same then deletes `session_runtime.cloud_session_id`
through the Agent Jobs API before clicking Bring Back.

`return-partial-run1/`, `return-run2/`, `return-partial-run3/` and
`gone-partial-run1/` are earlier attempts kept because they are the evidence for
the two bugs found on the way: a turn that ends with no frames at all on a cold
runner, and a recorder that mistook the prompt text for the model's answer.
