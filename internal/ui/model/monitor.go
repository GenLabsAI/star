package model

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/ui/chat"
)

// handleMonitorEvent updates the monitor line in the transcript for the
// session in view. A watched command is Star doing something, so its state
// lives on its own tool line and never becomes a turn or a dialog.
func (m *UI) handleMonitorEvent(ev pubsub.MonitorEvent) tea.Cmd {
	if ev.SessionID != "" && m.currentSessionID() != "" && ev.SessionID != m.currentSessionID() {
		return nil
	}
	if ev.ToolCallID == "" {
		return nil
	}
	item := m.chat.MessageItem(ev.ToolCallID)
	if item == nil {
		return nil
	}
	stateful, ok := item.(chat.MonitorStateItem)
	if !ok {
		return nil
	}
	if stateful.SetMonitorState(ev) && m.chat.Follow() {
		m.chat.ScrollToBottom()
	}
	return nil
}
