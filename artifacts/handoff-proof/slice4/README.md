# Slice 4: the holes the live run left behind

Slice 3 made both directions work on a real runner. This slice fixes the
three things a live run does not prove by itself:

1. **A recreated orb replayed the outbound bundle and silently lost work.**
   The setup step now refuses a superseded outbound tree and restores the
   newest return snapshot instead.
2. **A handback cost a model call.** It still does on this platform build,
   but for a measured reason, and the code now has one place to stop paying
   for it the day the platform grows the right hook.
3. **Direct in-place apply, reclaim and the stale-epoch refusal were
   unit-tested only.** All three ran live, on a real Deca runner.

## The recording

Run at **2026-12-07 03:14–03:18 UTC**. The "laptop" is a checkout on this VM
(host `4sn8iji94b`); the cloud machines were real ephemeral Deca runners
(`deca-2.6-mini`), cloud sessions `e085167c-…` (turn 1, settle, wake) and
`cead58ee-…` (the recreated orb), base commit
`918dea02edf810a86dda4daaaede0b489f5be51b` of `GenLabsAI/star`, handoff
`ho_e4ec5be9ed5a8039d08e5ffc06f8d79c`, 1,946 tracked / 3 untracked / 1
deleted / 569,344 bytes.

`slice4.txt` is the harness output for the whole run: both cloud sessions,
every verdict line, and the token counts. It is the authority.

## 1. A recreated orb does not eat a newer tree

The failure slice 3 documented: the applied marker lives in the checkout
(`.git/star-handoff-applied`). A recreated orb has a fresh clone, no marker,
and the old setup step replayed the outbound bundle — reverting the tree to
the state before the last cloud turn.

What runs now, in the setup block before the worktree is touched:

```
Star handoff ho_e4ec5be9…: the outbound tree is stale (this bundle is epoch 1,
the handoff reached epoch 2 with snapshot 7320f868…), refusing to replay it.
Restoring the newer snapshot instead.
star-handoff: restored snapshot ho_e4ec5be9… (worktree f6b20400…, index 796e996f…)
```

- The outbound branch now carries `worktree_tree` next to `index_tree`, and
  `restore.sh` (a new POSIX script, shipped on the same branch) rebuilds the
  snapshot's tree: pack import, tracked files by `checkout-index`, untracked
  tar, deletions, staged index, real modes, directory modes — then it
  verifies its own result against the snapshot's `status.txt` and refuses to
  report a partial restore.
- **Which tree wins is an epoch comparison, not a guess.** `return.sh` now
  writes the snapshot's lease one epoch past the hold it was given (the tree
  it saw is the one *after* the hold began). A snapshot whose epoch is ahead
  of the outbound sidecar is the session's newer tree; one that is not belongs
  to an earlier hold of byte-identical content and is ignored, so the
  outbound bundle is applied as before.
- A publish is *meant* to clear any return branch left for the same handoff
  id, but the recording here does not prove that it did: the delete push was
  built without the credential helper, so with a token as the only
  credential it failed at Debug level and the previous hold's snapshot
  survived. The `gone/` frames below are that stale branch being restored,
  not a guard working. `publish.go` now builds both pushes from the same
  credential-prefixed argv and logs a failed clear at Warn.
- On the laptop `MoveToLocal` accepts **only** the one epoch past the hold it
  was given and refuses anything else (`ErrLeaseStale`). This README used to
  say "the handed-out epoch or the one past it"; the equal-epoch arm was a
  bug, because `return.sh` can only produce that number from a *previous*
  hold of the same content.

Live proof: turn 2 ran on a **new cloud session** with a fresh clone
(`Cloning into '/tmp/agent-workspace/star'…`, no marker). Its `git status`
came back byte-identical to the snapshot's, the cloud turn's edit
(`NOTES.md`, `cloud-handoff/note.txt`) and its deletion
(`docs/design/slice4-laptop-note.md`) both survived, and the marker read
`ho_e4ec5be9…@7320f868…` — the snapshot, not the bundle.

The non-live half is unit-tested with the same scripts (`replay_test.go`):
no snapshot → the outbound bundle still applies; a dirty target → the
restore refuses before writing.

## 2. The cheaper trigger, measured

The snapshot fires from the resume hook, which the runner executes *before a
model step*. "Bring Back" therefore started a turn: one model call whose
only product is a snapshot.

This slice added the one cheaper trigger Star can reach without a platform
change: `SettleCloudSession`, a promptless attach that hands the runner its
resume script, runs `initialize` and `session/new`, never sends
`session/prompt`, and detaches. Measured on the real runner:

