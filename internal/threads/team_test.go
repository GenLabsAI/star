package threads

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// fakeTeamAPI is a test-only copy of the team routes from GenlabsAPI
// (GenLabsAI/star#105). It answers the team, project, invite and thread
// reads the Star client makes, including the 403 refusals.
type fakeTeamAPI struct {
	t                *testing.T
	lastInviteEmail  string
	lastInviteTeamID string
}

func (f *fakeTeamAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	write := func(status int, payload any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(payload)
	}
	forbidden := func() {
		write(http.StatusForbidden, map[string]any{"error": "Forbidden"})
	}
	path := r.URL.Path
	switch {
	case path == "/deca/v1/teams" && r.Method == http.MethodGet:
		write(http.StatusOK, map[string]any{"teams": []map[string]any{
			{"id": "team-1", "name": "Acme", "role": "member"},
			{"id": "team-2", "name": "Beta", "role": "owner"},
		}})
	case path == "/deca/v1/teams" && r.Method == http.MethodPost:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		write(http.StatusCreated, map[string]any{"team": map[string]any{
			"id": "team-new", "name": body["name"], "role": "owner",
		}})
	case path == "/deca/v1/teams/team-1/projects" && r.Method == http.MethodGet:
		write(http.StatusOK, map[string]any{"projects": []map[string]any{
			{"project_key": "github.com/acme/app"},
		}})
	case path == "/deca/v1/teams/forbidden/projects" && r.Method == http.MethodGet:
		forbidden()
	case path == "/deca/v1/teams/team-1/members" && r.Method == http.MethodGet:
		write(http.StatusOK, map[string]any{"members": []map[string]any{
			{"id": "m-1", "team_id": "team-1", "email": "owner@acme.test", "role": "owner"},
			{"id": "m-2", "team_id": "team-1", "email": "member@acme.test", "role": "member"},
		}})
	case path == "/deca/v1/teams/forbidden/members" && r.Method == http.MethodGet:
		forbidden()
	case path == "/deca/v1/teams/team-1/threads" && r.Method == http.MethodGet:
		write(http.StatusOK, map[string]any{"threads": []map[string]any{
			{"id": "thread-team-1", "project_key": "github.com/acme/app", "title": "Shared fix", "state": "open", "visibility": "public"},
		}})
	case path == "/deca/v1/teams/forbidden/threads" && r.Method == http.MethodGet:
		forbidden()
	case path == "/deca/v1/teams/team-1/invites" && r.Method == http.MethodPost:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.lastInviteEmail, _ = body["email"].(string)
		f.lastInviteTeamID, _ = body["team_id"].(string)
		write(http.StatusCreated, map[string]any{
			"invite": map[string]any{
				"id": "inv-1", "team_id": "team-1", "email": body["email"], "role": body["role"],
			},
			"token":       "tok-abc",
			"accept_path": "/teams/invite/accept?token=tok-abc",
		})
	case path == "/deca/v1/teams/forbidden/invites" && r.Method == http.MethodPost:
		forbidden()
	case path == "/deca/v1/teams/invites/tok-abc/accept" && r.Method == http.MethodPost:
		write(http.StatusOK, map[string]any{
			"member": map[string]any{"team_id": "team-1", "email": "member@acme.test", "role": "member"},
			"joined": true,
		})
	case path == "/deca/v1/teams/invites/bad-token/accept" && r.Method == http.MethodPost:
		forbidden()
	case path == "/deca/v1/teams/invites/other-email/accept" && r.Method == http.MethodPost:
		write(http.StatusForbidden, map[string]any{"error": "invite is for a different email"})
	case path == "/deca/v1/teams/invites/unverified/accept" && r.Method == http.MethodPost:
		write(http.StatusForbidden, map[string]any{"error": "email must be verified to accept a team invite"})
	case path == "/deca/v1/threads/thread-team-1" && r.Method == http.MethodGet:
		write(http.StatusOK, map[string]any{
			"thread":        map[string]any{"id": "thread-team-1", "title": "Shared fix"},
			"runs":          []any{},
			"events":        []any{},
			"last_sequence": 0,
			"role":          "viewer",
			"permissions":   []string{"read"},
			"team_name":     "Acme",
		})
	case path == "/deca/v1/threads/thread-member" && r.Method == http.MethodGet:
		write(http.StatusOK, map[string]any{
			"thread": map[string]any{
				"id": "thread-member", "title": "Team work",
				"role": "member", "permissions": []string{"read", "prompt", "answer", "cancel"},
			},
			"runs":   []any{},
			"events": []any{},
		})
	case path == "/deca/v1/threads/forbidden" && r.Method == http.MethodGet:
		forbidden()
	case path == "/deca/v1/threads/private-other" && r.Method == http.MethodGet:
		write(http.StatusNotFound, map[string]any{"error": "thread not found"})
	case path == "/deca/v1/threads" && r.Method == http.MethodGet:
		write(http.StatusOK, map[string]any{"threads": []map[string]any{
			{"id": "own-thread", "title": "My turn", "source": "cloud", "state": "active"},
			{"id": "thread-private-shared", "project_key": "github.com/acme/app", "title": "Private notes", "state": "open", "visibility": "private"},
			{"id": "thread-elsewhere", "project_key": "github.com/other/repo", "title": "Other project", "state": "open", "visibility": "private"},
		}})
	case path == "/deca/v1/runs" && r.Method == http.MethodGet:
		write(http.StatusOK, map[string]any{"runs": []map[string]any{
			{"id": "own-run", "thread_id": "own-thread", "state": "running", "started_at": "2026-12-19T00:00:00Z"},
		}})
	default:
		write(http.StatusNotFound, map[string]any{"error": "not found"})
	}
}

