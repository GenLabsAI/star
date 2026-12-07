#!/bin/sh
# Star handoff return snapshot, v1.
#
#   sh return.sh <repo> [handoff_id]
#
# Runs on the machine that currently holds a session's working tree (the
# cloud side). It captures that tree as two git trees plus a handful of
# text sidecars and pushes one commit on
# refs/heads/star/return/<id>. The laptop rebuilds a normal v1
# handoff bundle from the snapshot and applies it with the same verifier as
# the outbound direction, so the return trip keeps the same guarantees:
# staged/unstaged split, untracked files, deletions and real modes.
#
# Only git, tar, stat, dd and sha-free plumbing are needed. The bundle id is
# not computed here on purpose: JSON and sha256 framing stay in Go, where
# the format already lives.
#
# Sidecars written into the snapshot commit, under .star/handoff/:
#   tree.pack       thin pack of the index tree and worktree tree vs base
#   untracked.tar   untracked files and symlinks
#   base, index_tree, worktree_tree
#   modes.tsv       path <TAB> mode for every tracked and untracked path
#   dirs.tsv        path <TAB> mode for every non-ignored directory
#   deleted.txt     tracked paths absent from the worktree
#   status.txt      this machine's porcelain, for verification
#   lease           handoff_id / holder / epoch / expires_at
#   untracked.list  the untracked paths, one per line
set -eu

repo=${1:?usage: return.sh <repo> [handoff_id]}
cd "$repo"
meta="$repo/.git/star-handoff"
if [ -f "$meta/handoff_id" ]; then
  id=${2:-$(cat "$meta/handoff_id")}
else
  id=${2:-}
fi
[ -n "$id" ] || { echo "star-handoff: no handoff id; this checkout was not handed off" >&2; exit 1; }

# A snapshot is only meaningful from a checkout that actually holds this
# handoff. A fresh workspace (an orb that was reaped and recreated, or one
# whose setup step never reached the apply block) has the base commit and a
# clean tree; snapshotting it and applying that here looks like a successful
# return while every file the session had is gone. The marker is written by
# the applier or the restorer, so it is the honest answer to "did this
# checkout ever see the handoff?".
applied=$(cat "$repo/.git/star-handoff-applied" 2>/dev/null || true)
case "$applied" in
  "$id"*) ;;
  *)
    echo "star-handoff: this checkout never applied handoff $id (marker: ${applied:-absent}). It is a fresh workspace, not this session's tree, so it has no return snapshot to publish." >&2
    exit 1
    ;;
esac
base=$(cat "$meta/base" 2>/dev/null || git rev-parse HEAD)
head=$(git rev-parse HEAD)
if [ "$head" != "$base" ]; then
  echo "star-handoff: HEAD is $head but the handoff base is $base. Reset the commits (git reset --soft $base) before handing back; a handoff moves a dirty tree, not history." >&2
  exit 1
fi
# The snapshot is the tree after the hold began, so it names the next
# epoch: a side that only has the outbound bundle (a recreated orb) can
# then tell that its bundle is an older tree, and the laptop can accept
# either the epoch it handed out or the one snapshot past it.
if [ -f "$meta/lease" ]; then
  lease_id=$(sed -n 1p "$meta/lease")
  lease_holder=$(sed -n 2p "$meta/lease")
  lease_epoch=$(sed -n 3p "$meta/lease")
  lease_expires=$(sed -n 4p "$meta/lease")
  # The fifth line names the Star session that took the hold. Two sessions
  # can hand off byte-identical trees and therefore share this handoff id,
  # so the laptop refuses a snapshot whose session is not its own.
  lease_session=$(sed -n 5p "$meta/lease")
  case "$lease_epoch" in ''|*[!0-9]*) lease_epoch=0;; esac
  if [ -n "$lease_session" ]; then
    lease=$(printf '%s\n%s\n%s\n%s\n%s\n' "$lease_id" "$lease_holder" "$((lease_epoch + 1))" "$lease_expires" "$lease_session")
  else
    lease=$(printf '%s\n%s\n%s\n%s\n' "$lease_id" "$lease_holder" "$((lease_epoch + 1))" "$lease_expires")
  fi
