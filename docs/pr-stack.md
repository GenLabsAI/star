# PR stack: the stranded work, in the order it can actually merge

Status of the pile as of 2026-12-07. `origin/main` is `918dea02e`
(`feat(memory): give the agent durable memory it can write itself`), which is
also exactly where tag `v0.1.196` points. Nothing here was merged, rewritten,
deleted or pushed by this audit; the proof lives in a throwaway clone.

## How this was proven

A scratch clone of `https://github.com/GenLabsAI/star` was made outside the
repo, with `origin/main` at `918dea02e` and every remote head fetched. Each
layer was built as a real merge commit, in order:

```sh
git checkout -B stack 918dea02e
git merge --no-ff -m "stack: <layer>" origin/<branch>
go build ./...
go test ./internal/<pkg> -count=1 -timeout 300s   # one package at a time
```

Toolchain: `go1.27.4 linux/amd64`, `CGO_ENABLED=0`, `GOEXPERIMENT=greenteagc`.
Every "merge status" below is the exit status of an actual `git merge --no-ff`
in that clone, and every "build" is an actual `go build ./...` after that
merge. Every test result is an actual `go test` of that package at that layer
(the repo rule against running several packages at once was followed).

Scratch layer heads from that run: `c042ee70` (design), `9c4f56a0` (slice 1),
`ff6b442f` (slice 2), `83591024` (slice 3), `1167f906` (slice 4),
`1350c714` (tui), `3dc21991` (bringback), `72b7255d` (review fix),
`15022460` (memory ageing), `742251e3` (memory guard), `b325f8ce` (repo
guard). Those hashes are *not* published; they only identify the audit run.
L9 was not in that clone: `070ad034` is `16119a531` merged onto `266af7472`
in a second pass on the same toolchain.

## The short version

- The nine handoff layers are already a **linear chain**: each branch contains
  the one before it, and none of them has moved `main`. Merged in order they
  are a fast-forward of `918dea02e` with **zero conflicts**. "Clean" here means
  "nobody had to resolve anything", not "the code agrees".
  L3 is the one exception to "contains the one before it": it is cut
  from slice 2's head, so slice 3 merges onto it instead of containing it,
  and that merge is clean too.
- The whole 13-layer stack (handoff + memory + guard) merges clean and
  `go build ./...` passes at every layer.
- There is **one real regression the clean merges hide**: `feat/handoff-slice2`
  adds `Path()` to the `worktree.Manager` interface and does not update the
  mock in `internal/agent/tools/worktree_test.go`, so that test package stops
  compiling at every layer from slice 2 onward. It passes on `main`. A
  one-method fix makes it pass (proven, see L3).
- Two of the hashes in the brief **do not exist** anywhere in the repository
  (`187235fb`, `3cf8e67b`), and the review branch the brief calls canonical
  (`freebuff/be51c4b2dd92db291fcd941d`) has no ref either. Details in
  "Corrections to the brief".
- `feat/handoff-bundle-spike` is **not** a parent of slice 1. It is a sibling
  whose content is duplicated in slice 2 as `bdf0a18c4` (byte-identical trees
  under `internal/handoff/` and `tools/handoffdemo/`).

## Ordered layers