func newTeamClient(t *testing.T) *Client {
	client, _ := newTeamClientWithFake(t)
	return client
}

func newTeamClientWithFake(t *testing.T) (*Client, *fakeTeamAPI) {
	t.Helper()
	fake := &fakeTeamAPI{t: t}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return NewClient(server.URL, "sid-test", ""), fake
}

func TestTeamRoutes(t *testing.T) {
	t.Parallel()
	client, fake := newTeamClientWithFake(t)
	ctx := context.Background()

	teams, err := client.Teams(ctx)
	require.NoError(t, err)
	require.Len(t, teams, 2)
	require.Equal(t, "Acme", teams[0].Name)

	team, err := client.CreateTeam(ctx, "Gamma")
	require.NoError(t, err)
	require.Equal(t, "team-new", team.ID)
	require.Equal(t, "Gamma", team.Name)

	projects, err := client.TeamProjects(ctx, "team-1")
	require.NoError(t, err)
	require.Len(t, projects, 1)
	require.Equal(t, "github.com/acme/app", projects[0].ProjectKey)

	members, err := client.TeamMembers(ctx, "team-1")
	require.NoError(t, err)
	require.Len(t, members, 2)
	require.Equal(t, "owner@acme.test", members[0].Email)
	require.Equal(t, "owner", members[0].Role)

	threadList, err := client.TeamThreads(ctx, "team-1")
	require.NoError(t, err)
	require.Len(t, threadList, 2)
	byID := map[string]Thread{}
	for _, item := range threadList {
		byID[item.ID] = item
	}
	require.Equal(t, "team-public", byID["thread-team-1"].VisibilityLabel())
	require.Equal(t, "private", byID["thread-private-shared"].VisibilityLabel())
	_, otherProject := byID["thread-elsewhere"]
	require.False(t, otherProject)

	invite, err := client.CreateTeamInvite(ctx, "team-1", "member@acme.test", "member")
	require.NoError(t, err)
	require.Equal(t, "tok-abc", invite.Token)
	require.Equal(t, "member", invite.Role)
	require.Equal(t, "member@acme.test", invite.Email)
	require.Equal(t, "member@acme.test", fake.lastInviteEmail)
	require.True(t, strings.HasSuffix(invite.URL, "/teams/invite/accept?token=tok-abc"))
	require.Contains(t, invite.Link(client.BaseURL()), "/teams/invite/accept")

	accepted, err := client.AcceptTeamInvite(ctx, invite.URL)
	require.NoError(t, err)
	require.Equal(t, "team-1", accepted.Team.ID)
	require.Equal(t, "member", accepted.Role)

	accepted, err = client.AcceptTeamInvite(ctx, "tok-abc")
	require.NoError(t, err)
	require.Equal(t, "team-1", accepted.Team.ID)
	require.Equal(t, "member", accepted.Role)

	_, err = client.AcceptTeamInvite(ctx, "other-email")
	require.Error(t, err)
	require.Contains(t, err.Error(), "different email")
	_, err = client.AcceptTeamInvite(ctx, "unverified")
	require.Error(t, err)
	require.Contains(t, err.Error(), "Verify your email")
}

