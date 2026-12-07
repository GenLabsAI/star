# Slice 3: the tree comes back, and only one side may write

Two things this slice adds to the laptop → cloud crossing:

1. **The return trip.** A cloud machine's working tree comes back to the
   laptop with the same guarantees as the outbound direction: staged,
   unstaged, untracked and deleted paths survive, `git status` matches, and
   the same session/runtime row now says `where=local`. When the laptop has
   its own edits, the cloud tree goes to a **side worktree** and nothing is
   overwritten.
2. **The ownership lease.** One holder per session, with an epoch, an
   expiry, a durable record and a copy that travels out of band. A second
   handoff while another side holds the tree is **refused**, not silently
   applied.

## The recording

Run at **2026-12-07 02:41–02:47 UTC**. The "laptop" is a checkout on this
VM (host `4sn8iji94b`); the cloud machine was a **real ephemeral Deca
runner** (`deca-2.6-mini`), cloud session
`2d4ba134-2c7f-4702-a6e4-f835a92edf52`, checkout `/tmp/agent-workspace/star`,
base commit `918dea02edf810a86dda4daaaede0b489f5be51b` of
`GenLabsAI/star`.

1. **Laptop publishes** `ho_1263ba5a331675243f441f83cf7b009b`:
   1946 tracked (1 staged, 2 unstaged), 3 untracked, 1 deleted, 1 ignored
   path left behind, 569,344 bytes. The lease moves to
   `cloud/ho_1263…` at epoch 1, expiring 15 minutes later.
2. **The refusal.** A second `MoveToCloud` is attempted immediately:
   ```
   Another machine holds this session's working tree: held by
   cloud/ho_1263ba5a331675243f441f83cf7b009b until 2026-12-07T02:56:30Z
   (in 15m7s); bring it back or reclaim it first
   ```
   Nothing was re-hashed, re-published or overwritten. This is the
   data-loss case the design calls out.
3. **Cloud turn 1** applies the bundle in the setup step before the model
   runs, then the agent (a real model on the real runner) edits `NOTES.md`,
   adds `cloud-handoff/note.txt`, deletes the staged
   `docs/design/slice3-laptop-note.md`, and runs the exporter that travelled
   on the handoff branch:
   `star-handoff: return snapshot fcaaba73… on star/return/ho_1263…`.
4. **Wake turn.** A second real turn on the same session asks for nothing
   but "OK"; the resume hook runs before the model step and publishes a
   fresh snapshot (`e8220fff…`). This is the product path: the laptop never
   depends on the model running a script.
5. **Laptop diverges** while the cloud holds the tree: it edits `README.md`
   and creates `slice3-local-during-hold.txt`.
6. **Return trip.** The laptop fetches the snapshot, checks its lease epoch
   (1), rebuilds a v1 bundle (`ho_59602606…`) and applies it into
   `.crush/handoffs/<session>/ho_59602606…` because the local tree had
   diverged. The laptop's own tree is byte-identical afterwards; the side
   worktree's `git status` is byte-identical to the cloud's; the carried
   files hash identically on both machines.
7. **Recovery state.** The lease is released, and `session_runtime` for the
   *same* session reads `where=local state=idle
   handoff=ho_59602606…`.

`roundtrip.txt` is the harness output for the whole run (the authority).
`comparison.txt` is the machine comparison: cloud status, side status,
their diff (no difference), laptop status, both hash lists, and the verdict
lines. `cloud-turn.txt` is the two cloud turns' transcript, including the
setup line that applied the bundle and the resume line that snapshotted it.
`refusal.txt` is the refusal. `reconcile.diff` is what the user sees when a
diverged tree comes back.

## What this proves

- **The return crossing is real.** A tree edited on a real cloud runner —
  tracked edit, untracked file, deletion of a staged path — came back and
  reproduced the cloud's `git status` exactly. The content hashes match
  independently of the bundle's own verification.
- **Divergence never overwrites.** The laptop's edits survived byte-for-byte;
  the cloud tree landed in a side worktree; the side worktree is excluded
  from the user's status via `.git/info/exclude`, so it does not look like a
  new local change. A diff is written beside it.
