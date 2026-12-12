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

func appendToFile(t *testing.T, path, body string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	_, err = f.WriteString(body)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}