else
  lease=$(printf '%s\ncloud/unknown\n1\n0\n' "$id")
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/star-return.XXXXXX")
trap 'rm -rf "$work"' EXIT INT TERM
branch="star/return/$id"

index_tree=$(git write-tree)
# The worktree tree carries tracked paths only, so untracked files keep
# travelling in their own tar and stay untracked on the far side.
tmp_index="$work/index"
GIT_INDEX_FILE=$tmp_index git read-tree "$index_tree"
GIT_INDEX_FILE=$tmp_index git add --update -- .
worktree_tree=$(GIT_INDEX_FILE=$tmp_index git write-tree)

# The status is the applier's expected final state, so it has to describe
# the trees this snapshot carries: capture it after both trees are written,
# not before. The temp file is renamed into place so a reader never sees a
# half-written status.
git -c core.quotepath=false status --porcelain=v1 --untracked-files=all > "$work/status.txt.tmp"
mv "$work/status.txt.tmp" "$work/status.txt"

git ls-tree -r --name-only "$worktree_tree" | sort > "$work/tracked.list"
git ls-files --others --exclude-standard | sort > "$work/untracked.list"

# A checkout the setup step created for this wake-up holds only the outbound
# bundle until something is written here. Publishing that tree as the cloud
# machine's tree would let the laptop report the copy it already has as work
# that came back, which is how a reaped orb silently loses a session. The
# snapshot still travels, but it says outbound_only, and the laptop refuses
# it with a named reason instead of applying it. The flag is set by the
# applier and never by the restorer, so a restored snapshot is unaffected.
outbound_only=0
if [ -f "$meta/fresh-wake" ]; then
  out_tree=$(cat "$meta/worktree_tree" 2>/dev/null || true)
  out_index=$(cat "$meta/index_tree" 2>/dev/null || true)
  if [ "$worktree_tree" = "$out_tree" ] && [ "$index_tree" = "$out_index" ]; then
    outbound_only=1
    echo "star-handoff: this checkout was created for this wake-up and nothing has been written here; the snapshot is the outbound tree, not the session's cloud work." >&2
  fi
fi
printf '%s\n' "$outbound_only" > "$work/outbound_only"

mode_of() {
  if [ -L "$1" ]; then
    printf '777'
  elif p=$(stat -c '%a' "$1" 2>/dev/null); then
    printf '%s' "$p"
  elif p=$(stat -f '%Lp' "$1" 2>/dev/null); then
    printf '%s' "$p"
  else
    printf '644'
  fi
}

: > "$work/modes.tsv"
while IFS= read -r path; do
  [ -n "$path" ] || continue
  case "$path" in *"	"*) echo "star-handoff: cannot hand back a path containing a tab: $path" >&2; exit 1;; esac
  printf '%s\t%s\n' "$path" "$(mode_of "$path")" >> "$work/modes.tsv"
done < "$work/tracked.list"
while IFS= read -r path; do
  [ -n "$path" ] || continue
  printf '%s\t%s\n' "$path" "$(mode_of "$path")" >> "$work/modes.tsv"
done < "$work/untracked.list"

# Untracked payload. An archive with no members is a pair of zero blocks;
# Go's tar reader treats that as an empty archive.
if [ -s "$work/untracked.list" ]; then
  tar -cf "$work/untracked.tar" -T "$work/untracked.list"
else
  dd if=/dev/zero of="$work/untracked.tar" bs=1024 count=1 2>/dev/null
fi

# Every directory worth restoring a mode for. Ignored directories are the
# environment (node_modules, build output) and stay behind.
find . -path ./.git -prune -o -type d -print | sed 's|^\./||' | sort > "$work/alldirs.list"
: > "$work/dirs.tsv"
while IFS= read -r dir; do
  [ -n "$dir" ] || continue
  [ "$dir" = "." ] && continue
  if git check-ignore -q -- "$dir" 2>/dev/null; then
    continue
  fi
  printf '%s\t%s\n' "$dir" "$(mode_of "$dir")" >> "$work/dirs.tsv"
