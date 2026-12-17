package model

// Visual states for the Watchtower screen. Run with:
//
//	go test ./internal/ui/model -run TestWatchtowerScreenshots -count=1 -v
//	python3 artifacts/render_tui.py --pattern 'tui-watchtower*.json' artifacts/
//
// The frames use the production screen over the production UI; the data is
// the shape the account returns, so the layout is what a user sees.

import (
	"fmt"
	"image"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/watchtower"
	uv "github.com/charmbracelet/ultraviolet"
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
				Project: "github.com/genlabsai/star", Source: "local", Machine: "2a9e7br45r", Model: "deca-2.6-mini",
				State: watchtower.StateRunning, RunID: "run-local", StartedAt: now.Add(-2*time.Minute - 14*time.Second), LastActivity: now,
				Helpers: []watchtower.Helper{
					{ID: "h1", Name: "auth-review", State: watchtower.StateRunning, LastAt: now},
					{ID: "h2", Name: "retry-tests", State: watchtower.StateWaiting, LastAt: now},
					{ID: "h3", Name: "docs-check", State: watchtower.StateDone, LastAt: now},
				},
				Recent: []watchtower.Event{
					{At: now.Add(-time.Second), Role: "assistant", Text: "Reading payment/service.go"},
					{At: now.Add(-2 * time.Second), Role: "assistant", Text: "I found the retry scheduled before the charge settles."},
				},
			},
			{
				ID: "sess-cloud", ThreadID: "thread-cloud",
				Title: "Cloud release check", Prompt: "Build the release bundle on a cloud machine and report the checksums.",
				Project: "github.com/genlabsai/deploy", Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-mini",
				State: watchtower.StateWaiting, RunID: "run-cloud", StartedAt: now.Add(-40 * time.Second), LastActivity: now.Add(-40 * time.Second),
				Helpers: []watchtower.Helper{
					{ID: "h4", Name: "bundle-build", State: watchtower.StateWaiting, LastAt: now.Add(-40 * time.Second)},
				},
				Recent: []watchtower.Event{
					{At: now.Add(-40 * time.Second), Role: "assistant", Text: "The bundle is built. I need a human to approve the upload."},
					{At: now.Add(-45 * time.Second), Role: "user", Text: "Build the release bundle and report the checksums."},
				},
			},
			{
				ID: "sess-done", ThreadID: "thread-done", LocalSessionID: "sess-done",
				Title: "Login page copy", Prompt: "Fix the login page wording and run the frontend tests.",
				Project: "github.com/genlabsai/star", Source: "local", Machine: "2a9e7br45r", Model: "deca-2.6-mini",
				State: watchtower.StateDone, RunID: "run-done", StartedAt: now.Add(-12 * time.Minute), EndedAt: now.Add(-8 * time.Minute), LastActivity: now.Add(-8 * time.Minute),
				Recent: []watchtower.Event{
					{At: now.Add(-8 * time.Minute), Role: "assistant", Text: "Copy updated and all 42 tests pass."},
				},
			},
			{
				ID: "sess-failed", ThreadID: "thread-failed",
				Title: "Migrate staging schema", Prompt: "Apply the staging migration and verify the users table.",
				Project: "github.com/genlabsai/star", Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-pro",
				State: watchtower.StateFailed, RunID: "run-failed", StartedAt: now.Add(-30 * time.Minute), EndedAt: now.Add(-22 * time.Minute), LastActivity: now.Add(-22 * time.Minute),
				Recent: []watchtower.Event{
					{At: now.Add(-22 * time.Minute), Role: "assistant", Text: "Migration failed: permission denied on the staging database."},
				},
			},
			{
				ID: "sess-notes", ThreadID: "thread-notes",
				Title: "Draft release notes", Prompt: "Summarise merged pull requests into release notes for v0.9.",
				Project: "github.com/genlabsai/site", Source: "cloud", Machine: "build-02", Model: "deca-2.6-mini",
				State: watchtower.StateRunning, RunID: "run-notes", StartedAt: now.Add(-18 * time.Second), LastActivity: now,
				Recent: []watchtower.Event{
					{At: now.Add(-5 * time.Second), Role: "assistant", Text: "Checking the changelog format in docs/releases."},
				},
			},
			{
				ID: "sess-docs", ThreadID: "thread-docs",
				Title: "Update API docs", Prompt: "Document the new watchtower command and the seen behaviour.",
				Project: "github.com/genlabsai/star", Source: "cloud", Machine: "build-02", Model: "deca-2.6-mini",
				State: watchtower.StateDone, RunID: "run-docs", StartedAt: now.Add(-1 * time.Hour), EndedAt: now.Add(-35 * time.Minute), LastActivity: now.Add(-35 * time.Minute),
				Recent: []watchtower.Event{
					{At: now.Add(-35 * time.Minute), Role: "assistant", Text: "Added the watchtower section to docs/commands.md."},
				},
			},
		},
	}
}

