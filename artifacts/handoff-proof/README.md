# Handoff bundle, slice 0: the proof

A dirty working tree on one machine and the same repository on another, at
the same commit, become **byte-identical working trees** when the first is
bundled and the second applies the bundle: same contents, same hashes, same
permission bits, untracked files included, deletions applied, staged versus
unstaged preserved. A damaged bundle is refused before anything is written.

This is a spike. It moves a bundle and nothing else: no transport, no handoff
tool, no dialog, nothing in `internal/cloud/`.

Note on provenance: `docs/design/local-cloud-handoff.md` was not present in
this worktree (it is not on `main` and not in any ref this branch can see), so
the slice works from the design summary in the brief: transcript moves
verbatim, context is derived and rehydrated, environment is recreated, and the
working tree moves as a bundle addressed by a `handoff_id`.

## Files

| file | what it is |
| --- | --- |
| `roundtrip-transcript.txt` | the proof. Real captured output of `run-proof.sh`, ANSI stripped. This is the authority. |
| `proof.gif` | a **replay** of that transcript, rendered as a terminal. Not a screen recording: the sandbox had no recorder. Every character is from the transcript. |
| `run-proof.sh` | the driver: dirty tree → bundle → apply elsewhere → hash comparison, plus the refusal cases. |
| `record-proof.sh` | captures `run-proof.sh` with `script(1)` and renders the GIF. |
| `render_transcript.py` | transcript → GIF replay renderer (Pillow). |
| `bench.txt` | the size and time measurements, captured from the harness. |
| `../../internal/handoff/` | the package: bundle, apply, verify. |
| `../../internal/handoff/FORMAT.md` | the format and why it looks like this. |
| `../../tools/handoffdemo/` | the runnable harness behind every command in the transcript. |

Reproduce (needs `go`, `git`; `unshare` for the identity switch, `Pillow` for
the GIF):

```sh
bash artifacts/handoff-proof/run-proof.sh          # the proof, ~10 s
bash artifacts/handoff-proof/record-proof.sh       # transcript + GIF
go run ./tools/handoffdemo bench                   # the numbers, ~3 min
go test ./internal/handoff -count=1                # the test suite
```

## What the transcript shows, step by step

1. **A dirty tree.** Nine tracked paths (staged edits, unstaged edits, a
   modified binary, a mode change, a staged deletion, an unstaged deletion)
   plus five untracked paths (nested notes, a `0600` secret, an executable, a
   symlink, an empty directory, a `0700` directory) and two ignored paths.
2. **A bundle**: 226 KiB — a 12.7 KiB pack, a 205 KiB untracked tar, and the
   manifest. `tar tf` lists the three sections.
3. **The far side** is a clone of the same repository at the base commit, at
   a different absolute path, with a different git identity.
4. **Apply** runs under `unshare`: hostname `far-cloud`, uid 0 in the
   namespace, umask `077`, a different `HOME`. The bundle carries no uid, gid
   or absolute path, so this changes nothing about the result.
5. **Verification against the manifest**: 25 paths, 0 differences.
6. **Comparison of the two trees, walking both filesystems, no manifest
   involved**: 23 paths identical, 0 differences, and the 3 ignored paths
   (`build`, `build/out.o`, `debug.log`) left behind by design.
7. **`git status --porcelain` is identical** on both sides, and so is
   `git diff --cached --name-status`: the staged/unstaged split survived.
8. **A corrupted pack is refused** (`ErrCorrupt` on the section digest) and
   the target stays clean — nothing was written.
9. **A dirty far side is refused** (`ErrTargetDirty`, with the paths) and its
   one edit is untouched — no merge is attempted.
10. **A file edited mid-bundle is refused** (`ErrConcurrentChange` naming
    `src/parser.go`) and no bundle is produced.
11. **Determinism**: bundling the same tree twice produces the same handoff
    id and the same bytes.

