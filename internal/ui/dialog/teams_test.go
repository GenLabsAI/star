package dialog

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/stretchr/testify/require"
)

// TestTeamThreadsOpensInNormalChat checks picking a team thread returns
// the action that opens it in the normal chat view, with its team name.
func TestTeamThreadsOpensInNormalChat(t *testing.T) {
	t.Parallel()
	d := NewTeamThreads(newPickerTestCommon(), []TeamThreadItem{{
		Thread: threads.Thread{ID: "thread-1", Title: "Shared fix", Visibility: "public"},
		Team:   "Acme",
	}})
	action := d.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	open, ok := action.(ActionOpenCloudWork)
	require.True(t, ok)
	require.Equal(t, "thread-1", open.ThreadID)
	require.Equal(t, "Shared fix", open.Title)
	require.Equal(t, "Acme", open.Team)
}

// TestTeamThreadsDrawShowsTeamName checks each thread row shows its team
// name and the dialog offers no invite action.
func TestTeamThreadsDrawShowsTeamName(t *testing.T) {
	t.Parallel()
	d := NewTeamThreads(newPickerTestCommon(), []TeamThreadItem{{
		Thread: threads.Thread{ID: "thread-1", Title: "Shared fix", Visibility: "public"},
		Team:   "Acme",
	}})
	text := strings.Join(drawFits(t, d, 100, 20), "\n")
	require.Contains(t, text, "Shared fix")
	require.Contains(t, text, "Acme")
	require.NotContains(t, strings.ToLower(text), "invite")
}

// TestNoTeamManagementCommands checks the terminal command list has no
// create team, invite, accept invite or member command.
func TestNoTeamManagementCommands(t *testing.T) {
	t.Parallel()
	c := newPickerTestCommands(t)
	management := regexp.MustCompile(`\b(invite|invites|accept|accepts|member|members)\b`)
	for _, item := range c.defaultCommands() {
		label := strings.ToLower(item.title + " " + item.description + " " + item.id)
		require.False(t, management.MatchString(label), item.id)
		require.NotContains(t, label, "create team")
		require.NotContains(t, label, "make a team")
	}
}
