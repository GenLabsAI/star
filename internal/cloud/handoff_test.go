package cloud

// A project lifecycle hook must not be able to skip Star's handoff step.
//
// The TUI click-through recorded a cloud turn whose `.agents/setup` was the
// two-line stub `#!/bin/sh` + `exit 0`: the generated script appended the
// apply block after that stub, so `exit 0` ended the script first. The cloud
// machine never applied the handoff tree, never installed the return
// snapshotters, and the Bring Back that followed had nothing to export.
// These tests run the real script through a real shell.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/charmbracelet/crush/internal/handoff"
)

const stubbedHook = "#!/bin/sh\nset -eu\nexit 0\n"

func TestStubbedProjectHookCannotSkipTheStarStep(t *testing.T) {
	t.Parallel()
	ref := handoff.CloudRef{
		HandoffID: "ho_test",
		Branch:    handoff.BranchPrefix + "ho_test",
		Base:      "deadbeef",
		RepoURL:   "https://example.invalid/star.git",
	}
	for _, tc := range []struct {
		name string
		hook string
		step string
	}{
		{"setup", WithHandoff(ref, stubbedHook, "star", "main"), "star_handoff_apply"},
		{"resume", WithHandoffResume(ref, stubbedHook, "star"), "star_handoff_snapshot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := strings.Index(tc.hook, "exit 0")
			step := strings.Index(tc.hook, tc.step)
			require.Greater(t, body, -1, "the stub should be in the generated hook")
			require.Greater(t, step, -1, "the Star step should be in the generated hook")
			require.Less(t, body, step, "the Star step must come after the project hook")
			require.Contains(t, tc.hook, "if (\n", "the project hook must run in a subshell so its exit cannot end the script")
			require.Contains(t, tc.hook, "star_handoff_start=$PWD", "the start directory must be captured before the project hook runs")
		})
	}
}

func TestStubbedResumeHookStillRunsTheSnapshotStep(t *testing.T) {
	t.Parallel()
	start := t.TempDir()
	repo := filepath.Join(start, "star")
	meta := filepath.Join(repo, ".git", "star-handoff")
	require.NoError(t, os.MkdirAll(meta, 0o755))
	// A stand-in for the exporter the setup step installs: it proves the
	// step ran from the checkout the hook found.
	require.NoError(t, os.WriteFile(filepath.Join(meta, "return.sh"), []byte(
		"#!/bin/sh\nprintf 'ran\\n' > \"$1/.git/star-handoff/ran\"\nprintf 'abc123\\n' > \"$1/.git/star-handoff/return-commit\"\n",
	), 0o755))

	script := filepath.Join(start, "hook.sh")
	hook := WithHandoffResume(handoff.CloudRef{HandoffID: "ho_test"}, stubbedHook, "star")
	require.NoError(t, os.WriteFile(script, []byte(hook), 0o755))

	cmd := exec.Command("sh", script)
	cmd.Dir = start
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "hook output:\n%s", out)
	require.FileExists(t, filepath.Join(meta, "ran"), "the snapshot step must run even when the project hook exits")
	require.Contains(t, string(out), "return snapshot", "the snapshot line should reach the transcript")
}

func TestExpectCloudSessionRefusesASubstitution(t *testing.T) {
	t.Parallel()
	require.NoError(t, expectCloudSession(RunOptions{}, "anything"), "a session with no recorded id has nothing to pin")
	require.NoError(t, expectCloudSession(RunOptions{ExpectCloudSession: "s-1"}, "s-1"))
	err := expectCloudSession(RunOptions{ExpectCloudSession: "s-1"}, "s-2")
	require.ErrorIs(t, err, ErrCloudSessionGone)
	require.Contains(t, err.Error(), "expected session s-1")
	require.Contains(t, err.Error(), "offered s-2")
}
