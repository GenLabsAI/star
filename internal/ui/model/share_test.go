package model

import (
	"context"
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/stretchr/testify/require"
)

type fakeSharer struct {
	workspace.Workspace
	share     threads.Share
	shareErr  error
	revoked   bool
	revokeErr error
	role      string
	sessionID string
	calls     int
}

func (f *fakeSharer) ShareThread(_ context.Context, sessionID, role string) (threads.Share, error) {
	f.calls++
	f.sessionID = sessionID
	f.role = role
	return f.share, f.shareErr
}

func (f *fakeSharer) RevokeThreadShare(_ context.Context, sessionID string) (bool, error) {
	f.calls++
	f.sessionID = sessionID
	return f.revoked, f.revokeErr
}

func newShareUI(ws workspace.Workspace) *UI {
	return &UI{
		com:     &common.Common{Workspace: ws},
		session: &session.Session{ID: "sess-1"},
	}
}

func shareCmdMsg(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	require.NotNil(t, cmd)
	return cmd()
}

func TestShareSubmitCreatesLinkForEachRoleAndOff(t *testing.T) {
	t.Parallel()

	sharer := &fakeSharer{share: threads.Share{Role: threads.ShareRoleView, Token: "tok", URL: "https://api.genlabs.dev/deca/v1/shared/threads/tok"}, revoked: true}
	m := newShareUI(sharer)

	for _, tc := range []struct {
		input string
		role  string
	}{
		{"/share", threads.ShareRoleView},
		{"/share view", threads.ShareRoleView},
		{"/share comment", threads.ShareRoleComment},
		{"/share prompt", threads.ShareRolePrompt},
	} {
		handled, cmd := m.handleShareSubmit(tc.input)
		require.True(t, handled)
		msg, ok := shareCmdMsg(t, cmd).(shareResultMsg)
		require.True(t, ok)
		require.NoError(t, msg.err)
		require.Equal(t, tc.role, sharer.role)
		require.Equal(t, "sess-1", sharer.sessionID)
	}

	handled, cmd := m.handleShareSubmit("/share off")
	require.True(t, handled)
	msg, ok := shareCmdMsg(t, cmd).(shareResultMsg)
	require.True(t, ok)
	require.NoError(t, msg.err)
	require.True(t, msg.revoked)
	require.Equal(t, "sess-1", sharer.sessionID)

	handled, _ = m.handleShareSubmit("hello")
	require.False(t, handled)
}

func TestShareReportsErrorsAndUsage(t *testing.T) {
	t.Parallel()

	sharer := &fakeSharer{shareErr: errors.New("boom")}
	m := newShareUI(sharer)
	_, cmd := m.handleShareSubmit("/share view")
	msg, ok := shareCmdMsg(t, cmd).(shareResultMsg)
	require.True(t, ok)
	require.Error(t, msg.err)

	_, cmd = m.handleShareSubmit("/share bogus")
	info, ok := shareCmdMsg(t, cmd).(util.InfoMsg)
	require.True(t, ok)
	require.Contains(t, info.Msg, "Usage: /share")

	noSessionSharer := &fakeSharer{}
	noSession := &UI{com: &common.Common{Workspace: noSessionSharer}}
	handled, cmd := noSession.handleShareSubmit("/share")
	require.True(t, handled)
	require.NotNil(t, cmd)
	require.Equal(t, 0, noSessionSharer.calls)
}

func TestShareInfoText(t *testing.T) {
	t.Parallel()

	msg := shareResultMsg{share: threads.Share{Role: threads.ShareRolePrompt, URL: "https://x/shared/abc"}}
	require.Equal(t, "Shared thread (prompt): https://x/shared/abc", shareInfoText(msg))
	require.Equal(t, "Share link turned off — the old link stops working now.", shareInfoText(shareResultMsg{revoked: true}))
}
