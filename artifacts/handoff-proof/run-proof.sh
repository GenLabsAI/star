#!/usr/bin/env bash
# Proof: a dirty working tree -> bundle -> apply on another machine's copy of
# the repo -> byte-identical tree, with a manifest that refuses corruption.
#
#   bash artifacts/handoff-proof/run-proof.sh
#
# Everything it creates lives in $WORK (default /tmp/handoff-proof), never in
# this repository. It needs go and git; unshare is used, when available, to
# apply the bundle under a different machine identity (hostname, uid, HOME,
# umask).
set -uo pipefail

REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
WORK=${WORK:-/tmp/handoff-proof}
BIN="$WORK/bin/handoffdemo"
FAILURES=0

step() { printf '\n== %s ==\n' "$*"; }
run() { printf '\n$ %s\n' "$*"; "$@"; }
must() {
	printf '\n$ %s\n' "$*"
	if ! "$@"; then
		printf '\nFAIL (cannot continue): %s\n' "$*"
		exit 1
	fi
}
fail() { printf '\nFAIL: %s\n' "$*"; FAILURES=$((FAILURES + 1)); }
ok() { printf '  ok: %s\n' "$*"; }

expect_refusal() {
	# expect_refusal <label> <command...>
	local label=$1
	shift
	if "$@" >"$WORK/refusal.log" 2>&1; then
		rm -f "$WORK/refusal.log"
		fail "$label: the command succeeded and should not have"
		return 1
	fi
	printf '  refused: '
	sed -n 's/^ERROR: //p' "$WORK/refusal.log" | head -3
	ok "$label"
}

step "environment"
command -v go >/dev/null || {
	echo "go is not on PATH" >&2
	exit 1
}
run go version
run git --version
printf 'host %s, %s, uid %s, umask %s\n' "$(hostname)" "$(uname -srm)" "$(id -u)" "$(umask)"
HAVE_UNSHARE=0
if unshare -u --map-root-user true 2>/dev/null; then
	HAVE_UNSHARE=1
	printf 'unshare: available, so the apply runs as another identity\n'
else
	printf 'unshare: unavailable, so the apply runs with a different HOME and umask only\n'
fi

step "build the harness"
rm -rf "$WORK/src" "$WORK/far" "$WORK/far2" "$WORK/far3" "$WORK"/*.bundle
mkdir -p "$WORK/bin" "$WORK/far-home"
must bash -c "cd '$REPO_ROOT' && go build -o '$BIN' ./tools/handoffdemo"

step "1. a dirty working tree on the laptop"
must "$BIN" make "$WORK/src"
printf '\n$ git -C src status --short\n'
git -C "$WORK/src" -c core.quotepath=false status --short
printf '\n$ ls -l (the modes a bundle has to carry)\n'
(cd "$WORK/src" && ls -l .env.local scripts/build.sh tools/gen.bin private notes/link 2>/dev/null | sed 's/  */ /g')
printf '\n$ git -C src ls-files --others --ignored --exclude-standard --directory\n'
git -C "$WORK/src" ls-files --others --ignored --exclude-standard --directory
printf '  (ignored: environment, not session; these must not travel)\n'

step "2. bundle it"
must "$BIN" bundle "$WORK/src" "$WORK/tree.bundle"
printf '\n$ sha256sum tree.bundle\n'
(cd "$WORK" && sha256sum tree.bundle)
printf '\n$ tar tf tree.bundle\n'
tar tf "$WORK/tree.bundle"

step "3. the far side: same repo at the base commit, a different path"
must git -C "$WORK" clone --quiet --no-hardlinks src far
git -C "$WORK/far" config user.name cloud-machine
git -C "$WORK/far" config user.email cloud@example.invalid
printf '\n$ git -C far rev-parse HEAD   (the base commit, before any handoff)\n'
git -C "$WORK/far" rev-parse HEAD
printf '\n$ git -C far status --short   (clean: nothing to lose)\n'
git -C "$WORK/far" status --short
printf '  (empty above means clean)\n'

step "4. apply the bundle over there"
printf '\n$ unshare -u --map-root-user bash -c "hostname far-cloud; umask 077; handoffdemo apply tree.bundle far"\n'
if [ "$HAVE_UNSHARE" = 1 ]; then
	run env HOME="$WORK/far-home" WORK="$WORK" BIN="$BIN" unshare -u --map-root-user bash -c \
		'hostname far-cloud; umask 077; printf "  host %s uid %s umask %s HOME %s\n" "$(hostname)" "$(id -u)" "$(umask)" "$HOME"; exec "$BIN" apply "$WORK/tree.bundle" "$WORK/far"' ||
		fail "apply failed"
else
	printf '  host %s uid %s umask 0077 HOME %s user %s (no namespace: same host)\n' "$(hostname)" "$(id -u)" "$WORK/far-home" "$(git -C "$WORK/far" config user.name)"
	(umask 077 && HOME="$WORK/far-home" "$BIN" apply "$WORK/tree.bundle" "$WORK/far") || fail "apply failed"
