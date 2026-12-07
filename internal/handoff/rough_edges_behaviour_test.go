package handoff

// Regression tests for the rough edges in docs/handoff-review.md that this
// package's public API can express on the pre-fix commit too. They are
// deliberately free of the new sentinels and test seams, so running them
// against `266af7472` compiles and fails on the old behaviour rather than on
// a missing identifier. The tests that need new symbols live in
// rough_edges_test.go.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/sessionruntime"
	"github.com/stretchr/testify/require"
)

// TestSideWorktreeRefusesADirectoryItDidNotCreate is R2: the cleanup may
// only remove a worktree this code created and recorded. A directory at the
// same path with no record is the user's, and used to be deleted wholesale.
func TestSideWorktreeRefusesADirectoryItDidNotCreate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)

	dir := filepath.Join(f.src, ".crush", "handoffs", sanitizeSegment("sess-foreign"), sanitizeSegment("ho_foreign"))
	writeFile(t, dir, "user-data.txt", "not a worktree\n", 0o644)

	_, err := AddSideWorktree(ctx, f.src, "sess-foreign", "ho_foreign", f.base)
	require.Error(t, err)
	require.Contains(t, err.Error(), dir)
	require.FileExists(t, filepath.Join(dir, "user-data.txt"))
}

// TestSideWorktreeIsOnlyRemovedWhenRecorded is the other half of R2: even a
// worktree this code created is refused when it holds work the user has not
// reconciled. The second return used to replace it without a word.
func TestSideWorktreeIsOnlyRemovedWhenRecorded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)

	side, err := AddSideWorktree(ctx, f.src, "sess-side", "ho_side", f.base)
	require.NoError(t, err)
	writeFile(t, side, "reconcile-note.txt", "keep me\n", 0o644)

	_, err = AddSideWorktree(ctx, f.src, "sess-side", "ho_side", f.base)
	require.Error(t, err)
	require.Contains(t, err.Error(), side)
	require.FileExists(t, filepath.Join(side, "reconcile-note.txt"))
}

// TestSideWorktreeReplacesItsOwnCleanWorktree keeps the refusal from making
// a retry impossible: a clean worktree this code recorded is still replaced.
func TestSideWorktreeReplacesItsOwnCleanWorktree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)

	first, err := AddSideWorktree(ctx, f.src, "sess-side", "ho_side", f.base)
	require.NoError(t, err)
	second, err := AddSideWorktree(ctx, f.src, "sess-side", "ho_side", f.base)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.DirExists(t, second)
}

// TestSetupAndSnapshotBlocksQuoteTheRepoName is R3: the checkout name is
// data. In the old blocks it sat inside a double-quoted string, so a name
// with $(...) ran on the cloud machine when the block started.
func TestSetupAndSnapshotBlocksQuoteTheRepoName(t *testing.T) {
	t.Parallel()
	ref := CloudRef{HandoffID: "ho_quote", Base: "0000000000000000000000000000000000000000", Branch: "star/handoff/ho_quote", RepoURL: "file:///does-not-exist"}

	for _, tc := range []struct {
		name  string
		build func(name string) string
	}{
		{"setup", func(name string) string { return ApplySetupBlock(ref, name, "") }},
		{"snapshot", func(name string) string { return SnapshotBlock(ref, name) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := t.TempDir()
			pwned := filepath.Join(start, "pwned")
			block := tc.build(`repo $(touch ` + pwned + `)`)

			runHookBlock(t, start, block)
			_, err := os.Stat(pwned)
			require.True(t, os.IsNotExist(err), "the checkout name was executed as shell")
		})
	}
}

// TestSnapshotBlockReportsReturnStderr is R4: return.sh's real reasons
// ("this checkout never applied handoff ...") were discarded, leaving one
// generic line for every failure.
func TestSnapshotBlockReportsReturnStderr(t *testing.T) {
	t.Parallel()
	start := t.TempDir()
	repo := filepath.Join(start, "repo")
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".git", "star-handoff"), 0o755))
	reason := "star-handoff: this checkout never applied handoff ho_test (marker: absent)"
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".git", "star-handoff", "return.sh"),
		[]byte("#!/bin/sh\necho \""+reason+"\" >&2\nexit 1\n"), 0o755))

	out, err := runHookBlock(t, start, SnapshotBlock(CloudRef{HandoffID: "ho_test"}, "repo"))
	require.NoError(t, err)
	require.Contains(t, out, "return snapshot failed")
	require.Contains(t, out, reason, "the snapshot step must report what return.sh said")
}

