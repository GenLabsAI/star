package model

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/stretchr/testify/require"
)

// TestMonitorEventKeepsTheComposerUsable pins issue #45's UI: a watched
// command never opens a dialog, so the user can type a question while Star
// waits, and the answer comes back in the normal thread.
func TestMonitorEventKeepsTheComposerUsable(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.focus = uiFocusEditor
	u.textarea.Focus()

	_, _ = u.Update(pubsub.Event[pubsub.MonitorEvent]{
		Type: pubsub.CreatedEvent,
		Payload: pubsub.MonitorEvent{
			SessionID:  u.currentSessionID(),
			ToolCallID: "call-monitor",
			MonitorID:  "001",
			Command:    "npm run dev",
			Started:    time.Now(),
		},
	})
	require.False(t, u.dialog.HasDialogs(), "monitoring must not open a dialog")

	before := u.textarea.Value()
	for _, r := range "which port?" {
		_, _ = u.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	require.Equal(t, before+"which port?", u.textarea.Value())
}

// TestMonitorEventIgnoresAnotherSession keeps one session's monitor out of
// another session's view.
func TestMonitorEventIgnoresAnotherSession(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.session = &session.Session{ID: "sess-1"}
	u.focus = uiFocusMain

	_, _ = u.Update(pubsub.Event[pubsub.MonitorEvent]{
		Type: pubsub.CreatedEvent,
		Payload: pubsub.MonitorEvent{
			SessionID:  "some-other-session",
			ToolCallID: "call-monitor",
			MonitorID:  "001",
			Command:    "npm run dev",
			Started:    time.Now(),
		},
	})
	require.False(t, u.dialog.HasDialogs())
}