The test suite covers the same ground plus a wrong base commit, a second
apply, a re-addressed manifest, path traversal, and a full-pack variant that
needs no base commit.

## The format, in one paragraph

A bundle is an uncompressed tar of three sections: `tree.pack` (a git
packfile holding the objects behind the source's index tree and working tree,
delta-compressed against the base commit both machines share), `untracked.tar`
(the files git does not track, plus directory modes), and `manifest.json` (a
sha256 per file, a sha256 per section, and a `handoff_id` derived from the
payload). Apply stages the whole tree inside the target's `.git`, verifies
every byte against the manifest on the way in, then renames it into place, one
atomic rename per path, and restores the index from the source's index tree.
Details and the rejected alternatives are in `internal/handoff/FORMAT.md`.

Why binary rather than a textual diff: a pack carries a PNG, a compiled
object, a `0600` mode and a 40 MB blob exactly, with no context matching and
no "binary files differ". Why a thin pack rather than a tree copy: unchanged
megabytes cost nothing, so the bundle tracks the **edit**, not the repository.

## Numbers

Measured on this sandbox (4 vCPU, overlayfs, git 2.43.0, Go 1.27.4). Full
capture in `bench.txt`.

| repo | scenario | dirty payload | bundle | gzipped | bundle/payload | bundle | apply |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 10 MB | small edit | 256 KiB | 263 KiB | 260 KiB | 103% | 0.22 s | 0.16 s |
| 10 MB | all tracked rewritten (worst case) | 10.0 MiB | 10.0 MiB | 10.0 MiB | 100% | 1.08 s | 0.24 s |
| 10 MB | untracked payload | 10.0 MiB | 10.0 MiB | 10.0 MiB | 100% | 0.09 s | 0.20 s |
| 100 MB | small edit | 256 KiB | **269 KiB** | 261 KiB | 105% | 0.67 s | 0.76 s |
| 100 MB | all tracked rewritten (worst case) | 100.0 MiB | 100.0 MiB | 100.0 MiB | 100% | 16.8 s | 2.09 s |
| 100 MB | untracked payload | 100.0 MiB | 100.0 MiB | 100.0 MiB | 100% | 0.35 s | 0.59 s |
| 1 GB | small edit | 256 KiB | **326 KiB** | – | 127% | 2.46 s | 8.81 s |
| 1 GB | untracked payload | 1.0 GiB | 1.0 GiB | 1.0 GiB | 100% | 6.67 s | 20.2 s |
| 250 MB | small edit | 256 KiB | 279 KiB | – | 109% | 0.70 s | 1.72 s |
| 250 MB | all tracked rewritten (worst case) | 250.0 MiB | 250.1 MiB | – | 100% | 40.7 s | 4.79 s |

The payload is incompressible pseudo-random bytes wherever the table says
"rewritten" or "payload", so `bundle/payload` of 100% is the honest worst
case: nothing left to squeeze. `gzipped` is the whole container through gzip,
which is what a transport would send; it does nothing for random data and a
few percent for mixed trees.

**How big does a bundle get?** It tracks the dirty bytes, not the repo. A
256 KiB edit in a 100 MB repo is a 269 KiB bundle (0.3% of the repo); in a
1 GB repo it is 326 KiB (0.03%). The worst case is a payload that is all
incompressible: then the bundle is the payload plus ~1% of framing, and no
format can do better without a chunked/dedup scheme. Text and code do better
than the table: the pack's zlib and delta machinery compresses code well, and
the table deliberately reports random bytes.

**How long does it take?** At 100 MB: 0.7 s to bundle a small edit, 16.8 s to
bundle a full rewrite of every tracked byte, and 0.3 s to bundle 100 MB of
untracked payload. At 1 GB: 2.5 s and 8.8 s for a small edit (bundling and
applying), 6.7 s and 20.2 s for a 1 GB untracked payload. Two things dominate
and neither is the *payload*:

