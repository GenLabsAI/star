#!/bin/sh
# Star handoff applier, v1.
#
#   sh apply.sh <bundle.tar> <repo>
#
# Applies a handoff bundle to a clean git worktree that is at the bundle's
# base commit. It is the same operation as handoff.Apply in Go, written in
# POSIX sh so the cloud machine needs only git, tar and sha256sum.
#
# Nothing is written to the worktree until every section digest, every file
# hash and every path has been checked. Files are staged inside .git and
# renamed into place; the source's index tree is restored last, so the far
# side's `git status` matches the source's.
#
# The script lives next to four sidecars written by Publish:
#   sections.tsv   name <TAB> size <TAB> sha256
#   tracked.tsv    kind <TAB> mode <TAB> size <TAB> sha256 <TAB> oid <TAB> path
#   untracked.tsv  kind <TAB> mode <TAB> size <TAB> sha256 <TAB> - <TAB> path
#   deleted.txt    one tracked path per line
#   base, index_tree, status.txt, handoff_id
set -eu

bundle=${1:?usage: apply.sh <bundle.tar> <repo>}
repo=${2:?usage: apply.sh <bundle.tar> <repo>}
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
id=$(cat "$here/handoff_id")
base=$(cat "$here/base")
index_tree=$(cat "$here/index_tree")

TAB=$(printf '\t')
fail() { echo "star-handoff: $*" >&2; exit 1; }

# A marker of "<id>" is this bundle; "<id>@<snapshot>" means a newer
# return snapshot was restored over it, which is also already applied.
applied=$(cat "$repo/.git/star-handoff-applied" 2>/dev/null || true)
case "$applied" in
  "$id"|"$id@"*)
    echo "star-handoff: $id is already applied"
    exit 0
    ;;
esac

# ---------------------------------------------------------------- envelope
scratch=$(mktemp -d "${TMPDIR:-/tmp}/star-handoff.XXXXXX")
stage=
cleanup() { rm -rf "$scratch"; if [ -n "$stage" ]; then rm -rf "$stage"; fi; }
trap cleanup EXIT INT TERM

tar -xf "$bundle" -C "$scratch" || fail "bundle is not a readable tar"
for section in tree.pack untracked.tar manifest.json; do
  [ -f "$scratch/$section" ] || fail "bundle is missing $section"
done

while IFS="$TAB" read -r name size sum; do
  [ -n "$name" ] || continue
  file="$scratch/$name"
  [ -f "$file" ] || fail "bundle is missing $name"
  actual_size=$(wc -c < "$file" | tr -d ' ')
  [ "$actual_size" = "$size" ] || fail "$name size is $actual_size, manifest says $size"
  actual=$(sha256sum "$file" | cut -d' ' -f1)
  [ "$actual" = "$sum" ] || fail "$name digest does not match the manifest"
done < "$here/sections.tsv"

# ---------------------------------------------------------------- target
git -C "$repo" rev-parse --absolute-git-dir >/dev/null 2>&1 || fail "$repo is not a git worktree"
git -C "$repo" rev-parse -q --verify "$base^{commit}" >/dev/null 2>&1 || fail "$repo does not have base commit $base"
head=$(git -C "$repo" rev-parse HEAD)
[ "$head" = "$base" ] || fail "$repo is at $head, bundle is a delta against $base"
dirty=$(git -C "$repo" -c core.quotepath=false status --porcelain=v1 --untracked-files=all)
[ -z "$dirty" ] || { printf '%s\n' "$dirty" >&2; fail "$repo is already dirty; nothing was written"; }

# ---------------------------------------------------------------- paths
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
git -C "$repo" index-pack --fix-thin --stdin < "$scratch/tree.pack" >/dev/null \
  || fail "could not import the bundle's pack"

# ---------------------------------------------------------------- stage
stage="$repo/.git/star-handoff-stage.$$"
mkdir -p "$stage"

while IFS="$TAB" read -r kind mode size sum oid path; do
  [ -n "$kind" ] || continue
  safe_path "$path" || fail "unsafe path in bundle: $path"
  dest="$stage/$path"
  case "$kind" in
    dir)
      mkdir -p "$dest"
      chmod "$mode" "$dest"
      ;;
    file)
      mkdir -p "$(dirname "$dest")"
      git -C "$repo" cat-file blob "$oid" > "$dest" || fail "missing git object for $path"
      actual_size=$(wc -c < "$dest" | tr -d ' ')
      [ "$actual_size" = "$size" ] || fail "$path size is $actual_size, manifest says $size"
      actual=$(sha256sum "$dest" | cut -d' ' -f1)
      [ "$actual" = "$sum" ] || fail "$path digest does not match the manifest"
      chmod "$mode" "$dest"
      ;;
    symlink)
      target=$(git -C "$repo" cat-file blob "$oid") || fail "missing git object for $path"
      actual=$(printf '%s' "$target" | sha256sum | cut -d' ' -f1)
      [ "$actual" = "$sum" ] || fail "$path link target does not match the manifest"
      mkdir -p "$(dirname "$dest")"
      ln -s "$target" "$dest"
      ;;
    *)
      fail "unknown entry kind $kind for $path"
      ;;
  esac
