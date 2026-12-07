package handoff

// Regression tests for the four data-loss findings in docs/handoff-review.md
// that need a full return fixture: the missing pre-image (S5), a reclaim
// landing mid-return (S3), and a snapshot that belongs to another session
// (S4). Each one asserts that the laptop tree is unchanged when the trip
// refuses.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/sessionruntime"
	"github.com/stretchr/testify/require"
)

// TestReturnSavesAPreImageBeforeOverwriting is the S5 guarantee: the direct
// path overwrites the tree with Force, so it must leave a bundle of the tree
// it replaced, and that bundle must restore byte for byte.
func TestReturnSavesAPreImageBeforeOverwriting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnFixture(t)
	before := takeSnapshot(t, f.src)

	summary, err := f.mover.MoveToLocal(ctx, f.sessionID)
	require.NoError(t, err)
	require.Equal(t, "direct", summary.Mode)
	require.NotEmpty(t, summary.PreImage, "an in-place overwrite must leave a pre-image")
	require.FileExists(t, summary.PreImage)

	// The pre-image is a normal bundle of the tree as it stood before the
	// apply, so the existing verifier can restore it.
	body, err := os.ReadFile(summary.PreImage)
	require.NoError(t, err)
	restored := cloneAt(t, f.origin, f.base)
	_, err = Apply(ctx, bytes.NewReader(body), restored, ApplyOptions{})
	require.NoError(t, err)

	ignored := ignoredPaths(t, f.src)
	diff := CompareSnapshots(pruneSnapshot(before, ignored), pruneSnapshot(takeSnapshot(t, restored), ignored))
	require.Empty(t, diffLines(diff), "the pre-image does not reproduce the tree the apply replaced")
}

// TestFailedInPlaceApplyIsRolledBack is the other half of S5: a failure
// after the renames have replaced files must put the original bytes back,
// not leave a half-cloud tree with no record of what was there.
func TestFailedInPlaceApplyIsRolledBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnFixture(t)
	before := takeSnapshot(t, f.src)
	f.mover.opts.applyHook = func(stage ApplyStage) error {
		if stage == ApplyStageInstalled {
			return errors.New("simulated failure after the renames")
		}
		return nil
	}

	_, err := f.mover.MoveToLocal(ctx, f.sessionID)
	require.Error(t, err)
	require.Contains(t, err.Error(), "rolled back")

	diff := CompareSnapshots(withoutScratch(before), withoutScratch(takeSnapshot(t, f.src)))
	require.Empty(t, diffLines(diff), "a failed in-place apply lost the local tree")

	// The cloud machine still holds the tree: nothing was claimed as home.
	lease, err := f.leases.Get(ctx, f.sessionID)
	require.NoError(t, err)
	require.Zero(t, lease.ReleasedAt)
	require.True(t, sessionruntime.IsCloudHolder(lease.Holder))
}

// TestReclaimDuringReturnRefusesTheApply is S3: a reclaim that lands while
// the return is fetching must not be overwritten by the tree it superseded.
func TestReclaimDuringReturnRefusesTheApply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnFixture(t)
	before := takeSnapshot(t, f.src)
	f.mover.opts.afterLease = func() {
		_, err := f.leases.Reclaim(ctx, f.sessionID, "laptop/test")
		require.NoError(t, err)
	}

	_, err := f.mover.MoveToLocal(ctx, f.sessionID)
	require.Error(t, err)
	require.ErrorIs(t, err, sessionruntime.ErrLeaseStale)

	diff := CompareSnapshots(withoutScratch(before), withoutScratch(takeSnapshot(t, f.src)))
	require.Empty(t, diffLines(diff), "a reclaim mid-return did not stop the apply")

	lease, err := f.leases.Get(ctx, f.sessionID)
	require.NoError(t, err)
	require.Equal(t, "laptop/test", lease.Holder)
}

// TestReturnRefusesAnotherSessionsSnapshot is S4: the handoff id is a
// function of the content, so two sessions with the same dirty tree share
// the id, branch and epoch sequence. Only the session id tells their claims
// apart, and a snapshot from the other session must never be applied.
// TestPublishedHandoffWithAFailingRuntimeRowIsNotAFailure is W4: the branch
// and the lease are the state that matters. A runtime row that cannot be
// written is a label failure, and reporting it as a publish failure makes a
// successful handoff look like it never started (a retry is then refused
// with "held by the cloud machine").
func TestPublishedHandoffWithAFailingRuntimeRowIsNotAFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src, _, _ := dirtySourceRepo(t)

	dir := t.TempDir()
	conn, err := db.Connect(ctx, dir)
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	mover := NewMover(MoverOptions{
		WorkingDir: func(string) string { return src },
		Runtime:    sessionruntime.NewStore(conn),
	})
	summary, err := mover.MoveToCloud(ctx, "sess-publish")
	require.NoError(t, err, "a publish that succeeded must not be reported as a failure")
	require.NotEmpty(t, summary.HandoffID)
	require.NotEmpty(t, summary.Branch)
}

func TestReturnRefusesAnotherSessionsSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnFixture(t)

	// Session B hands off a byte-identical tree: same content id, same
	// holder, an epoch sequence that starts over.
	const other = "sess-other"
	local, err := f.leases.Acquire(ctx, other, "laptop/test", time.Hour)
	require.NoError(t, err)
	_, err = f.leases.Transfer(ctx, other, sessionruntime.CloudHolder(f.manifest.HandoffID), local.Epoch, time.Hour, sessionruntime.Handoff{
		HandoffID:    f.manifest.HandoffID,
		Branch:       BranchPrefix + f.manifest.HandoffID,
		Base:         f.manifest.Base,
		IndexTree:    f.manifest.IndexTree,
		WorktreeTree: f.manifest.WorktreeTree,
	})
	require.NoError(t, err)

	before := takeSnapshot(t, f.src)
	_, err = f.mover.MoveToLocal(ctx, other)
	require.Error(t, err)
	require.ErrorIs(t, err, sessionruntime.ErrLeaseHeld)
	require.Contains(t, err.Error(), "belongs to session")

	diff := CompareSnapshots(withoutScratch(before), withoutScratch(takeSnapshot(t, f.src)))
	require.Empty(t, diffLines(diff), "another session's cloud tree was applied")
}
