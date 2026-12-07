# Stack runtime pass: the handoff chain merged and driven for real

`docs/pr-stack.md` proves the 12-layer stack merges and builds. It does not
prove the merged whole still does the thing a user does. This directory is one
runtime pass of the nine handoff layers (memory and repo-guard left out, as
asked), built as local merges on **`verify/stack-runtime`**, then driven through
the real Bubble Tea TUI: laptop tree → Hand Off to Cloud → a real
`deca-2.6-mini` cloud turn that edits the tree → Bring Back to Laptop, with the
returned tree checked by porcelain and content hashes.

- Branch: `verify/stack-runtime` (never `main`)
- Base: `origin/main` `918dea02` (`feat(memory): give the agent durable memory it can write itself`)
- Stack tip before this documentation commit: `a8a26e57`
- Toolchain: `go1.27.4 linux/amd64`, `CGO_ENABLED=0`, `GOEXPERIMENT=greenteagc`
- Recorded: 2026-12-07, against the real Deca Agent API, the real ACP runner
  and the real handoff git branches on `GenLabsAI/star`

## The stack as merged

Nine real `git merge --no-ff`, in the doc's order, each exited 0 with no
conflicts:

```
90aeb433 stack: L0 feat/local-cloud-handoff-design-revised
dd655ef2 stack: L1 feat/handoff-slice1
c2f8ecc2 stack: L2 feat/handoff-slice2
9e9d8b9f stack: L3 fix/worktree-path-mock
e867268a stack: L4 feat/handoff-slice3
48d1eac9 stack: L5 feat/handoff-slice4
5cad31fc stack: L6 feat/handoff-tui-proof
8465dce6 stack: L7 fix/handoff-bringback-target
a8a26e57 stack: L8 fix/handoff-review-findings
```

`go build ./...` passes. `go test` passes, one package at a time (repo rule),
for `internal/{handoff,cloud,sessionruntime,workspace,app,worktree,config,
agent/tools,preview,preview/edge,preview/publisher,ui/model,ui/dialog}` and
`go run ./tools/splashguard` reports `splash contract: ok`. Full log and exit
codes: `stack-build.txt`.

`internal/agent` fails on this host and only for an environmental reason:
`common_test.go:66` hardcodes `/tmp/crush-test/<name>` and that directory
belongs to another chat's user (`mkdir ...: permission denied`). It fails the
same way on unmodified `main`; it is not a stack result. The exact error and
ownership evidence are in `stack-build.txt`.

## The trip that was driven

Real `star-core` in a real pty, real key bytes, a real `deca-2.6-mini` model
turn on a real cloud machine. The pty stream is the authority (`run2/capture.cast`);
`run2/handoff-stack-runtime.mp4` and `.gif` are that stream replayed, not a
re-enactment.

| t (s) | what happened |
| --- | --- |
| 11.0 | palette → `Hand Off to Cloud`: "Bundling this session's working tree for the cloud…" |
| 13.5 | "Working tree published: 2326 tracked, 2 untracked, 0 deleted (handoff ho_d07e92dc9)" |
| 19.5 | the session's own `CLOUD` badge |
| 52.9 | the prompt is submitted (typing it took the time before this) |
| 153.2 | the cloud turn ends in 1m35s with `DONE` and "Cloud work is ready on the cloud machine"; badge `CLOUD · 10c1431d` |
| 156.3 | palette → `Bring Back to Laptop`: "Bringing this session's working tree back from the cloud…" |
| 207.6 | "Working tree brought back: 2326 tracked, 3 untracked, 0 deleted (handoff ho_e8398076b)", badge `LOCAL` |

Total 216.75s, 17 labelled frames, 1,017,680 bytes of pty output.

The cloud turn's own command changed `NOTES.md` and created `cloud-note.txt`
on the cloud machine. Both are on the laptop afterwards.

The real cloud session was `10c1431d-d1db-4c1f-b8ea-5f67870f66de`
(`cloud-session.txt` has the log lines and the termination receipt). The
outbound handoff is `ho_d07e92dc9dffc7a4b424f26e9018fe5b`; the return bundle
is `ho_e8398076b6297cddc9c8a95cfccb878b`, which is what the toast and
`session_runtime.handoff_id` both name, with `where_ = local, state = idle`.

