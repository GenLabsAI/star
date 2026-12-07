# Slice 2: a dirty tree crosses to the cloud

A session running on the laptop publishes its working tree, a cloud session
starts on that tree, and `git status` plus every carried file's sha256 match
on the other side. Staged, unstaged, untracked and deleted paths all survive.

The cloud machine was **real**: a Deca cloud runner (`deca-2.6-mini`), an
ephemeral x86_64 GitHub Actions machine at `/tmp/agent-workspace/star`, git
2.56.1, not a container on this VM and not a mock.

## The recording

`handoff.gif` — five captured frames, about 16 seconds:

1. **Laptop, `/tmp/hp1/laptop`**: the dirty tree — ` D CLA.md`, ` M NOTES.md`,
   one staged file, four untracked paths (including a `0600` secret and an
   executable).
2. **TUI**: `ctrl+p` → filter `hand off` → the palette action **Hand Off to
   Cloud**.
3. **TUI after Enter**: `OKAY! Working tree published (handoff
   ho_09bc973822142cd5fa83c9be881dc6e8): 1946 tracked, 4 untracked …`, and the
   status line flips from `LOCAL` to `CLOUD`.
4. **Cloud machine**: the agent runs
   `cd star; git status --porcelain=v1 --untracked-files=all` and
   `cat .git/star-handoff-applied`; the tool output is the same seven paths,
   and the marker names the same `ho_09bc…` id. The setup log above it says
   `star-handoff: applied ho_09bc… (1946 tracked, 4 untracked entries)` and
   `Star handoff ho_09bc… applied at /tmp/agent-workspace/star`.
5. **Cloud machine**: `sha256sum` of every carried file that still exists.
   Every hash equals the laptop's; `CLA.md` is absent on both sides, which is
   the deletion being real.

The GIF is a **replay of captured terminal frames**
(`frames/*.txt`, from `tmux capture-pane`), not a screen recording: the VM has
no screen recorder and no browser. Every character is from the capture; the
renderer is `render_frames.py`. The authoritative artifacts are the text
files.

`comparison.txt` is the machine comparison: the laptop's porcelain, the
cloud's porcelain, a unified diff of the two (no differences), both sha256
lists and a diff of those (no differences), and the two verdict lines
`porcelain identical: True` / `carried file hashes identical: True`.

`cloud-turn.txt` is the cloud turn's own output, extracted from the local
message store (setup log, porcelain, marker, hashes).

## What this proves

- **The crossing exists in the product.** The TUI action publishes; the next
  prompt for that session starts a cloud turn that fetches and applies the
  bundle in the setup step, before the first model step. No `star` subcommand,
  no manual copy.
- **The tree, not a clone of the base branch.** The cloud did not start from a
  clean `918dea02`: `CLA.md` is deleted, `NOTES.md` is modified, one file is
  staged, and four untracked paths exist. All of that came from the laptop's
  session.
- **Content, not just names.** The six surviving carried files hash identically
  on both machines. The bundle's per-file digests were verified on the way in;
  the sha256 comparison is independent of the bundle.
- **The session record is written.** `session_runtime` for the session is
  `where=cloud, state=moving, handoff_id=ho_09bc…` when published, then
  `cloud_session_id=<id>, state=idle` once the runner names itself. Slice 1's
  table is the place the result is written, as the brief asked.
- **The transport is ordinary git.** One commit on
  `refs/heads/star/handoff/<ho_id>` carries `bundle.tar`, the POSIX-sh
  applier, and the sidecars (`sections.tsv`, `tracked.tsv`, `untracked.tsv`,
  `dirs.tsv`, `deleted.txt`, `base`, `index_tree`, `handoff_id`,
  `status.txt`, `README.md`). The cloud already has repository credentials, so
  no new secret or service is involved. The branch is content-addressed: the
  same tree publishes the same commit, so a retry is not a force-push
  conflict (found by running the TUI twice; fixed in `publish.go`).

## What this does not prove

- **Only laptop → cloud.** There is no return trip in this slice, and no
  concurrent-edit lease: while the cloud holds the tree, a laptop edit would
  be overwritten by the next handoff.
- **One run, one repo, one provider.** The star repository at `918dea02`, one
  model (`deca-2.6-mini`), one cloud image. Other stacks, filesystems (APFS,
  NTFS), Windows/macOS modes, huge payloads and gitignored files are untested.
  Ignored files are deliberately left behind; the manifest lists them.
- **The environment rebuild is not the expensive one.** The star repo's
  generated bootstrap (`go mod download`) took minutes and delayed the first
  step; the recording uses the project's `.agents/setup` hook (echo only), so
  it proves the handoff, not a from-scratch dependency install.
- **Not a durable cloud machine.** The runner is ephemeral. The branch and the
  record survive; the machine does not. Reopening the session later starts a
  new cloud session from the same tree only through the ordinary cloud path.
- **The transcript is a replay.** No pixels from a real screen recorder. The
  model's prose in frame 4 is model-authored; the tool output is not.
- **No throughput or size claims.** That was slice 0's benchmark; this slice
  measures correctness of the crossing, not speed.

## Cloud availability during the recording

The first three cloud attempts (01:32, 01:39, 01:42 UTC) created sessions and
opened the relay, but **no runner ever attached**: the client got
`cloud runner did not announce readiness`. A terminal session created against
the same API also received zero bytes, so it was a platform-wide dispatch
outage, not this feature. The harness that had succeeded at 01:26 failed the
same way, which ruled the TUI out as the cause. The three sessions were
cancelled; the API recovered by 01:53, and the recorded turn is that run.
Nothing in this directory depends on the outage; it is noted so a reader does
not mistake the retries for handoff instability.

## Reproduce

```sh
# unit + round-trip tests for the transport and the applier
go test ./internal/handoff ./internal/sessionruntime ./internal/cloud -count=1

# the same crossing without the TUI (real cloud; needs DECA_API_KEY)
go run ./tools/handoffproof cross \
  -base 918dea02edf810a86dda4daaaede0b489f5be51b -work /tmp/hp -keep

# the TUI path: build, start on a dirty clone, ctrl+p, "hand off", Enter,
# then ask the agent for git status.
go build -o /tmp/star . && /tmp/star --cwd <dirty-clone>
```

## Files

| file | what it is |
| --- | --- |
| `handoff.gif` | the five-frame replay |
| `frames/*.txt` | the raw captures the GIF renders (authority) |
| `comparison.txt` | laptop vs cloud porcelain and sha256, with diffs |
| `cloud-turn.txt` | the cloud turn's setup log and tool output |
| `render_frames.py` | frames → GIF (Pillow) |
| `../../internal/handoff/publish.go` | publish, apply block, brief |
| `../../internal/handoff/apply.sh` | the POSIX-sh applier run in setup |
| `../../internal/handoff/mover.go` | `MoveToCloud` / `Pending` / `Clear` |
| `../../tools/handoffproof/` | the headless crossing used as a control |
