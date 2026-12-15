package chat

import (
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// TestMonitorToolShowsItsOwnLineInTheTranscript pins issue #45's UI: a
// watched command shows as "Star is monitoring a command" in the transcript,
// with the command and no XML, and the same line turns into the exit report
// when the command ends.
func TestMonitorToolShowsItsOwnLineInTheTranscript(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	tc := message.ToolCall{
		ID:       "call-monitor",
		Name:     tools.MonitorToolName,
		Input:    `{"command":"npm run dev","description":"Watch the dev server"}`,
		Finished: true,
	}
	result := &message.ToolResult{ToolCallID: "call-monitor", Content: "Star is now watching monitor 001"}
	item := NewToolMessageItem(&sty, "msg-1", tc, result, false, "")
	monitor, ok := item.(MonitorStateItem)
	require.True(t, ok, "the monitor call must render as its own transcript line")
	require.False(t, GroupableTool(tools.MonitorToolName), "the monitor line must not fold into a tool group")

	started := time.Now().Add(-4 * time.Second)
	require.True(t, monitor.SetMonitorState(pubsub.MonitorEvent{
		ToolCallID: "call-monitor",
		MonitorID:  "001",
		Command:    "npm run dev",
		Started:    started,
		Output:     "dev server listening on :3000",
	}))

	running := ansi.Strip(item.Render(120))
	require.Contains(t, running, "Star is monitoring a command")
	require.Contains(t, running, "npm run dev")
	require.Contains(t, running, "Running")
	require.NotContains(t, running, "<monitor")

	// The exit updates the same line in place: status, output, no dialog.
	require.True(t, monitor.SetMonitorState(pubsub.MonitorEvent{
		ToolCallID: "call-monitor",
		MonitorID:  "001",
		Done:       true,
		ExitStatus: "Exit code 3",
		Output:     "dev server listening on :3000\nboom: port in use",
	}))

	finished := ansi.Strip(item.Render(120))
	require.Contains(t, finished, "Star watched a command")
	require.Contains(t, finished, "Exit code 3")
	require.Contains(t, finished, "boom: port in use")
	require.NotContains(t, finished, "Star is monitoring a command")
	require.NotContains(t, finished, "<monitor")
}

// TestMonitorToolWithoutStateStillRenders keeps a session loaded from
// history legible before any event arrives.
func TestMonitorToolWithoutStateStillRenders(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	tc := message.ToolCall{
		ID:       "call-monitor",
		Name:     tools.MonitorToolName,
		Input:    `{"command":"tail -f server.log"}`,
		Finished: true,
	}
	result := &message.ToolResult{ToolCallID: "call-monitor", Content: "Star is now watching monitor 001"}
	item := NewToolMessageItem(&sty, "msg-1", tc, result, false, "")
	rendered := ansi.Strip(item.Render(120))
	require.Contains(t, rendered, "Star is monitoring a command")
	require.Contains(t, rendered, "tail -f server.log")
}
