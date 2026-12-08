package model

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/ui/dialog"
)

// monitorToastTickMsg keeps the monitor toast's elapsed time live. The toast
// itself is passive: it never wakes the agent and never takes the keyboard.
type monitorToastTickMsg struct{}

// handleMonitorEvent opens or updates the monitor toast for the session in
// view. Monitor progress is Star doing something, so it never becomes a turn
// in the transcript: the agent is woken separately, once the command exits.
func (m *UI) handleMonitorEvent(ev pubsub.MonitorEvent) tea.Cmd {
	if ev.SessionID != "" && m.currentSessionID() != "" && ev.SessionID != m.currentSessionID() {
		return nil
	}
	if existing, ok := m.dialog.Dialog(dialog.MonitorToastID).(*dialog.MonitorToast); ok {
		existing.Apply(ev)
	} else {
		m.dialog.OpenDialog(dialog.NewMonitorToast(m.com, ev))
	}
	return m.monitorToastTick()
}

// monitorToastTick re-renders the monitor toast while it is on screen, so
// "Running for 12s" keeps counting. Returns nil when the toast is gone.
func (m *UI) monitorToastTick() tea.Cmd {
	if !m.dialog.ContainsDialog(dialog.MonitorToastID) {
		return nil
	}
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return monitorToastTickMsg{}
	})
}
