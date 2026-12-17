package threads

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestShareThreadCreatesUpdatesAndRevokes covers the link lifecycle: one
// link per thread, a role change keeps the token, and revoking turns it off.
func TestShareThreadCreatesUpdatesAndRevokes(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, _ := newTestRecorder(t, fake)
	ctx := context.Background()

	share, err := recorder.ShareThread(ctx, "sess-1", ShareRoleView)
	require.NoError(t, err)
	require.Equal(t, ShareRoleView, share.Role)
	require.NotEmpty(t, share.Token)
	require.Contains(t, share.Link(), share.Token)

	threadID := recorder.ThreadIDFor("sess-1")
	require.NotEmpty(t, threadID)

	updated, err := recorder.ShareThread(ctx, "sess-1", ShareRoleComment)
	require.NoError(t, err)
	require.Equal(t, ShareRoleComment, updated.Role)
	require.Equal(t, share.Token, updated.Token, "changing the role keeps the same link")

	revoked, err := recorder.RevokeThreadShare(ctx, "sess-1")
	require.NoError(t, err)
	require.True(t, revoked)
	require.Empty(t, fake.shares)

	again, err := recorder.RevokeThreadShare(ctx, "sess-1")
	require.NoError(t, err)
	require.False(t, again)
}

func TestShareRejectsUnknownRolesAndSignedOutSessions(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, client := newTestRecorder(t, fake)
	ctx := context.Background()

	_, err := client.ShareThread(ctx, "thread-1", "owner")
	require.Error(t, err)

	signedOut := NewRecorder(t.TempDir(), "", "box-1")
	_, err = signedOut.ShareThread(ctx, "sess-1", ShareRoleView)
	require.ErrorIs(t, err, ErrShareNeedsSignIn)
	_, err = signedOut.RevokeThreadShare(ctx, "sess-1")
	require.ErrorIs(t, err, ErrShareNeedsSignIn)

	// A session with no account thread has no link to revoke.
	revoked, err := recorder.RevokeThreadShare(ctx, "sess-unknown")
	require.NoError(t, err)
	require.False(t, revoked)
}

func TestRunTokenCannotShareAThread(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	_, client := newTestRecorder(t, fake)
	ctx := context.Background()

	thread, err := client.CreateThread(ctx, testProject, "cloud", "run token proof")
	require.NoError(t, err)
	minted, err := client.CreateRun(ctx, thread.ID, "box-1", "deca-2.6-pro")
	require.NoError(t, err)

	before := fake.requests
	machine := client.WithRunToken(minted.RunToken, thread.ID)
	_, err = machine.ShareThread(ctx, thread.ID, ShareRoleView)
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrShareNeedsSignIn))
	require.Equal(t, before, fake.requests, "the client refuses before any request leaves")
}