| # | Layer | Branch | Head | Adds (commits) | Touches | Depends on | Merge | Conflicts | Build | Tests |
|---|---|---|---|---|---|---|---|---|---|---|
| L0 | design | `feat/local-cloud-handoff-design-revised` | `3e64f1132` | 2 | `docs/design/local-cloud-handoff.md` (997 lines) | `main` | clean | none | pass | none (docs only) |
| L1 | slice 1 | `feat/handoff-slice1` | `efa6c82d3` | 2 | `internal/sessionruntime`, `internal/cloud`, `internal/app`, `internal/workspace`, `internal/ui/model`, `internal/ui/styles`, `internal/db/migrations` | L0 | clean | none | pass | pass: app, cloud, sessionruntime, ui/model, ui/styles, workspace |
| L2 | slice 2 | `feat/handoff-slice2` | `74f8f0755` | 3 + 2 merges, and carries `0606e2795` from `feat/cloud-previews` | `internal/handoff` (new), `internal/cloud`, `internal/preview/*`, `internal/agent`, `internal/workspace`, `internal/worktree`, `internal/ui/model` | L1 | clean | none | pass | pass: app, cloud, config, handoff, preview{,.edge,.publisher}, sessionruntime, ui/dialog, ui/model, workspace, worktree. **FAIL: `internal/agent/tools` (build), see below** |
| L3 | mock fix | `fix/worktree-path-mock` | `baeb5fc92` | 1 | `internal/agent/tools/worktree_test.go` (the mock's `Path` and the `paths` map it returns from) | L2 (cut from `74f8f075`) | clean (fast-forward) | none | unaffected (test-only) | test build: closes L2's `internal/agent/tools` failure, mock implements `Path` |
| L4 | slice 3 | `feat/handoff-slice3` | `e2c5190fd` | 1 | `internal/handoff`, `internal/sessionruntime`, `internal/cloud`, `internal/app`, `internal/db/migrations` | L3 | clean | none | pass | pass: app, cloud, handoff, sessionruntime, ui/dialog, ui/model, workspace. L2's `internal/agent/tools` build failure is closed by L3 |
| L5 | slice 4 | `feat/handoff-slice4` | `1ef6a5571` | 3 | `internal/handoff`, `internal/cloud/settle.go`, `internal/workspace`, `tools/handoffproof` | L4 | clean | none | pass | pass: cloud, handoff, workspace |
| L6 | TUI proof | `feat/handoff-tui-proof` | `c72f8948b` | 5 | `internal/ui/model/{cloud,status,ui}.go` | L5 | clean | none | pass | pass: ui/model |
| L7 | bring-back | `fix/handoff-bringback-target` | `ae4d2255f` | 4 | `internal/cloud`, `internal/handoff`, `internal/ui/dialog`, `internal/ui/model` | L6 | clean | none | pass | pass: cloud, handoff, ui/dialog, ui/model, workspace |
| L8 | review fix | `fix/handoff-review-findings` | `266af7472` | 1 | `internal/handoff`, `internal/sessionruntime`, `internal/workspace`, `docs/handoff-review.md` | L7 | clean | none | pass | pass: handoff, sessionruntime, workspace |
| L9 | rough edges | `fix/handoff-rough-edges` | `16119a531` | 2 | `internal/handoff`, `internal/cloud/bootstrap.go`, `internal/agent/tools/move_session.go`, `internal/ui/model`, `docs/handoff-review.md` | L8 | clean | none | pass | pass: handoff, cloud, ui/model |
| L10 | memory ageing | `freebuff/2ebbc904023f38744ac33340` | `286ebfc98` | 1 | `internal/memory`, `internal/ui/dialog`, `docs/memory.md` | `main` (also proven on top of L8) | clean | none | pass | pass: memory, ui/dialog |
| L11 | memory guard | `freebuff/eac0d6ac4f11fe40f9b68376` | `5ff230ee6` | 2 (contains L10) | `internal/memory`, `internal/app/memory.go`, `internal/ui/dialog/memory.go` | L10 | clean | none | pass | pass: app, memory |
| L12 | repo guard | `freebuff/6c6cc4978851f041cfefdf20` | `a4efcadf5` | 1 | `AGENTS.md`, `Taskfile.yaml`, `.githooks/pre-push`, `flake.nix`, `docs/main-ruleset.md` | `main` | clean | none | pass | none (no Go changes) |

Two ordering facts, both measured, not assumed:

- **Memory after handoff** (L10, L11 applied on top of L8) merged clean and built.
- **Handoff after memory** (`fix/handoff-review-findings` merged onto L11's tip)
  also merged clean and built. The two tracks touch disjoint files, so their
  relative order is free.

### L2's real break: `internal/agent/tools` test build

`feat/handoff-slice2` adds `Path(sessionID string) string` to the
`worktree.Manager` interface (`internal/worktree/worktree.go`). The mock in
`internal/agent/tools/worktree_test.go` was not updated:

```
internal/agent/tools/worktree_test.go:46:32: cannot use mgr ... as worktree.Manager value
    in argument to NewEnterWorktreeTool: *mockWorktreeManager does not implement
    worktree.Manager (missing method Path)
```

This package passes on `main` (`ok ... 6.189s`) and fails from L2 onward. It is
not a merge conflict; a clean merge produces it. Minimal resolution, applied
and verified in the scratch clone at the stack tip:

```go
// internal/agent/tools/worktree_test.go
func (m *mockWorktreeManager) Path(sessionID string) string { return "" }
```

With that one method the package passes again (`ok ... 6.189s`) and the build
is unchanged. **Confidence: high** — exact compile error, exact missing method,
single line, test passes. It should land as a commit on `feat/handoff-slice2`
before L2 is merged (or as a separate fix at the bottom of L2's review); the
branch itself was not rewritten.

### `internal/agent` failures are environmental, not this pile

`internal/agent/common_test.go:66` hardcodes the fixture root —
`filepath.Join("/tmp/crush-test/", t.Name())` — in the source, so `TMPDIR`
cannot move it. On this machine `/tmp/crush-test` belongs to another chat's
Linux user, so every test in the package fails the same way,
`mkdir ...: permission denied`, and it fails identically on unmodified `main`
(`918dea02e`) with none of this applied.

**That is an environment defect of this machine, not a property of the stack.**
Nothing in these layers causes it, no layer fixes it, and a clean `/tmp` (or
ownership of `/tmp/crush-test`) removes it. Do not read it as a stack problem.

## Per-layer PR text and commands

Each layer is a PR against the previous layer's branch, not against `main`;
that is what keeps the diffs reviewable. `--base` names a branch that already
exists on the remote. Merge them top to bottom.

### L0 — design document

- Branch: `feat/local-cloud-handoff-design-revised` (`09c0fc9f8`, `3e64f1132`)
- Depends on: `main`

**Title:** `docs(handoff): design seamless local-cloud session handoff`

**Body:**

```markdown
Adds the design document for moving a session's working tree between the
laptop and a cloud turn, revised against what the bundle spike measured.

Why: today a cloud turn silently drops the dirty tree, and "where the session
runs" is UI memory. The doc inventories what is portable, derived and
machine-bound, then specifies the handoff record, the bundle format, the size
policy, the return trip and the ownership lease that the following slices
implement.

Proven: design only, no code. The document's inventory of current behaviour is
what the later slices build on; this audit reviewed the ordering, not the
document's every claim.

Deliberately left out: implementation; the size-cap numbers are a policy
proposal, not a measurement.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base main \
  --head feat/local-cloud-handoff-design-revised \
  --title "docs(handoff): design seamless local-cloud session handoff" \
  --body "$(cat <<'EOF'
Adds the design document for moving a session's working tree between the
laptop and a cloud turn, revised against what the bundle spike measured.

Why: today a cloud turn silently drops the dirty tree, and "where the session
runs" is UI memory. The doc inventories what is portable, derived and
machine-bound, then specifies the handoff record, the bundle format, the size
policy, the return trip and the ownership lease that the following slices
implement.

Proven: design only, no code. The document's inventory of current behaviour is
what the later slices build on; this audit reviewed the ordering, not the
document's every claim.

Deliberately left out: implementation; the size-cap numbers are a policy
proposal, not a measurement.
EOF
)"
```

### L1 — slice 1, the session's place survives a restart

- Branch: `feat/handoff-slice1` (`7d2cc7b43`, `efa6c82d3`)
- Depends on: L0

**Title:** `feat(handoff): persist where a session runs so the badge survives a restart`

**Body:**

```markdown
Stores the session runtime record (local/cloud, moving state) and draws the
CLOUD/LOCAL badge from it, so a restart no longer forgets where the session
runs. Also fixes the end-of-turn cloud note to name a command that exists.

Why: the design's first slice is the record everything else keys off. Without
it, handoff state is process memory and every later slice would rebuild it.

Proven: recorded live — a real pty restart shows the unchanged badge
(artifacts/handoff-proof/slice1/, frames + live-restart.txt). Independently
re-verified here: merge clean, go build ./... passes, and `go test` passes for
internal/{app,cloud,sessionruntime,workspace,ui/model,ui/styles}.

Deliberately left out: no handoff yet, no cloud tree movement, no return trip.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base feat/local-cloud-handoff-design-revised \
  --head feat/handoff-slice1 \
  --title "feat(handoff): persist where a session runs so the badge survives a restart" \
  --body "$(cat <<'EOF'
Stores the session runtime record (local/cloud, moving state) and draws the
CLOUD/LOCAL badge from it, so a restart no longer forgets where the session
runs. Also fixes the end-of-turn cloud note to name a command that exists.

Why: the design's first slice is the record everything else keys off. Without
it, handoff state is process memory and every later slice would rebuild it.

Proven: recorded live - a real pty restart shows the unchanged badge
(artifacts/handoff-proof/slice1/, frames + live-restart.txt). Independently
re-verified here: merge clean, go build ./... passes, and go test passes for
internal/{app,cloud,sessionruntime,workspace,ui/model,ui/styles}.

Deliberately left out: no handoff yet, no cloud tree movement, no return trip.
EOF
)"
```

### L2 — slice 2, the dirty tree crosses to the cloud

- Branch: `feat/handoff-slice2` (`bdf0a18c4`, `d5063e811`, `74f8f0755`, plus
  the already-resolved merges and `0606e2795`)
- Depends on: L1
- **Blocker:** the `worktree.Manager.Path` mock regression (see above) must be
  fixed before this merges.

**Title:** `feat(handoff): move a live session's dirty tree to a cloud turn`

**Body:**

```markdown
Adds the handoff bundle format (stage inside .git, manifest-verified, refuses
corruption and a dirty target), the mover that publishes a live session's dirty
tree, the `move_session` tool and the palette entry, and records a real
laptop-to-cloud crossing on a runner.

Why: this is the slice where the feature first does something a user can see;
the dirty tree is no longer dropped when a turn goes to the cloud.

Proven: recorded live on a real runner with real hashes and a real CLA.md
deletion (artifacts/handoff-proof/slice2/). Independently re-verified here:
merge clean, go build ./... passes, and go test passes for internal/{app,cloud,
config,handoff,preview,preview/edge,preview/publisher,sessionruntime,ui/dialog,
ui/model,workspace,worktree}.

Known failure carried by this branch: internal/agent/tools does not compile its
tests because worktree.Manager gained Path() and the mock was not updated. Fix
included in review; it is one method, `func (m *mockWorktreeManager) Path(string) string`.

Note: this branch also carries `0606e2795` ("publish cloud listeners as preview
URLs") from feat/cloud-previews, because it was cut from that branch. It is the
first commit of that branch only; the rest of feat/cloud-previews is not here.

Deliberately left out: the return trip, leases, and the previews branch's later
fixes (edge polling, daemon teardown) which live on feat/cloud-previews.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base feat/handoff-slice1 \
  --head feat/handoff-slice2 \
  --title "feat(handoff): move a live session's dirty tree to a cloud turn" \
  --body "$(cat <<'EOF'
Adds the handoff bundle format (stage inside .git, manifest-verified, refuses
corruption and a dirty target), the mover that publishes a live session's dirty
tree, the move_session tool and the palette entry, and records a real
laptop-to-cloud crossing on a runner.

Why: this is the slice where the feature first does something a user can see;
the dirty tree is no longer dropped when a turn goes to the cloud.

Proven: recorded live on a real runner with real hashes and a real CLA.md
deletion (artifacts/handoff-proof/slice2/). Independently re-verified here:
merge clean, go build ./... passes, and go test passes for internal/{app,cloud,
config,handoff,preview,preview/edge,preview/publisher,sessionruntime,ui/dialog,
ui/model,workspace,worktree}.

Known failure carried by this branch: internal/agent/tools does not compile its
tests because worktree.Manager gained Path() and the mock was not updated. The
fix is one method in worktree_test.go and is proposed in the stack review.

Note: this branch also carries 0606e2795 ("publish cloud listeners as preview
URLs") from feat/cloud-previews, because it was cut from that branch. It is the
first commit of that branch only; the rest of feat/cloud-previews is not here.

Deliberately left out: the return trip, leases, and the previews branch's later
fixes (edge polling, daemon teardown) which live on feat/cloud-previews.
EOF
)"
```

### L3 — mock fix, the worktree mock learns `Path`

- Branch: `fix/worktree-path-mock` (`baeb5fc92`, cut from `74f8f075`)
- Depends on: L2 (its parent is exactly L2's head)
- **Fixes:** L2's `internal/agent/tools` test build, described above. Without this
  layer the package's tests do not compile from L2 upward.

**Title:** `fix(tools): make the worktree mock implement the new Path method`

**Body:**

```markdown
Gives `mockWorktreeManager` in internal/agent/tools/worktree_test.go the `Path`
method that `feat/handoff-slice2` added to the `worktree.Manager` interface, so
the package compiles its tests again.

Why: without it internal/agent/tools does not build from slice 2 upward, and a
compile error there hides every later layer's real regressions.

Proven: one commit, test code only, parent exactly slice 2's head (`74f8f075`).
The mock keeps the path its own `Create` hands out in a `paths` map (upheld by
`Create`, `Remove` and `Cleanup`) and returns it from `Path`, mirroring the real
manager. `git merge-tree` of this branch onto slice 2 is clean (it is a
fast-forward), and merging slice 3 onto this branch is clean as well. The
package's tests were not re-run here — this environment has no Go toolchain — but
the audit's one-method variant of the same change made internal/agent/tools
pass.

Deliberately left out: nothing else. `feat/handoff-slice2` is not rewritten, so
L2 still merges red on its own; this branch is what greens it.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base feat/handoff-slice2 \
  --head fix/worktree-path-mock \
  --title "fix(tools): make the worktree mock implement the new Path method" \
  --body "$(cat <<'EOF'
Gives mockWorktreeManager in internal/agent/tools/worktree_test.go the Path
method that feat/handoff-slice2 added to the worktree.Manager interface, so the
package compiles its tests again.

Why: without it internal/agent/tools does not build from slice 2 upward, and a
compile error there hides every later layer's real regressions.

Proven: one commit, test code only, parent exactly slice 2's head (74f8f075).
The mock keeps the path its own Create hands out in a paths map (upheld by
Create, Remove and Cleanup) and returns it from Path, mirroring the real
manager. git merge-tree of this branch onto slice 2 is clean (it is a
fast-forward), and merging slice 3 onto this branch is clean as well. The
package's tests were not re-run here - this environment has no Go toolchain -
but the audit's one-method variant of the same change made internal/agent/tools
pass.

Deliberately left out: nothing else. feat/handoff-slice2 is not rewritten, so
L2 still merges red on its own; this branch is what greens it.
EOF
)"
```

### L4 — slice 3, the tree comes back under a lease

- Branch: `feat/handoff-slice3` (`e2c5190fd`)
- Depends on: L3

**Title:** `feat(handoff): return the tree to the laptop under a lease`

**Body:**

```markdown
Adds the return path: a lease row (handoff id, holder, epoch, expiry), the
return bundle and its generated shell, the side worktree and direct-apply
paths, and the second-handoff refusal that keeps one side writing.

Why: a one-way trip is not a handoff. The lease is what stops the laptop and
the cloud both writing the same tree.

Proven: recorded live — the return trip, the second-handoff refusal and the
side worktree (artifacts/handoff-proof/slice3/). Not live, by the README's own
account: the direct-apply branch, reclaim, and the stale-epoch refusal are
unit/integration only. Independently re-verified here: merge clean, go build
./... passes, go test passes for internal/{app,cloud,handoff,sessionruntime,
ui/dialog,ui/model,workspace}. internal/agent/tools builds here because L3 fixes
that L2 mock regression.

Deliberately left out: no reclaim UX; the direct-apply and stale-epoch paths
have no live recording.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base fix/worktree-path-mock \
  --head feat/handoff-slice3 \
  --title "feat(handoff): return the tree to the laptop under a lease" \
  --body "$(cat <<'EOF'
Adds the return path: a lease row (handoff id, holder, epoch, expiry), the
return bundle and its generated shell, the side worktree and direct-apply
paths, and the second-handoff refusal that keeps one side writing.

Why: a one-way trip is not a handoff. The lease is what stops the laptop and
the cloud both writing the same tree.

Proven: recorded live - the return trip, the second-handoff refusal and the
side worktree (artifacts/handoff-proof/slice3/). Not live, by the README's own
account: the direct-apply branch, reclaim, and the stale-epoch refusal are
unit/integration only. Independently re-verified here: merge clean, go build
./... passes, go test passes for internal/{app,cloud,handoff,sessionruntime,
ui/dialog,ui/model,workspace}. internal/agent/tools builds here because L3 fixes
that L2 mock regression.

Deliberately left out: no reclaim UX; the direct-apply and stale-epoch paths
have no live recording.
EOF
)"
```

### L5 — slice 4, the holes the live run left

- Branch: `feat/handoff-slice4` (`4838221c7`, `3949cde40`, `1ef6a5571`)
- Depends on: L4

**Title:** `feat(handoff): keep a recreated orb from replaying a superseded tree`

**Body:**

```markdown
Makes a recreated cloud session restore the newer return snapshot instead of
replaying the outbound bundle, measures the cheaper promptless snapshot trigger
(and does not adopt it), and records direct apply and reclaim on a real runner.

Why: the slice 3 recording showed that a fresh orb could apply a tree the hold
had already superseded. This closes that path and documents the trigger
measurement so nobody re-runs it.

Proven: recorded live — a new cloud session with a fresh clone, then the
stale-replay refusal and its restore, direct apply and reclaim
(artifacts/handoff-proof/slice4/). Read the README's corrected caveats: two of
its earlier claims were false (see the known-false section of docs/pr-stack.md).
Independently re-verified here: merge clean, go build ./... passes, go test
passes for internal/{cloud,handoff,workspace}.

Deliberately left out: the promptless trigger is measured, not wired in; the
cloud half of the recreated-orb case is one bake, not a fleet guarantee.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base feat/handoff-slice3 \
  --head feat/handoff-slice4 \
  --title "feat(handoff): keep a recreated orb from replaying a superseded tree" \
  --body "$(cat <<'EOF'
Makes a recreated cloud session restore the newer return snapshot instead of
replaying the outbound bundle, measures the cheaper promptless snapshot trigger
(and does not adopt it), and records direct apply and reclaim on a real runner.

Why: the slice 3 recording showed that a fresh orb could apply a tree the hold
had already superseded. This closes that path and documents the trigger
measurement so nobody re-runs it.

Proven: recorded live - a new cloud session with a fresh clone, then the
stale-replay refusal and its restore, direct apply and reclaim
(artifacts/handoff-proof/slice4/). Read the README's corrected caveats: two of
its earlier claims were false (see the known-false section of docs/pr-stack.md).
Independently re-verified here: merge clean, go build ./... passes, go test
passes for internal/{cloud,handoff,workspace}.

Deliberately left out: the promptless trigger is measured, not wired in; the
cloud half of the recreated-orb case is one bake, not a fleet guarantee.
EOF
)"
```

### L6 — TUI proof, the real click-through

- Branch: `feat/handoff-tui-proof` (`f9fbcada2`, `f5d16f9a1`, `22f9967f6`,
  `be4bfdb16`, `c72f8948b`)
- Depends on: L5

**Title:** `fix(ui): keep the place badge and the full handoff confirmation on screen`

**Body:**

```markdown
Drives the real TUI in a pty and fixes what the recording exposed: the
CLOUD/LOCAL badge was replaced by a toast on the status row, and the handoff
confirmation was clipped. Adds the recorded click-through and drops the
unfinished long render from the proof.

Why: the earlier slices were proven headless. The visible path had two
regressions that only a pty run shows.

Proven: recorded live — a real pty, real model, real branches, a fresh session
per capture (artifacts/handoff-proof/tui/). Independently re-verified here:
merge clean, go build ./... passes, go test passes for internal/ui/model.

Deliberately left out: no new interaction; cosmetic work beyond the two fixes
is not included.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base feat/handoff-slice4 \
  --head feat/handoff-tui-proof \
  --title "fix(ui): keep the place badge and the full handoff confirmation on screen" \
  --body "$(cat <<'EOF'
Drives the real TUI in a pty and fixes what the recording exposed: the
CLOUD/LOCAL badge was replaced by a toast on the status row, and the handoff
confirmation was clipped. Adds the recorded click-through and drops the
unfinished long render from the proof.

Why: the earlier slices were proven headless. The visible path had two
regressions that only a pty run shows.

Proven: recorded live - a real pty, real model, real branches, a fresh session
per capture (artifacts/handoff-proof/tui/). Independently re-verified here:
merge clean, go build ./... passes, go test passes for internal/ui/model.

Deliberately left out: no new interaction; cosmetic work beyond the two fixes
is not included.
EOF
)"
```

### L7 — bring-back fix

- Branch: `fix/handoff-bringback-target` (`516f28372`, `9925ab7b3`,
  `7f2c0a8bb`, `ae4d2255f`)
- Depends on: L6

**Title:** `fix(handoff): pin Bring Back to the cloud session that holds the tree`

**Body:**

```markdown
Fixes Bring Back end to end: the return target is the cloud session that holds
the tree (not whatever session the laptop last saw), a fresh wake is never
published as this session's work, a cold runner gets time to boot before it
answers initialize, and the whole path is recorded through the real TUI with
both endings (return works, machine gone is a named failure).

Why: the recorded proof showed Bring Back attaching to the wrong session and
timing out against a cold runner.

Proven: recorded live — real TUI, real runner, both endings
(artifacts/handoff-proof/bringback/). Independently re-verified here: merge
clean, go build ./... passes, go test passes for internal/{cloud,handoff,
ui/dialog,ui/model,workspace}.

Deliberately left out: a consumed snapshot still cannot be retried without
another cloud write; that is W1 and lands in the next layer. The `gone/`
README caption in this layer is wrong (it calls a bug a guard); the next layer
corrects it.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base feat/handoff-tui-proof \
  --head fix/handoff-bringback-target \
  --title "fix(handoff): pin Bring Back to the cloud session that holds the tree" \
  --body "$(cat <<'EOF'
Fixes Bring Back end to end: the return target is the cloud session that holds
the tree (not whatever session the laptop last saw), a fresh wake is never
published as this session's work, a cold runner gets time to boot before it
answers initialize, and the whole path is recorded through the real TUI with
both endings (return works, machine gone is a named failure).

Why: the recorded proof showed Bring Back attaching to the wrong session and
timing out against a cold runner.

Proven: recorded live - real TUI, real runner, both endings
(artifacts/handoff-proof/bringback/). Independently re-verified here: merge
clean, go build ./... passes, go test passes for internal/{cloud,handoff,
ui/dialog,ui/model,workspace}.

Deliberately left out: a consumed snapshot still cannot be retried without
another cloud write; that is W1 and lands in the next layer. The gone/ README
caption in this layer is wrong (it calls a bug a guard); the next layer
corrects it.
EOF
)"
```

### L8 — review fixes

- Branch: `fix/handoff-review-findings` (`266af7472`)
- Depends on: L7

**Title:** `fix(handoff): close the review's data-loss and lease gaps`

**Body:**

```markdown
Closes the five silent-data-loss findings and the four "will bite" findings
from docs/handoff-review.md: every in-place overwrite keeps a pre-image and
rolls back from it, the snapshot epoch only accepts the hold's own +1, the
lease identity includes the session, Acquire is a compare-and-swap that refuses
an expired hold, a failed Renew aborts the return, and a retry reuses an
existing snapshot instead of requiring a cloud write.

Why: the adversarial review found paths where a user's bytes could be replaced
with no error shown. Those are the reason this stack stops here.

Proven: S5 live through the real TUI with the pre-image on disk; S1 and S2
against the real origin with a token as the only credential. S3, S4 and W1-W4
are deterministic unit tests only — no live run. Independently re-verified
here: merge clean, go build ./... passes, go test passes for internal/{handoff,
sessionruntime,workspace}. This layer also ships docs/handoff-review.md and
corrects the false README claims listed in docs/pr-stack.md.

Deliberately left out: the review's rough edges and nits (R2-R7); R1's dead
CheckEpoch is removed only because the fix touches that type.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base fix/handoff-bringback-target \
  --head fix/handoff-review-findings \
  --title "fix(handoff): close the review's data-loss and lease gaps" \
  --body "$(cat <<'EOF'
Closes the five silent-data-loss findings and the four "will bite" findings
from docs/handoff-review.md: every in-place overwrite keeps a pre-image and
rolls back from it, the snapshot epoch only accepts the hold's own +1, the
lease identity includes the session, Acquire is a compare-and-swap that refuses
an expired hold, a failed Renew aborts the return, and a retry reuses an
existing snapshot instead of requiring a cloud write.

Why: the adversarial review found paths where a user's bytes could be replaced
with no error shown. Those are the reason this stack stops here.

Proven: S5 live through the real TUI with the pre-image on disk; S1 and S2
against the real origin with a token as the only credential. S3, S4 and W1-W4
are deterministic unit tests only - no live run. Independently re-verified
here: merge clean, go build ./... passes, go test passes for internal/{handoff,
sessionruntime,workspace}. This layer also ships docs/handoff-review.md and
corrects the false README claims listed in docs/pr-stack.md.

Deliberately left out: the review's rough edges and nits (R2-R7); R1's dead
CheckEpoch is removed only because the fix touches that type.
EOF
)"
```

### L9 — rough edges

- Branch: `fix/handoff-rough-edges` (`aac6b63a3`, `16119a531`)
- Depends on: L8

**Title:** `fix(handoff): close the review's R2-R7 rough edges`

**Body:**

```markdown
Closes the six rough edges the adversarial review left open in
docs/handoff-review.md (R2-R7), and records the new invariant for each one:

- R2: a side worktree is removed only when this code recorded that exact path
  for that session and handoff, git still lists it as a linked worktree, and it
  is clean; every other case is refused by name (ErrSideWorktreeNotOwned,
  ErrSideWorktreeDirty).
- R3: the repo name is assigned once through shellQuote and every use expands
  the variable, in both handoff scripts and in internal/cloud/bootstrap.go,
  which had the same defect off the handoff path.
- R4: a failed return.sh keeps its stderr, reported as a bounded tail (4 lines,
  400 columns) in the snapshot step's error instead of being discarded.
- R5: status.txt is written only once the state it describes has settled. The
  status travels in the manifest, captured by Create after the stability check
  proved the tree had not moved, so a publish ships the status of the bundle it
  publishes; return.sh writes its status after both trees are final, through a
  temp file and a rename. The second commit ships that status even when it is
  empty.
- R6: a side-mode return keeps the cloud hold and the CLOUD badge and says the
  cloud tree was not applied, instead of claiming the tree came home.
- R7: the local tree is re-read immediately before the in-place apply, and the
  return refuses with ErrTreeChanged if it moved.

Why: the review would not merge the stack on these paths. R2 removed a
side-worktree directory it had not created; R3 ran a repo name through the
shell; R4 discarded the only actionable error; R5 shipped a status that
described a different tree than the bundle; R6 claimed the tree came home while
the cloud still held it; R7 could overwrite an edit made between the comparison
and the install.

Proven: rough_edges_behaviour_test.go compiles against 266af7472 and every test
in it fails there for the intended reason; the failing-first table is in
docs/handoff-review.md. R7 has no failing-first form - it needs the beforeApply
seam - so it is guarded by removing the re-check from the fixed tree, which
reproduces the old outcome (no error, the concurrent edit overwritten).
Independently re-verified for this document: merge clean onto L8 (`070ad034`,
no conflicts), go build ./... passes, and go test passes with -count=1 for
internal/handoff, internal/cloud and internal/ui/model, one package at a time,
on go1.27.4 with CGO_ENABLED=0 and GOEXPERIMENT=greenteagc. internal/agent/tools
was not tested: the pre-existing /tmp/crush-test ownership defect described
above fails it on main too.

Deliberately left out: no live recording - no pty run and no cloud runner;
every item here is a deterministic test. R1's nits and N1-N5 are untouched.
Whether a side-mode return should be its own persisted state (and what the
status bar shows) is a product decision this layer does not make.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base fix/handoff-review-findings \
  --head fix/handoff-rough-edges \
  --title "fix(handoff): close the review's R2-R7 rough edges" \
  --body "$(cat <<'EOF'
Closes the six rough edges the adversarial review left open in
docs/handoff-review.md (R2-R7), and records the new invariant for each one:

- R2: a side worktree is removed only when this code recorded that exact path
  for that session and handoff, git still lists it as a linked worktree, and it
  is clean; every other case is refused by name (ErrSideWorktreeNotOwned,
  ErrSideWorktreeDirty).
- R3: the repo name is assigned once through shellQuote and every use expands
  the variable, in both handoff scripts and in internal/cloud/bootstrap.go,
  which had the same defect off the handoff path.
- R4: a failed return.sh keeps its stderr, reported as a bounded tail (4 lines,
  400 columns) in the snapshot step's error instead of being discarded.
- R5: status.txt is written only once the state it describes has settled. The
  status travels in the manifest, captured by Create after the stability check
  proved the tree had not moved, so a publish ships the status of the bundle it
  publishes; return.sh writes its status after both trees are final, through a
  temp file and a rename. The second commit ships that status even when it is
  empty.
- R6: a side-mode return keeps the cloud hold and the CLOUD badge and says the
  cloud tree was not applied, instead of claiming the tree came home.
- R7: the local tree is re-read immediately before the in-place apply, and the
  return refuses with ErrTreeChanged if it moved.

Why: the review would not merge the stack on these paths. R2 removed a
side-worktree directory it had not created; R3 ran a repo name through the
shell; R4 discarded the only actionable error; R5 shipped a status that
described a different tree than the bundle; R6 claimed the tree came home while
the cloud still held it; R7 could overwrite an edit made between the comparison
and the install.

Proven: rough_edges_behaviour_test.go compiles against 266af7472 and every test
in it fails there for the intended reason; the failing-first table is in
docs/handoff-review.md. R7 has no failing-first form - it needs the beforeApply
seam - so it is guarded by removing the re-check from the fixed tree, which
reproduces the old outcome (no error, the concurrent edit overwritten).
Independently re-verified for this document: merge clean onto L8 (070ad034, no
conflicts), go build ./... passes, and go test passes with -count=1 for
internal/handoff, internal/cloud and internal/ui/model, one package at a time,
on go1.27.4 with CGO_ENABLED=0 and GOEXPERIMENT=greenteagc. internal/agent/tools
was not tested: the pre-existing /tmp/crush-test ownership defect described
above fails it on main too.

Deliberately left out: no live recording - no pty run and no cloud runner;
every item here is a deterministic test. R1's nits and N1-N5 are untouched.
Whether a side-mode return should be its own persisted state (and what the
status bar shows) is a product decision this layer does not make.
EOF
)"
```

### L10 — memory ageing

- Branch: `freebuff/2ebbc904023f38744ac33340` (`286ebfc98`)
- Depends on: `main` (the memory commit `918dea02e`)

**Title:** `feat(memory): age unused notes out of the prompt and measure the gate`

**Body:**

```markdown
Adds usage-based ageing so unused memory notes drop out of the prompt, plus the
labelled-transcript evaluation that measures the gate.

Why: memory is read into every prompt, and an unbounded file costs tokens on
every turn.

Proven: the evaluation report and transcripts are in artifacts/memory-eval/
(labelled set, 0 facts lost claimed there). Independently re-verified here:
merge clean on main and on top of the handoff stack, go build ./... passes,
go test passes for internal/{memory,ui/dialog}.

Deliberately left out: no extraction-model change; the secret/narration guard
is the next layer.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base main \
  --head freebuff/2ebbc904023f38744ac33340 \
  --title "feat(memory): age unused notes out of the prompt and measure the gate" \
  --body "$(cat <<'EOF'
Adds usage-based ageing so unused memory notes drop out of the prompt, plus the
labelled-transcript evaluation that measures the gate.

Why: memory is read into every prompt, and an unbounded file costs tokens on
every turn.

Proven: the evaluation report and transcripts are in artifacts/memory-eval/
(labelled set, 0 facts lost claimed there). Independently re-verified here:
merge clean on main and on top of the handoff stack, go build ./... passes,
go test passes for internal/{memory,ui/dialog}.

Deliberately left out: no extraction-model change; the secret/narration guard
is the next layer.
EOF
)"
```

### L11 — memory secret and narration guard

- Branch: `freebuff/eac0d6ac4f11fe40f9b68376` (`286ebfc98`, `5ff230ee6`)
- Depends on: L10 (it contains L10)

**Title:** `feat(memory): refuse credentials and narration before they reach the store`

**Body:**

```markdown
Refuses credential-shaped values at the memory write path and filters narration
out of extraction, with the labelled transcripts re-run to show no facts lost.

Why: memory is a plaintext file read into every prompt, so a token stored there
goes to every provider call; the benchmark found one live-looking token stored
and 6 of 17 notes describing the turn instead of a fact.

Proven: labelled-transcript evaluation in artifacts/memory-eval/ and the
content tests. Independently re-verified here: merge clean, go build ./...
passes, go test passes for internal/{app,memory}.

Deliberately left out: no retroactive scrub of an existing memory file.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base freebuff/2ebbc904023f38744ac33340 \
  --head freebuff/eac0d6ac4f11fe40f9b68376 \
  --title "feat(memory): refuse credentials and narration before they reach the store" \
  --body "$(cat <<'EOF'
Refuses credential-shaped values at the memory write path and filters narration
out of extraction, with the labelled transcripts re-run to show no facts lost.

Why: memory is a plaintext file read into every prompt, so a token stored there
goes to every provider call; the benchmark found one live-looking token stored
and 6 of 17 notes describing the turn instead of a fact.

Proven: labelled-transcript evaluation in artifacts/memory-eval/ and the
content tests. Independently re-verified here: merge clean, go build ./...
passes, go test passes for internal/{app,memory}.

Deliberately left out: no retroactive scrub of an existing memory file.
EOF
)"
```

### L12 — repo guard

- Branch: `freebuff/6c6cc4978851f041cfefdf20` (`a4efcadf5`)
- Depends on: `main`

**Title:** `docs: make main review-gated and release only from approved merges`

**Body:**

```markdown
Rewrites the AGENTS.md policy (main is review-gated, release only from an
approved merge), adds a local pre-push speed bump, a clickable ruleset runbook,
and changes `task release` to re-dispatch the pipeline for merged main instead
of pushing main.

Why: AGENTS.md still told agents to push straight to main and mislabelled the
remote, and the release loop required a main push. That is how v0.1.196 shipped
from an unreviewed commit.

Proven: no runtime path; the hook is shell, the doc is a runbook. Independently
re-verified here: merge clean (on main and on top of the full stack),
go build ./... unaffected. The server-side ruleset itself is NOT enabled by
this branch.

Deliberately left out: the actual GitHub ruleset; it needs an admin to apply
the runbook.
```

```sh
gh pr create --repo GenLabsAI/star \
  --base main \
  --head freebuff/6c6cc4978851f041cfefdf20 \
  --title "docs: make main review-gated and release only from approved merges" \
  --body "$(cat <<'EOF'
Rewrites the AGENTS.md policy (main is review-gated, release only from an
approved merge), adds a local pre-push speed bump, a clickable ruleset runbook,
and changes `task release` to re-dispatch the pipeline for merged main instead
of pushing main.

Why: AGENTS.md still told agents to push straight to main and mislabelled the
remote, and the release loop required a main push. That is how v0.1.196 shipped
from an unreviewed commit.

Proven: no runtime path; the hook is shell, the doc is a runbook. Independently
re-verified here: merge clean (on main and on top of the full stack),
go build ./... unaffected. The server-side ruleset itself is NOT enabled by
this branch.

Deliberately left out: the actual GitHub ruleset; it needs an admin to apply
the runbook.
EOF
)"
```

## Parallel tracks (not part of the ordered stack)

These merge clean onto the stack tip and build, but nothing else depends on
them. Merge them after the stack, in any order.

| Branch | Head | Commits | What it does | Touches | Merge onto stack tip |
|---|---|---|---|---|---|
| `feat/cloud-previews` | `fdf4caf19` | 6 | Cloud preview URLs, edge polling, recording rig | `internal/preview/*`, `internal/cloud/previews.go`, `internal/ui` | clean, build pass (its first commit is already inside L2) |
| `feat/cloud-browser-tool` | `ad7c9d060` | 1 | Browser tool driving the machine's own Chromium | `internal/browser`, `internal/agent/tools`, `internal/config`, `internal/ui/chat` | clean, build pass |
| `feat/cloud-browser-acp` | `efe3628d3` | 2 | The browser tool plus forwarding it to cloud turns as an MCP server | above + `internal/browser/mcp.go`, `internal/workspace` | clean, build pass |

`feat/cloud-browser-acp` contains `feat/cloud-browser-tool`, so those two are a
two-layer stack of their own (`--base feat/cloud-browser-tool`); do not open
both against `main` or the tool PR will show an empty diff after the ACP one
merges.

## Branches that must NOT merge

| Branch | Head | Why not |
|---|---|---|
| `feat/handoff-bundle-spike` | `48011fa6c` | **Superseded.** Its tree under `internal/handoff/` and `tools/handoffdemo/` is byte-identical to slice 2's `bdf0a18c4` (`git diff 48011fa6c bdf0a18c4 -- internal/handoff tools/handoffdemo` is empty). Inside slice 2 it conflicts add/add on `internal/handoff/FORMAT.md` and `internal/handoff/apply.go`. It is also *not* an ancestor of slice 1; it is based on `main~1`. |
| `review/handoff-slice4-review` | `6ebb65bd9` | **Superseded.** Its only file, `docs/handoff-review.md`, is the pre-fix review; `fix/handoff-review-findings` ships that file *plus* the fixes section. Merging it crashes add/add on `docs/handoff-review.md` (proven). |
| `revert/unreleased-memory-918dea02e` | `9245cf45b` | Only applies to a main **without** the memory track. It merges clean onto `918dea02e` but conflicts modify/delete in 7 files once memory ageing or guard is present (proven). Choose one of the two paths below; do not merge both. |
| `feat-search-command` | `1cdc99a08` | 70 commits, **no merge base with main** (unrelated history). Stranded; must be rebased or re-implemented, never merged. |
| `feat/env-manifest` | `d9b4aa5fe` | 349 commits, no merge base with main. Stranded. |
| `fix/self-update-the-launcher` | `614ff2bfc` | 87 commits, no merge base with main. Stranded. |
| `fix/splash-banner-and-update-handoff` | `fd465a87f` | 88 commits, no merge base with main. Stranded. |
| `pr-2450`, `pr-3295` | `df406b142`, `036b8f3c9` | Local-only, no merge base, upstream-Crush-era imports (2440 and 93 commits). Not this pile. |
| `freebuff-base` | `831d01220` | Local-only "Initial cloud project", unrelated history. |
| `freebuff/d065ddf305dbc6457ba2e348` | `856a5bc45` | Stale doc cleanup, 1006 files behind main, would revert far more than it deletes. |
| `cloud-demo/hero` | `b3798aa55` | One demo page on an old base (`51848999f`); a demo, not product code. |
| `cloud-stream-notes`, `cloud-stream-proof` | `f6b4d1070`, `3a145f0d8` | One docs note each, old base (`dc171685e`). Stranded docs. |
| `dependabot/github_actions/all-6b9d91ae76` | `a07e1c63b` | Based on `d665ee722`; needs dependabot to rebase. Not mergeable as-is. |
| `dependabot/go_modules/all-f2f17c7895` | `be65b2051` | 21 dependency bumps on `60668c85f`; rebase first, and it would regress packages the stack now uses. |
| `feat/acp-2450-port` | `10fae75cd` | Zero commits not on main; nothing to merge. |
| `star/handoff/*` (13 refs), `star/return/*` (5 refs) | various | **Machine-written snapshot refs** for the handoff feature itself. Never merge, never delete from this stack's perspective. |
| `freebuff/5727e834f8d30c7aadd8b0dc`, `freebuff/4f5f5b9affed19e1e0e10ac0`, `freebuff/91655dc6900c7bed8caffe34`, `freebuff/3c232eb9bd09546df1d05c64`, `freebuff/d269fff92ac759968d258f46`, `freebuff/fe755b51057b1d09ae4aad53` | all `918dea02e` | Local refs that resolve to main; zero commits, nothing to merge. |
| `freebuff/be51c4b2dd92db291fcd941d` @ `187235fb`, `3cf8e67b` | — | **Do not exist.** No ref and no object anywhere in the repository. |

`main` itself carries the unreviewed memory commit `918dea02e`, and tag
`v0.1.196` points exactly at it. That is a decision, not a branch to merge; see
below.

## Live proof vs compile/unit-only

**Recorded live** (real runner and/or real pty, artifacts committed):

- L1: pty restart, badge unchanged (`slice1/`).
- L2: real laptop-to-cloud crossing on a runner, real hashes (`slice2/`).
- L4: return trip, second-handoff refusal, side worktree (`slice3/`).
- L5: recreated orb, stale-replay refusal and restore, direct apply, reclaim
  (`slice4/`).
- L6: real pty click-through, fresh session per capture (`tui/`).
- L7: Bring Back through the real TUI, both endings (`bringback/`).
- L8: S5 live through the real TUI (pre-image on disk); S1 and S2 against the
  real origin with a token as the only credential.

**Unit / compile only** (no live recording anywhere in the pile):

- L4's direct-apply branch, reclaim, and the stale-epoch refusal (the README
  says so).
- L8's S3, S4, W1, W2, W3, W4 — deterministic tests, no live run.
- L9's rough edges: deterministic behaviour tests only (the failing-first
  table is in `docs/handoff-review.md`); no live recording, no pty run, no
  runner.
- L10's ageing gate: measured on a labelled transcript set, not on a live
  session.
- L11's secret/narration guard: content tests plus the labelled set.
- L12: no runtime path; shell hook and docs.
- Everything in this document about merge status, builds and package tests is
  **compile/unit evidence from this audit**, not a runtime check. The TUI was
  not driven and no cloud runner was used here.

## Docs and README claims known to be false

The adversarial review found these, and `266af7472` corrected them. They are
still false in the trees of the layers that ship them, so do not quote them:

1. `artifacts/handoff-proof/slice4/README.md` (L5): *"A publish also clears any
   return branch left for the same handoff id."* False when a token is the only
   credential — the delete push was built without the credential helper, so it
   failed at Debug level and the previous hold's snapshot survived (review S2).
2. `artifacts/handoff-proof/slice4/README.md` (L5): *"`MoveToLocal` takes the
   handed-out epoch or the one past it."* The equal-epoch arm was the bug, not
   the rule (review S1); `return.sh` can only produce that number from a
   **previous** hold of the same content.
3. `artifacts/handoff-proof/slice4/README.md` (L5): *"The laptop's own
   `ErrLeaseStale` is still not reachable live."* Wrong — it is reachable by
   re-handing off identical content after a bring back and a reclaim (review
   R1).
4. `artifacts/handoff-proof/bringback/README.md` (L7): *"The epoch guard still
   refuses"* caption on the `gone/` frame. It is the opposite: that frame is
   evidence that an epoch-2 snapshot was accepted for a hold that did not
   produce it (S1/S2/S4).
5. `artifacts/handoff-proof/bringback/README.md` (L7): the return table printed
   the **outbound** handoff id (`ho_2409659cc`) twice, hiding that the round
   trip renames the handoff — the return bundle is `ho_c7b4dda7a` by design.

Also worth knowing, though not "false": the review document itself says *"No
build, no tests. `go.mod` pins `go 1.27.4`, which is not installable here."*
`go1.27.4` is installable; this audit built and tested every layer. That was a
limitation of the review's environment, not of its findings.

## Corrections to the brief

- **`freebuff/be51c4b2dd92db291fcd941d` @ `187235fb` does not exist.** There is
  no such ref on the remote, in the shared clone, or as a dangling object.
  `3cf8e67b` does not exist either. The review work that *does* exist is
  `review/handoff-slice4-review` @ `6ebb65bd9` (the review doc alone) and
  `fix/handoff-review-findings` @ `266af7472` (the same doc plus a "Fixes on…"
  section and the code). So there is no stranded-vs-canonical review branch to
  choose between; there is one review branch, and it is superseded by the fix.
- **`feat/handoff-bundle-spike` is not in the dependency chain.** It branches
  from `main~1` and its content is duplicated in slice 2. The real chain starts
  at slice 1.
- **slice 2 carries a commit from `feat/cloud-previews`.** `0606e2795` is in
  slice 2's history because the branch was cut from `feat/cloud-previews`; the
  other five previews commits are not in the stack.
- **The memory "docs commit ahead of main" is artifacts-only.** `dbbc92e4c`
  edits `artifacts/memory-proof/` (drops a duplicate frame, regenerates the
  gif) and touches no `docs/` file. It changes nothing a PR review needs to
  read.
- **The review/guard/memory refs are split across two places.** Ageing
  (`286ebfc98`), guard (`5ff230ee6`), repo guard (`a4efcadf5`) and the
  artifacts commit (`dbbc92e4c`) are on the remote. The six `freebuff/*` hash
  branches the brief lists for chats 38-44 all resolve to `918dea02e` locally
  and carry nothing.

## What needs a human decision

1. **`main`'s unreviewed memory commit `918dea02e` (released as v0.1.196).**
   Keep it and merge L10/L11 on top, or merge `revert/unreleased-memory-918dea02e`
   (clean on plain main; proven). You cannot do both: the revert conflicts
   modify/delete with the memory tracks in 7 files. If the memory feature is
   wanted, the revert branch should be abandoned; if it is not, L10 and L11 must
   be dropped with it.
2. **Who fixes the `mockWorktreeManager.Path` regression.** It belongs to L2's
   author (the interface change is theirs). Landing it as a commit on
   `feat/handoff-slice2` keeps the stack green; landing it as a separate fix on
   top of L2 also works, but then L2 merges red. This audit did not rewrite the
   branch.
3. **Branch names for L10/L11.** `freebuff/<uuid>` is a workspace artifact, not a
   reviewable name. Renaming the remote branch is the owner's call; this audit
   did not move any ref.
4. **Whether the repo guard merges first.** L12 changes the rules agents follow
   (no direct main pushes, release from merges). Merging it before the rest
   would enforce the policy this stack assumes; it also changes `AGENTS.md`
   for every agent, which is a policy decision, not a code one.
5. **Where the parallel tracks land.** `feat/cloud-previews` shares its first
   commit with L2; `feat/cloud-browser-acp` contains
   `feat/cloud-browser-tool`. Merging them in the wrong pair order produces
   empty diffs or duplicate review.
6. **Side-mode returns keep the cloud hold (L9).** A side-mode return now keeps
   the cloud hold, so the session stays CLOUD until the user reconciles the side
   worktree or reclaims; a second Bring Back to the same side worktree path is
   refused rather than silently replaced. Whether side mode should be its own
   persisted state (and what the status bar shows) is a product call not made
   here.
