package dialog

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/commands"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/stretchr/testify/require"
)

func newPickerTestCommands(t *testing.T) *Commands {
	t.Helper()
	c, err := NewCommands(newPickerTestCommon(), "", false, false, false, false, nil, nil)
	require.NoError(t, err)
	return c
}

// TestCommandsResizeKeepsFilter verifies resizing the terminal does not
// clear what the user typed into the command filter.
func TestCommandsResizeKeepsFilter(t *testing.T) {
	t.Parallel()
	c := newPickerTestCommands(t)
	drawFits(t, c, 100, 30)
	for _, r := range "sess" {
		c.HandleMsg(keyMsg(r))
	}
	filtered := len(c.list.FilteredItems())
	text := strings.Join(drawFits(t, c, 90, 30), "\n")
	require.Equal(t, "sess", c.input.Value())
	require.Contains(t, text, "> sess")
	require.Len(t, c.list.FilteredItems(), filtered)
}

// TestCommandsShowsScrollbar verifies the command list shows a scrollbar
// when it overflows, like the other pickers.
func TestCommandsShowsScrollbar(t *testing.T) {
	t.Parallel()
	c := newPickerTestCommands(t)
	text := strings.Join(drawFits(t, c, 100, 12), "\n")
	require.Contains(t, text, "┃")
}

// namedAgentTestWorkspace is a picker workspace with one named agent.
type namedAgentTestWorkspace struct{ pickerTestWorkspace }

func (namedAgentTestWorkspace) Config() *config.Config {
	return &config.Config{
		Options: &config.Options{TUI: &config.TUIOptions{}},
		Agents: map[string]config.Agent{
			"reviewer": {
				ID:          "reviewer",
				Name:        "reviewer",
				Description: "Reviews changes.",
				Named:       true,
			},
		},
	}
}

// TestCommandsAgentsTabListsNamedAgents verifies named agents appear by name
// in the commands picker and selecting one asks to switch to it.
func TestCommandsAgentsTabListsNamedAgents(t *testing.T) {
	t.Parallel()
	com := &common.Common{Styles: newPickerTestCommon().Styles, Workspace: namedAgentTestWorkspace{}}
	c, err := NewCommands(com, "", false, false, false, false, nil, nil)
	require.NoError(t, err)

	// Tab from System to Agents.
	c.HandleMsg(tea.KeyPressMsg{Code: tea.KeyTab})
	text := strings.Join(drawFits(t, c, 100, 30), "\n")
	require.Contains(t, text, "Agents")
	require.Contains(t, text, "reviewer")
	require.Contains(t, text, "Reviews changes.")

	action := c.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	selectAgent, ok := action.(ActionSelectAgent)
	require.True(t, ok, "expected ActionSelectAgent, got %T", action)
	require.Equal(t, "reviewer", selectAgent.Name)
}

// TestCommandsHelpHidesTabWithoutLists verifies tab is only advertised
// when there are other command lists to switch to, after enter and esc.
func TestCommandsHelpHidesTabWithoutLists(t *testing.T) {
	t.Parallel()
	c := newPickerTestCommands(t)
	text := strings.Join(drawFits(t, c, 100, 30), "\n")
	require.NotContains(t, text, "tab")
	require.Contains(t, text, "esc")

	c, err := NewCommands(newPickerTestCommon(), "", false, false, false, false,
		[]commands.CustomCommand{{ID: "user:hi", Name: "hi"}}, nil)
	require.NoError(t, err)
	help := c.ShortHelp()
	require.Equal(t, "tab", help[len(help)-1].Help().Key)
}
