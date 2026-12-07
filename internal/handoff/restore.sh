#!/bin/sh
# Star handoff snapshot restorer, v1.
#
#   sh restore.sh <snapshot-dir> <repo>
#
# The counterpart of apply.sh for a *return snapshot*. A cloud orb that is
# recreated for a handoff inherits the outbound bundle branch, but the
# session's tree has moved on since: the machine that held it publishes a
# return snapshot after every turn. Replaying the outbound bundle over that
# snapshot is how a recreated orb silently drops everything written after
# the last handoff, so the setup step calls this instead and restores the
# tree the snapshot describes.
#
# The snapshot directory holds what return.sh wrote:
#   tree.pack        thin pack of the index tree and the worktree tree
#   untracked.tar    untracked files and symlinks
#   base, index_tree, worktree_tree
#   modes.tsv        path <TAB> disk mode, for every tracked and untracked path
#   dirs.tsv         path <TAB> mode, for every non-ignored directory
#   deleted.txt      tracked paths absent from the snapshot's worktree
#   status.txt       the source machine's porcelain, checked at the end
#   lease, handoff_id
#
# Nothing is written to the worktree until the pack is imported, both trees
# resolve, and every path in the sidecars is safe.
set -eu

here=${1:?usage: restore.sh <snapshot-dir> <repo>}
repo=${2:?usage: restore.sh <snapshot-dir> <repo>}
id=$(cat "$here/handoff_id")
base=$(cat "$here/base")
index_tree=$(cat "$here/index_tree")
worktree_tree=$(cat "$here/worktree_tree")
TAB=$(printf '\t')
fail() { echo "star-handoff: $*" >&2; exit 1; }

# ---------------------------------------------------------------- target
git -C "$repo" rev-parse --absolute-git-dir >/dev/null 2>&1 || fail "$repo is not a git worktree"
git -C "$repo" rev-parse -q --verify "$base^{commit}" >/dev/null 2>&1 || fail "$repo does not have base commit $base"
head=$(git -C "$repo" rev-parse HEAD)
[ "$head" = "$base" ] || fail "$repo is at $head, the snapshot is against $base"
dirty=$(git -C "$repo" -c core.quotepath=false status --porcelain=v1 --untracked-files=all)
[ -z "$dirty" ] || { printf '%s\n' "$dirty" >&2; fail "$repo is already dirty; nothing was written"; }

safe_path() {
  case "$1" in ''|/*) return 1;; esac
  old_ifs=$IFS
  IFS=/
  for component in $1; do
    case "$component" in ''|.|..|.git) IFS=$old_ifs; return 1;; esac
  done
  IFS=$old_ifs
  return 0
}

# ---------------------------------------------------------------- pack
git -C "$repo" index-pack --fix-thin --stdin < "$here/tree.pack" >/dev/null \
  || fail "could not import the snapshot's pack"
git -C "$repo" rev-parse -q --verify "$worktree_tree^{tree}" >/dev/null 2>&1 \
  || fail "the snapshot's worktree tree $worktree_tree is missing"
git -C "$repo" rev-parse -q --verify "$index_tree^{tree}" >/dev/null 2>&1 \
  || fail "the snapshot's index tree $index_tree is missing"

# ---------------------------------------------------------------- tracked
# checkout-index writes exactly the paths of the worktree tree, from the
# object store, with the tree's own file modes. 0644/0755 is all git can
# express; modes.tsv restores the real bits afterwards.
scratch=$(mktemp -d "${TMPDIR:-/tmp}/star-restore.XXXXXX")
trap 'rm -rf "$scratch"' EXIT INT TERM
GIT_INDEX_FILE=$scratch/index git -C "$repo" read-tree "$worktree_tree" \
  || fail "could not read the snapshot's worktree tree"
GIT_INDEX_FILE=$scratch/index git -C "$repo" checkout-index -a -f --prefix="$repo/" \
  || fail "could not restore the tracked files"

# ---------------------------------------------------------------- untracked
tar -tf "$here/untracked.tar" > "$scratch/untracked.list" || fail "untracked tar is unreadable"
while IFS= read -r member; do
  [ -n "$member" ] || continue
  case "$member" in /*|*/../*|..|../*|*/..|*/./*|./*) fail "unsafe path in untracked tar: $member";; esac
done < "$scratch/untracked.list"
tar -xf "$here/untracked.tar" -C "$repo" || fail "untracked tar could not be extracted"

# ---------------------------------------------------------------- deleted
while IFS= read -r path; do
  [ -n "$path" ] || continue
  safe_path "$path" || fail "unsafe path in the snapshot: $path"
  rm -f "$repo/$path"
done < "$here/deleted.txt"

# ---------------------------------------------------------------- index/modes
# The staged tree goes in after the files, so `git status` shows the same
# staged/unstaged split the machine that handed back had.
git -C "$repo" read-tree "$index_tree" || fail "could not restore the snapshot index"

if [ -f "$here/dirs.tsv" ]; then
  while IFS="$TAB" read -r path mode; do
    [ -n "$path" ] || continue
    safe_path "$path" || fail "unsafe path in the snapshot: $path"
    mkdir -p "$repo/$path"
    chmod "$mode" "$repo/$path"
  done < "$here/dirs.tsv"
fi

if [ -f "$here/modes.tsv" ]; then
  while IFS="$TAB" read -r path mode; do
    [ -n "$path" ] || continue
    safe_path "$path" || fail "unsafe path in the snapshot: $path"
    [ -e "$repo/$path" ] || continue
    chmod "$mode" "$repo/$path"
  done < "$here/modes.tsv"
fi

# ---------------------------------------------------------------- verify
actual=$(git -C "$repo" -c core.quotepath=false status --porcelain=v1 --untracked-files=all)
expected=$(cat "$here/status.txt")
if [ "$actual" != "$expected" ]; then
  echo "star-handoff: restored tree does not match the snapshot status" >&2
  printf '%s\n' "$expected" > "$scratch/expected.txt"
  printf '%s\n' "$actual" > "$scratch/actual.txt"
  diff -u "$scratch/expected.txt" "$scratch/actual.txt" >&2 || true
  fail "refusing to report a partial restore (handoff $id)"
fi

echo "star-handoff: restored snapshot $id (worktree $worktree_tree, index $index_tree)"