done < "$here/tracked.tsv"

# The untracked tar is extracted into the stage, never the worktree. GNU tar
# already refuses absolute and ".." members; check again so a busybox tar
# cannot escape either.
tar -tf "$scratch/untracked.tar" > "$scratch/untracked.list" || fail "untracked tar is unreadable"
while IFS= read -r member; do
  [ -n "$member" ] || continue
  case "$member" in /*|*/../*|..|../*|*/..|*/./*|./*) fail "unsafe path in untracked tar: $member";; esac
done < "$scratch/untracked.list"
tar -xf "$scratch/untracked.tar" -C "$stage" || fail "untracked tar could not be extracted"

while IFS="$TAB" read -r kind mode size sum oid path; do
  [ -n "$kind" ] || continue
  safe_path "$path" || fail "unsafe path in bundle: $path"
  dest="$stage/$path"
  case "$kind" in
    dir)
      [ -d "$dest" ] || mkdir -p "$dest"
      chmod "$mode" "$dest"
      ;;
    file)
      [ -f "$dest" ] || fail "untracked tar is missing $path"
      actual_size=$(wc -c < "$dest" | tr -d ' ')
      [ "$actual_size" = "$size" ] || fail "$path size is $actual_size, manifest says $size"
      actual=$(sha256sum "$dest" | cut -d' ' -f1)
      [ "$actual" = "$sum" ] || fail "$path digest does not match the manifest"
      chmod "$mode" "$dest"
      ;;
    symlink)
      [ -L "$dest" ] || fail "untracked tar is missing symlink $path"
      target=$(readlink "$dest")
      actual=$(printf '%s' "$target" | sha256sum | cut -d' ' -f1)
      [ "$actual" = "$sum" ] || fail "$path link target does not match the manifest"
      ;;
    *)
      fail "unknown entry kind $kind for $path"
      ;;
  esac
done < "$here/untracked.tsv"

# ---------------------------------------------------------------- install
# Empty directories and directory modes travel in their own list; create
# them before the files so a file inside one has somewhere to land.
while IFS="$TAB" read -r mode path; do
  [ -n "$path" ] || continue
  safe_path "$path" || fail "unsafe path in bundle: $path"
  mkdir -p "$repo/$path"
done < "$here/dirs.tsv"

install_path() {
  path=$1
  src="$stage/$path"
  dest="$repo/$path"
  safe_path "$path" || fail "unsafe path in bundle: $path"
  mkdir -p "$(dirname "$dest")"
  if [ -d "$src" ] && [ ! -L "$src" ]; then
    mkdir -p "$dest"
  else
    rm -f "$dest"
    mv "$src" "$dest"
  fi
}

while IFS="$TAB" read -r kind mode size sum oid path; do
  [ -n "$kind" ] || continue
  install_path "$path"
done < "$here/tracked.tsv"

while IFS="$TAB" read -r kind mode size sum oid path; do
  [ -n "$kind" ] || continue
  install_path "$path"
done < "$here/untracked.tsv"

while IFS= read -r path; do
  [ -n "$path" ] || continue
  safe_path "$path" || fail "unsafe path in bundle: $path"
  rm -f "$repo/$path"
done < "$here/deleted.txt"

# Restore the source's index last: the worktree is now the source's working
# tree and the index is the source's staged tree, so `git status` agrees.
git -C "$repo" read-tree "$index_tree" || fail "could not restore the source index"

# Directory modes travel separately because neither tar extraction order nor
# git can express them.
while IFS="$TAB" read -r mode path; do
  [ -n "$path" ] || continue
  [ -d "$repo/$path" ] || continue
  chmod "$mode" "$repo/$path"
done < "$here/dirs.tsv"

# ---------------------------------------------------------------- verify
actual=$(git -C "$repo" -c core.quotepath=false status --porcelain=v1 --untracked-files=all)
expected=$(cat "$here/status.txt")
if [ "$actual" != "$expected" ]; then
  echo "star-handoff: applied tree does not match the source status" >&2
  printf '%s\n' "$expected" > "$scratch/expected.txt"
  printf '%s\n' "$actual" > "$scratch/actual.txt"
  diff -u "$scratch/expected.txt" "$scratch/actual.txt" >&2 || true
  fail "refusing to report a partial handoff (handoff $id)"
fi

printf '%s\n' "$id" > "$repo/.git/star-handoff-applied"
echo "star-handoff: applied $id ($(wc -l < "$here/tracked.tsv" | tr -d ' ') tracked, $(wc -l < "$here/untracked.tsv" | tr -d ' ') untracked entries)"