## The hash proof

`run2/hash-compare.txt` is the text log. The return ref
`refs/heads/star/return/ho_d07e92dc9dffc7a4b424f26e9018fe5b` is a bundle-only
snapshot commit (`9ac716d9`, "Star handoff … return snapshot") whose tree holds
the tracked deltas in `.star/handoff/tree.pack` and the untracked files in
`.star/handoff/untracked.tar`. `compare_return_bundle.py` indexes that thin
pack, walks its trees, and compares:

```
NOTES.md       laptop b682c0d6f9317a605b9ed6b8d43ff342fb6239fa
               cloud  b682c0d6f9317a605b9ed6b8d43ff342fb6239fa  MATCH
README.md      laptop b00c4ea987bf9a31dc736cc567a0d4e29b967e5e
               cloud  b00c4ea987bf9a31dc736cc567a0d4e29b967e5e  MATCH

.agents/setup   sha256 306c6ca7…  MATCH   (present before the trip)
laptop-note.txt sha256 2d78dee7…  MATCH   (present before the trip)
cloud-note.txt  sha256 fa11c069…  MATCH   (created on the cloud machine)
```

Porcelain, before → after:

```
 M README.md          →   M NOTES.md
?? .agents/setup      →   M README.md
?? laptop-note.txt    →  ?? .agents/setup
                      →  ?? cloud-note.txt
                      →  ?? laptop-note.txt
```

**RESULT: PASS.** The laptop's bytes after Bring Back are the cloud machine's
bytes, and the cloud edit is on the laptop.

## What is in here

```
README.md                     this file
record_stack_runtime.py       pty driver: publish, cloud turn, bring back
compare_return_bundle.py      return-bundle → laptop hash comparison
run2/capture.cast             raw asciicast v2 of the real session (authority)
run2/handoff-stack-runtime.mp4   replay of that stream, 140x45 terminal at 8fps
run2/handoff-stack-runtime.gif   the same, smaller
run2/stills/                  one PNG per labelled frame
run2/frames/                  the same frames as text
run2/timeline.json            every key sent and every frame, with times
run2/laptop-before.{txt,json} laptop git state before the trip
run2/laptop-after.{txt,json}  laptop git state after the trip
run2/hash-compare.txt         the before/after comparison above
stack-build.txt               merge list, build, per-package tests, splashguard
cloud-session.txt             the cloud session id, log lines and termination
```

## Substitutions (all of them)

1. **Binary**: `star-core` (the Go core the launcher execs), built from this
   branch. The Rust launcher is not in the loop: `cargo` is not installed on
   this host. The splash and the launcher/core handshake are not exercised;
   `splashguard` still passes on the merged tree.
2. **Auth**: the project's `DECA_API_KEY` used as a Bearer key. The cloud
   session route accepted it (`POST /deca/v1/cloud/acp/session` → 200). There
   is no `DECA_SESSION_ID` web-session cookie for this project, so the cookie
   path the earlier `record_bringback.py` hard-required was not used; this
   driver accepts either credential. The model, gateway, runner and git
   branches are the real ones.
3. **`.agents/setup`**: a two-line stub (`#!/bin/sh` + `exit 0`) in the demo
   checkout, so the runner does not spend ten minutes on generated dependency
   setup. It is a documented product hook, it was used the same way in the
   earlier handoff proofs, and it rides along as an ordinary untracked file
   (and comes back as one).
4. **The cloud prompt** is a literal one-command instruction naming
   `/tmp/agent-workspace/star`; the model still decides to call the tool. No
   model was stubbed, scripted or recorded from a fixture.
5. **Recorder**: this directory has its own copy of the pty driver rather than
   reusing `record_bringback.py`, because that one refuses to start without
   `DECA_SESSION_ID` and its comparison read the screen. Same pty, same
   keystrokes, same raw-byte capture.
6. **Video**: rendered with the ffmpeg bundled in the `imageio-ffmpeg` wheel
   (no system ffmpeg here). Idle spans over 3s are shortened at 8fps; the cast
   and `timeline.json` keep the real timestamps.
