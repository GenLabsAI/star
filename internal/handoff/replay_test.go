package handoff

// A recreated cloud orb must not replay the outbound bundle over a newer
// return snapshot. These tests run the real setup script and the real POSIX
// restorer against a bare origin, so the shell that runs on the runner is
// what is being proven, not a Go re-implementation of it.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// publishedHandoff is a source tree exported and published to a bare origin.
type publishedHandoff struct {
	src       string
	bare      string
	base      string
	manifest  *Manifest
	published *Published
}

func publishFixture(t *testing.T) publishedHandoff {
	t.Helper()
	src, bare, base := dirtySourceRepo(t)
	var bundle bytes.Buffer
	m, err := Create(context.Background(), src, &bundle, Options{})
	require.NoError(t, err)
	bundlePath := filepath.Join(t.TempDir(), "tree.bundle")
	require.NoError(t, os.WriteFile(bundlePath, bundle.Bytes(), 0o600))
	published, err := Publish(t.Context(), src, m, bundlePath, PublishOptions{
		RemoteURL: bare,
		Lease: LeaseRecord{
			HandoffID: m.HandoffID,
			Holder:    "cloud/" + m.HandoffID,
			Epoch:     1,
			ExpiresAt: time.Now().Add(time.Hour).Unix(),
		},
	})
	require.NoError(t, err)
	return publishedHandoff{src: src, bare: bare, base: base, manifest: m, published: published}
}

// cloudCheckout applies the handoff to a fresh clone, the way the setup step
// on a warm orb does, and leaves the return snapshotters in .git.
func cloudCheckout(t *testing.T, f publishedHandoff) string {
	t.Helper()
	orb := cloneAt(t, f.bare, f.base)
	out, err := runShell(t, orb, f.published.Branch)
	require.NoErrorf(t, err, "applier output:\n%s", out)
	installSnapshotters(t, orb, f.published.Branch)
	return orb
}

// installSnapshotters copies the branch's .star/handoff files into
// .git/star-handoff, which is where return.sh expects them.
func installSnapshotters(t *testing.T, repo, branch string) {
	t.Helper()
	dir := filepath.Join(repo, ".git", "star-handoff")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	git(t, repo, "fetch", "--quiet", "origin", "refs/heads/"+branch+":refs/remotes/origin/"+branch)
	for _, name := range []string{"handoff_id", "base", "lease", "index_tree", "worktree_tree", "return.sh"} {
		body, err := exec.Command("git", "-C", repo, "show",
			"refs/remotes/origin/"+branch+":.star/handoff/"+name).Output()
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), body, 0o644))
	}
}

// publishSnapshot runs the far side's exporter in a checkout that holds the
// tree, so the origin has a return snapshot for the handoff.
func publishSnapshot(t *testing.T, repo string) string {
	t.Helper()
	cmd := exec.Command("sh", filepath.Join(repo, ".git", "star-handoff", "return.sh"), repo)
	cmd.Env = cleanGitEnv()
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "return.sh output:\n%s", out)
	require.Contains(t, string(out), "return snapshot")
	body, err := os.ReadFile(filepath.Join(repo, ".git", "star-handoff", "return-commit"))
	require.NoError(t, err)
	return strings.TrimSpace(string(body))
}

