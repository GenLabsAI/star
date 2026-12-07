#!/bin/sh
# Create the scratch worktree the recording reviews: a clean git repository
# with a compiled Go package and an AGENTS.md so Star does not start its
# first-run initialization turn. The driver then writes the defects with
# seed_scratch.py.
set -eu
dir="${1:?usage: setup_scratch.sh <dir>}"
rm -rf "$dir"
mkdir -p "$dir"
cd "$dir"
git init -q
git config user.email review@example.com
git config user.name "Review Proof"
printf 'module scratch\n\ngo 1.21\n' > go.mod
printf '# scratch\n\nA scratch worktree for the code review proof.\n' > AGENTS.md
printf 'package store\n\nfunc Add(a, b int) int { return a + b }\n' > store.go
git add -A
git commit -qm initial
