package model

import (
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

// A terminal that restored an older buffer, or repainted its own chrome over
// the pane, keeps cells that Bubble Tea believes it already wrote. The next
// frame leaves those cells blank, so no later frame writes them: only a full
// erase and redraw clears the ghosts.
func TestRepaintTickErasesTheWholeScreen(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 100, 30

	_, cmd := u.Update(repaintTickMsg{})
	require.True(t, asksForFullRepaint(t, cmd),
		"a repaint tick must ask Bubble Tea to erase the screen and draw every cell")
}

// Focus is when a terminal is most likely to have repainted behind the
// program's back, so regaining it must take the screen back as well.
func TestFocusRegainedErasesTheWholeScreen(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 100, 30

	_, cmd := u.Update(tea.FocusMsg{})
	require.True(t, asksForFullRepaint(t, cmd),
		"regaining focus must not keep painting over a stale screen copy")
}

// An inline view is cleared from the cursor down, so erasing it would throw
// away the scrollback above it. A screen with no size has nothing to heal.
func TestRepaintSkipsInlineAndUnlaidOutScreens(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 100, 30
	u.altScreenDisabled = true
	require.Nil(t, u.repaintCmd(),
		"an inline view must not erase the scrollback above it")

	u.altScreenDisabled = false
	u.width, u.height = 0, 0
	require.Nil(t, u.repaintCmd(),
		"a screen that has not been sized has not painted anything yet")
}

// asksForFullRepaint reports whether cmd asks Bubble Tea to erase the screen,
// looking through the batches Update wraps its commands in. Timers are
// skipped: they answer seconds later, and they are not what the test is
// about.
func asksForFullRepaint(t *testing.T, cmd tea.Cmd) bool {
	t.Helper()
	want := reflect.TypeOf(tea.ClearScreen())

	queue := []tea.Cmd{cmd}
	for depth := 0; depth < 4 && len(queue) > 0; depth++ {
		var next []tea.Cmd
		for _, c := range queue {
			msg, answered := commandMessage(c)
			if !answered || msg == nil {
				continue
			}
			if batch, ok := msg.(tea.BatchMsg); ok {
				next = append(next, batch...)
				continue
			}
			if reflect.TypeOf(msg) == want {
				return true
			}
		}
		queue = next
	}
	return false
}

// commandMessage runs cmd and reports the message it produced, giving up on
// the commands that are timers.
func commandMessage(cmd tea.Cmd) (tea.Msg, bool) {
	if cmd == nil {
		return nil, false
	}
	done := make(chan tea.Msg, 1)
	go func() {
		defer func() { _ = recover() }()
		done <- cmd()
	}()
	select {
	case msg := <-done:
		return msg, true
	case <-time.After(200 * time.Millisecond):
		return nil, false
	}
}
