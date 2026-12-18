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
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/watchtower"
	"github.com/charmbracelet/crush/internal/workspace"
	uv "github.com/charmbracelet/ultraviolet"
)

// watchtowerShotWorkspace accepts answers so the answered screenshot shows
// the real submit path completing.
type watchtowerShotWorkspace struct {
	workspace.Workspace
}

func (watchtowerShotWorkspace) QuestionAnswer(string, []question.Answer) bool { return true }

// watchtowerProofSnapshot has the three key states together, plus a local
// waiting card that can be answered here and a cloud waiting card that
// cannot.
func watchtowerProofSnapshot() watchtower.Snapshot {
	now := time.Now()
	return watchtower.Snapshot{
		SignedIn: true,
		Machine:  "2a9e7br45r",
		At:       now,
		Sessions: []watchtower.Session{
			{
				ID: "sess-wait", ThreadID: "thread-wait", LocalSessionID: "sess-wait",
				Title: "Approve release upload", Prompt: "Build the release bundle and ask before uploading it.",
				Project: "github.com/genlabsai/star", Source: "local", Machine: "2a9e7br45r", Model: "deca-2.6-mini",
				State: watchtower.StateWaiting, RunID: "run-wait", StartedAt: now.Add(-time.Minute - 20*time.Second), LastActivity: now.Add(-20 * time.Second),
				Question: &question.Request{
					ID:        "batch-demo",
					SessionID: "sess-wait",
					Questions: []question.Question{{
						ID:          "q1",
						Type:        question.TypeYesNo,
						Text:        "Approve the release upload?",
						Description: "The bundle is built and checked. Uploading publishes it to the release channel.",
					}},
				},
				Recent: []watchtower.Event{
					{At: now.Add(-20 * time.Second), Role: "assistant", Text: "The bundle is built. I need a human to approve the upload."},
				},
			},
			{
				ID: "sess-local", ThreadID: "thread-local", LocalSessionID: "sess-local",
				Title: "Fix checkout retry", Prompt: "Our checkout retries are double-charging customers. Trace where the retry is scheduled.",
				Project: "github.com/genlabsai/star", Source: "local", Machine: "2a9e7br45r", Model: "deca-2.6-mini",
				State: watchtower.StateRunning, RunID: "run-local", StartedAt: now.Add(-2*time.Minute - 14*time.Second), LastActivity: now,
				Recent: []watchtower.Event{
					{At: now.Add(-time.Second), Role: "assistant", Text: "Reading payment/service.go"},
				},
			},
			{
				ID: "sess-cloud", ThreadID: "thread-cloud",
				Title: "Cloud release check", Prompt: "Build the release bundle on a cloud machine and report the checksums.",
				Project: "github.com/genlabsai/deploy", Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-mini",
				State: watchtower.StateWaiting, RunID: "run-cloud", StartedAt: now.Add(-40 * time.Second), LastActivity: now.Add(-40 * time.Second),
				Recent: []watchtower.Event{
					{At: now.Add(-40 * time.Second), Role: "assistant", Text: "The bundle is built. I need a human to approve the upload."},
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
		},
	}
}

func watchtowerDetailSnapshot() watchtower.Snapshot {
	now := time.Now()
	return watchtower.Snapshot{
		SignedIn: true,
		Machine:  "2a9e7br45r",
		At:       now,
		Sessions: []watchtower.Session{{
			ID: "sess-detail", ThreadID: "thread-detail",
			Title: "Cloud release check", Prompt: "Build the release bundle on a cloud machine and report the checksums.",
			Project: "github.com/genlabsai/deploy", Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-mini",
			State: watchtower.StateDone, RunID: "run-detail", StartedAt: now.Add(-20 * time.Minute), EndedAt: now.Add(-12 * time.Minute), LastActivity: now.Add(-12 * time.Minute),
			Recent: []watchtower.Event{
				{At: now.Add(-12 * time.Minute), Role: "assistant", Text: "Bundle built and checksums published."},
				{At: now.Add(-13 * time.Minute), Role: "user", Text: "Build the release bundle."},
			},
		}},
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

func openWatchtowerShot(snap watchtower.Snapshot, act func(u *UI, w *dialog.Watchtower)) TUIShotSetup {
	return func(u *UI) {
		w := dialog.NewWatchtower(u.com)
		w.SetSnapshot(snap)
		u.dialog.OpenDialog(w)
		if act != nil {
			act(u, w)
		}
	}
}

func watchtowerDrawAt(w *dialog.Watchtower, u *UI) {
	scr := uv.NewScreenBuffer(u.width, u.height)
	w.Draw(scr, image.Rect(0, 0, u.width, u.height))
}

func TestWatchtowerScreenshots(t *testing.T) {
	dir := TUIShotDir(t)
	empty := watchtower.Snapshot{SignedIn: true, Machine: "2a9e7br45r", At: time.Now()}

	expand := func(u *UI, w *dialog.Watchtower) {
		watchtowerDrawAt(w, u)
		w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	answerShot := openWatchtowerShot(watchtowerProofSnapshot(), func(u *UI, w *dialog.Watchtower) {
		u.com.Workspace = watchtowerShotWorkspace{u.com.Workspace}
		watchtowerDrawAt(w, u)
		w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
		w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyLeft})
		w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	})
	panShot := openWatchtowerShot(watchtowerManySnapshot(), func(u *UI, w *dialog.Watchtower) {
		watchtowerDrawAt(w, u)
		for i := 0; i < 12; i++ {
			w.HandleMsg(tea.KeyPressMsg{Code: 'L', Text: "L"})
			w.HandleMsg(tea.KeyPressMsg{Code: 'J', Text: "J"})
		}
	})
	detailShot := openWatchtowerShot(watchtowerDetailSnapshot(), func(u *UI, w *dialog.Watchtower) {
		watchtowerDrawAt(w, u)
		w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	})

	shots := []TUIShot{
		{Name: "watchtower-canvas-140", Width: 140, Height: 45, Setup: openWatchtowerShot(watchtowerProofSnapshot(), nil)},
		{Name: "watchtower-canvas-100", Width: 100, Height: 30, Setup: openWatchtowerShot(watchtowerProofSnapshot(), nil)},
		{Name: "watchtower-expanded-140", Width: 140, Height: 45, Setup: openWatchtowerShot(watchtowerProofSnapshot(), expand)},
		{Name: "watchtower-expanded-100", Width: 100, Height: 30, Setup: openWatchtowerShot(watchtowerProofSnapshot(), expand)},
		{Name: "watchtower-answered-140", Width: 140, Height: 45, Setup: answerShot},
		{Name: "watchtower-answered-100", Width: 100, Height: 30, Setup: answerShot},
		{Name: "watchtower-many-140", Width: 140, Height: 45, Setup: panShot},
		{Name: "watchtower-many-100", Width: 100, Height: 30, Setup: panShot},
		{Name: "watchtower-detail-140", Width: 140, Height: 45, Setup: detailShot},
		{Name: "watchtower-empty-140", Width: 140, Height: 45, Setup: openWatchtowerShot(empty, nil)},
		{Name: "watchtower-empty-100", Width: 100, Height: 30, Setup: openWatchtowerShot(empty, nil)},
		{Name: "watchtower-empty-80", Width: 80, Height: 24, Setup: openWatchtowerShot(empty, nil)},
	}
	CaptureTUIShots(t, dir, shots)
}
