# Handoff review: the tree overwrite path

Review of `fix/handoff-bringback-target` (`ae4d2255f`), which sits on
`feat/handoff-slice4` (`1ef6a5571`). Scope: `internal/handoff/`,
`internal/sessionruntime/`, `internal/cloud/handoff.go`,
`internal/cloud/runner.go` + `settle.go` (the parts handoff uses),
`internal/workspace/app_workspace_handoff.go`,
`internal/agent/tools/move_session.go`, the generated setup/resume scripts,
`return.sh`, `apply.sh`, `restore.sh`, the `handoff_lease` table, and
`artifacts/handoff-proof/`.

This is a review, not a redesign. Nothing in the feature was changed; the only
file this commit adds is this one.

## Verdict

The format layer (slice 0) is the strongest thing here: it stages inside
`.git`, verifies every byte against a manifest, and refuses corrupt input
before the worktree is touched. The **transport and product layers are the weak
ones**, and they are weak exactly where a tree gets written over another tree.

Five paths can end with a user's bytes gone and no error shown, or with the
wrong tree accepted as the right one. Two are reachable without any race, one
is demonstrated by the project's own recording, and one is a race the lease was
supposed to stop. I would not merge this as-is.

| severity | count |
| --- | --- |
| silent data loss | 5 |
| will bite | 4 |
| rough edge | 7 |
| nit | 5 |

## Method, and what I could not do

- Read every Go file in `internal/handoff/` and `internal/sessionruntime/`, the
  three shell scripts, and the handoff paths in `internal/cloud/` and
  `internal/workspace/`.
- Checked the bringback and slice-4 artifacts frame by frame against their
  READMEs; checked slices 0–3 and `tui/` at README + comparison-file level.
- **No build, no tests.** `go.mod` pins `go 1.27.4`, which is not installable
  here, so `go build ./...` could not run. The diff is Markdown only, so
  nothing depends on a compile.
- One thing I tested rather than assumed: a plain `git fetch` into
  `refs/remotes/*` accepts a force-pushed branch **without** `+` (verified
  against a local bare remote). That rules out a finding I would otherwise have
  filed against the two refspecs in the setup block.
- I did not run the feature: no Deca runner, no cloud session, no pty.

---

## Silent data loss

### S1. A snapshot at the outbound epoch is accepted as "the tree after my hold", so a predecessor hold's tree is applied as a return

`internal/handoff/mover.go:409` (the `== sessionEpoch` arm),
`internal/handoff/publish.go:206-209` (the branch that is never cleared).

```go
func returnEpochCurrent(sessionEpoch, snapshotEpoch int64) bool {
	return snapshotEpoch == sessionEpoch || snapshotEpoch == sessionEpoch+1
}
```

`return.sh` only ever writes `hold + 1`, so a snapshot stamped exactly
`sessionEpoch` can only come from a **different hold whose epoch was one
lower** — in practice, the previous handoff of the same content. The `==` arm
therefore says "a previous hold's snapshot is as good as this hold's", and
because a republished identical tree reuses `ho_x`, the branch it lands on is
the same one. Combined with S2 (the clear does not work), that branch still
holds the old snapshot.

No race is needed:

1. Handoff #1 of content `ho_x` at epoch 1. A warm orb takes the turn and the
   model writes nothing, so the resume hook publishes a snapshot `S` that is
   byte-identical to the outbound tree, stamped epoch 2, on `star/return/ho_x`.
   (`outbound_only` does not fire here: that flag is only set for a checkout the
   setup step created for this wake, and a warm orb already holds the tree.)
2. Bring Back. `Release` (epoch 1). The laptop's tree is unchanged, because the
   cloud wrote nothing.
3. Hand off again. The tree is byte-identical, so the id is `ho_x` again.
   `Acquire` from the released row gives epoch 2; `Publish` clears the return
   branch — and does not (S2) — so `star/return/ho_x` still holds `S` at epoch
   2, which is now this hold's epoch.
4. The model calls `move_session {"destination":"local"}`. This path has no
   `before`/`after` snapshot check — it goes straight to `MoveToLocal`.
5. Lease is `{cloud/ho_x, epoch 2}`; the snapshot is `{cloud/ho_x, epoch 2}`.
   `returnEpochCurrent(2, 2)` is **true**. The handoff id matches, the holder
   matches, `outbound_only` is 0.
6. `Apply` writes the *previous* hold's tree over the current one, releases the
   lease, marks the session local, and the toast says "Working tree brought
   back".

Anything the cloud wrote after `S` and anything written on the laptop between
steps 3 and 5 is gone, with a success message.

The palette path is protected here only by `app_workspace_handoff.go:132`
(which requires the snapshot commit to change), so it needs the tool path —
which is exposed to the model. The same-content requirement is what makes this
narrow: it takes a hand back and a re-hand-off with no cloud write in between.
That is a plausible user action (handed off by mistake, took it back, handed it
off again), and the arm can never be right in any other case either.

**Smallest fix:** delete the `==` arm. `return.sh` always stamps `hold+1`, so
`E+1` is the only legitimate value; accepting `E` exists solely to accept a
predecessor hold. (Do this *after* S2, or the branch stays stale and every
same-content re-handoff refuses instead.)

### S2. The publish-time clear of the return branch silently does nothing when a token is supplied

`internal/handoff/publish.go:206-209`.