7. **What was not driven**: reclaim, the second-handoff refusal, the
   "cloud session gone" refusal, lease expiry, and the side-worktree path.
   This pass is the one round trip, because that is the path the earlier
   slices disagreed about. Those cases remain covered by tests, not by this
   recording.

Two driver bugs were found and fixed *in this harness* during the pass, and
they are worth naming so nobody repeats them: the publish toast prints a
**short** handoff id while the return ref carries the full one (compare by
prefix, never by a guessed value), and the return ref is a **bundle-only**
commit whose diff against its parent is "every file deleted", so comparing a
laptop with `git ls-tree` of that commit proves nothing. The first attempt's
comparison was invalid for both reasons and its artefacts were deleted; the
recording kept here is a second, complete trip.

## What broke in the merge

Nothing was found that is broken in the merged stack and not on the individual
branches. All nine merges were clean, the merged tree builds, every handoff
package passes, and the end-to-end trip completed with matching hashes on the
first full attempt. The one regression the stack doc already names — slice 2's
`worktree.Manager.Path` leaving the `internal/agent/tools` mock uncompilable —
is closed by L3 as designed (`internal/agent/tools` passes here).

## What a human still needs to decide

- **Merge the stack in the doc's order** (with `fix/worktree-path-mock` between
  L2 and L4), and decide the PR bases exactly as `docs/pr-stack.md` proposes.
  This pass does not change that order.
- **Memory and repo-guard** were deliberately left out of this branch; they
  still need their own pass or an explicit decision to merge them separately.
- **`internal/agent`'s hardcoded fixture root** (`/tmp/crush-test`) is a real
  portability defect on hosts where `/tmp` is shared. It is unrelated to this
  stack, but it hides every later regression in that package; fixing it is a
  separate change someone should own.
- **Slice 4's promptless snapshot trigger** was measured and deliberately not
  adopted. This run used the wake turn; the settle path was not the one that
  produced the return.
- **The `gone`/reclaim/lease-expiry paths** are still test-only. If the stack is
  merged, someone should decide whether that is acceptable for the first
  release or whether those need their own recorded pass.

## Reproducing

```sh
# a fresh clone, the nine merges
git clone https://github.com/GenLabsAI/star.git /tmp/verify-stack
cd /tmp/verify-stack && git checkout -B stack origin/main
for b in feat/local-cloud-handoff-design-revised feat/handoff-slice1 \
         feat/handoff-slice2 fix/worktree-path-mock feat/handoff-slice3 \
         feat/handoff-slice4 feat/handoff-tui-proof \
         fix/handoff-bringback-target fix/handoff-review-findings; do
  git merge --no-ff -m "stack: $b" "origin/$b" || break
done
CGO_ENABLED=0 GOEXPERIMENT=greenteagc go build -o bin/star-core .
go build ./...

# a laptop checkout with the dirty tree the proof carries
git clone -b verify/stack-runtime https://github.com/GenLabsAI/star.git /tmp/tui-laptop
cd /tmp/tui-laptop
printf '\nlaptop edit: this line was written on the laptop before the handoff.\n' >> README.md
printf 'untracked note from the laptop\n' > laptop-note.txt
printf '#!/bin/sh\nexit 0\n' > .agents/setup && chmod +x .agents/setup

# the trip
set -a; . ./.env.local; set +a
python3 artifacts/handoff-proof/stack-runtime/record_stack_runtime.py \
  --binary /tmp/verify-stack/bin/star-core --workdir /tmp/tui-laptop \
  --out artifacts/handoff-proof/stack-runtime/run2

# the video
python3 artifacts/handoff-proof/tui/render_cast.py \
  artifacts/handoff-proof/stack-runtime/run2/capture.cast \
  artifacts/handoff-proof/stack-runtime/run2/timeline.json \
  --out artifacts/handoff-proof/stack-runtime/run2/handoff-stack-runtime.mp4 \
  --gif artifacts/handoff-proof/stack-runtime/run2/handoff-stack-runtime.gif \
  --stills artifacts/handoff-proof/stack-runtime/run2/stills
```

`--compare-only` re-runs just the hash comparison for a finished run.