```
[proof]  settle attach error: cloud runner did not run the resume hook without a prompt
[proof]  snapshot before="1b6581b3b3fa" after="1b6581b3b3fa"
[proof]  promptless settle produced the snapshot: false
[proof]  wake turn used 2462 input and 2 output tokens to export one snapshot
```

So on this platform build the hook belongs to the step, not to the attach.
Star pays **2,464 tokens and one model step** for a snapshot that contains no
model output. The code still tries the cheap path once per process and
remembers the answer (a fresh Star re-probes), so the day the platform runs
the hook on attach, handbacks stop costing a call with no further change.

**What it costs in the platform, not just in Star.** The runner writes the
setup and resume scripts to `/tmp/agent-workspace/.agents-run-setup.sh` and
`.agents-run-resume.sh` and runs them as part of starting a step — the
transcript shows `[orb] setup done` and `[orb] resume check ok` before the
model runs. A post-turn hook is therefore not a new mechanism: it is the same
`resume_script` file, run once after `session/prompt` returns and before the
orb idles. Additive field (`post_turn_script`, or `resume_script` with a
`when: turn_end` marker) in the `acp_init` frame next to `setup_script` and
`resume_script`; the bridge writes it to another file and runs it. Cost: one
shell exec (the snapshot is ~0.4 s of git plumbing and one push) per turn on a
machine that is already warm — no model call, no runner wake, no extra
artifact storage. A detach hook would be cheaper still to implement but the
wrong trigger: the laptop drops and rejoins the relay mid-turn (`acp_resume`
exists exactly for that), so "detached" is not "the turn ended", and a
snapshot taken then would race the model still writing files.

## 3. Direct apply and reclaim, live

```
[proof]  return mode: direct (handoff ho_8b2247e0…)
[proof]  direct apply reproduced the cloud status: true
[proof]  direct apply carried the cloud bytes: true
[proof]  lease released after the direct apply: true (epoch 1)
[proof]  reclaim moved epoch 2 -> 3, holder 4sn8iji94b/903cb85c
[proof]  a bring-back after the reclaim is refused: true
[proof]  publishing after the reclaim works: ho_db1f5a94… (epoch 4)
```

The direct path is the one slice 3 never took: the laptop did not touch its
tree during the hold, so the return bundle applied over it in place. The
laptop's `git status` matches the cloud's and the carried files hash
identically.

Reclaim ran while a real runner still held the lease: the epoch moved 2 → 3,
the holder became the laptop, a bring-back was refused because the tree is
already local, and a fresh handoff then succeeded at epoch 4 — the tree really
was handed back, not just marked.

## What this proves, and what it does not

- **Proven live:** the stale-replay refusal and its restore (on a recreated
  orb, with a fresh clone), direct in-place apply, reclaim, the epoch the
  snapshot carries, and the second-handoff refusal.
- **The laptop's own `ErrLeaseStale` is reachable.** An earlier draft said it
  was not; that was wrong. Re-handing off identical content after a bring
  back and a reclaim reuses the handoff id and branch, and with the clear
  broken (above) the old snapshot's epoch is one behind the new hold, so the
  refusal fires on a real row. The refusal is right; the old advice ("reclaim
  and re-export") was not, and now says to wake the cloud machine once so it
  snapshots the current hold.
- **The cloud half of the recreated-orb case is one bake, not a fleet.** A
  new cloud session id produced a new sandbox with a fresh clone here; the
  platform does not promise that, and the warm-orb path is the marker, which
  is unchanged.
- **No laptop divergence in this run.** That path was slice 3's; this run
  took the direct branch on purpose.
- **The settle result is a measurement, not a limitation of the code.** It
  says this bridge runs the resume hook only with a step. If that changes,
  the same code takes the cheap path.

## Files

| file | what it is |
| --- | --- |
| `slice4.txt` | the harness output for the whole run (authority) |
| `../../internal/handoff/restore.sh` | the new snapshot restorer (POSIX sh) |
| `../../internal/handoff/publish.go` | setup block: stale-replay guard; branch sidecars |
| `../../internal/handoff/return.sh` | snapshot lease epoch, one past the hold |
| `../../internal/handoff/mover.go` | accepted snapshot epochs, `ReturnCommit` |
| `../../internal/cloud/settle.go` | the promptless attach and its fallback |
| `../../internal/handoff/replay_test.go` | the same scripts, no cloud |
| `../../tools/handoffproof/slice4.go` | this harness |

## Reproduce

```sh
# unit + integration (no cloud): replay guard, no-snapshot apply, dirty target
go test ./internal/handoff ./internal/sessionruntime -count=1

# the real crossing (needs DECA_API_KEY and a write-scoped GITHUB_TOKEN)
go run ./tools/handoffproof slice4 \
  -base 918dea02edf810a86dda4daaaede0b489f5be51b -work /tmp/slice4 -keep
```