- **Bundling** reads the whole tree once to hash it, then git reads it again
  to stage it, then the packer compresses what changed. On a small edit the
  cost is the tree scan (2.5 s for 1 GB), not the edit.
- **Applying** writes the payload, then verifies the resulting tree by
  hashing all of it: 8.8 s on a 1 GB repo with a 300 KiB bundle. That is the
  price of the proof, not of the transfer.

The worst case flattens to ~6 MB/s once a tree has enough large blobs for the
packer's delta search to cost real time: 9.3 MB/s at 10 MB, 6.0 MB/s at
100 MB, 6.1 MB/s at 250 MB (40.7 s). Extrapolating that rate, a 1 GB
all-tracked incompressible rewrite is roughly three minutes of bundling — the
case not run here because of disk, not because the format changes shape.
Incompressible data also defeats delta search, so these are the bad numbers,
not the typical ones.

**Where is the cap?** The format stops being sane when the *payload* stops
being sane, and the wall is transfer, not CPU:

- ~100 MB: fine. Seconds of CPU, and a few seconds over a fast link.
- ~1 GB: workable. 7 s to bundle, 20 s to apply, ~2 GB of scratch disk on the
  far side (bundle plus staging tree). Over a 30 Mbps uplink the transfer is
  ~4.5 minutes, which dwarfs the CPU work.
- ~5 GB: painful. Minutes of CPU for incompressible content, ~10 GB of scratch
  disk, and ~25 minutes of transfer. At this point a resumable, chunked
  transfer with a per-chunk manifest is the right shape, and this single-file
  container is the wrong one.
- The absolute limit on the far side is disk: it needs the bundle **and** a
  staging copy of the tree (≈ 2× payload) before the first rename.

`MaxBytes` (default 4 GiB) already refuses a bundle larger than that.

## Failure modes found while building this

1. **A tree tip does not prune.** `git pack-objects --revs <tree> ^<base>`
   applies exclusions to commit walks only, so it packs every blob under the
   tree. The first cut shipped 30% of the repository for a 256 KiB edit.
   Wrapping each tree in a deterministic throwaway commit fixed it (0.3%).
   This is the single most important measurement in the slice.
2. **Corruption after partial writes.** The first apply wrote files as it
   verified them, so a bad untracked entry left a half-applied tree. Apply now
   stages and verifies everything inside `.git` first; a corrupt bundle never
   touches the worktree.
3. **Apply is O(tree), not O(payload).** It materializes and verifies every
   tracked path, so a 300 KiB bundle onto a 1 GB repo takes 8.8 s. Correct,
   but the obvious optimization (skip unchanged paths, verify by hash only)
   would make it O(diff).
4. **Not idempotent.** A second apply is refused as a dirty target, which is
   right, but it means recovery from a crash mid-rename needs a revert first
   (`git checkout -- .` on the far side). There is no journal.
5. **No lease.** Apply assumes it owns the target between the cleanliness
   check and the renames. An edit that lands in that window is overwritten,
   and the post-apply verification will not notice: the tree matches the
   manifest, the concurrent edit is simply gone.
6. **Ignored files are dropped on purpose.** That is right for `node_modules`
   and build output. It is a data-loss risk for an ignored file the session
   actually edited (`.env`, a local config). The manifest names every skipped
   path under `ignored_skipped` so the drop is visible, but the policy is a
   product decision, not a format one.
7. **A same-size, same-mtime rewrite during bundling escapes the stability
   check.** The check compares size, mode and mtime. A rewrite that preserves
   all three is caught only if it happened before git wrote the blob (the blob
   is hashed against the earlier disk hash).
8. **Submodules, sockets and FIFOs are skipped with a warning**, not carried.
   A FIFO in a working tree will make `TakeSnapshot` fail rather than silently
   differ.

## What this proves, and what it does not

