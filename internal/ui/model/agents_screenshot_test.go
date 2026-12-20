package model

// Visual state for the named agents picker. Run with:
//
//	go test ./internal/ui/model -run TestNamedAgentsScreenshots -count=1 -v
//	python3 artifacts/render_tui.py --pattern 'tui-named-agents*.json' artifacts/

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/ui/dialog"
)

func setupNamedAgentsPicker(u *UI) {
	ws := u.com.Workspace.(*testWorkspace)
	ws.cfg.Options.TUI = &config.TUIOptions{}
	ws.cfg.Agents = map[string]config.Agent{
		"reviewer": {
			ID:          "reviewer",
			Name:        "reviewer",
			Description: "Reviews a change for bugs, regressions and missing tests.",
			Named:       true,
		},
		"migrator": {
			ID:          "migrator",
			Name:        "migrator",
			Description: "Plans and runs database migrations.",
			Named:       true,
		},
	}
	commands, err := dialog.NewCommands(u.com, "sess-1", true, false, false, false, nil, nil)
	if err != nil {
		panic(err)
	}
	u.dialog.OpenDialog(commands)
	// The first draw rebuilds the command list; do it before switching tabs
	// so the capture shows the Agents list.
	_ = u.View()
	commands.HandleMsg(tea.KeyPressMsg{Code: tea.KeyTab})
}

func TestNamedAgentsScreenshots(t *testing.T) {
	dir := TUIShotDir(t)
	shots := []TUIShot{
		{Name: "named-agents-picker-140", Width: 140, Height: 45, Setup: setupNamedAgentsPicker},
		{Name: "named-agents-picker-100", Width: 100, Height: 30, Setup: setupNamedAgentsPicker},
	}
	CaptureTUIShots(t, dir, shots)
}
