package model

import (
	"context"
	"testing"

	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/stretchr/testify/require"
)

// TeamThreadRoleGuards checks that a viewer can only read and a member
// can prompt and answer, with a plain refusal message.
func TestTeamThreadRoleGuards(t *testing.T) {
	t.Parallel()

	u := &UI{teamAccess: map[string]threads.Access{
		"viewer-session": {Role: threads.RoleViewer},
		"member-session": {Role: threads.RoleMember},
		"perms-session":  {Role: threads.RoleMember, Permissions: threads.PermissionList{"read", "prompt"}},
	}}

	require.Equal(t, threads.ReadOnlyTeamThreadMessage, u.teamPromptRefusal("viewer-session"))
	require.Equal(t, threads.ReadOnlyTeamThreadMessage, u.teamAnswerRefusal("viewer-session"))
	require.Empty(t, u.teamPromptRefusal("member-session"))
	require.Empty(t, u.teamAnswerRefusal("member-session"))
	require.Empty(t, u.teamPromptRefusal("perms-session"))
	require.Equal(t, threads.ReadOnlyTeamThreadMessage, u.teamAnswerRefusal("perms-session"))
	require.Empty(t, u.teamPromptRefusal("own-session"))
}

// TeamRefusalMessageIsPlain checks the message the viewer sees is one
// plain sentence that says they can only read.
func TestTeamRefusalMessageIsPlain(t *testing.T) {
	t.Parallel()
	u := &UI{teamAccess: map[string]threads.Access{
		"s1": {Role: "viewer"},
	}}
	refusal := u.teamPromptRefusal("s1")
	require.Contains(t, refusal, "can only read")
	require.NotContains(t, refusal, "403")
	require.NotContains(t, refusal, "HTTP")
	require.Equal(t, threads.ReadOnlyTeamThreadMessage, refusal)
}

// teamViewWorkspace is a workspace stub with a fixed team thread list.
type teamViewWorkspace struct {
	workspace.Workspace
	teams   []threads.Team
	threads map[string][]threads.Thread
}

func (w *teamViewWorkspace) Teams(context.Context) ([]threads.Team, error) {
	return w.teams, nil
}

func (w *teamViewWorkspace) TeamThreads(_ context.Context, teamID string) ([]threads.Thread, error) {
	return w.threads[teamID], nil
}

// TestTeamsListsTeamThreads checks /teams lists the account's team
// threads with the team name on each.
func TestTeamsListsTeamThreads(t *testing.T) {
	t.Parallel()
	ws := &teamViewWorkspace{
		teams: []threads.Team{{ID: "team-1", Name: "Acme", Role: "member"}},
		threads: map[string][]threads.Thread{
			"team-1": {
				{ID: "thread-1", Title: "Shared fix", Visibility: "public", Role: "member"},
			},
		},
	}
	u := &UI{com: &common.Common{Workspace: ws}}

	handled, cmd := u.handleTeamsSubmit("/teams")
	require.True(t, handled)
	require.NotNil(t, cmd)
	msg, ok := cmd().(teamThreadsLoadedMsg)
	require.True(t, ok)
	require.NoError(t, msg.err)
	require.Len(t, msg.items, 1)
	require.Equal(t, "thread-1", msg.items[0].Thread.ID)
	require.Equal(t, "Shared fix", msg.items[0].Thread.Title)
	require.Equal(t, "Acme", msg.items[0].Team)
}

// teamChatWorkspace is a cloud lister stub that opens a team thread.
type teamChatWorkspace struct {
	workspace.Workspace
	openedThreadID string
	access         threads.Access
}

func (w *teamChatWorkspace) CloudWork(context.Context) ([]threads.Work, error) {
	return nil, nil
}

func (w *teamChatWorkspace) OpenCloudWork(context.Context, string, string) (session.Session, error) {
	return session.Session{}, nil
}

func (w *teamChatWorkspace) OpenTeamThread(_ context.Context, threadID, _ string) (session.Session, threads.Access, error) {
	w.openedThreadID = threadID
	return session.Session{ID: "session-team"}, w.access, nil
}

// TestTeamThreadOpensInNormalChat checks a team thread opens in the
// normal chat view with the role and team the server returned.
func TestTeamThreadOpensInNormalChat(t *testing.T) {
	t.Parallel()
	ws := &teamChatWorkspace{access: threads.Access{Role: threads.RoleViewer, Team: "Acme"}}
	u := &UI{com: &common.Common{Workspace: ws}}

	cmd := u.openCloudWorkItem("thread-1", "Shared fix", "Acme", false)
	msg, ok := cmd().(cloudWorkOpenedMsg)
	require.True(t, ok)
	require.NoError(t, msg.err)
	require.Equal(t, "thread-1", msg.threadID)
	require.Equal(t, "session-team", msg.sessionID)
	require.True(t, msg.hasAccess)
	require.Equal(t, "Acme", msg.access.Team)
	require.Equal(t, "thread-1", ws.openedThreadID)

	u.setTeamAccess(msg.sessionID, msg.access)
	require.Equal(t, threads.ReadOnlyTeamThreadMessage, u.teamPromptRefusal(msg.sessionID))
	require.Equal(t, threads.ReadOnlyTeamThreadMessage, u.teamAnswerRefusal(msg.sessionID))
}

// TestTeamsCommandsDoNotOfferManagement checks the terminal has no
// create, invite, accept or member action.
func TestTeamsCommandsDoNotOfferManagement(t *testing.T) {
	t.Parallel()
	u := &UI{}
	for _, text := range []string{
		"/teams create My Team",
		"/teams invite team-1 someone@example.com",
		"/teams accept https://example.test/invite",
		"/teams members team-1",
		"/teams bogus",
	} {
		handled, cmd := u.handleTeamsSubmit(text)
		require.True(t, handled, text)
		require.NotNil(t, cmd, text)
		msg, ok := cmd().(util.InfoMsg)
		require.True(t, ok, text)
		require.Contains(t, msg.Msg, "/teams", text)
		require.Contains(t, msg.Msg, "genlabs.dev/star", text)
	}
}
