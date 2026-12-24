package dialog

import (
	"image"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/threads"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// TestTeamsMemberRoleShowsInFull checks that a long email address shortens
// the email, not the member role, at every dialog width.
func TestTeamsMemberRoleShowsInFull(t *testing.T) {
	t.Parallel()
	com := newPickerTestCommon()
	teams := []threads.Team{{ID: "team-1", Name: "Acme", Role: "owner"}}
	members := map[string][]threads.TeamMember{
		"team-1": {
			{Email: "owner@local.test", Role: "owner"},
			{Email: "member@local.test", Role: "member"},
			{Email: "very.long.name@company.example.com", Role: "viewer"},
		},
	}
	for _, width := range []int{120, 80, 60, 44} {
		d := NewTeams(com, teams, nil, members)
		scr := uv.NewScreenBuffer(width, 24)
		d.Draw(scr, image.Rect(0, 0, width, 24))
		screen := scr.String()
		for _, role := range []string{"owner", "member", "viewer"} {
			require.Containsf(t, screen, "· "+role, "role %q is clipped at width %d:\n%s", role, width, screen)
		}
		require.NotContainsf(t, screen, "ow…", "role is truncated at width %d:\n%s", width, screen)
		require.NotContainsf(t, screen, "ber\n", "member row wraps at width %d:\n%s", width, screen)
	}
}

// TestTeamsLongEmailKeepsRole checks the row itself keeps the role whole
// after the email is shortened.
func TestTeamsLongEmailKeepsRole(t *testing.T) {
	t.Parallel()
	com := newPickerTestCommon()
	teams := []threads.Team{{ID: "team-1", Name: "Acme"}}
	members := map[string][]threads.TeamMember{
		"team-1": {{Email: "a.very.long.address@company.example.com", Role: "owner"}},
	}
	d := NewTeams(com, teams, nil, members)
	row := -1
	for i, r := range d.rows {
		if r.role == "owner" {
			row = i
			break
		}
	}
	require.NotEqual(t, -1, row, "member row missing")
	rendered := ansi.Strip(d.row(row, 42))
	require.True(t, strings.HasSuffix(strings.TrimSpace(rendered), " · owner"), "role clipped: %q", rendered)
	require.Contains(t, rendered, "…", "email should be the part that is shortened: %q", rendered)
}
