package model

// Visual states for the Watchtower screen. Run with:
//
//	go test ./internal/ui/model -run TestWatchtowerScreenshots -count=1 -v
//	python3 artifacts/render_tui.py --pattern 'tui-watchtower*.json' artifacts/
//
// The frames use the production dialog over the production UI; the data is
// the shape the account returns, so the layout is what a user sees.

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/watchtower"
)

func watchtowerDemoSnapshot() watchtower.Snapshot {
	now := time.Now()
	return watchtower.Snapshot{
		SignedIn: true,
		Machine:  "2a9e7br45r",
		At:       now,
		Sessions: []watchtower.Session{
			{
				ID: "sess-local", ThreadID: "thread-local", LocalSessionID: "sess-local",
				Title: "Fix checkout retry", Prompt: "Our checkout retries are double-charging customers. Trace where the retry is scheduled.",
				Source: "local", Machine: "2a9e7br45r", Model: "deca-2.6-mini",
				State: watchtower.StateRunning, LastActivity: now,
				Helpers: []watchtower.Helper{
					{ID: "h1", Name: "auth-review", State: watchtower.StateRunning, LastAt: now},
					{ID: "h2", Name: "retry-tests", State: watchtower.StateWaiting, LastAt: now},
					{ID: "h3", Name: "docs-check", State: watchtower.StateDone, LastAt: now},
				},
				Recent: []watchtower.Event{
					{At: now.Add(-time.Second), Role: "assistant", Text: "I found the retry scheduled before the charge settles."},
					{At: now.Add(-2 * time.Second), Role: "assistant", Text: "Reading payment/service.go"},
				},
			},
			{
				ID: "sess-cloud", ThreadID: "thread-cloud",
				Title: "Cloud release check", Prompt: "Build the release bundle on a cloud machine and report the checksums.",
				Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-mini",
				State: watchtower.StateWaiting, LastActivity: now.Add(-40 * time.Second),
				Helpers: []watchtower.Helper{
					{ID: "h4", Name: "bundle-build", State: watchtower.StateWaiting, LastAt: now.Add(-40 * time.Second)},
				},
				Recent: []watchtower.Event{
					{At: now.Add(-40 * time.Second), Kind: "helper", Text: "bundle-build waiting"},
					{At: now.Add(-45 * time.Second), Role: "assistant", Text: "The bundle is built. I need a human to approve the upload."},
				},
			},
			{
				ID: "sess-done", ThreadID: "thread-done", LocalSessionID: "sess-done",
				Title: "Login page copy", Prompt: "Fix the login page wording and run the frontend tests.",
				Source: "local", Machine: "2a9e7br45r", Model: "deca-2.6-mini",
				State: watchtower.StateDone, LastActivity: now.Add(-8 * time.Minute),
				Recent: []watchtower.Event{
					{At: now.Add(-8 * time.Minute), Role: "assistant", Text: "Copy updated and all 42 tests pass."},
				},
			},
			{
				ID: "sess-failed", ThreadID: "thread-failed",
				Title: "Migrate staging schema", Prompt: "Apply the staging migration and verify the users table.",
				Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-pro",
				State: watchtower.StateFailed, LastActivity: now.Add(-22 * time.Minute),
				Recent: []watchtower.Event{
					{At: now.Add(-22 * time.Minute), Role: "assistant", Text: "Migration failed: permission denied on the staging database."},
				},
			},
		},
	}
}

func openWatchtowerShot(t *testing.T, detail bool) TUIShotSetup {
	t.Helper()
	return func(u *UI) {
		w := dialog.NewWatchtower(u.com)
		w.SetSnapshot(watchtowerDemoSnapshot())
		u.dialog.OpenDialog(w)
		if detail {
			// Move to the cloud session and open its read-only view.
			w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyDown})
			w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
	}
}

func TestWatchtowerScreenshots(t *testing.T) {
	dir := TUIShotDir(t)
	shots := []TUIShot{
		{Name: "watchtower-140", Width: 140, Height: 45, Setup: openWatchtowerShot(t, false)},
		{Name: "watchtower-100", Width: 100, Height: 30, Setup: openWatchtowerShot(t, false)},
		{Name: "watchtower-detail-140", Width: 140, Height: 45, Setup: openWatchtowerShot(t, true)},
		{Name: "watchtower-empty-140", Width: 140, Height: 45, Setup: func(u *UI) {
			w := dialog.NewWatchtower(u.com)
			w.SetSnapshot(watchtower.Snapshot{SignedIn: true, Machine: "2a9e7br45r", At: time.Now()})
			u.dialog.OpenDialog(w)
		}},
	}
	CaptureTUIShots(t, dir, shots)
}
