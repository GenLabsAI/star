package model

import (
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/session"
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
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
		"a repaint tick must ask Bubble Tea to erase the screen and draw every cell")
}

// The heal is a one-shot command, so a tick that forgets to re-arm it heals
// the screen exactly once and never again.
func TestRepaintTickRearmsTheTimer(t *testing.T) {
	u := newFrameTestUI(t)
	u.width, u.height = 100, 30
	u.repaintEvery = 5 * time.Millisecond

	_, cmd := u.Update(repaintTickMsg{})
	require.True(t, hasMessage(cmd, repaintTickMsg{}),
		"a repaint tick must schedule the next one")
}

// Init is what starts the chain that never runs again if it is not armed here.
func TestInitArmsTheHealRepaint(t *testing.T) {
	u := newFrameTestUI(t)
	u.width, u.height = 100, 30
	u.repaintEvery = 5 * time.Millisecond

	require.True(t, hasMessage(u.Init(), repaintTickMsg{}),
		"Init must arm the heal repaint")
}

// Focus is when a terminal is most likely to have repainted behind the
// program's back, so regaining it must take the screen back as well.
func TestFocusRegainedErasesTheWholeScreen(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 100, 30

	_, cmd := u.Update(tea.FocusMsg{})
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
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

// A session switch replaces every row of the chat, and the rows the new
// session leaves blank are where a stale buffer keeps the old one visible: the
// heal belongs with the switch, not with the next tick.
func TestSessionSwitchAsksForFullRepaint(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 100, 30

	_, cmd := u.Update(repaintTickMsg{})
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
		"the tick heals the screen")

	u.session = &session.Session{ID: "switched"}
	_, cmd = u.Update(repaintTestMsg{})
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
		"switching sessions must erase the rows the new one leaves blank")

	_, cmd = u.Update(repaintTestMsg{})
	require.False(t, hasMessage(cmd, tea.ClearScreen()),
		"an update that leaves the session alone must not repaint")
}

// hasMessage reports whether running cmd produces a message of want's type.
func hasMessage(cmd tea.Cmd, want any) bool {
	wantType := reflect.TypeOf(want)
	for _, msg := range messages(cmd, 3, 100*time.Millisecond) {
		if reflect.TypeOf(msg) == wantType {
			return true
		}
	}
	return false
}

// messages runs the commands cmd carries, looking through the batches Update
// wraps them in, and returns the messages that arrive within deadline. Timers
// are skipped: they answer later, and they are not what these tests are about.
func messages(cmd tea.Cmd, depth int, deadline time.Duration) []tea.Msg {
	if depth <= 0 {
		return nil
	}
	msg, answered := runCommand(cmd, deadline)
	if !answered || msg == nil {
		return nil
	}
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var out []tea.Msg
	for _, c := range batch {
		out = append(out, messages(c, depth-1, deadline)...)
	}
	return out
}

// runCommand runs cmd and reports the message it produced, giving up after
// deadline. Panics from commands whose workspace is a stub are contained.
func runCommand(cmd tea.Cmd, deadline time.Duration) (tea.Msg, bool) {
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
	case <-time.After(deadline):
		return nil, false
	}
}
