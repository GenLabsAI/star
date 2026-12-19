package model

import (
	"testing"

	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/stretchr/testify/require"
)

// TestTeamThreadRoleGuards checks that a viewer can only read and a
// member can prompt and answer, with a plain refusal message.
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

// TestTeamRefusalMessageIsPlain checks the message the viewer sees is
// one plain sentence that says they can only read.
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

// TestTeamsCommandParsing checks the terminal commands say what they do
// even when no workspace is attached.
func TestTeamsCommandParsing(t *testing.T) {
	t.Parallel()
	u := &UI{}
	handled, _ := u.handleCloudSubmit("/teams", nil)
	require.True(t, handled)
	handled, _ = u.handleCloudSubmit("/teams create My Team", nil)
	require.True(t, handled)
	handled, _ = u.handleCloudSubmit("/teams invite team-1 admin", nil)
	require.True(t, handled)
	handled, _ = u.handleCloudSubmit("/teams accept https://example.test/invite", nil)
	require.True(t, handled)
	handled, cmd := u.handleCloudSubmit("/teams bogus", nil)
	require.True(t, handled)
	msg, ok := cmd().(util.InfoMsg)
	require.True(t, ok)
	require.Contains(t, msg.Msg, "/teams")
}
