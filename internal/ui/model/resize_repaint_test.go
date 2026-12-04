package model

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

// The first size of a launch arrives just before Bubble Tea enters the
// alternate screen, and Bubble Tea erases before it enters. A terminal that
// restores a saved buffer on the way in therefore puts the launcher's splash
// under cells the renderer believes are blank, and it never writes them again:
// the splash shows through the UI. The size change has to ask for a full
// repaint, which the program runs after the switch.
func TestFirstSizeErasesTheWholeScreen(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 0, 0

	_, cmd := u.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
		"the first size must repaint every cell once the screen exists")

	// A resize is where a terminal reflows or restores its buffer, so it
	// needs the same heal.
	_, cmd = u.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
		"a resize must repaint every cell")

	// The same size again changes nothing on screen and must not cost a
	// whole frame.
	_, cmd = u.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	require.False(t, hasMessage(cmd, tea.ClearScreen()),
		"an unchanged size must not force a full frame")
}
