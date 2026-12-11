package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/machine"
	"github.com/stretchr/testify/require"
)

// TestReadOnlyReasonOnlyForAnotherMachine pins the rule: a thread from
// another computer is read-only; one from this computer, and one written
// before sessions carried a machine, can continue.
func TestReadOnlyReasonOnlyForAnotherMachine(t *testing.T) {
	t.Parallel()

	require.Empty(t, ReadOnlyReason(Session{Machine: machine.Name()}))
	require.Empty(t, ReadOnlyReason(Session{}), "a thread with no machine is an older one, not a locked one")
	require.False(t, IsReadOnly(Session{}))

	reason := ReadOnlyReason(Session{Machine: "other-laptop"})
	require.NotEmpty(t, reason)
	require.Contains(t, reason, "other-laptop")
	require.True(t, IsReadOnly(Session{Machine: "other-laptop"}))
}

// TestEnsureWorkingDirRecreatesDeletedDir pins that a deleted working
// directory comes back empty instead of locking the thread out.
func TestEnsureWorkingDirRecreatesDeletedDir(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "gone", "inner")
	require.NoError(t, EnsureWorkingDir(Session{WorkingDir: dir}))
	info, err := os.Stat(dir)
	require.NoError(t, err)
	require.True(t, info.IsDir())

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries, "the recreated directory is empty")

	// A thread that records no directory is left alone.
	require.NoError(t, EnsureWorkingDir(Session{}))
}
