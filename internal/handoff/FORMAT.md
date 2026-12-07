# Handoff bundle format, v1 (spike)

Moves a *dirty* working tree between two machines that share a git repository.
It is a patch, not a copy: a bundle carries the staged tree, the working tree
and the untracked files, addressed by a `handoff_id`, with hashes on every
file so the far side can refuse anything that does not check out.

The split this serves: a session has a transcript (moves verbatim), context
(derived, rehydrated on the far side) and environment (recreated, never
moved). This format moves the working tree and nothing else.

## Container

An uncompressed tar with three entries, written in this order:

| entry | contents |
| --- | --- |
| `tree.pack` | git packfile of the objects behind the index tree and the working tree |
| `untracked.tar` | untracked files and symlinks |
| `manifest.json` | the manifest, written last because it describes the first two |

`tar tf` and `tar xf` make a bundle inspectable with tools everyone has; no
custom framing. The container is uncompressed because the pack is already
zlib-compressed and because compression is the transport's job (the proof
measures the gzip size a relay would actually send).

## Manifest

```jsonc
{
  "version": 1,
  "handoff_id": "ho_cee4e0ed95ea91ff2a6b587aa947a7be",
  "source": { "hostname": "...", "user": "...", "worktree": "/abs/path", "git": "..." },
  "base_commit": "<sha>",          // what the pack is a delta against
  "full_pack": false,              // true: self-contained, base not required
  "index_tree": "<sha>",           // what was staged, as a tree
  "worktree_tree": "<sha>",        // the tracked working tree, as a tree
  "tracked":   [{"path","kind","mode","size","sha256","oid"}],
  "untracked": [{"path","kind","mode","size","sha256"}],
  "dirs":      [{"path","kind":"dir","mode","sha256":""}],
  "deleted":   ["path", ...],
  "ignored_skipped": ["build/", "debug.log"],   // named, not silently dropped
  "sections": [{"name","size","sha256"}, ...],  // digests of the two payloads
  "stats": { ... }
}
```

`mode` is the permission bits actually on disk, not git's 100644/100755
approximation: a `0600` secret stays `0600`, a `0700` directory stays `0700`.
`oid` is the git blob id for tracked entries; the far side reads the content
by oid and checks it against `sha256` before writing it.

The published branch also carries `worktree_tree` beside `index_tree`, so a
recreated orb can compare its outbound tree with the newest snapshot without
importing anything.

`handoff_id` is `ho_` + the first 16 bytes of sha256 over the payload view:
version, base, both trees, `tracked`, `untracked`, `dirs`, `deleted` and
`sections`. It deliberately excludes `source`, so the same dirty tree bundles
to the same id (and the same bytes) on any machine, and any change to a file,
a mode or a payload changes it.

A manifest cannot authenticate itself — a bundle could be rebuilt with a
fresh consistent id. The id is only worth as much as where it came from, so a
caller that learned it out of band (a handoff record, a log line, a branch
name) passes it as `ExpectID` and the far side refuses a mismatch.

## Why a thin pack

- **Binary.** A textual diff cannot represent a PNG, a compiled object or a
  `0600` mode, and it has to guess. A pack carries bytes exactly.
- **Delta against the base.** Both machines have the repository at the base
  commit. Only objects the dirty state needs travel; unchanged megabytes cost
  nothing. A 100 MB repo with a small edit produces a bundle measured in
  hundreds of KiB (see `bench.txt`), which is what makes the format viable at
  all: a copy-the-tree design would move the whole repository per handoff.
- **Exclusions need commit tips.** `git pack-objects --revs <tree> ^<base>`
  does *not* prune objects reachable from `<base>`: revision exclusions apply
  to commit walks, so a bare tree tip re-lists every blob under it. The first
  cut of this package did exactly that and produced 30% of the repository for
  a 256 KiB edit. The fix is to wrap each tree in a throwaway commit
  (deterministic identity and date, parented on the base) and pack those:
  same tree, real exclusions, 0.3%.

Alternative considered: `git bundle`. It is the same object machinery, but a
bundle can only carry commits reachable from refs, it has no place for
untracked files or per-file hashes, and its prerequisites are ref-based. It
would end up inside a container of its own with a manifest next to it. This
format reuses the pack and nothing else.

`full_pack` exists for the case where the far side cannot be assumed to have
the base commit (a fresh clone, a different repository copy). It costs the
whole tree.

## What travels

Carried: tracked file contents; real permission bits; the staged/unstaged
split (the index tree is restored with `git read-tree`, so the far side shows
the same `git status`); untracked files, symlinks and empty directories;
directory modes; deletions (tracked paths absent from the working tree).

Not carried, on purpose:

- **gitignored paths.** They are environment (`node_modules`, build output,
  `.env`), recreated rather than moved. The manifest names them under
  `ignored_skipped` so the omission is visible.
- **mtimes.** Container headers are zeroed, which is what makes bundles
  deterministic. Timestamps are environment, not session.
- **ownership, uid/gid, xattrs, hardlink identity.** Modes travel; identity
  does not, so applying as another user is not a permission change.
- **history, refs, stash, submodule contents.** A submodule path is skipped
  with a warning in `warnings`.
- **sockets, FIFOs, device files.** They cannot be carried and are refused
  rather than dropped.

## Apply

1. Read the container, hashing each section as it lands in scratch.
2. Check the manifest version, recompute `handoff_id`, compare `ExpectID`.
3. Compare section sizes and digests with the manifest.
4. Validate every path: relative, clean, no `..`, nothing under `.git`,
   nothing underneath a symlink the bundle itself would create.