func TestTeamThreadReadCarriesRoleAndPermissions(t *testing.T) {
	t.Parallel()
	client := newTeamClient(t)
	ctx := context.Background()

	viewer, err := client.GetThread(ctx, "thread-team-1", 0)
	require.NoError(t, err)
	access := viewer.Access()
	require.Equal(t, "viewer", access.Role)
	require.False(t, access.CanPrompt())
	require.False(t, access.CanAnswer())
	require.True(t, access.ReadOnly())
	require.Equal(t, ReadOnlyTeamThreadMessage, access.RefusalMessage())
	require.Equal(t, "Acme", viewer.TeamLabel())

	member, err := client.GetThread(ctx, "thread-member", 0)
	require.NoError(t, err)
	require.Equal(t, "member", member.Access().Role)
	require.True(t, member.Access().CanPrompt())
	require.True(t, member.Access().CanAnswer())
	require.True(t, member.Access().CanCancel())
}

func TestTeamForbiddenIsPlain(t *testing.T) {
	t.Parallel()
	client := newTeamClient(t)
	ctx := context.Background()

	cases := []struct {
		name string
		call func() error
		want string
	}{
		{
			name: "thread read",
			call: func() error {
				_, err := client.GetThread(ctx, "forbidden", 0)
				return err
			},
			want: "You do not have access to this team thread.",
		},
		{
			name: "projects",
			call: func() error {
				_, err := client.TeamProjects(ctx, "forbidden")
				return err
			},
			want: "You cannot see this team's projects.",
		},
		{
			name: "threads",
			call: func() error {
				_, err := client.TeamThreads(ctx, "forbidden")
				return err
			},
			want: "You cannot see this team's threads.",
		},
		{
			name: "members",
			call: func() error {
				_, err := client.TeamMembers(ctx, "forbidden")
				return err
			},
			want: "You cannot see this team's members.",
		},
		{
			name: "private thread",
			call: func() error {
				_, err := client.GetThread(ctx, "private-other", 0)
				return err
			},
			want: "This thread is not shared with your account. It may be private.",
		},
		{
			name: "invite",
			call: func() error {
				_, err := client.CreateTeamInvite(ctx, "forbidden", "member@acme.test", "member")
				return err
			},
			want: "Only a team owner or admin can make an invite link.",
		},
		{
			name: "accept",
			call: func() error {
				_, err := client.AcceptTeamInvite(ctx, "bad-token")
				return err
			},
			want: "You cannot join with this invite link.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			require.Error(t, err)
			var forbiddenErr *ForbiddenError
			require.True(t, errors.As(err, &forbiddenErr))
			require.Equal(t, tc.want, err.Error())
			require.NotContains(t, err.Error(), "HTTP")
			require.NotContains(t, err.Error(), "{")
		})
	}
}