```go
args := []string{"push", "--quiet", "--force", "--no-verify"}
env := []string{}
if opts.Token != "" {
    args = append([]string{"-c", `credential.helper=!f() { … }; f`}, args...)
    env = append(env, "STAR_GIT_TOKEN="+opts.Token)
}
…
if _, err := r.git(ctx, env, "push", "--quiet", "--no-verify", remote,
    ":refs/heads/"+ReturnBranch(m.HandoffID)); err != nil {
    slog.Debug("No stale return branch to clear", …)
}
```

The delete push is built from literals, not from `args`, so it is the one push
that never gets the credential helper. `opts.Token` is populated from
`cloud.FindGitHubToken` (`internal/app/app.go:298`) and `gitEnv` sets
`GIT_TERMINAL_PROMPT=0`, so on any repository whose credential the ambient
config cannot silently supply, the delete fails — at `Debug` level.

Slice 4's README claims the opposite: "A publish also clears any return branch
left for the same handoff id." It does not.

This is what S1 needs to exist, and it is what the `gone/` recording shows:
`artifacts/handoff-proof/bringback/gone/frames/09-turn-cloud-done.txt`

> the outbound tree is stale (this bundle is epoch 1, the handoff reached epoch
> 2 with snapshot 5cd509597e87…), refusing to replay it. Restoring the newer
> snapshot instead.

That run published its own handoff; the only way an epoch-2 snapshot was on the
branch is that the clear did not happen. The README reads this frame as "the
guard doing its job". It is the guard accepting a tree its own hold did not
produce.

**Smallest fix:** build both pushes from the same `args` prefix (lift the
credential `-c` + env into a helper), and log a failed clear at `Warn` with the
branch name.

### S3. `Reclaim` landing mid-return is indistinguishable from a fresh snapshot, and the result is an in-place overwrite

`internal/handoff/mover.go:299`, `:325`, `:343`, `:361`, `:391`;
`internal/sessionruntime/lease.go:304`.

`MoveToLocal` reads the lease once, then spends seconds in
`FetchReturn`/`ReadReturnSnapshot`. The check that should catch a mid-flight
`Reclaim` is this line:

```go
if renewed, err := m.opts.Leases.Renew(ctx, sessionID, lease.Holder, lease.Epoch, …); err == nil {
    lease = renewed
}
```

`err` here is the signal that the row no longer says "cloud holds this at epoch
E". It is discarded. Everything after it uses the lease value read before the
reclaim.

The epoch arithmetic then makes the two cases collide. `Reclaim` bumps the epoch
by one (`lease.go:304`), and `return.sh` stamps every snapshot one past the hold
it was given. A snapshot from the hold the user just reclaimed and a legitimate
post-hold snapshot therefore both carry `E+1`, and `returnEpochCurrent(E, E+1)`
accepts both. The handoff id and holder checks also pass, because they are
compared against the *stale* lease.

1. Handoff published at epoch 5; the cloud machine holds the tree.
2. User clicks Bring Back. `MoveToLocal` reads `{cloud/ho_x, epoch 5}` and
   starts the fetch.
3. User — or the agent, via `move_session {"destination":"reclaim"}`, which is
   reachable from any local turn — reclaims. Row becomes `{laptop/…, epoch 6}`,
   `handoff_id` cleared, `released_at` set.
4. The fetch returns a snapshot from the epoch-5 hold, stamped 6.
5. `returnEpochCurrent(5, 6)` → true. `snap.Lease.Holder` → `cloud/ho_x`
   (matches the stale lease). `direct` is computed from the stale
   `lease.IndexTree` / `lease.WorktreeTree`; if nothing has been written yet it
   is still `true`.
6. `Apply(…, Force: true)` overwrites the tree. Whatever the user wrote after
   the reclaim is gone, `VerifyTree` passes (the tree matches the manifest), the
   `Release` is a no-op (epoch 6 ≠ 5), `SetLocalHandoff` marks the session
   local, and the toast says "Working tree brought back".

The reclaim did nothing, and nothing tells the user.

**Smallest fix:** treat a failed `Renew` as the refusal it is —
`if renewed, err := …; err != nil { return summary, err }`. That makes the row
the authority, which is what the comment above those lines already claims.

### S4. The lease identity is the content id, so it cannot tell two sessions apart

`internal/sessionruntime/lease.go:87` (`CloudHolder`), `internal/handoff/publish.go`
(branch names), `internal/handoff/mover.go:325-338`.

`CloudHolder` is `"cloud/" + handoffID` and both branches are `…/<handoffID>`.
The id is derived from the payload only, by design, so **two sessions with the
same dirty tree get the same holder, the same branch and the same epoch
sequence.** `artifacts/handoff-proof/tui/README.md` says it outright: "Deleting
that directory starts a fresh Star session; the handoff branch for an identical
tree is still reused by design."

Everything `MoveToLocal` checks — handoff id, holder, epoch ∈ {E, E+1} — is
satisfied across those sessions, so session B's Bring Back can fetch and apply
*session A's* cloud tree and report B's handoff id. A recreated orb for B
restores A's snapshot because it is one epoch "ahead".

The bringback recordings are consecutive captures from the same checkout, and
the `tui/` README says the DB is deleted between captures. `gone/meta.json` and
`return/meta.json` are 14 minutes apart on the same workdir, and
`gone/session-runtime.json` records session `12cf8300-…` against handoff
`ho_c7b4dda7a…` — the same handoff the return run published. Under the
fresh-session rule those are two sessions sharing one content id, and the frame
quoted in S2 is the cross-session restore.

**Smallest fix:** put the Star session id in the lease sidecar (a fifth line is
a format change — a `v2` sidecar with `session_id` is cleaner) and require
`snap.Lease.SessionID == sessionID` before applying; or salt
`CloudHolder(sessionID, handoffID)` and the branch names with the session.