5. Open the target: it must be a git worktree, contain the base commit, be at
   the base commit, and be clean (`git status --porcelain` empty).
6. `git index-pack --fix-thin` the pack into the target's object store, then
   confirm every oid the manifest names now resolves.
7. Build the whole tree in a scratch directory inside the target's `.git`,
   hashing every blob and every tar entry against the manifest on the way in.
8. Only now touch the worktree: create directories, then one `rename` per
   path, then apply deletions, then `git read-tree <index_tree>`, then set
   directory modes.
9. Verify the resulting tree against the manifest and fail if anything is off.

Steps 1–7 are pure: a corrupted bundle is refused before the worktree is
touched. The one mutation before step 8 is the pack import, which only adds
objects (the same garbage a failed fetch leaves).

## Failure modes

| situation | result |
| --- | --- |
| pack or untracked tar damaged in transit | `ErrCorrupt` on the section digest, nothing written |
| manifest edited in flight | `ErrCorrupt` on the id recomputation, nothing written |
| manifest file hash edited and the id recomputed | `ErrCorrupt` on the first blob whose content disagrees, nothing written |
| path traversal or a path under a symlink | `ErrCorrupt` before any write |
| target missing the base commit | `ErrBaseMismatch`, nothing written |
| target already dirty | `ErrTargetDirty` with the paths, nothing written |
| source file changes while bundling | `ErrConcurrentChange` naming the paths, no bundle produced |
| crash during the rename phase | some paths installed, the rest not; the report names the counts, and re-applying needs the target reverted first |

A file rewritten with exactly the same size and mtime during the window
between hashing and staging is not detected by the stability check; it is
still detected if it happened before git wrote the blob, because the blob is
hashed against the earlier disk hash.

## Return snapshots

The other direction uses the same bundle and the same verifier, but the far
side has no Go binary, so it publishes a *snapshot* instead of a bundle:

```
refs/heads/star/return/<handoff_id>   (one commit; .star/handoff/*)
  tree.pack        thin pack of the index tree and worktree tree vs base
  untracked.tar    untracked files and symlinks
  base, index_tree, worktree_tree
  modes.tsv        path <TAB> disk mode for every tracked/untracked path
  dirs.tsv         path <TAB> mode for every non-ignored directory
  deleted.txt, status.txt, untracked.list
  lease            handoff_id / holder / epoch / expires_at
```

`internal/handoff/return.sh` writes it with git plumbing only. On the laptop,
`BuildReturnBundle` imports the pack, hashes every blob and untracked entry,
and writes a normal v1 container, so `Apply` verifies it exactly like an
outbound bundle. The handoff id of the return bundle is computed on the
laptop from the rebuilt payload; the out-of-band anchor is the snapshot
commit plus the lease sidecar, whose epoch must match the local lease row.

Why a snapshot and not a shell-written manifest: the id is a sha256 over a
canonical JSON view of the manifest, and reproducing Go's JSON byte-for-byte
in POSIX sh is a bug waiting to happen. Keeping the framing in Go means the
format still has one writer and one verifier.

A return bundle is applied **directly** only when the laptop's HEAD, index
tree and worktree tree still equal the outbound ones. Otherwise it is
checked out in `<repo>/.crush/handoffs/<session>/<id>` and the local edits
are left exactly as they were; `.git/info/exclude` keeps that scratch tree
out of `git status`.

The snapshot's `lease` sidecar names one epoch **past** the hold it was
given: the tree it captured is the one that exists after the hold began. The
laptop therefore accepts the handed-out epoch or the one past it, and the
cloud side can tell a snapshot that is newer than its own bundle from one
that is not.

## Replaying on a recreated orb

A recreated cloud machine has no `.git/star-handoff-applied` marker, so the
setup step used to replay the outbound bundle — silently reverting the tree
to the state before the last cloud turn. The setup step now looks for
`refs/heads/star/return/<id>` before touching the worktree:

- **snapshot epoch ahead of the bundle's** → the bundle is superseded. It is
  refused and `restore.sh` rebuilds the snapshot's tree instead (pack import,
  tracked files by `checkout-index`, untracked tar, deletions, staged index,
  real modes), then verifies the result against the snapshot's `status.txt`.
  The marker records `<id>@<snapshot commit>`.
- **no snapshot, or one that is not newer** → the outbound bundle is applied
  as before. A snapshot that is not newer belongs to an earlier hold of
  byte-identical content; `Publish` clears that branch for the same reason.

## The lease

`handoff_lease` (SQLite) holds one row per session: holder, monotonic epoch,
handoff id, the outbound trees, acquisition and expiry. The holder is a
machine plus a process instance. Every publish takes it before hashing and
transfers it to `cloud/<handoff_id>` at the same epoch; every return apply
checks the snapshot's epoch against it and refuses a superseded or expired
lease. Reclaim bumps the epoch, which invalidates anything in flight. The
same record travels on the branch as the `lease` sidecar, so the far side
echoes the ownership it was given rather than choosing its own.

Return snapshots are pushed by the cloud machine, so that turn needs a
write-capable git credential. Star sends its own token in the session
config; without one the runner falls back to a read-only CI token and the
push is refused with 403 (observed live in `artifacts/handoff-proof/slice3`).

## Possible next steps (not done here)

- A handoff record that carries the `handoff_id` out of band (the transport's
  job) so `ExpectID` is always checked against something the wire cannot
  rewrite.
- An incremental variant: send only the pack and let the far side keep a
  cache of previously received bundles.
- A lock file or a lease on the source, so two handoffs cannot interleave.
- zstd instead of zlib inside the pack (`pack.compression` and `core.compression`
  are configurable; not measured here).