func TestTeamAccessRoles(t *testing.T) {
	t.Parallel()

	for _, role := range []string{"owner", "admin", "member", ""} {
		access := Access{Role: role}
		require.True(t, access.CanPrompt(), "role %q can prompt", role)
		require.True(t, access.CanAnswer(), "role %q can answer", role)
		require.False(t, access.ReadOnly())
	}
	viewer := Access{Role: "viewer"}
	require.False(t, viewer.CanPrompt())
	require.False(t, viewer.CanAnswer())
	require.True(t, viewer.ReadOnly())
	require.Equal(t, "You can only read this team thread.", viewer.RefusalMessage())

	// Permissions from the server win over the role when present.
	readOnly := Access{Role: "member", Permissions: PermissionList{"read"}}
	require.False(t, readOnly.CanPrompt())
	require.True(t, readOnly.ReadOnly())

	listed := Access{Permissions: PermissionList{"read", "prompt", "answer", "cancel"}}
	require.True(t, listed.CanPrompt())
	require.True(t, listed.CanCancel())

	var flags PermissionList
	require.NoError(t, json.Unmarshal([]byte(`{"read":true,"prompt":false}`), &flags))
	require.Contains(t, []string(flags), "read")
	require.NotContains(t, []string(flags), "prompt")

	// The real backend sends a map with can_<action> keys. A member's
	// can_prompt must allow prompting, and a viewer's false values must not.
	var memberFlags PermissionList
	require.NoError(t, json.Unmarshal([]byte(`{"can_view":true,"can_prompt":true,"can_answer":true,"can_cancel":true}`), &memberFlags))
	member := Access{Role: RoleMember, Permissions: memberFlags}
	require.True(t, member.CanPrompt())
	require.True(t, member.CanAnswer())
	require.True(t, member.CanCancel())

	var viewerFlags PermissionList
	require.NoError(t, json.Unmarshal([]byte(`{"can_view":true,"can_prompt":false,"can_answer":false,"can_cancel":false}`), &viewerFlags))
	readOnlyViewer := Access{Role: RoleViewer, Permissions: viewerFlags}
	require.False(t, readOnlyViewer.CanPrompt())
	require.False(t, readOnlyViewer.CanAnswer())
	require.True(t, readOnlyViewer.ReadOnly())
}

func TestInviteTokenFromLink(t *testing.T) {
	t.Parallel()
	require.Equal(t, "tok-abc", inviteToken("https://api.genlabs.dev/teams/invite/accept?token=tok-abc"))
	require.Equal(t, "tok-abc", inviteToken("https://api.genlabs.dev/deca/v1/teams/invites/tok-abc/accept"))
	require.Equal(t, "tok-abc", inviteToken("tok-abc"))
}

func TestCloudWorkIncludesTeamSessions(t *testing.T) {
	t.Parallel()
	client := newTeamClient(t)
	recorder := NewRecorder(t.TempDir(), "", "box")
	recorder.UseClient(client, "github.com/genlabsai/star")

	work, err := recorder.CloudWork(context.Background())
	require.NoError(t, err)
	require.Len(t, work, 3)

	byThread := map[string]Work{}
	for _, item := range work {
		byThread[item.ThreadID] = item
	}
	own, ok := byThread["own-thread"]
	require.True(t, ok)
	require.Empty(t, own.TeamName)
	require.Equal(t, RunRunning, own.State)

	teamItem, ok := byThread["thread-team-1"]
	require.True(t, ok)
	require.Equal(t, "Acme", teamItem.TeamName)
	require.Equal(t, "Shared fix", teamItem.Title)
	require.Equal(t, "public", teamItem.Visibility)
	require.Equal(t, "open", teamItem.StateLabel())

	privateItem, ok := byThread["thread-private-shared"]
	require.True(t, ok)
	require.Equal(t, "private", privateItem.Visibility)
}
