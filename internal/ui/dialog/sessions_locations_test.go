package dialog

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/stretchr/testify/require"
)

func TestSessionEntriesShowWhereEachThreadLives(t *testing.T) {
	t.Parallel()

	d := newSessionMouseDialog(t, nil, "")
	d.LoadEntries([]SessionEntry{
		{Session: session.Session{ID: "l1", Title: "Local notes"}, Location: "this device"},
		{
			Session:       session.Session{ID: "thread:c1", Title: "Cloud answer"},
			Location:      "cloud",
			AccountThread: &AccountThreadRef{ThreadID: "c1"},
		},
		{
			Session:       session.Session{ID: "thread:l2", Title: "Local elsewhere"},
			Location:      "local, read-only",
			AccountThread: &AccountThreadRef{ThreadID: "l2"},
		},
		{
			Session:       session.Session{ID: "thread:t1", Title: "Shared fixes"},
			Location:      "team Alpha",
			TeamThread:    true,
			AccountThread: &AccountThreadRef{ThreadID: "t1", Team: "Alpha"},
		},
	}, "l1")

	screen := strings.Join(drawFits(t, d, 100, 30), "\n")
	require.Contains(t, screen, "[this device] Local notes")
	require.Contains(t, screen, "[cloud] Cloud answer")
	require.Contains(t, screen, "[local, read-only] Local elsewhere")
	require.NotContains(t, screen, "Shared fixes", "team threads stay hidden by default")

	d.HandleMsg(ctrlT)
	screen = strings.Join(drawFits(t, d, 100, 30), "\n")
	require.Contains(t, screen, "[team Alpha] Shared fixes", "the team filter shows team threads")

	d.HandleMsg(ctrlT)
	screen = strings.Join(drawFits(t, d, 100, 30), "\n")
	require.NotContains(t, screen, "Shared fixes", "the team filter hides them again")
}

func TestSelectingAccountRowCarriesItsThread(t *testing.T) {
	t.Parallel()

	d := newSessionMouseDialog(t, nil, "")
	d.LoadEntries([]SessionEntry{
		{
			Session:       session.Session{ID: "thread:t1", Title: "Shared fixes"},
			Location:      "team Alpha",
			AccountThread: &AccountThreadRef{ThreadID: "t1", Team: "Alpha"},
		},
	}, "")
	action := d.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	selected, ok := action.(ActionSelectSession)
	require.True(t, ok)
	require.NotNil(t, selected.AccountThread)
	require.Equal(t, "t1", selected.AccountThread.ThreadID)
	require.Equal(t, "Alpha", selected.AccountThread.Team)
}

func TestAccountRowCannotBeRenamedOrDeletedLocally(t *testing.T) {
	t.Parallel()

	d := newSessionMouseDialog(t, nil, "")
	d.LoadEntries([]SessionEntry{
		{
			Session:       session.Session{ID: "thread:c1", Title: "Cloud answer"},
			Location:      "cloud",
			AccountThread: &AccountThreadRef{ThreadID: "c1"},
		},
	}, "")
	d.HandleMsg(ctrlR)
	require.Equal(t, sessionsModeNormal, d.sessionsMode, "a cloud thread has no local title to rename")
	d.HandleMsg(ctrlX)
	require.Equal(t, sessionsModeNormal, d.sessionsMode, "a cloud thread is not deleted from this device")
}
