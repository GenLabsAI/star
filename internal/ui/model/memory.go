package model

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/dialog"
)

// openMemoryDialog shows the notes the agent keeps between sessions. It
// reads the stores fresh each time it opens, so a note captured by the
// post-turn extractor is visible without restarting.
func (m *UI) openMemoryDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.MemoryID) {
		m.dialog.BringToFront(dialog.MemoryID)
		return nil
	}
	m.dialog.OpenDialog(dialog.NewMemory(m.com))
	return nil
}
