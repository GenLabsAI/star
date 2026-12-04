package model

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// repaintInterval bounds how long a corrupted screen can survive.
//
// Bubble Tea's renderer remembers every cell it has written and sends only the
// cells that changed, which is what makes a frame cheap. That memory is an
// assumption about the terminal, and terminals break it: any of them can
// restore an older alternate-screen buffer, and an emulator that repaints or
// reflows its pane behind the program's back leaves cells the renderer will
// never send again. The next frame cannot repair that by itself, because the
// cells the live frame leaves blank are exactly the cells that are never
// written: a closed palette's rows, a card that moved, the header the splash
// painted all stay on screen as ghosts beside the live layout, which reads as
// command rows jutting over to the left, MCP cards hovering over the editor,
// or a header painted twice.
//
// A full erase and redraw is the only thing that re-establishes the screen, so
// the UI asks for one on a timer and again whenever the terminal may have
// painted behind its back (it regained focus). It costs one whole frame per
// interval, and the erase reaches the terminal in the same update as that
// frame, so it does not flicker. The splash keeps the same invariant for the
// same reason: see launcher/SPLASH_REGRESSIONS.md §1.
const repaintInterval = 2 * time.Second

// repaintTickMsg asks for the next heal repaint.
type repaintTickMsg struct{}

// repaintCmd erases the screen and makes Bubble Tea draw every cell of the
// next frame instead of diffing it against cells it believes are still there.
//
// It returns nil when there is nothing to heal: an inline (non-fullscreen)
// view is cleared from the cursor down and would throw away the scrollback
// above it, and a screen without a size has not painted anything yet.
func (m *UI) repaintCmd() tea.Cmd {
	if m.altScreenDisabled || m.width <= 0 || m.height <= 0 {
		return nil
	}
	return func() tea.Msg {
		return tea.ClearScreen()
	}
}

// repaintCadence is how often the heal runs. repaintEvery overrides the
// default, which is what lets a test watch the timer fire.
func (m *UI) repaintCadence() time.Duration {
	if m.repaintEvery > 0 {
		return m.repaintEvery
	}
	return repaintInterval
}

// repaintTicker schedules the next heal repaint.
func (m *UI) repaintTicker() tea.Cmd {
	return tea.Tick(m.repaintCadence(), func(time.Time) tea.Msg {
		return repaintTickMsg{}
	})
}

// repaintTick requests a full erase and redraw and keeps the heal timer armed.
func (m *UI) repaintTick() tea.Cmd {
	return tea.Batch(m.repaintCmd(), m.repaintTicker())
}

// finishUpdate closes an update: it adds the full repaint a dialog or session
// change asks for and batches the commands the update produced. Every return
// path goes through it, so a handler that returns early cannot skip a heal.
func (m *UI) finishUpdate(cmds []tea.Cmd) (tea.Model, tea.Cmd) {
	if cmd := m.dialogChangeRepaint(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.sessionChangeRepaint(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

// dialogChangeRepaint asks for a full repaint when a modal appeared or
// disappeared during this update, and does nothing otherwise.
//
// A modal is the largest change a single frame can make, and the cells it
// uncovers are exactly the cells a stale terminal buffer shows through: the
// chat underneath, which the previous frames left blank. Healing on the spot
// puts the reported ghost of a palette's own rows behind the user instead of
// waiting for the next tick.
func (m *UI) dialogChangeRepaint() tea.Cmd {
	if m.dialog == nil {
		return nil
	}
	open := m.dialog.HasDialogs()
	if open == m.dialogsShown {
		return nil
	}
	m.dialogsShown = open
	return m.repaintCmd()
}

// sessionChangeRepaint asks for a full repaint when the session in view
// changed during this update, and does nothing otherwise.
//
// A session switch replaces every row of the chat. The rows the new session
// leaves blank are where a stale terminal buffer keeps the old one visible, so
// the heal belongs with the switch.
func (m *UI) sessionChangeRepaint() tea.Cmd {
	id := m.currentSessionID()
	if id == m.sessionShown {
		return nil
	}
	m.sessionShown = id
	return m.repaintCmd()
}