### S5. The direct path overwrites with `Force` and keeps no pre-image

`internal/handoff/mover.go:343-371`; `internal/handoff/apply.go:56-62`,
`:203-217`.

`readOpts.Force = true` switches off *both* of `Apply`'s guards: the
clean-target check and the HEAD-against-base check. The justification in the
comment is "the trees were compared above" — true when `LocalTrees` ran, never
re-checked afterwards.

- **A concurrent edit is lost silently.** `Apply` cannot notice: the resulting
  tree matches the manifest exactly, so `VerifyTree` passes. This is failure
  mode 5 in slice 0's own README ("the concurrent edit is simply gone"), and
  the lease does not cover it, because the window is inside one process.
- **Any failure after the first rename leaves a half-cloud tree with the
  original bytes gone.** The renames (`apply.go:203`) run before `read-tree`
  (`:215`) and before `VerifyTree`; an error in either returns with files
  already installed. There is no journal (slice 0, failure mode 4) and no
  backup. `MoveToLocal` runs under the three-minute `runCtx` from
  `app_workspace_handoff.go:113` / `:135`, which also covers a ~100 s cloud
  turn, so a slow or large apply can hit the deadline in that window;
  `read-tree` honours the context and fails, leaving the tree mixed and the
  index stale. `Apply` returns a populated `*Report` alongside the error in
  every one of these cases, and `MoveToLocal` discards it, so the user is not
  even told which paths were installed.

**Smallest fix:** before a `Force` apply, write the current dirty tree to a
bundle under `.git/star-handoff/pre-apply-<unix>.tar` (`Create` does the work
and is cheap) and report the path in `ReturnSummary`. Without a pre-image every
other finding here is permanent; with one, none of them is.

---

## Will bite

### W1. Bring Back cannot be retried once a snapshot exists

`internal/workspace/app_workspace_handoff.go:107`, `:132`.

```go
before := w.app.Handoffs.ReturnCommit(runCtx, sessionID)
…
after := w.app.Handoffs.ReturnCommit(runCtx, sessionID)
if after == "" || after == before {
    return …, fmt.Errorf("… published no return snapshot …")
}
```

A snapshot commit is deterministic (fixed dates, one parent, tree-addressed), so
re-waking an unchanged tree republishes *the same commit*. Any attempt that
fetched a snapshot and then failed — a timeout after the snapshot, a refused
apply, a side-worktree error, a closed laptop — leaves `before` non-empty, and
the next attempt gets `after == before` and reports "published no return
snapshot" without ever calling `MoveToLocal`. The only way out is to make the
cloud write a file.

`MoveToLocal` already has the guards that make this comparison unnecessary
(handoff id, holder, epoch, `outbound_only`).

**Smallest fix:** when `before != ""`, do not require a new commit — go straight
to `MoveToLocal` and let it refuse. Keep the strict comparison for `before == ""`.

### W2. The session pin is empty for exactly the sessions that need it

`internal/workspace/app_workspace_handoff.go:143-160`;
`internal/cloud/runner.go:142-147`.

`handoffReturnTarget` returns `"", nil` when there is no `session_runtime` row,
and also when the row exists with `cloud_session_id = ''` — which is what
`SetHandoff` inserts on a session that has never run in the cloud
(`sessionruntime.go:140`). An empty `ExpectCloudSession` is documented as
"accepts whatever the platform offers", so for a session whose handoff cloud
turn has not run yet the pin is a no-op and Bring Back attaches to whatever
chat-affine machine the platform returns. That is the pre-fix behaviour, with no
error.

