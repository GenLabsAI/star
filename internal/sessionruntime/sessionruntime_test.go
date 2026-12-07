package sessionruntime_test

import (
	"context"
	"testing"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/sessionruntime"
	"github.com/stretchr/testify/require"
)

// newStore opens a store over a fresh data directory. A second call with
// the same directory stands in for the next process: new store, new
// connection handle, same database file.
func newStore(t *testing.T, dir string) *sessionruntime.Store {
	t.Helper()
	conn, err := db.Connect(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Release(dir)) })
	return sessionruntime.NewStore(conn)
}

func TestGetMissingRecord(t *testing.T) {
	t.Parallel()

	store := newStore(t, t.TempDir())
	_, err := store.Get(context.Background(), "never-seen")
	require.ErrorIs(t, err, sessionruntime.ErrNotFound)
}

func TestLocationSurvivesAFreshStore(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ctx := context.Background()

	// A cloud turn starts in one process and records the cloud session
	// it is attached to.
	first := newStore(t, dir)
	require.NoError(t, first.SetCloudSession(ctx, "sess-1", "cloud-abc123"))

	// The next process reads the same data directory.
	second := newStore(t, dir)
	got, err := second.Get(ctx, "sess-1")
	require.NoError(t, err)
	require.Equal(t, sessionruntime.WhereCloud, got.Where)
	require.Equal(t, "cloud-abc123", got.CloudSessionID)
	require.Equal(t, sessionruntime.StateIdle, got.State)
	require.NotEmpty(t, got.Origin)
	require.NotZero(t, got.UpdatedAt)
}

func TestSetWhereTogglesAndForgetsCloudSession(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ctx := context.Background()
	store := newStore(t, dir)

	require.NoError(t, store.SetCloudSession(ctx, "sess-1", "cloud-abc123"))

	// /cloud on keeps the known cloud session: nothing is lost by
	// re-stating the mode.
	require.NoError(t, store.SetWhere(ctx, "sess-1", sessionruntime.WhereCloud))
	got, err := store.Get(ctx, "sess-1")
	require.NoError(t, err)
	require.Equal(t, sessionruntime.WhereCloud, got.Where)
	require.Equal(t, "cloud-abc123", got.CloudSessionID)

	// /cloud off is a local session: no cloud machine is attached.
	require.NoError(t, store.SetWhere(ctx, "sess-1", sessionruntime.WhereLocal))
	got, err = store.Get(ctx, "sess-1")
	require.NoError(t, err)
	require.Equal(t, sessionruntime.WhereLocal, got.Where)
	require.Empty(t, got.CloudSessionID)
}

func TestSetWhereRejectsUnknownLocation(t *testing.T) {
	t.Parallel()

	store := newStore(t, t.TempDir())
	require.Error(t, store.SetWhere(context.Background(), "sess-1", sessionruntime.Where("peer:elsewhere")))
}

func TestDeleteForgetsTheRecord(t *testing.T) {
	t.Parallel()

	store := newStore(t, t.TempDir())
	ctx := context.Background()
	require.NoError(t, store.SetWhere(ctx, "sess-1", sessionruntime.WhereCloud))
	require.NoError(t, store.Delete(ctx, "sess-1"))
	_, err := store.Get(ctx, "sess-1")
	require.ErrorIs(t, err, sessionruntime.ErrNotFound)
}
