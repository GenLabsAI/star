package workspace

import (
	"testing"

	"github.com/charmbracelet/crush/internal/sessionruntime"
	"github.com/stretchr/testify/require"
)

func cloudLease(id string) sessionruntime.Lease {
	return sessionruntime.Lease{HandoffID: id, Holder: sessionruntime.CloudHolder(id)}
}

// TestResolveReturnTargetRequiresAPin is W2: an empty cloud session id is
// not "accept whatever the platform offers". The platform default is a
// fresh workspace that holds none of the session's tree, so a trip without
// a pin is refused by name instead of attaching anywhere.
func TestResolveReturnTargetRequiresAPin(t *testing.T) {
	t.Parallel()

	got, err := resolveReturnTarget(sessionruntime.Runtime{CloudSessionID: "cloud-sess-1"}, cloudLease("ho_abc"))
	require.NoError(t, err)
	require.Equal(t, "cloud-sess-1", got)

	_, err = resolveReturnTarget(sessionruntime.Runtime{CloudSessionID: ""}, cloudLease("ho_abc"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "no cloud session id")

	err = returnTargetUnpinned(cloudLease("ho_abc"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "cannot be pinned")

	// A record that names a different handoff is still refused first.
	_, err = resolveReturnTarget(sessionruntime.Runtime{CloudSessionID: "cloud-sess-1", HandoffID: "ho_other"}, cloudLease("ho_abc"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "this session's record says")
}

// TestSnapshotAdvancedIsWhyARetryNeedsNoCloudWrite is W1: a snapshot commit
// is deterministic, so re-waking an unchanged tree republishes the same
// commit. A "new commit" rule would refuse a retry forever once any
// snapshot exists.
func TestSnapshotAdvancedIsWhyARetryNeedsNoCloudWrite(t *testing.T) {
	t.Parallel()
	require.True(t, snapshotAdvanced("", "c1"), "the first snapshot is progress")
	require.True(t, snapshotAdvanced("c1", "c2"), "a new commit is progress")
	require.False(t, snapshotAdvanced("", ""), "no snapshot is not progress")
	require.False(t, snapshotAdvanced("c1", "c1"), "the same tree republishes the same commit")
}