**Proves.** For a dirty tree with staged, unstaged, binary, mode-changed,
deleted and untracked content, a bundle applied on a clone at the same base
commit produces a tree that is identical by filesystem walk (contents, hashes,
modes, symlinks, empty directories), with the same `git status` and the same
staged set. A bundle with a flipped bit in either section is refused by
digest; a manifest edited in flight is refused by id; a path that escapes the
worktree is refused; a target already dirty or at a different commit is
refused; a source file moving under the bundler is refused. Bundling the same
tree twice gives the same bytes. None of this depends on the target's absolute
path, uid, hostname, umask or git identity.

**Does not prove.** It ran on one machine: "another machine" is a different
directory, a user namespace, a hostname, a umask and a git identity, not a
second computer or a network hop — there is no transport here. The 1 GB rows
were measured on one overlayfs with one git version (2.43.0) and one Go
toolchain; other filesystems (case-insensitive, APFS, NTFS) will have their own
path and mode surprises, and Windows/macOS mode semantics are untested. The
bundle does not carry ownership, xattrs, mtimes, sparse files, hardlink
identity or submodules. Two concurrent applies to one target are not tested
and not prevented. The GIF is a replay of a transcript, not a screen capture.
Nothing here has been through the released `star` binary: this is a new
package with a harness, not a feature.

## What this rules in or out for the rest of the design

**Rules in.**

- The three-way split holds: transcript moves verbatim, context is derived,
  and the working tree moves as a **binary patch against a shared base**.
- Thin packs are the right object format: unchanged bytes are free, and a
  bundle is proportional to the edit.
- The **index tree must travel** alongside the working tree. Without it the
  far side cannot tell a staged change from an unstaged one, and "the same
  session, elsewhere" is not true.
- A content-derived `handoff_id` is enough to address a bundle and to detect
  a manifest edited in flight, provided the id arrives out of band.
- Per-file sha256 plus section digests are cheap enough to be mandatory, and
  they buy a refusal *before* anything is written.
- Real permission bits belong in the manifest: git's 644/755 cannot express a
  `0600` secret or a `0700` directory, and sessions do have those.
- Gitignored paths should not move. They are environment.
- The far side needs the base commit. That is a reasonable premise (the cloud
  workspace is a clone), and the `full_pack` variant exists for when it fails.

**Rules out.**

- Copying the working tree, tarring the repo, or shipping a `git bundle` of
  the working state: the first two are unbounded in repo size, the third
  cannot carry untracked files or per-file hashes.
- Packing bare trees: measured 33× worse.
- Merging into a dirty far side, or applying over one silently. Refusing is
  the only defensible default; anything else needs a product decision.
- Treating mtimes or ownership as part of "the same tree": they make bundles
  non-deterministic and do not survive a machine change anyway.
- A hide-and-retry model for concurrent edits: with no lease on either side,
  both ends can believe they own the tree.

**Decisions the next slice has to make.**

1. **Who owns the tree during a handoff.** A lease (the handoff record) or a
   lock file, and what the local side does while the far side holds it. Without
   this, failure mode 5 is a data-loss bug, not a footnote.
2. **What "dirty far side" means in the product.** Refuse is the format's
   answer; the product needs a policy (hand back first? stash to a
   `handoff/<id>` ref? prompt?).
3. **Ignored files.** Carry a named allowlist (`.env*`), or refuse to hand off
   when the session touched an ignored file, or accept the drop and say so.
4. **Transfer shape.** Above ~1 GB payload, a single-file bundle is the wrong
   container: chunk it, hash per chunk, resume. The manifest already has the
   shape for it (per-section, per-file digests).
5. **Apply cost.** Make apply O(diff) by skipping unchanged tracked paths and
   verifying them by hash instead of rewriting them, or drop the full-tree
   verification and rely on git's index. For 1 GB repos the current 9 s per
   handoff is the difference between "instant" and "noticeable".
6. **A journal for the rename phase**, so a crashed apply can be resumed or
   unwound instead of leaving a partial tree.
