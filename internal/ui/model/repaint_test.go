package model

import (
	"reflect"
	"slices"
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
	require.True(t, hasClearScreen(quickMessages(cmd)),
		"a repaint tick must ask Bubble Tea to erase the screen and draw every cell")
}

// The heal is a one-shot command, so a tick that forgets to re-arm it heals
// the screen exactly once and never again.
func TestRepaintTickRearmsTheTimer(t *testing.T) {
	shortenRepaintInterval(t, 5*time.Millisecond)

	u := newFrameTestUI(t)
	u.width, u.height = 100, 30

	_, cmd := u.Update(repaintTickMsg{})
	msgs := quickMessages(cmd)
	require.Contains(t, messageTypes(msgs), reflect.TypeOf(repaintTickMsg{}),
		"a repaint tick must schedule the next one")
}

// Init is what starts the chain that never runs again if it is not armed here.
func TestInitArmsTheHealRepaint(t *testing.T) {
	shortenRepaintInterval(t, 5*time.Millisecond)

	u := newFrameTestUI(t)
	u.width, u.height = 100, 30

	require.Contains(t, messageTypes(quickMessages(u.Init())), reflect.TypeOf(repaintTickMsg{}),
		"Init must arm the heal repaint")
}

// Focus is when a terminal is most likely to have repainted behind the
// program's back, so regaining it must take the screen back as well.
func TestFocusRegainedErasesTheWholeScreen(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 100, 30

	_, cmd := u.Update(tea.FocusMsg{})
	require.True(t, hasClearScreen(quickMessages(cmd)),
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

// shortenRepaintInterval makes the heal timer fire within a test and restores
// it afterwards.
func shortenRepaintInterval(t *testing.T, d time.Duration) {
	t.Helper()
	previous := repaintInterval
	repaintInterval = d
	t.Cleanup(func() { repaintInterval = previous })
}

// hasClearScreen reports whether any of the messages ask Bubble Tea to erase
// the screen.
func hasClearScreen(msgs []tea.Msg) bool {
	return slices.Contains(messageTypes(msgs), reflect.TypeOf(tea.ClearScreen()))
}

// messageTypes returns the dynamic type of every message.
func messageTypes(msgs []tea.Msg) []reflect.Type {
	types := make([]reflect.Type, 0, len(msgs))
	for _, msg := range msgs {
		types = append(types, reflect.TypeOf(msg))
	}
	return types
}

// quickMessages runs the commands a command carries, looking through the
// batches Update wraps them in, and returns the messages that arrive right
// away. Timers are skipped: they answer seconds later, and they are not what
// these tests are about.
func quickMessages(cmd tea.Cmd) []tea.Msg {
	const answerWithin = 100 * time.Millisecond

	var msgs []tea.Msg
	queue := []tea.Cmd{cmd}
	for depth := 0; depth < 4 && len(queue) > 0; depth++ {
		var next []tea.Cmd
		for _, c := range queue {
			msg, answered := runCommand(c, answerWithin)
			if !answered || msg == nil {
				continue
			}
			if batch, ok := msg.(tea.BatchMsg); ok {
				next = append(next, batch...)
				continue
			}
			msgs = append(msgs, msg)
		}
		queue = next
	}
	return msgs
}

// runCommand runs cmd and reports the message it produced, giving up after
// d. Panics from commands whose workspace is a stub are contained.
func runCommand(cmd tea.Cmd, d time.Duration) (tea.Msg, bool) {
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
	case <-time.After(d):
		return nil, false
	}
}
