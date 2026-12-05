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
// the splash shows through the UI. The first size has to ask for a full
// repaint, which the program runs after the switch.
func TestFirstSizeErasesTheWholeScreen(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 0, 0

	_, cmd := u.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
		"the first size must repaint every cell once the screen exists")

	// A later resize is Bubble Tea's own job: it erases and repaints from a
	// blank model on every resize, and a second full frame per resize event
	// would double the cost of dragging a window edge.
	_, cmd = u.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	require.False(t, hasMessage(cmd, tea.ClearScreen()),
		"a resize must not force an extra full frame")
}
