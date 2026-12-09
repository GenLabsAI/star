#!/usr/bin/env bash
# Merge charmbracelet/crush into Star on the long-lived upstream/sync branch.
#
# The script never touches main. It merges, applies the rules recorded in
# docs/upstream-sync.md, builds, tests, and commits only when both pass. On any
# failure it aborts the merge and leaves the tree as it found it.
#
# Usage: scripts/sync-upstream.sh [--no-test]
#   --no-test   skip go test ./... (local quick runs only; CI always tests)

set -euo pipefail

BRANCH="upstream/sync"
UPSTREAM_REMOTE="upstream"
UPSTREAM_URL="https://github.com/charmbracelet/crush.git"
UPSTREAM_BRANCH="main"
NOTES="docs/upstream-sync.md"
REPORT=".sync-report.md"
RUN_TESTS=1

for arg in "$@"; do
	case "$arg" in
	--no-test) RUN_TESTS=0 ;;
	-h | --help)
		sed -n '2,12p' "$0"
		exit 0
		;;
	*)
		echo "unknown argument: $arg" >&2
		exit 2
		;;
	esac
done

say() { printf '%s\n' "$*"; }
fail() {
	printf 'sync-upstream: %s\n' "$*" >&2
	exit 1
}

# --- guards ----------------------------------------------------------------

cd "$(git rev-parse --show-toplevel)"

current="$(git rev-parse --abbrev-ref HEAD)"
[ "$current" = "$BRANCH" ] || fail "must run on $BRANCH, not $current"

[ -z "$(git status --porcelain)" ] || fail "working tree is not clean"

[ -f "$NOTES" ] || fail "$NOTES is missing; it holds the conflict rules"

# --- fetch -----------------------------------------------------------------

if ! git remote get-url "$UPSTREAM_REMOTE" >/dev/null 2>&1; then
	git remote add "$UPSTREAM_REMOTE" "$UPSTREAM_URL"
fi

say "Fetching $UPSTREAM_REMOTE/$UPSTREAM_BRANCH..."
git fetch --no-tags "$UPSTREAM_REMOTE" "$UPSTREAM_BRANCH"

upstream_head="$(git rev-parse "$UPSTREAM_REMOTE/$UPSTREAM_BRANCH")"
base="$(sed -n 's/^last-synced-upstream: *//p' "$NOTES" | head -n1)"

[ -n "$base" ] || fail "no last-synced-upstream line in $NOTES"
git cat-file -e "$base^{commit}" 2>/dev/null || fail "recorded base $base is not in this clone"

if [ "$base" = "$upstream_head" ]; then
	say "Already at upstream $upstream_head. Nothing to do."
	exit 0
fi

git merge-base --is-ancestor "$base" "$upstream_head" ||
	fail "recorded base $base is not an ancestor of upstream $UPSTREAM_BRANCH; fix $NOTES"

commits="$(git rev-list --count "$base..$upstream_head")"
say "Taking $commits upstream commit(s): $base..$upstream_head"

# --- merge -----------------------------------------------------------------

abort() {
	say "Aborting the merge; the tree is unchanged."
	git merge --abort 2>/dev/null || true
	git checkout -- . 2>/dev/null || true
	exit 1
}

say "Merging $UPSTREAM_REMOTE/$UPSTREAM_BRANCH into $BRANCH..."
if ! git merge --no-ff --no-commit "$UPSTREAM_REMOTE/$UPSTREAM_BRANCH"; then
	say "Merge reported conflicts."
fi

# --- apply the recorded rules ---------------------------------------------