- **The lease refuses the unsafe operation.** The second handoff failed
  before any work, naming the holder and the expiry. The epoch is carried on
  the branch in a `lease` sidecar; the receiving side checks it against its
  own row (a stale epoch is refused; unit-tested). Every cloud turn that
  names itself renews the row, and the handback renews it before fetching,
  so the 15-minute expiry measures *silence* from the holder rather than
  wall-clock time.
- **The session keeps its identity.** Same session id, same
  `session_runtime` row, now `where=local`; the transcript gets an
  attributable note ("Picked up work from the cloud machine (handoff …)").
- **The product's snapshot path works without the model.** The wake turn's
  resume hook published the snapshot before its model step; the harness also
  recorded the agent running the same exporter explicitly in turn 1.

## Bugs the live run found

1. **The cloud runner's default git token is read-only.** The first live
   attempt (02:23 UTC) applied the bundle and made the edits, but
   `return.sh` got **403** pushing the snapshot branch. The harness had not
   sent the write-scoped `GITHUB_TOKEN`; the product does send its own token
   in the session config, and with it the push succeeded. Star's error when
   no snapshot exists now says the cloud credential cannot push, instead of
   only suggesting a wake.
2. **A ref cannot be both a branch and a directory.** The first unit run
   pushed `star/handoff/<id>/return` while `star/handoff/<id>` existed; git
   rejected it. Return snapshots now live on `star/return/<id>`.
3. **The snapshot's trees are not fetched by `git fetch`.** They live inside
   `tree.pack`, which is a blob in the snapshot commit, so the laptop
   imports the pack before reading the trees (the same "only adds objects"
   mutation the apply path already makes).
4. Platform dispatch dropped the runner once ("did not announce readiness",
   02:41 retry); the successful run is the one recorded. Same outage slice 2
   documented.

(The harness also compared status lists in different orders and printed one
false verdict; it now sorts both. That was a proof bug, not a product bug.)

## What this does not prove

- **Not a physical laptop.** Both the laptop checkout and the orchestrating
  process ran on this VM. The cloud half was a real remote runner; the
  laptop half was a real worktree, git and process, but not a second
  computer or a TUI sitting in front of a person.
- **One run, one repo, one model, one base commit.** No Windows/macOS
  filesystems, no huge payloads, no submodules.
- **The direct-apply branch is unit-tested, not live.** The live run took the
  side-worktree branch on purpose (the laptop diverged during the hold).
- **Reclaim and the stale-epoch refusal are unit-tested, not live.** The live
  refusal is the second handoff. `/cloud off` reclaiming was not exercised
  through the TUI.
- **A dead cloud machine still loses its tree.** The snapshot is pushed by
  the machine that holds it. If the orb is recreated rather than reused, the
  setup step re-applies the outbound bundle and edits made between the last
  snapshot and the death are gone. The wake path used a warm, reused runner;
  the cold path was not tested.
- **The wake turn costs a model call.** The snapshot is deterministic, but a
  turn has to start. A cloud-side post-turn hook would remove the cost; the
  exporter is already there, only the trigger is missing. The live run used
  the resume hook (which fires before a model step), so this is the path
  measured.
- **No GIF and no TUI frames.** This slice is text captures from the real
  processes; there is no screen recording, and the palette actions were not
  clicked through here (the workspace methods they call are what the harness
  called).

## Files

| file | what it is |
| --- | --- |
| `roundtrip.txt` | full harness output, including both cloud turns (authority) |
| `comparison.txt` | cloud vs side status and hashes, laptop status, verdicts |
| `cloud-turn.txt` | the cloud turns' transcript: setup apply, edits, exporter, resume |
| `refusal.txt` | the second handoff being refused |
| `reconcile.diff` | the diff a diverged return shows the user |
| `../../internal/handoff/return.sh` | the far-side exporter (POSIX sh) |
| `../../internal/handoff/return.go` | snapshot → v1 bundle, side worktree, fetch |
| `../../internal/sessionruntime/lease.go` | the lease, epoch fencing, reclaim |
| `../../tools/handoffproof/roundtrip.go` | this harness |

## Reproduce

```sh
# unit + integration (no cloud): direct apply, side worktree, stale epoch
go test ./internal/handoff ./internal/sessionruntime -count=1

# the real crossing (needs DECA_API_KEY and a write-scoped GITHUB_TOKEN)
go run ./tools/handoffproof roundtrip \
  -base 918dea02edf810a86dda4daaaede0b489f5be51b -work /tmp/slice3 -keep
```