// runSetupBlock writes the generated setup script and runs it from a fresh
// start directory, exactly as the runner does before the first model step.
func runSetupBlock(t *testing.T, start, repoName string, ref CloudRef, branch string) (string, error) {
	t.Helper()
	script := filepath.Join(t.TempDir(), "setup.sh")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nset -eu\nstar_handoff_start=$PWD\n"+ApplySetupBlock(ref, repoName, branch)), 0o644))
	cmd := exec.Command("sh", script)
	cmd.Dir = start
	cmd.Env = append(cleanGitEnv(), "STAR_WORKSPACE="+filepath.Dir(start))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestRecreatedOrbRestoresNewerSnapshotInsteadOfReplaying(t *testing.T) {
	t.Parallel()
	f := publishFixture(t)

	// Orb 1 applies the bundle, then a turn edits the tree the way a model
	// would, and the exporter publishes the snapshot.
	orb1 := cloudCheckout(t, f)
	writeTree := func(path, body string) {
		full := filepath.Join(orb1, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}
	appendTo := func(path, body string) {
		f, err := os.OpenFile(filepath.Join(orb1, path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		require.NoError(t, err)
		_, err = f.WriteString(body)
		require.NoError(t, err)
		require.NoError(t, f.Close())
	}
	appendTo("src/main.go", "\n// written on the cloud machine\n")
	writeTree("cloud/handoff-note.txt", "written after the handoff\n")
	require.NoError(t, os.Remove(filepath.Join(orb1, "keep.txt")))
	snapshot := publishSnapshot(t, orb1)

	cloudStatus := gitOut(t, orb1, "status", "--porcelain=v1", "--untracked-files=all")
	noteBody, err := os.ReadFile(filepath.Join(orb1, "cloud/handoff-note.txt"))
	require.NoError(t, err)

	// Orb 2 is a recreated cloud machine: a fresh clone with no applied
	// marker. The old setup step replayed the outbound bundle here.
	start := t.TempDir()
	out, err := runSetupBlock(t, start, "repo", f.published.CloudRef, "")
	require.NoErrorf(t, err, "setup output:\n%s", out)
	require.Contains(t, out, "the outbound tree is stale")
	require.Contains(t, out, "refusing to replay it")
	require.Contains(t, out, "restored snapshot "+f.manifest.HandoffID)

	orb2 := filepath.Join(start, "repo")
	require.Equal(t, cloudStatus, gitOut(t, orb2, "status", "--porcelain=v1", "--untracked-files=all"),
		"the recreated orb must carry the snapshot's tree, not the outbound one")
	gotNote, err := os.ReadFile(filepath.Join(orb2, "cloud/handoff-note.txt"))
	require.NoError(t, err)
	require.Equal(t, noteBody, gotNote, "work written after the handoff must survive the replay")
	_, err = os.Stat(filepath.Join(orb2, "keep.txt"))
	require.True(t, os.IsNotExist(err), "the deletion made on the cloud machine must survive")

	// The marker names the snapshot, so a warm pass over the same orb does
	// not restore again.
	marker, err := os.ReadFile(filepath.Join(orb2, ".git", "star-handoff-applied"))
	require.NoError(t, err)
	require.Equal(t, f.manifest.HandoffID+"@"+snapshot, strings.TrimSpace(string(marker)))
}

func TestColdOrbWithoutSnapshotAppliesTheOutboundBundle(t *testing.T) {
	t.Parallel()
	f := publishFixture(t)

	// No return snapshot exists yet: this is the first wake-up, and the
	// outbound bundle is still the newest picture of the tree.
	start := t.TempDir()
	out, err := runSetupBlock(t, start, "repo", f.published.CloudRef, "")
	require.NoErrorf(t, err, "setup output:\n%s", out)
	require.Contains(t, out, "applied at")
	require.NotContains(t, out, "stale")

	orb := filepath.Join(start, "repo")
	require.Equal(t,
		strings.TrimSpace(gitOut(t, f.src, "status", "--porcelain=v1", "--untracked-files=all")),
		strings.TrimSpace(gitOut(t, orb, "status", "--porcelain=v1", "--untracked-files=all")))
	marker, err := os.ReadFile(filepath.Join(orb, ".git", "star-handoff-applied"))
	require.NoError(t, err)
	require.Equal(t, f.manifest.HandoffID, strings.TrimSpace(string(marker)))
}

func TestRestoreRefusesADirtyTarget(t *testing.T) {
	t.Parallel()
	f := publishFixture(t)
	orb1 := cloudCheckout(t, f)
	appendToFile(t, filepath.Join(orb1, "src/main.go"), "\n// cloud edit\n")
	publishSnapshot(t, orb1)

	// A checkout that is not clean must be refused before anything lands,
	// exactly like the bundle applier.
	start := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(start, "repo"), 0o755))
	gitT(t, start, "clone", "--quiet", f.bare, filepath.Join(start, "repo"))
	gitT(t, filepath.Join(start, "repo"), "checkout", "--quiet", "--detach", f.base)
	appendToFile(t, filepath.Join(start, "repo", "keep.txt"), "local edit\n")
	before := gitOut(t, filepath.Join(start, "repo"), "status", "--porcelain=v1", "--untracked-files=all")

	script := filepath.Join(t.TempDir(), "setup.sh")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nset -eu\nstar_handoff_start=$PWD\n"+ApplySetupBlock(f.published.CloudRef, "repo", "")), 0o644))
	cmd := exec.Command("sh", script)
	cmd.Dir = start
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "a dirty target must fail the setup: %s", out)
	require.Contains(t, string(out), "already dirty")
	require.Equal(t, before, gitOut(t, filepath.Join(start, "repo"), "status", "--porcelain=v1", "--untracked-files=all"))
}

func TestSnapshotMarksAFreshCheckoutAsOutboundOnly(t *testing.T) {
	t.Parallel()
	f := publishFixture(t)

	// A recreated orb: the setup step applied the bundle and marked the
	// checkout as created for this wake-up. Nothing has been written since,
	// so its tree is only the laptop's own copy.
	orb := cloudCheckout(t, f)
	require.NoError(t, os.WriteFile(filepath.Join(orb, ".git", "star-handoff", "fresh-wake"), []byte("1\n"), 0o644))

	commit := publishSnapshot(t, orb)
	snap, err := ReadReturnSnapshot(t.Context(), orb, commit)
	require.NoError(t, err)
	require.True(t, snap.OutboundOnly, "a fresh checkout must not be published as the cloud machine's work")

	// Once the machine has written something, its snapshot is real work and
	// the laptop applies it.
	appendToFile(t, filepath.Join(orb, "src/main.go"), "\n// cloud edit\n")
	commit = publishSnapshot(t, orb)
	snap, err = ReadReturnSnapshot(t.Context(), orb, commit)
	require.NoError(t, err)
	require.False(t, snap.OutboundOnly)
}

func TestReturnRefusesToSnapshotAFreshCheckout(t *testing.T) {
	t.Parallel()
	f := publishFixture(t)

	// A checkout that never applied the handoff has no claim to the
	// session's tree at all. Snapshotting it would apply a clean base tree
	// over the laptop's dirty one and look like a successful return.
	orb := cloneAt(t, f.bare, f.base)
	installSnapshotters(t, orb, f.published.Branch)
	cmd := exec.Command("sh", filepath.Join(orb, ".git", "star-handoff", "return.sh"), orb)
	cmd.Env = cleanGitEnv()
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "a checkout that never applied the handoff must not publish")
	require.Contains(t, string(out), "never applied handoff "+f.manifest.HandoffID)
	require.NotContains(t, string(out), "star-handoff: return snapshot")
	require.NoFileExists(t, filepath.Join(orb, ".git", "star-handoff", "return-commit"))

	refs := gitOut(t, f.bare, "for-each-ref", "--format=%(refname)", "refs/heads/"+ReturnBranch(f.manifest.HandoffID))
	require.Empty(t, strings.TrimSpace(refs))
}

func TestReturnEpochIsAcceptedOnlyCurrent(t *testing.T) {
	t.Parallel()
	require.True(t, returnEpochCurrent(4, 5), "the cloud snapshots one epoch past the hold it was given")
	require.False(t, returnEpochCurrent(4, 4), "an epoch equal to the hold can only be a previous hold's snapshot")
	require.False(t, returnEpochCurrent(4, 3), "a snapshot older than the hold is stale")
	require.False(t, returnEpochCurrent(4, 6))
}

func appendToFile(t *testing.T, path, body string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	_, err = f.WriteString(body)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}
