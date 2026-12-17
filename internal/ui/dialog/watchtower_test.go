package dialog

import (
	"image"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/watchtower"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func newWatchtowerForTest() *Watchtower {
	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s}
	return newWatchtower(com, watchtower.New(nil, nil, "here", "", ""))
}

func drawWatchtower(w *Watchtower, width, height int) string {
	scr := uv.NewScreenBuffer(width, height)
	w.Draw(scr, image.Rect(0, 0, width, height))
	return ansi.Strip(scr.Render())
}

func watchtowerTestSnapshot() watchtower.Snapshot {
	now := time.Now()
	return watchtower.Snapshot{
		SignedIn: true,
		Machine:  "here",
		At:       now,
		Sessions: []watchtower.Session{
			{
				ID: "local-run", LocalSessionID: "local-run", Title: "Running local agent",
				Project: "github.com/genlabsai/star", Source: "local", Machine: "here", Model: "deca-2.6-mini",
				State: watchtower.StateRunning, RunID: "run-1", StartedAt: now.Add(-time.Minute),
				Recent: []watchtower.Event{{At: now, Role: "assistant", Text: "Reading files"}},
			},
			{
				ID: "local-done", LocalSessionID: "local-done", Title: "Finished local agent",
				Source: "local", Machine: "here", State: watchtower.StateDone, RunID: "run-2",
				StartedAt: now.Add(-time.Hour), EndedAt: now.Add(-time.Minute), LastActivity: now.Add(-time.Minute),
				Recent: []watchtower.Event{{At: now.Add(-time.Minute), Role: "assistant", Text: "All tests pass."}},
			},
			{
				ID: "cloud-done", ThreadID: "thread-cloud", Title: "Finished cloud agent",
				Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-mini",
				State: watchtower.StateDone, RunID: "run-3",
				StartedAt: now.Add(-time.Hour), EndedAt: now.Add(-5 * time.Minute), LastActivity: now.Add(-5 * time.Minute),
				Recent: []watchtower.Event{
					{At: now.Add(-6 * time.Minute), Role: "user", Text: "Build the bundle."},
					{At: now.Add(-5 * time.Minute), Role: "assistant", Text: "Bundle built."},
				},
			},
			{
				ID: "cloud-wait", ThreadID: "thread-wait", Title: "Waiting cloud agent",
				Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-mini",
				State: watchtower.StateWaiting, RunID: "run-4", StartedAt: now.Add(-2 * time.Minute),
				Recent: []watchtower.Event{{At: now.Add(-time.Minute), Role: "assistant", Text: "Need approval."}},
			},
			{
				ID: "cloud-fail", ThreadID: "thread-fail", Title: "Failed cloud agent",
				Source: "cloud", Machine: "deca cloud", State: watchtower.StateFailed, RunID: "run-5",
				StartedAt: now.Add(-time.Hour), EndedAt: now.Add(-10 * time.Minute), LastActivity: now.Add(-10 * time.Minute),
				Recent: []watchtower.Event{{At: now.Add(-10 * time.Minute), Role: "assistant", Text: "Permission denied."}},
			},
		},
	}
}

func TestWatchtowerScreenIsFullAndOrganised(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	view := drawWatchtower(w, 140, 45)
	require.Contains(t, view, "Watchtower")
	require.Contains(t, view, "live")
	require.Contains(t, view, "RUNNING")
	require.Contains(t, view, "WAITING ON YOU")
	require.Contains(t, view, "DONE")
	require.Contains(t, view, "FAILED")
	require.Contains(t, view, "Running local agent")
	require.Contains(t, view, "this machine")
	require.Contains(t, view, "cloud")
	require.Contains(t, view, "deca-2.6-mini")
	require.Contains(t, view, "Reading files")
	require.Contains(t, view, "All tests pass.")
}

func TestWatchtowerNavigationOpensLocalAndMarksSeen(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	drawWatchtower(w, 80, 24)

	// At 80 columns the grid has two columns; right moves to index 1.
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyRight})
	action := w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	selectAction, ok := action.(ActionSelectSession)
	require.True(t, ok, "enter on a local agent opens its session")
	require.Equal(t, "local-done", selectAction.Session.ID)
	require.Len(t, w.Sessions(), 4, "a finished card leaves the screen once opened")

	// A running agent stays on the screen after it is opened.
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyLeft})
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyUp})
	action = w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	selectAction, ok = action.(ActionSelectSession)
	require.True(t, ok)
	require.Equal(t, "local-run", selectAction.Session.ID)
	require.Len(t, w.Sessions(), 4)
}

func TestWatchtowerOpensReadOnlyForRemoteAndMarksSeen(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	drawWatchtower(w, 80, 24)

	// Grid is two columns: right, down, left lands on the cloud card.
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyRight})
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyDown})
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyLeft})
	action := w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Nil(t, action, "a remote agent opens the read-only view in place")
	require.Len(t, w.Sessions(), 4, "opening a finished agent marks it seen")

	detail := drawWatchtower(w, 100, 30)
	require.Contains(t, detail, "Finished cloud agent")
	require.Contains(t, detail, "read-only")
	require.Contains(t, detail, "Bundle built.")

	// Esc goes back to the grid, where the opened finished card is gone.
	require.Nil(t, w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEscape}))
	grid := drawWatchtower(w, 100, 30)
	require.NotContains(t, grid, "Finished cloud agent")
	require.Contains(t, grid, "Waiting cloud agent")
	require.Contains(t, grid, "Running local agent")
}

func TestWatchtowerEmptyStateAndLiveTick(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtower.Snapshot{SignedIn: true, Machine: "here", At: time.Now()})
	view := drawWatchtower(w, 80, 24)
	require.Contains(t, view, "Nothing is running right now.")

	before := w.tickFrame
	action := w.HandleMsg(watchtowerTickMsg{})
	require.IsType(t, ActionCmd{}, action, "the animation tick keeps the screen live")
	require.Greater(t, w.tickFrame, before)
}
