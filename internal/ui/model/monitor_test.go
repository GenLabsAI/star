package model

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// TestMonitorEventUpdatesTheTranscriptLine pins the issue #45 UI: a monitor
// event updates the monitor call's own line in the transcript, opens no
// dialog, and the composer keeps taking typing while the command runs.
func TestMonitorEventUpdatesTheTranscriptLine(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.session = &session.Session{ID: "sess-1"}
	u.focus = uiFocusEditor
	u.textarea.Focus()

	tc := message.ToolCall{
		ID:       "call-1",
		Name:     tools.MonitorToolName,
		Input:    `{"command":"npm run dev","description":"Watch the dev server"}`,
		Finished: true,
	}
	result := &message.ToolResult{ToolCallID: "call-1", Content: "Star is now watching monitor 001"}
	u.chat.SetMessages(chat.NewToolMessageItem(u.com.Styles, "msg-1", tc, result, false, ""))
	item, ok := u.chat.MessageItem("call-1").(*chat.MonitorToolMessageItem)
	require.True(t, ok, "the monitor call must be its own transcript item")

	_, _ = u.Update(pubsub.Event[pubsub.MonitorEvent]{
		Type: pubsub.CreatedEvent,
		Payload: pubsub.MonitorEvent{
			SessionID:  "sess-1",
			ToolCallID: "call-1",
			MonitorID:  "001",
			Command:    "npm run dev",
			Started:    time.Now().Add(-3 * time.Second),
		},
	})
	require.False(t, u.dialog.HasDialogs(), "the monitor must not open a dialog")

	running := ansi.Strip(item.Render(120))
	require.Contains(t, running, "Star is monitoring a command")
	require.Contains(t, running, "Running")

	// Typing goes to the composer while the line is running.
	before := u.textarea.Value()
	for _, r := range "hello" {
		_, _ = u.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	require.Equal(t, before+"hello", u.textarea.Value(),
		"the monitor line must not take the keyboard")

	// The exit updates the same line in place.
	_, _ = u.Update(pubsub.Event[pubsub.MonitorEvent]{
		Type: pubsub.UpdatedEvent,
		Payload: pubsub.MonitorEvent{
			SessionID:  "sess-1",
			ToolCallID: "call-1",
			Done:       true,
			ExitStatus: "Exit code 1",
			Output:     "boom\n",
		},
	})
	require.True(t, item.Done())
	require.Equal(t, "Exit code 1", item.ExitStatus())
	finished := ansi.Strip(item.Render(120))
	require.Contains(t, finished, "Star watched a command")
	require.Contains(t, finished, "Exit code 1")
	require.Contains(t, finished, "boom")
	require.NotContains(t, finished, "<monitor")
}

// TestMonitorEventIgnoresAnotherSession keeps one session's monitor out of
// another session's transcript view.
func TestMonitorEventIgnoresAnotherSession(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.session = &session.Session{ID: "sess-1"}
	u.focus = uiFocusMain

	tc := message.ToolCall{
		ID:       "call-1",
		Name:     tools.MonitorToolName,
		Input:    `{"command":"npm run dev"}`,
		Finished: true,
	}
	result := &message.ToolResult{ToolCallID: "call-1", Content: "Star is now watching monitor 001"}
	u.chat.SetMessages(chat.NewToolMessageItem(u.com.Styles, "msg-1", tc, result, false, ""))
	item, ok := u.chat.MessageItem("call-1").(*chat.MonitorToolMessageItem)
	require.True(t, ok)

	_, _ = u.Update(pubsub.Event[pubsub.MonitorEvent]{
		Type: pubsub.CreatedEvent,
		Payload: pubsub.MonitorEvent{
			SessionID:  "some-other-session",
			ToolCallID: "call-1",
			MonitorID:  "001",
			Command:    "npm run dev",
			Started:    time.Now(),
		},
	})
	require.False(t, item.Done())
	require.False(t, u.dialog.HasDialogs())
}