func watchtowerManySnapshot() watchtower.Snapshot {
	now := time.Now()
	snap := watchtower.Snapshot{SignedIn: true, Machine: "2a9e7br45r", At: now}
	states := []watchtower.State{
		watchtower.StateRunning, watchtower.StateWaiting, watchtower.StateDone,
		watchtower.StateFailed, watchtower.StateRunning, watchtower.StateStopped,
	}
	projects := []string{"github.com/genlabsai/star", "github.com/genlabsai/deploy", "github.com/genlabsai/site"}
	results := []string{
		"Reading payment/service.go",
		"The bundle is built. I need a human to approve the upload.",
		"Copy updated and all 42 tests pass.",
		"Migration failed: permission denied on the staging database.",
		"Running the focused recorder tests.",
		"Stopped by the owner.",
	}
	for i := 0; i < 30; i++ {
		state := states[i%len(states)]
		id := fmt.Sprintf("agent-%02d", i+1)
		row := watchtower.Session{
			ID:       id,
			ThreadID: "thread-" + id,
			Title:    fmt.Sprintf("Agent %02d: %s", i+1, []string{"fix retry logic", "check release", "update docs", "migrate schema", "draft notes", "refactor auth"}[i%6]),
			Prompt:   "Work on the assigned task and report the result.",
			Project:  projects[i%len(projects)],
			Source:   "cloud",
			Machine:  "deca cloud",
			Model:    []string{"deca-2.6-mini", "deca-2.5-mini", "deca-2.5-pro"}[i%3],
			State:    state,
			RunID:    fmt.Sprintf("run-%02d", i+1),
			Recent:   []watchtower.Event{{At: now.Add(-time.Duration(i) * time.Minute), Role: "assistant", Text: results[i%len(results)]}},
		}
		if i%4 == 0 {
			row.LocalSessionID = id
			row.Source = "local"
			row.Machine = "2a9e7br45r"
		}
		if row.Active() {
			row.StartedAt = now.Add(-time.Duration(i+1) * 17 * time.Second)
			row.LastActivity = now
		} else {
			row.StartedAt = now.Add(-time.Duration(i+3) * time.Minute)
			row.EndedAt = now.Add(-time.Duration(i+1) * time.Minute)
			row.LastActivity = row.EndedAt
		}
		snap.Sessions = append(snap.Sessions, row)
	}
	return snap
}

func openWatchtowerShot(t *testing.T, snap watchtower.Snapshot, detail bool) TUIShotSetup {
	t.Helper()
	return func(u *UI) {
		w := dialog.NewWatchtower(u.com)
		w.SetSnapshot(snap)
		u.dialog.OpenDialog(w)
		if detail {
			// Lay out once so the grid columns are known, then move to the
			// cloud session and open its read-only transcript.
			scr := uv.NewScreenBuffer(140, 45)
			w.Draw(scr, image.Rect(0, 0, 140, 45))
			w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyRight})
			w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
	}
}

func TestWatchtowerScreenshots(t *testing.T) {
	dir := TUIShotDir(t)
	empty := watchtower.Snapshot{SignedIn: true, Machine: "2a9e7br45r", At: time.Now()}
	shots := []TUIShot{
		{Name: "watchtower-cards-140", Width: 140, Height: 45, Setup: openWatchtowerShot(t, watchtowerDemoSnapshot(), false)},
		{Name: "watchtower-cards-100", Width: 100, Height: 30, Setup: openWatchtowerShot(t, watchtowerDemoSnapshot(), false)},
		{Name: "watchtower-cards-80", Width: 80, Height: 24, Setup: openWatchtowerShot(t, watchtowerDemoSnapshot(), false)},
		{Name: "watchtower-detail-140", Width: 140, Height: 45, Setup: openWatchtowerShot(t, watchtowerDemoSnapshot(), true)},
		{Name: "watchtower-empty-140", Width: 140, Height: 45, Setup: openWatchtowerShot(t, empty, false)},
		{Name: "watchtower-empty-100", Width: 100, Height: 30, Setup: openWatchtowerShot(t, empty, false)},
		{Name: "watchtower-empty-80", Width: 80, Height: 24, Setup: openWatchtowerShot(t, empty, false)},
		{Name: "watchtower-many-140", Width: 140, Height: 45, Setup: openWatchtowerShot(t, watchtowerManySnapshot(), false)},
		{Name: "watchtower-many-80", Width: 80, Height: 24, Setup: openWatchtowerShot(t, watchtowerManySnapshot(), false)},
	}
	CaptureTUIShots(t, dir, shots)
}