# rule_for prints the rule for a path. The rules file lists a path as a
# heading, then "- rule: <rule>" under it. A heading may end in /* to cover a
# whole directory.
rule_for() {
	local path="$1" rule=""
	rule="$(awk -v want="$path" '
		/^### / {
			heading = substr($0, 5)
			sub(/[[:space:]]+$/, "", heading)
			match_here = (heading == want)
			next
		}
		match_here && /^- rule: / {
			rule = substr($0, 9)
			sub(/[[:space:]]+$/, "", rule)
			print rule
			exit
		}
	' "$NOTES")"
	if [ -z "$rule" ]; then
		# Fall back to a directory rule such as internal/backend/*.
		local dir
		dir="$(dirname "$path")"
		while [ "$dir" != "." ] && [ "$dir" != "/" ]; do
			rule="$(awk -v want="$dir/*" '
				/^### / {
					heading = substr($0, 5)
					sub(/[[:space:]]+$/, "", heading)
					match_here = (heading == want)
					next
				}
				match_here && /^- rule: / {
					rule = substr($0, 9)
					sub(/[[:space:]]+$/, "", rule)
					print rule
					exit
				}
			' "$NOTES")"
			[ -n "$rule" ] && break
			dir="$(dirname "$dir")"
		done
	fi
	printf '%s' "$rule"
}

conflicts="$(git diff --name-only --diff-filter=U)"
resolved=""
needs_review=""
unruled=""

if [ -n "$conflicts" ]; then
	while IFS= read -r path; do
		[ -n "$path" ] || continue
		rule="$(rule_for "$path")"
		case "$rule" in
		keep-star)
			git checkout --ours -- "$path"
			git add -- "$path"
			resolved="$resolved$path|keep-star|kept Star's side"$'\n'
			;;
		take-upstream)
			git checkout --theirs -- "$path"
			git add -- "$path"
			resolved="$resolved$path|take-upstream|took upstream's side"$'\n'
			;;
		drop)
			git rm -q -- "$path"
			resolved="$resolved$path|drop|kept it deleted"$'\n'
			;;
		command:*)
			cmd="${rule#command: }"
			git checkout --ours -- "$path"
			say "Running recorded command for $path: $cmd"
			if ! bash -c "$cmd"; then
				abort
			fi
			git add -- "$path"
			resolved="$resolved$path|command|regenerated with: $cmd"$'\n'
			;;
		merge)
			git checkout --ours -- "$path"
			git add -- "$path"
			resolved="$resolved$path|merge|kept Star's side; needs review"$'\n'
			needs_review="$needs_review$path"$'\n'
			;;
		*)
			unruled="$unruled$path"$'\n'
			;;
		esac
	done <<<"$conflicts"
fi

if [ -n "$unruled" ]; then
	say "No rule in $NOTES for these conflicted paths:"
	printf '%s' "$unruled" | sed 's/^/  /'
	say "Add a rule for each one, then run again."
	abort
fi

if [ -n "$(git diff --name-only --diff-filter=U)" ]; then
	say "Conflicts remain after applying the rules:"
	git diff --name-only --diff-filter=U | sed 's/^/  /'
	abort
fi

# --- checks ----------------------------------------------------------------

say "go build ./..."
if ! go build ./...; then
	say "go build ./... failed."
	abort
fi
build_result="PASS"

test_result="skipped"
if [ "$RUN_TESTS" = 1 ]; then
	say "go test ./..."
	if ! go test ./...; then
		say "go test ./... failed."
		abort
	fi
	test_result="PASS"
fi

# --- record and commit -----------------------------------------------------

python3 - "$NOTES" "$upstream_head" <<'PY'
import re, sys
path, sha = sys.argv[1], sys.argv[2]
text = open(path).read()
text = re.sub(r"(?m)^last-synced-upstream: .*$", "last-synced-upstream: " + sha, text)
open(path, "w").write(text)
PY
git add -- "$NOTES"

git commit --no-verify -m "chore: sync upstream charmbracelet/crush to ${upstream_head:0:9}" \
	-m "Merged ${commits} upstream commit(s) from ${base:0:9} to ${upstream_head:0:9} on ${BRANCH}.
Conflicts were resolved with the rules in ${NOTES}."

# --- report ----------------------------------------------------------------

{
	echo "# Upstream sync"
	echo
	echo "- branch: \`$BRANCH\`"
	echo "- base: \`$base\`"
	echo "- upstream head: \`$upstream_head\`"
	echo "- commits taken: $commits"
	echo
	echo "## Commits taken"
	echo
	echo '```'
	git log --oneline --no-merges "$base..$upstream_head"
	echo '```'
	echo
	echo "## Conflicting files"
	echo
	if [ -z "$resolved" ]; then
		echo "None. The merge applied cleanly."
	else
		echo "| file | rule | result |"
		echo "| --- | --- | --- |"
		printf '%s' "$resolved" | while IFS='|' read -r f r d; do
			[ -n "$f" ] && echo "| \`$f\` | $r | $d |"
		done
	fi
	echo
	echo "## Checks"
	echo
	echo "- \`go build ./...\`: $build_result"
	echo "- \`go test ./...\`: $test_result"
	if [ -n "$needs_review" ]; then
		echo
		echo "## Needs review"
		echo
		echo "These files were merged with the \`merge\` rule: Star's side was kept."
		echo "Read the rule in \`$NOTES\` and check that no upstream change was lost."
		echo
		printf '%s' "$needs_review" | sed 's/^/- `/; s/$/`/'
	fi
} >"$REPORT"

say "Done. Merge commit: $(git rev-parse --short HEAD)"
say "Report: $REPORT"
