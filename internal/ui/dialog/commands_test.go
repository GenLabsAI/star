package dialog

import (
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/commands"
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

// TestCommandsHideNonBetaEntries checks the launch-cut commands stay
// registered but do not show in the palette, while Terminals and the other
// commands still do.
func TestCommandsHideNonBetaEntries(t *testing.T) {
	t.Parallel()
	c := newPickerTestCommands(t)

	registered := make(map[string]*CommandItem)
	for _, cmd := range c.defaultCommands() {
		registered[cmd.ID()] = cmd
	}
	hidden := []string{"push_cloud_work", "cloud_work", "teams", "teams_open"}
	for _, id := range hidden {
		cmd, ok := registered[id]
		require.True(t, ok, "%s must stay registered", id)
		require.True(t, cmd.Hidden(), "%s must be hidden", id)
	}

	shown := make(map[string]bool)
	for _, item := range c.list.FilteredItems() {
		if cmd, ok := item.(*CommandItem); ok {
			shown[cmd.ID()] = true
		}
	}
	for _, id := range hidden {
		require.False(t, shown[id], "%s must not show in the palette", id)
	}
	for _, id := range []string{"terminals", "cloud", "watchtower"} {
		require.True(t, shown[id], "%s must still show in the palette", id)
	}
}

// TestCommandsTeamManagementFiltersShowNoMatches checks the hidden team
// management commands have no palette entry and their filtered view says
// No matches.
func TestCommandsTeamManagementFiltersShowNoMatches(t *testing.T) {
	t.Parallel()
	c := newPickerTestCommands(t)
	for _, query := range []string{
		"teams create",
		"teams invite",
		"teams accept",
		"accept team invite",
		"make a team",
		"i invite",
	} {
		c.input.SetValue(query)
		c.applyFilter(query)
		require.Emptyf(t, c.list.FilteredItems(), "query %q must have no palette entry", query)
		text := strings.Join(drawFits(t, c, 100, 30), "\n")
		require.Containsf(t, text, "No matches.", "query %q must show No matches.", query)
	}
}