`outbound_only` keeps the laptop from reporting a false success in that case, so
this is not loss — but the property the slice added ("refuses a substituted
machine") does not hold here.

**Smallest fix:** when the lease says a cloud machine holds the tree and
`CloudSessionID` is empty, return an error rather than `""`.

### W3. `Acquire` is a read-modify-write, and it silently takes an expired hold

`internal/sessionruntime/lease.go:177-200`.

`Get`, then an unconditional `INSERT … ON CONFLICT DO UPDATE SET epoch =
excluded.epoch`. No `WHERE epoch = ?`, no transaction, and `Mover.mu` does not
cover `MoveToCloud`. Two concurrent handoffs compute the same `epoch+1` and both
win; both then publish.

Separately the only refusal is `cur.Active(now) && cur.Holder != holder`, so an
*expired* cloud hold is taken automatically, although `ErrLeaseExpired`'s own
comment says "the recovery path is explicitly reclaiming and re-exporting".
That is the two-writer case the lease exists to prevent, decided silently.

**Smallest fix:** make the upsert conditional (`… WHERE handoff_lease.epoch =
?`, check rows affected) and refuse an expired cloud hold with
`ErrLeaseExpired` unless the caller asked for a reclaim.

### W4. A successful publish can be reported as a failure

`internal/handoff/mover.go:258-263`.

After `Publish` succeeds and the lease has been transferred, a failure from
`Runtime.SetHandoff` or `SetWhere` is returned as `return summary, err`. The
branch is live and the cloud holds the lease, but the user sees an error; a
retry is refused with `ErrLeaseHeld` ("held by cloud/… bring it back or reclaim
it first"), which is baffling for a handoff that never appeared to start.

**Smallest fix:** log those two writes and return the summary. The tree and the
branch are the state that matters; the row is a label.

---

## Rough edge

### R1. `ErrLeaseStale` *is* reachable — the earlier "unreachable" report is wrong — and its message is wrong; `CheckEpoch` is dead code

`internal/handoff/mover.go:325`, `:409`; `internal/sessionruntime/lease.go:348`.

A previous report called this branch unreachable. It is reachable, and the
holder/handoff-id checks do not shadow it: they compare against the *same*
handoff id and the *same* `cloud/<id>` holder whenever the tree is handed off
again. The sequence is S1's without the `==` arm doing the work:

1. Handoff #1 of `ho_x` at epoch 1, a cloud turn that wrote nothing, snapshot
   `S` at epoch 2 on `star/return/ho_x`.
2. Bring Back (applies the identical tree, releases the lease), then `Reclaim`
   → epoch 2.
3. Hand off the same tree → `Acquire` → epoch 3. The clear fails (S2), so the
   branch still holds `S` at epoch 2.
4. `move_session {"destination":"local"}` → lease epoch 3, newest snapshot epoch
   2 → `returnEpochCurrent(3, 2)` false → **`ErrLeaseStale`**, advising "the
   bundle was taken at epoch 2, the session is at epoch 3; reclaim and
   re-export".

The refusal is arguably right and the *advice* is wrong: the fix is to wake the
cloud machine once so it snapshots the current hold, not to reclaim again.

`LeaseStore.CheckEpoch` has no non-test caller at all, so that one is genuinely
dead.

**Smallest fix:** keep the arm (it is the guard against a stale branch) but make
the error say "wake the cloud machine once so it snapshots this hold", and
delete `CheckEpoch`. Once S2 is fixed this path stops being reachable, and the
arm can go with it.

### R2. A second Bring Back deletes the side worktree from the first, without asking

`internal/handoff/return.go:398-404`.

```go
if _, err := os.Stat(dir); err == nil {
    _, _ = r.git(ctx, nil, "worktree", "remove", "--force", dir)
    _ = os.RemoveAll(dir)
}
```

`dir` is `.crush/handoffs/<session>/<handoffID>`. A side worktree is where the
cloud tree landed *because* the user had edits; it can hold work the user has
not reconciled. A second Bring Back of the same handoff destroys it. It is
derived data (the branch may still have it), so not S-tier — but the user is
never told, and the only pointer is a line in the transcript note.

**Smallest fix:** if the directory exists and is dirty, refuse and name it; only
remove a clean one.

### R3. `repoName` is interpolated into the generated shell unquoted

`internal/handoff/publish.go:327-353`, `:427-443`.

`ref.RepoURL`, `ref.Base` and `ref.Branch` go through `shellQuote`; `repoName`
does not, and it is embedded inside double quotes:
`repo_dir="$start_dir/<repoName>"`. A repository directory containing `"`,
`` ` `` or `$(…)` breaks out of the quoting and executes on the cloud runner.
`SnapshotBlock` embeds it the same way.

**Smallest fix:** assign it once through `shellQuote` to a variable
(`star_handoff_repo=<quoted>`) and reference `"$star_handoff_repo"` everywhere.

### R4. The snapshot hook swallows the only actionable error

`internal/handoff/publish.go:443` — `sh … return.sh … >/dev/null 2>&1`.

`return.sh` writes its real reasons to stderr ("this checkout never applied
handoff …", "HEAD is … but the handoff base is …", "could not push the return
snapshot …"). All of it is dropped, and the fallback line says only "the working
tree is unchanged". `AgentHandoffToLocal` then guesses at the cause in a
paragraph, after the actual reason was printed and thrown away.

**Smallest fix:** keep stderr (`>/dev/null`) and let it reach the `[orb]` log.

### R5. The publish `status.txt` is read after the bundle was cut

`internal/handoff/publish.go:99` (`git status` at publish time) vs
`internal/handoff/bundle.go` (`Create`).

`Create` snapshots the tree; `Publish` then reads `git status` afresh and ships
it as `status.txt`, which `apply.sh` treats as the expected final status. If the
tree changes in between, `apply.sh` fails **after** installing the files
("applied tree does not match the source status"), the cloud checkout is left
partial, and the setup step exits non-zero — which the harness may ignore, so
the model can run on the partial tree. The bundle is still verifiable, so this
is not corruption; it is a half-applied tree with no rollback.

**Smallest fix:** record the porcelain inside `Create` (it already computes the
same stats) and carry it in the manifest, or refuse the publish when the status
differs from what `Create` saw.

### R6. Side mode says "home" when the tree is not home

`internal/handoff/mover.go:385-393`;
`internal/agent/tools/move_session.go` (`destination: "local"` text).

Both the lease release and `SetLocalHandoff` run in side mode, so the session is
recorded `where=local` while the cloud tree sits in `.crush/handoffs/…`. The next
"Hand Off to Cloud" publishes the *laptop's* tree from the session worktree, and
the only other copy of the cloud work is a branch the next publish of the same
content is supposed to delete. The agent tool's text also ends with "`git
status` in the session tree now matches the cloud machine" after saying the
opposite one clause earlier.

**Smallest fix:** keep the cloud hold (or a distinct state) until the side
worktree is reconciled, and drop the contradictory sentence.

### R7. Nothing re-checks the tree between `LocalTrees` and `Apply`

`internal/handoff/mover.go:343-361`.

Covered as the first bullet of S5; listed separately because the fix is
independent and cheap: re-run `LocalTrees` (or `git status --porcelain`)
immediately before the install loop and refuse if it changed. Two extra git
calls close the window; the lease cannot, because the window is inside one
process.

---

## Nits

- **N1.** `internal/sessionruntime/lease.go:20` and `sessionruntime.go:14` cite
  `docs/design/local-cloud-handoff.md` §5.5 and §4.2 as the specification for
  the lease. That file is not in the tree. Two load-bearing comments point at a
  document a reviewer cannot read.
- **N2.** Nothing ever deletes `star/handoff/<id>` or `star/return/<id>`; the
  published README says "Delete the branch when done". The proof left five
  `star/return/*` branches on the real origin.
- **N3.** `apply.sh` builds `$repo/.git/star-handoff-stage.$$` and the setup
  block writes `.git/star-handoff-applied`: both assume `.git` is a directory.
  True for a cloud clone; false for a linked worktree. `apply.sh` also needs GNU
  `sha256sum`, so the "POSIX" applier is Linux-only in practice.
- **N4.** `VerifyTree` (`verify.go`) checks only the paths the manifest names, so
  it cannot see an *extra* file in the target. `apply.sh` catches that with its
  final `git status` comparison; the Go path, which is the one the laptop uses,
  does not.
- **N5.** `star_handoff_apply` sets `set -eu` inside a function. In POSIX sh that
  applies to the rest of the script, not the function. Harmless today (the block
  is last), fragile the day anything is appended after it.

---

## Does the epoch order things?

Short answer: it orders **holds of one content id**, and nothing else. It is not
a session identity and it is not a clock.

The rule is `snapshot.epoch = hold.epoch + 1`. Both numbers are per-hold
counters from the lease row (`Acquire`/`Reclaim` bump by one; `Transfer`
deliberately keeps the epoch). Consequences:

**1. A reclaim and a post-hold snapshot collide.** `Reclaim` bumps `E → E+1`;
a snapshot of the hold at `E` is stamped `E+1`. Any comparison that has to choose
between "the tree after my hold" and "a hold I just superseded" sees the same
number. That is S3's mechanism, and it is why `returnEpochCurrent` is generous —
the generosity is compensating for a numbering scheme that cannot express the
difference.

**2. A predecessor hold's snapshot outranks the current hold.** Because a
snapshot at exactly `E` is accepted (S1), the *previous* handoff of identical
content — same id, same branch, same holder, epoch `E-1`'s snapshot stale at
`E` — is preferred over the tree the user just handed off. The wrong tree wins
while every check passes.

**3. Two legitimate writers can pick the older tree.** Content address + fixed
dates + one parent means two holds of the same tree produce the *same* branch,
so the epoch sidecar is the only difference:

   - session A, hold epoch 1, snapshot `S_A` at epoch 2 on `star/return/ho_x`;
   - session B, same dirty tree, fresh DB, hold epoch 1; the publish clears
     nothing (S2), so `star/return/ho_x` still holds `S_A` at epoch 2;
   - B's recreated orb: outbound epoch 1, snapshot epoch 2 → `2 > 1` → restore
     `S_A`. B's cloud machine now holds A's tree;
   - B's laptop: lease `{cloud/ho_x, 1}`, snapshot `{cloud/ho_x, 2}` → accepted
     → A's tree applied and reported as B's.

   The `gone/` frame is the same-session version, and the `tui/` README
   documents the fresh-session-per-capture rule that makes the cross-session
   version reachable.

**4. The number tracks claims, not content.** A snapshot is taken only on the
resume hook, so "newest" means "the tree at the last wake". A recreated orb that
ran `restore.sh` inherits the *outbound* sidecar and will stamp its next
snapshot from that number, not from the tree it now holds.

**What would fix the class:** make the identity `(session, handoff, hold)`, let
the epoch be a claim counter that never overlaps a snapshot of the same hold
(`acquire`/`reclaim` increment only), and have `return.sh` echo the *hold* epoch
plus a distinct snapshot sequence of its own. Then "newer" is a fact rather than
an inference.

---

## The generated shell

`composeHook` (`internal/cloud/handoff.go`) is right: the project hook runs in a
subshell, so `exit 0`, `exec`, or a `set -e` failure cannot skip the Star block,
and `star_handoff_start` is captured before the hook can `cd`. The `set -eu`
leak (N5) is the only thing this shape gets wrong.

The remaining shell findings, in the order they bite:

| case | what happens |
| --- | --- |
| project hook that fails | reported on stderr, handoff continues — correct |
| project hook that prints to stdout | lands in the `[orb] setup` log, harmless |
| missing `git` / `tar` / `sha256sum` | `set -eu` aborts the function mid-way; nothing is applied, but nothing says *which* binary was missing |
| shallow clone | `git fetch` of the handoff ref works; `git archive` of the fetched ref works. No issue found |
| different git version | `rev-parse --absolute-git-dir`, `index-pack --fix-thin`, `checkout-index --prefix` are all ≥ 2.13. No issue found |
| `.git` not a directory | apply block, staging dir and marker all fail (N3) |
| repo name with shell metacharacters | executes on the runner (R3) |
| `return.sh` failure | reason discarded (R4) |
| `apply.sh` final status mismatch | files already installed, exits non-zero (R5) |
| snapshot fetch | silent `if` — a failure looks like "no snapshot yet" |

Worth protecting: the `already applied` short-circuit (`publish.go:367`) runs
*before* the checkout, so a warm orb that already holds the tree never
re-checks the branch. That is correct for a warm orb, and is why the
`fresh-wake` marker exists for the other direction.

---

## Session targeting

The pin is a real improvement — `expectCloudSession` is checked on the turn
(`runner.go:255`), on the recreate retry (`:276`) and on the promptless settle
(`settle.go:70`), and a mismatch fails before a prompt is sent. What it does not
cover:

1. **Empty pin** (W2): no `cloud_session_id` ⇒ accept anything.
2. **An id that attaches but is not the tree owner.** The recorded id is
   whatever the platform returned for this chat. If the platform recycles an id,
   or replaces the machine under the same id, the pin passes and the tree is not
   there. Nothing in the protocol distinguishes "same id, same machine" from
   "same id, new machine" — only the tree does, and the tree checks
   (`outbound_only` + epoch) are what S1–S4 undermine.
3. **A resumed ACP session that is not holding the tree.** `SettleCloudSession`
   sends `setup_script: ""` by design (a settle must never rebuild), so a resume
   hook on a machine without `.git/star-handoff` silently produces no snapshot.
   Correct, but it means "settle returned nil" says nothing about whether the
   machine holds the tree.

---

## Do the proofs prove what they claim?

| artifact | claim | verdict |
| --- | --- | --- |
| `README.md` (slice 0) | byte-identical trees, corruption refused, dirty target refused, determinism | **Holds.** Also the most honest artifact here: it names its own failure modes, including the concurrent-edit window (mode 5) and the missing journal (mode 4) that this review files as S5 and R7. |
| `slice1/` | the record survives a restart; the badge is the same | **Holds** at the level claimed (headless frames + a real pty restart). Scoped to the badge and the `/cloud push` fix; does not overreach. |
| `slice2/` | a real runner, real hashes, the `CLA.md` deletion real | **Holds.** `comparison.txt` is machine output. |
| `slice3/` | return trip, second-handoff refusal, side worktree | **Holds** for what it shows. The refusal text quoted in the README is verbatim in `slice3.txt`. |
| `slice4/` | "a publish also clears any return branch left for the same handoff id"; "`MoveToLocal` takes the handed-out epoch or the one past it, and refuses anything else (`ErrLeaseStale`)" | **Weaker than the summary.** The first is false whenever a token is used (S2). The second describes a guard whose "one past it" arm is the bug (S1) and whose refusal is reachable only through the first being false (R1). Both are load-bearing sentences, not asides. |
| `bringback/return/` | the trip works end to end; the id is stable | **Holds for the trip.** The README's table says the publish at t=12.5 reported `ho_2409659cc`; the frame says `ho_c7b4dda7a`. `ho_2409659cc` is the id of the *rebuilt* bundle from `BuildReturnBundle` (a different content id by design) and appears only in the final toast. The README prints one id twice, which hides that the round trip renames the handoff. |
| `bringback/gone/` | a replaced machine is a named failure; the epoch guard "doing its job" | **Holds for the refusal** (6.2 s, tree untouched, row left `cloud/moving`). The epoch frame proves the opposite of its caption: the orb accepted an epoch-2 snapshot its own hold did not produce, because the previous hold's branch was never cleared (S2). |
| `bringback/` (counts) | 238.7 s / 24 frames / 1.1 MB; 120.1 s / 18 frames | **Holds** against `meta.json` (`238.66`, `1100114`) and the frame directories. |
| `tui/` | real pty, real model, real branches; a fresh session per capture | **Holds**, and its "the handoff branch for an identical tree is still reused by design" line is the clearest statement of S4 in the repo. |

Net: the artifacts are unusually good for a five-slice feature — real
transcripts, real runners, stated limits. Two of the README claims I checked are
contradicted by the code, and in both cases the README is the more confident of
the two.

---

## What this review did not cover

- No live run: no Deca account, no runner, no pty. Every claim about runtime
  behaviour not present in a recorded transcript is read from code.
- `internal/preview/`, `internal/browser/`, `internal/memory/` (out of scope by
  instruction) and the launcher.
- Cloud provider behaviour: whether the platform can recycle an ACP session id,
  and what its stash does to a workspace between turns.
- Windows/macOS path and mode semantics, which slice 0 also excludes.
- `.agents/setup` behaviour beyond the composition boundary.

## Before merge, in order

1. **S5** — a pre-image for any in-place overwrite. Everything else becomes
   recoverable after this, and it is the finding I would refuse to ship without.
2. **S2** — the clear push must carry the credential; log failures loudly. It is
   one line and it unblocks 3 and 4.
3. **S1** — drop the `== sessionEpoch` arm.
4. **S3** — stop swallowing the `Renew` error.
5. **S4 / W2** — put the session in the lease identity; refuse an unpinned
   return.
6. **W1** — make a retry possible without a cloud write.
7. The rest, in the order they appear above.

---

# Fixes on `fix/handoff-review-findings`

The five silent-data-loss findings and the four "will bite" findings are
fixed here, with the tests named below. The rough edges and nits are not
on this branch (R1's dead `CheckEpoch` is removed because the fix touches
the same type); R2–R7 are fixed on `fix/handoff-rough-edges`, below.

## The invariants, in one line each

- **Epoch:** a return snapshot is current only at `hold epoch + 1`; an equal
  epoch can only be a *previous* hold's snapshot of identical content, so it
  is refused (`returnEpochCurrent`, `TestReturnEpochIsAcceptedOnlyCurrent`).
- **Lease identity:** a hold is `(session id, handoff id, epoch)`; the
  sidecar carries the session id and a snapshot from another session is
  refused even when the content id, holder and epoch all match
  (`LeaseRecord.SessionID`, `TestReturnRefusesAnotherSessionsSnapshot`).
- **Acquire:** the write is a compare-and-swap on the epoch that was read,
  and an expired cloud hold is refused until it is reclaimed explicitly
  (`acquireAt`, `TestAcquireIsACompareAndSwap`,
  `TestAcquireRefusesAnExpiredCloudHold`).
- **Return lease:** the return holds the lease it read or it does not apply;
  a failed `Renew` is the refusal, not a warning
  (`TestReclaimDuringReturnRefusesTheApply`).
- **Overwrite:** every in-place apply is preceded by a bundle of the tree it
  replaces, and a failure after the renames rolls back from it
  (`savePreImage`/`rollback`, `TestReturnSavesAPreImageBeforeOverwriting`,
  `TestFailedInPlaceApplyIsRolledBack`).

## What each fix did

| finding | fix | test that fails without it | live |
| --- | --- | --- | --- |
| S5 | `MoveToLocal` writes `pre-apply-*.tar` (a normal v1 bundle, newest 5 kept) inside `.git/star-handoff` before the `Force` apply; a failed apply removes the paths the bundle added and restores the pre-image on a context the cancelled run cannot cut; the path is reported in `ReturnSummary.PreImage` and in the error. The side worktree path is unchanged and never overwrites the user's tree. | `TestReturnSavesAPreImageBeforeOverwriting`, `TestFailedInPlaceApplyIsRolledBack` | yes: real TUI Bring Back |
| S1 | the `== sessionEpoch` arm is deleted. | `TestReturnEpochIsAcceptedOnlyCurrent` | yes: real origin |
| S2 | both pushes are built from one credential-prefixed argv; a failed clear logs at `Warn` with the branch. | `TestPublishClearsTheStaleReturnBranchWithTokenAuth` | yes: real origin |
| S3 | a failed `Renew` returns before the fetch; nothing is applied. | `TestReclaimDuringReturnRefusesTheApply` | no (deterministic unit case) |
| S4 | the lease sidecar is five lines (`handoff_id`, `holder`, `epoch`, `expires_at`, `session_id`); `return.sh` preserves the session; `MoveToLocal` refuses a session mismatch. A four-line sidecar from an older publish is refused at that check. | `TestReturnRefusesAnotherSessionsSnapshot` | no |
| W1 | when the settle or wake cannot reach the machine, or the wake republished the same commit, an existing snapshot is applied; `MoveToLocal`'s guards decide whether it is still this hold. A wake that produces a *new* commit still applies the new one. | `TestSnapshotAdvancedIsWhyARetryNeedsNoCloudWrite` | no |
| W2 | an empty recorded cloud session id (or no record) is a named refusal instead of a no-op pin. | `TestResolveReturnTargetRequiresAPin` | no |
| W3 | `Acquire` is a conditional upsert and refuses an expired cloud hold with `ErrLeaseExpired`. | `TestAcquireIsACompareAndSwap`, `TestAcquireRefusesAnExpiredCloudHold` | no |
| W4 | a failed `session_runtime` write after a successful publish is logged, not returned. | `TestPublishedHandoffWithAFailingRuntimeRowIsNotAFailure` | no |
| R1 | `LeaseStore.CheckEpoch` deleted (no non-test caller); the stale-epoch advice now says to wake the cloud machine once, not to reclaim again. | covered by the epoch tests | – |

## Live proof (2026-12-07)

**S5, through the real TUI.** A clean checkout of `main` (`918dea02e`)
with the laptop's dirty tree was driven through the palette by
`artifacts/handoff-proof/bringback/record_bringback.py` (`--run return`), a
real Deca runner (`deca-2.6-mini`), 194.2 s:

```
OKAY!  Working tree brought back: 1946 tracked, 3 untracked, 0 deleted (handoff ho_de5d1a262). A…   LOCAL
```

The real path wrote the recovery point before the apply:

```
-rw-r--r-- 567296  .git/star-handoff/pre-apply-1796629630729486388-ho_de5d1a2626f7e21e057f454b9c5e38c7.tar
```

Applying that bundle to a fresh clone at the base reproduces the laptop's
pre-return tree exactly (1946 tracked, 2 untracked; `git status` =
` M README.md`, `?? .agents/setup`, `?? laptop-note.txt`) and does **not**
contain the cloud-only `cloud-note.txt`. The tree after the return does
contain the cloud edit and `cloud-note.txt`, so the pre-image is the tree
the apply replaced, not the tree it installed.

**S1 + S2, against the real origin.** A temporary harness (not committed)
cloned `GenLabsAI/star`, published a dirty tree with a token as the only
credential, ran the real `return.sh` in the simulated cloud checkout
(snapshot at epoch 2), then released and re-handoffed the same content
(hold epoch 2) and published again:

```
PASS cloud published snapshot 36e97e93d5cb… at epoch 2
PASS S2: the token-authenticated publish cleared the previous hold's return branch
PASS S1: held epoch 2 refused the predecessor hold's snapshot at epoch 2: This handoff's lease epoch was superseded: snapshot epoch 2, session epoch 2; wake the cloud machine once so it snapshots this hold
```

The S2 step is a real `ls-remote` after the publish (empty). The S1 step
re-seeded the deleted snapshot on the branch to model the pre-fix clear
failure: the old `==` arm accepted it, and this branch refuses it. The
harness's branches were deleted afterwards.

Not live: S3, S4, W1–W4. Their tests are deterministic and local; the live
TUI run exercises none of those windows.

## Notes for the next reviewer

- The pre-image is a *bundle*, not a stash tree, so the existing `Apply`
  verifier restores it and it survives a branch deletion. It does not carry
  gitignored files, which a return trip never overwrites either.
- The rollback runs on `context.WithoutCancel` with its own two-minute bound:
  the apply may have failed *because* the caller's three-minute deadline
  expired, and the bytes still have to come back.
- `TestFailedInPlaceApplyIsRolledBack` injects the failure through
  `MoverOptions.applyHook` (`ApplyStageInstalled`), the same kind of test
  seam `Create` already has (`Options.Hook`). The test asserts the behaviour
  the old code could not produce (mixed tree) rather than compiling against
  the old signature.
- A snapshot published before this branch has no session line; it is
  refused by name rather than applied. That is deliberate: the recording in
  `artifacts/handoff-proof/bringback/gone/` is exactly that snapshot being
  applied to the wrong hold.

---

# Rough edges on `fix/handoff-rough-edges`

R2–R7 are fixed on this branch, based on `fix/handoff-review-findings`
(`266af7472`). R1's nits and N1–N5 are untouched.

## The invariants, in one line each

- **R2 (side worktree):** a side worktree is removed only when this code
  recorded that exact path for that session and handoff, git still lists it
  as a linked worktree, and it is clean; everything else is refused by name
  (`ErrSideWorktreeNotOwned`, `ErrSideWorktreeDirty`,
  `TestSideWorktreeRefusesADirectoryItDidNotCreate`,
  `TestSideWorktreeIsOnlyRemovedWhenRecorded`,
  `TestSideWorktreeReplacesItsOwnCleanWorktree`,
  `TestSideWorktreeRefusalIsNamed`).
- **R3 (quoting):** the checkout name is assigned once through
  `shellQuote` and every use expands the variable, in both generated blocks
  and in the generated bootstrap
  (`TestSetupAndSnapshotBlocksQuoteTheRepoName`,
  `TestBootstrapQuotesTheRepoName`).
- **R4 (snapshot stderr):** a failed `return.sh` keeps its stderr, reported
  as a bounded tail (4 lines, 400 columns) in the snapshot step's message
  (`TestSnapshotBlockReportsReturnStderr`).
- **R5 (status.txt):** the porcelain travels in the manifest, captured by
  `Create` after the stability check proved the tree had not moved, so a
  publish ships the status of the bundle it publishes; `return.sh` writes
  its status after both trees are final, through a temp file and a rename
  (`TestCreateRecordsTheTreesStatus`,
  `TestPublishShipsTheStatusTheBundleDescribes`).
- **R6 (side-mode label):** a side-mode return neither records the session
  local nor releases the cloud hold; the session note, the agent tool text
  and the status toast say the cloud tree was not applied and name the side
  worktree, so the CLOUD badge stays true
  (`TestSideReturnKeepsTheCloudHoldAndSaysItWasNotApplied`).
- **R7 (re-check before apply):** the local HEAD, index tree and worktree
  tree are re-read immediately before an in-place apply, and a change
  refuses with `ErrTreeChanged`
  (`TestReturnRefusesWhenTheTreeChangesBeforeApply`).

## Claims in this review that the branch makes wrong

- "The rough edges and nits are not [fixed] … this branch does not touch
  them" described `fix/handoff-review-findings` only; R2–R7 are fixed on
  this branch.
- R2: "if the directory exists and is dirty, refuse and name it; only
  remove a clean one." Clean is not sufficient: a clean directory this code
  did not record is refused too, and a recorded path git no longer lists as
  a linked worktree is refused.
- R3: "`repoName` is interpolated into the generated shell unquoted" is no
  longer true of either block, nor of `internal/cloud/bootstrap.go`, which
  had the same defect on a non-handoff path.
- R4: "the snapshot hook swallows the only actionable error" is no longer
  true; the generic sentence remains only as a prefix to the real reason.
- R5: "`Publish` then reads `git status` afresh and ships it as
  `status.txt`" is no longer true; the status is captured inside `Create`.
  `apply.sh` can still fail after installing files if the tree moves
  *inside* `Create`'s capture, but the status and the bundle now describe
  one state.
- R6: "Both the lease release and `SetLocalHandoff` run in side mode" is no
  longer true: neither runs in side mode, and the agent tool's
  contradictory closing sentence is gone.
- R7: "Nothing re-checks the tree between `LocalTrees` and `Apply`" is no
  longer true; the re-check is the first thing before the install loop, and
  the pre-image remains as the recovery point for the failure path that
  follows it.

## Failing first, per item

`rough_edges_behaviour_test.go` compiles against `266af7472` and every test
in it fails there for the intended reason:

| item | test | old failure |
| --- | --- | --- |
| R2 | `TestSideWorktreeRefusesADirectoryItDidNotCreate` | no error; the directory is deleted |
| R2 | `TestSideWorktreeIsOnlyRemovedWhenRecorded` | no error; the unreconciled worktree is replaced |
| R3 | `TestSetupAndSnapshotBlocksQuoteTheRepoName` | `$(...)` in the name runs |
| R3 | `TestBootstrapQuotesTheRepoName` | `$(...)` in the name runs |
| R4 | `TestSnapshotBlockReportsReturnStderr` | the reason is discarded |
| R5 | `TestPublishShipsTheStatusTheBundleDescribes` | the applier refuses: "applied tree does not match the source status" |
| R6 | `TestSideReturnKeepsTheCloudHoldAndSaysItWasNotApplied` | the hold is released and the session is recorded local |

R7 cannot be failing-first as written: the old code has no point at which a
test can change the tree between the comparison and the install, so the
test needs the `beforeApply` seam, and against `266af7472` the file does not
compile. Removing only the re-check from the fixed tree reproduces the old
outcome (no error, the concurrent edit overwritten), which is how the test
was checked to guard the behaviour rather than the seam.

## What is still a product decision

A side-mode return keeps the cloud hold, so the session stays CLOUD until
the user reconciles the side worktree or reclaims. Whether it should instead
move to a distinct persisted state (and what the status bar should say) is
a product decision this branch does not make; it only makes the existing
label true.