fi
printf '\n$ git -C far status --short   (the same dirty tree, staged and unstaged)\n'
git -C "$WORK/far" -c core.quotepath=false status --short

step "5. verify the far side against the manifest, without the source"
must "$BIN" verify "$WORK/far" "$WORK/tree.bundle"

step "6. compare both trees byte for byte (no manifest involved)"
if run "$BIN" compare -ignore-from "$WORK/src" "$WORK/src" "$WORK/far"; then
	ok "trees are identical"
else
	fail "trees differ"
fi

step "7. git agrees about the shape of the dirt"
git -C "$WORK/src" status --porcelain=v1 -uall >"$WORK/status-src.txt" || fail "status src"
git -C "$WORK/far" status --porcelain=v1 -uall >"$WORK/status-far.txt" || fail "status far"
printf '\n$ diff status-src.txt status-far.txt   (git status --porcelain, both sides)\n'
if diff -u "$WORK/status-src.txt" "$WORK/status-far.txt"; then
	if [ -s "$WORK/status-src.txt" ]; then
		ok "porcelain status is identical and not empty"
	else
		fail "both statuses are empty, which proves nothing"
	fi
else
	fail "porcelain status differs"
fi
git -C "$WORK/src" diff --cached --name-status >"$WORK/staged-src.txt" || fail "staged src"
git -C "$WORK/far" diff --cached --name-status >"$WORK/staged-far.txt" || fail "staged far"
printf '\n$ diff staged-src.txt staged-far.txt   (what is staged, both sides)\n'
if diff -u "$WORK/staged-src.txt" "$WORK/staged-far.txt"; then
	ok "the staged set is identical"
else
	fail "the staged set differs"
fi

step "8. a corrupted bundle is refused and writes nothing"
printf '\n$ handoffdemo corrupt -section pack -offset 32 tree.bundle broken.bundle\n'
must "$BIN" corrupt -section pack -offset 32 "$WORK/tree.bundle" "$WORK/broken.bundle"
must git -C "$WORK" clone --quiet --no-hardlinks src far2
printf '\n$ handoffdemo apply broken.bundle far2\n'
expect_refusal "corrupt pack refused" "$BIN" apply "$WORK/broken.bundle" "$WORK/far2"
printf '\n$ git -C far2 status --short   (still clean: a refused bundle touches nothing)\n'
git -C "$WORK/far2" status --short
printf '  (empty above means the target was untouched)\n'

step "9. a dirty far side is refused, not merged"
must git -C "$WORK" clone --quiet --no-hardlinks src far3
printf '\n$ echo "cloud-side edit" >> far3/README.md\n'
echo "cloud-side edit" >>"$WORK/far3/README.md"
printf '$ git -C far3 status --short\n'
git -C "$WORK/far3" status --short
printf '\n$ handoffdemo apply tree.bundle far3\n'
expect_refusal "dirty target refused" "$BIN" apply "$WORK/tree.bundle" "$WORK/far3"
printf '\n$ git -C far3 status --short   (unchanged: still just the cloud-side edit)\n'
git -C "$WORK/far3" status --short

step "10. a file that changes mid-bundle is refused, not silently half-carried"
run "$BIN" race "$WORK/src"
printf '\n$ git -C src status --short   (the mid-bundle edit is on disk; the bundle was refused)\n'
git -C "$WORK/src" -c core.quotepath=false status --short
printf '\n$ git -C src checkout -- src/parser.go   (put the demo tree back)\n'
git -C "$WORK/src" checkout -- src/parser.go

step "11. the same tree bundles to the same bytes"
must "$BIN" bundle "$WORK/src" "$WORK/tree-again.bundle"
printf '\n$ sha256sum tree.bundle tree-again.bundle\n'
(cd "$WORK" && sha256sum tree.bundle tree-again.bundle)
if [ "$(sha256sum <"$WORK/tree.bundle" | cut -d' ' -f1)" = "$(sha256sum <"$WORK/tree-again.bundle" | cut -d' ' -f1)" ]; then
	ok "bundling is deterministic: same tree, same handoff id, same bytes"
else
	fail "bundling is not deterministic"
fi

step "result"
printf 'the bundle carried a dirty tree with staged changes, unstaged edits,\n'
printf 'untracked files, a binary, a mode change, deletions and an ignored\n'
printf 'artifact left behind, and the far side has the same files, the same\n'
printf 'hashes, the same modes and the same git status.\n'
printf '\nnumbers for this tree are printed by the bundle and apply steps above;\n'
printf 'for the size and time table run: go run ./tools/handoffdemo bench\n'

if [ "$FAILURES" -ne 0 ]; then
	printf '\n%d check(s) failed\n' "$FAILURES"
	exit 1
fi
printf '\nall checks passed\n'