done < "$work/alldirs.list"

# Deleted: anything the base or the index knows that the worktree lost.
{ git ls-tree -r --name-only "$base"; git ls-tree -r --name-only "$index_tree"; } | sort -u > "$work/known.list"
comm -23 "$work/known.list" "$work/tracked.list" > "$work/deleted.txt"

# Pack the two trees as a delta against the base. Revision exclusions only
# apply to commit walks, so each tree is wrapped in a deterministic
# throwaway commit parented on the base.
make_commit() {
  tree=$1
  message=$2
  printf '%s\n' "$message" | \
    env GIT_AUTHOR_NAME=handoff GIT_AUTHOR_EMAIL=handoff@example.invalid \
    GIT_AUTHOR_DATE='2000-01-01T00:00:00 +0000' \
    GIT_COMMITTER_NAME=handoff GIT_COMMITTER_EMAIL=handoff@example.invalid \
    GIT_COMMITTER_DATE='2000-01-01T00:00:00 +0000' \
    git commit-tree "$tree" -p "$base"
}
wt_commit=$(make_commit "$worktree_tree" "handoff: return working tree")
idx_commit=$(make_commit "$index_tree" "handoff: return index")
printf '%s\n%s\n^%s\n' "$wt_commit" "$idx_commit" "$base" \
  | git -c pack.threads=0 pack-objects --revs --stdout > "$work/tree.pack"

printf '%s\n' "$id" > "$work/handoff_id"
printf '%s\n' "$base" > "$work/base"
printf '%s\n' "$index_tree" > "$work/index_tree"
printf '%s\n' "$worktree_tree" > "$work/worktree_tree"
printf '%s\n' "$lease" > "$work/lease"

cat > "$work/README.md" <<EOF
# Star handoff $id, return snapshot

The working tree on the machine that just held it, captured before the
handoff returns to the laptop.

- base commit: \`$base\`
- index tree: \`$index_tree\`
- worktree tree: \`$worktree_tree\`
- branch: \`$branch\`

This branch is a transport. The laptop rebuilds a v1 bundle from these
files and applies it with the same verifier as the outbound direction.
EOF

# One commit on the return branch, content-addressed by its payload. The
# sidecars are written through a throwaway index so the worktree's real
# index is never touched.
publish_index="$work/publish-index"
GIT_INDEX_FILE=$publish_index git read-tree --empty
for name in tree.pack untracked.tar handoff_id base index_tree worktree_tree lease \
            modes.tsv dirs.tsv deleted.txt status.txt untracked.list outbound_only README.md; do
  oid=$(git hash-object -w -- "$work/$name")
  GIT_INDEX_FILE=$publish_index git update-index --add --cacheinfo "100644,$oid,.star/handoff/$name"
done
snapshot_tree=$(GIT_INDEX_FILE=$publish_index git write-tree)
snapshot_commit=$(printf '%s\n' "Star handoff $id return snapshot" | \
  env GIT_AUTHOR_DATE='2000-01-01T00:00:00 +0000' \
      GIT_COMMITTER_DATE='2000-01-01T00:00:00 +0000' \
      git -c user.name="Star Handoff" -c user.email="handoff@star.invalid" \
      -c commit.gpgsign=false \
      commit-tree "$snapshot_tree" -p "$base")

remote=${STAR_HANDOFF_REMOTE:-origin}
if ! git push --quiet --force --no-verify "$remote" "$snapshot_commit:refs/heads/$branch"; then
  echo "star-handoff: could not push the return snapshot to $branch. The cloud machine's git credential may be read-only; a snapshot nobody can fetch is not a return." >&2
  exit 1
fi

mkdir -p "$meta"
printf '%s\n' "$snapshot_commit" > "$meta/return-commit"
printf '%s\n' "$branch" > "$meta/return-branch"
echo "star-handoff: return snapshot $snapshot_commit on $branch"
