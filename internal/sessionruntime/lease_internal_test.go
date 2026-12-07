package sessionruntime

import (
	"context"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/stretchr/testify/require"
)

// TestAcquireIsACompareAndSwap drives the write the way two racing handoffs
// do: both read the same epoch, and only the first one may install epoch+1.
// The loser is fenced instead of silently overwriting the winner's claim.
func TestAcquireIsACompareAndSwap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Connect(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dir) })
	store := NewLeaseStore(conn)

	first, err := store.Acquire(ctx, "sess-1", "laptop/aaaa", time.Hour)
	require.NoError(t, err)
	require.EqualValues(t, 1, first.Epoch)

	// Writer two read epoch 1 before writer three installed epoch 2.
	winner, err := store.acquireAt(ctx, "sess-1", "laptop/cccc", time.Hour, 1)
	require.NoError(t, err)
	require.EqualValues(t, 2, winner.Epoch)

	_, err = store.acquireAt(ctx, "sess-1", "laptop/bbbb", time.Hour, 1)
	require.ErrorIs(t, err, ErrLeaseStale)

	got, err := store.Get(ctx, "sess-1")
	require.NoError(t, err)
	require.Equal(t, "laptop/cccc", got.Holder)
	require.EqualValues(t, 2, got.Epoch)
}
