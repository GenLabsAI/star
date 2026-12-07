package sessionruntime_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/sessionruntime"
	"github.com/stretchr/testify/require"
)

func newLeases(t *testing.T, dir string) *sessionruntime.LeaseStore {
	t.Helper()
	conn, err := db.Connect(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Release(dir)) })
	return sessionruntime.NewLeaseStore(conn)
}

func TestLeaseAcquireRefusesAnotherHolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newLeases(t, t.TempDir())

	first, err := store.Acquire(ctx, "sess-1", "laptop/aaaa", time.Hour)
	require.NoError(t, err)
	require.EqualValues(t, 1, first.Epoch)
	require.True(t, first.Active(time.Now()))

	// The same holder retrying is allowed and bumps the epoch.
	again, err := store.Acquire(ctx, "sess-1", "laptop/aaaa", time.Hour)
	require.NoError(t, err)
	require.EqualValues(t, 2, again.Epoch)

	// A different holder is refused, and the error names who has it.
	_, err = store.Acquire(ctx, "sess-1", "laptop/bbbb", time.Hour)
	require.ErrorIs(t, err, sessionruntime.ErrLeaseHeld)
	require.Contains(t, err.Error(), "laptop/aaaa")
}

func TestLeaseTransferKeepsTheEpoch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newLeases(t, t.TempDir())

	local, err := store.Acquire(ctx, "sess-1", "laptop/aaaa", time.Hour)
	require.NoError(t, err)

	cloudHolder := sessionruntime.CloudHolder("ho_abc")
	cloud, err := store.Transfer(ctx, "sess-1", cloudHolder, local.Epoch, time.Hour, sessionruntime.Handoff{
		HandoffID:    "ho_abc",
		Branch:       "star/handoff/ho_abc",
		Base:         "base123",
		IndexTree:    "idx",
		WorktreeTree: "wt",
	})
	require.NoError(t, err)
	require.Equal(t, cloudHolder, cloud.Holder)
	require.EqualValues(t, local.Epoch, cloud.Epoch, "a transfer must not invalidate the bundle in flight")
	require.True(t, sessionruntime.IsCloudHolder(cloud.Holder))
	require.Equal(t, "star/handoff/ho_abc", cloud.Branch)

	// A stale sender is fenced by the epoch.
	_, err = store.CheckEpoch(ctx, "sess-1", local.Epoch-1)
	require.ErrorIs(t, err, sessionruntime.ErrLeaseStale)
	_, err = store.CheckEpoch(ctx, "sess-1", cloud.Epoch)
	require.NoError(t, err)
}

func TestLeaseExpiryIsTheRecoveryPath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newLeases(t, t.TempDir())

	held, err := store.Acquire(ctx, "sess-1", "laptop/aaaa", time.Nanosecond)
	require.NoError(t, err)
	time.Sleep(2 * time.Millisecond)

	// The holder never released: expiry lets the next machine take it,
	// with a higher epoch.
	next, err := store.Acquire(ctx, "sess-1", "laptop/bbbb", time.Hour)
	require.NoError(t, err)
	require.Equal(t, "laptop/bbbb", next.Holder)
	require.Greater(t, next.Epoch, held.Epoch)

	_, err = store.CheckEpoch(ctx, "sess-1", held.Epoch)
	require.ErrorIs(t, err, sessionruntime.ErrLeaseStale)
}

func TestReclaimBumpsTheEpochAndClearsTheHandoff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newLeases(t, t.TempDir())

	local, err := store.Acquire(ctx, "sess-1", "laptop/aaaa", time.Hour)
	require.NoError(t, err)
	cloud, err := store.Transfer(ctx, "sess-1", sessionruntime.CloudHolder("ho_abc"), local.Epoch, time.Hour, sessionruntime.Handoff{
		HandoffID: "ho_abc",
		Branch:    "star/handoff/ho_abc",
	})
	require.NoError(t, err)

	reclaimed, err := store.Reclaim(ctx, "sess-1", "laptop/bbbb")
	require.NoError(t, err)
	require.Equal(t, "laptop/bbbb", reclaimed.Holder)
	require.Greater(t, reclaimed.Epoch, cloud.Epoch)
	require.Empty(t, reclaimed.HandoffID)
	require.Empty(t, reclaimed.Branch)
	require.False(t, reclaimed.Active(time.Now()))

	// The cloud copy's epoch is now stale: its bundle is refused.
	_, err = store.CheckEpoch(ctx, "sess-1", cloud.Epoch)
	require.ErrorIs(t, err, sessionruntime.ErrLeaseStale)
}

func TestReleaseLetsTheOtherMachinePublishAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newLeases(t, t.TempDir())

	local, err := store.Acquire(ctx, "sess-1", "laptop/aaaa", time.Hour)
	require.NoError(t, err)
	require.NoError(t, store.Release(ctx, "sess-1", "laptop/aaaa", local.Epoch))

	next, err := store.Acquire(ctx, "sess-1", "laptop/bbbb", time.Hour)
	require.NoError(t, err)
	require.Equal(t, "laptop/bbbb", next.Holder)

	// Releasing with the wrong holder changes nothing.
	require.NoError(t, store.Release(ctx, "sess-1", "laptop/cccc", next.Epoch))
	got, err := store.Get(ctx, "sess-1")
	require.NoError(t, err)
	require.Zero(t, got.ReleasedAt)
}

func TestLeaseMissingRecord(t *testing.T) {
	t.Parallel()
	store := newLeases(t, t.TempDir())
	_, err := store.Get(context.Background(), "never-seen")
	require.True(t, errors.Is(err, sessionruntime.ErrLeaseNotFound))
}
