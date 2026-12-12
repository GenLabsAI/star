package tools

import (
	"context"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/stretchr/testify/require"
)

// TestMonitorToolReportsProgressAndWakesOnceOnExit pins the shape of the
// monitor channel: progress goes to the monitor broker for the TUI, and the
// agent is woken exactly once, when the command exits, by a hidden wakeup that
// carries the result. Output lines must never become agent turns.
func TestMonitorToolReportsProgressAndWakesOnceOnExit(t *testing.T) {
	t.Parallel()

	wakeups := pubsub.NewBroker[pubsub.WakeupEvent]()
	defer wakeups.Shutdown()
	monitors := pubsub.NewBroker[pubsub.MonitorEvent]()
	defer monitors.Shutdown()
	events := wakeups.Subscribe(t.Context())
	progress := monitors.Subscribe(t.Context())

	tool := NewMonitorTool(wakeups, monitors)
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "session-1")
	response, err := tool.Run(ctx, fantasy.ToolCall{
		ID:    "call-1",
		Name:  MonitorToolName,
		Input: `{"command":"printf 'first\nsecond\n'","description":"test monitor"}`,
	})
	require.NoError(t, err)
	require.Contains(t, response.Content, "Star is now watching")
	require.Contains(t, response.Content, "woken with its result")

	// The first monitor event names the command, so the toast can show it.
	select {
	case ev := <-progress:
		require.False(t, ev.Payload.Done)
		require.Equal(t, "printf 'first\nsecond\n'", ev.Payload.Command)
		require.Equal(t, "test monitor", ev.Payload.Description)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the monitor start event")
	}

	// The exit is the only wakeup, and it is hidden.
	var wakeup pubsub.WakeupEvent
	select {
	case ev := <-events:
		wakeup = ev.Payload
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the exit wakeup")
	}
	require.True(t, wakeup.Hidden, "the result must not appear as a user message")
	require.Contains(t, wakeup.Prompt, "finished")
	require.Contains(t, wakeup.Prompt, "second")
	require.NotContains(t, wakeup.Prompt, "<monitor_")

	// No further wakeups: new output does not start a turn.
	select {
	case ev := <-events:
		t.Fatalf("unexpected second wakeup: %q", ev.Payload.Prompt)
	case <-time.After(1500 * time.Millisecond):
	}

	// The last monitor event reports the exit for the toast.
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-progress:
			if !ev.Payload.Done {
				continue
			}
			require.Empty(t, ev.Payload.ExitStatus)
			require.Contains(t, ev.Payload.Output, "second")
			return
		case <-deadline:
			t.Fatal("timed out waiting for the monitor exit event")
		}
	}
}

func TestMonitorToolRequiresSession(t *testing.T) {
	t.Parallel()

	wakeups := pubsub.NewBroker[pubsub.WakeupEvent]()
	defer wakeups.Shutdown()
	monitors := pubsub.NewBroker[pubsub.MonitorEvent]()
	defer monitors.Shutdown()
	tool := NewMonitorTool(wakeups, monitors)

	_, err := tool.Run(t.Context(), fantasy.ToolCall{
		ID:    "call-1",
		Name:  MonitorToolName,
		Input: `{"command":"echo test"}`,
	})
	require.ErrorContains(t, err, "session ID is required")
}