// TestPublishShipsTheStatusTheBundleDescribes is R5: the publish used to
// read git status after the bundle was cut, so apply.sh compared the
// applied tree with a state the bundle no longer described.
func TestPublishShipsTheStatusTheBundleDescribes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src, bare, base := dirtySourceRepo(t)

	var bundle bytes.Buffer
	m, err := Create(ctx, src, &bundle, Options{})
	require.NoError(t, err)
	atCut := strings.TrimRight(gitOut(t, src, "status", "--porcelain=v1", "--untracked-files=all"), "\n")

	bundlePath := filepath.Join(t.TempDir(), "tree.bundle")
	require.NoError(t, os.WriteFile(bundlePath, bundle.Bytes(), 0o600))

	// The tree moves after the bundle was cut, before the publish.
	writeFile(t, src, "src/main.go", "package main\n\nfunc main() { println(\"moved on\") }\n", 0o644)
	writeFile(t, src, "late.txt", "written after the bundle was cut\n", 0o644)

	published, err := Publish(ctx, src, m, bundlePath, PublishOptions{RemoteURL: bare})
	require.NoError(t, err)

	target := cloneAt(t, bare, base)
	out, err := runShell(t, target, published.Branch)
	require.NoErrorf(t, err, "the applier must verify against the bundle's own status:\n%s", out)
	require.Equal(t, atCut, strings.TrimRight(gitOut(t, target, "status", "--porcelain=v1", "--untracked-files=all"), "\n"))
}

// TestSideReturnKeepsTheCloudHoldAndSaysItWasNotApplied is R6: a side-mode
// return left the cloud tree in a side worktree but recorded the session as
// local and released the hold, so the tree was labelled home when it was not.
func TestSideReturnKeepsTheCloudHoldAndSaysItWasNotApplied(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnFixture(t)
	require.NoError(t, f.runtime.SetHandoff(ctx, f.sessionID, f.manifest.HandoffID, sessionruntime.StateMoving))

	writeFile(t, f.src, "README.md", "# demo\n\nbase text\n\nA LOCAL EDIT WHILE THE CLOUD HELD THE TREE\n", 0o644)
	var notes []string
	f.mover.opts.Note = func(_ context.Context, _ string, text string) { notes = append(notes, text) }

	summary, err := f.mover.MoveToLocal(ctx, f.sessionID)
	require.NoError(t, err)
	require.Equal(t, "side", summary.Mode)
	require.NotEmpty(t, summary.SideWorktree)

	lease, err := f.leases.Get(ctx, f.sessionID)
	require.NoError(t, err)
	require.Zero(t, lease.ReleasedAt, "a side return must keep the cloud machine's hold")
	require.True(t, sessionruntime.IsCloudHolder(lease.Holder))

	rt, err := f.runtime.Get(ctx, f.sessionID)
	require.NoError(t, err)
	require.Equal(t, sessionruntime.WhereCloud, rt.Where, "a side return is not home")

	require.Len(t, notes, 1)
	require.Contains(t, notes[0], "was not applied to the session tree")
	require.Contains(t, notes[0], summary.SideWorktree)
	require.NotContains(t, notes[0], "Picked up work")
}

// runHookBlock runs a generated hook block the way the runner does: from the
// start directory, with a git that fails rather than reaching a network.
func runHookBlock(t *testing.T, start, block string) (string, error) {
	t.Helper()
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexit 1\n"), 0o755))
	script := filepath.Join(t.TempDir(), "hook.sh")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nstar_handoff_start=$PWD\n"+block), 0o755))
	cmd := exec.Command("sh", script)
	cmd.Dir = start
	cmd.Env = append(cleanGitEnv(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STAR_WORKSPACE="+start,
		"HOME="+start,
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
