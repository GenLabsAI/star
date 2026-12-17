package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

type finishedJob struct {
	sessionID string
	job       *shell.BackgroundShell
}

// TestMonitorToolReportsExitAsAJobReport pins issue #45's wake path: the
// monitor line in the transcript is updated from monitor events, and the
// exit reaches the agent through the same job report a background bash job
// sends, so a busy session folds it in instead of losing it.
func TestMonitorToolReportsExitAsAJobReport(t *testing.T) {
	t.Parallel()

	monitors := pubsub.NewBroker[pubsub.MonitorEvent]()
	defer monitors.Shutdown()
	progress := monitors.Subscribe(t.Context())

	finished := make(chan finishedJob, 1)
	jobs := BackgroundJobs{report: func(sessionID string, job *shell.BackgroundShell) {
		finished <- finishedJob{sessionID: sessionID, job: job}
	}}

	tool := NewMonitorTool(monitors, jobs)
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "session-1")
	response, err := tool.Run(ctx, fantasy.ToolCall{
		ID:    "call-1",
		Name:  MonitorToolName,
		Input: `{"command":"printf 'first\nsecond\n'","description":"test monitor"}`,
	})
	require.NoError(t, err)
	require.Contains(t, response.Content, "Star is now watching")
	require.Contains(t, response.Content, "wakes you")
	require.NotContains(t, response.Content, "cannot wake you")

	// The first event names the command and the tool call, so the transcript
	// line can show it and later update in place.
	select {
	case ev := <-progress:
		require.False(t, ev.Payload.Done)
		require.Equal(t, "call-1", ev.Payload.ToolCallID)
		require.Equal(t, "printf 'first\nsecond\n'", ev.Payload.Command)
		require.Equal(t, "test monitor", ev.Payload.Description)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the monitor start event")
	}

	// The exit arrives as a job report for the same session.
	select {
	case done := <-finished:
		require.Equal(t, "session-1", done.sessionID)
		require.Equal(t, toolResultMetadata(t, response), done.job.ID)
		_, _, isDone, _ := done.job.GetOutput()
		require.True(t, isDone)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the exit report")
	}

	// The transcript line gets a final event with the exit status and the
	// output, and no XML tag.
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-progress:
			if !ev.Payload.Done {
				continue
			}
			require.Equal(t, "call-1", ev.Payload.ToolCallID)
			require.Empty(t, ev.Payload.ExitStatus)
			require.Contains(t, ev.Payload.Output, "second")
			require.NotContains(t, ev.Payload.Output, "<monitor_")
			return
		case <-deadline:
			t.Fatal("timed out waiting for the monitor exit event")
		}
	}
}

// TestMonitorToolReportsFailureExit keeps a crash visible: a non-zero exit
// reaches the report and the transcript line with its status.
func TestMonitorToolReportsFailureExit(t *testing.T) {
	t.Parallel()

	monitors := pubsub.NewBroker[pubsub.MonitorEvent]()
	defer monitors.Shutdown()
	progress := monitors.Subscribe(t.Context())

	finished := make(chan *shell.BackgroundShell, 1)
	jobs := BackgroundJobs{report: func(_ string, job *shell.BackgroundShell) {
		finished <- job
	}}

	tool := NewMonitorTool(monitors, jobs)
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "session-1")
	_, err := tool.Run(ctx, fantasy.ToolCall{
		ID:    "call-2",
		Name:  MonitorToolName,
		Input: `{"command":"echo boom >&2; exit 3"}`,
	})
	require.NoError(t, err)

	select {
	case job := <-finished:
		_, _, done, exitErr := job.GetOutput()
		require.True(t, done)
		require.Error(t, exitErr)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the failure report")
	}

	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-progress:
			if !ev.Payload.Done {
				continue
			}
			require.Contains(t, ev.Payload.ExitStatus, "Exit code 3")
			require.Contains(t, ev.Payload.Output, "boom")
			return
		case <-deadline:
			t.Fatal("timed out waiting for the failure exit event")
		}
	}
}

// TestMonitorToolSaysWhenItCannotReport keeps the tool honest in a run that
// cannot wake the agent: the result says so instead of promising a wakeup.
func TestMonitorToolSaysWhenItCannotReport(t *testing.T) {
	t.Parallel()

	monitors := pubsub.NewBroker[pubsub.MonitorEvent]()
	defer monitors.Shutdown()

	tool := NewMonitorTool(monitors, BackgroundJobs{})
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "session-1")
	response, err := tool.Run(ctx, fantasy.ToolCall{
		ID:    "call-3",
		Name:  MonitorToolName,
		Input: `{"command":"sleep 30","description":"no report"}`,
	})
	require.NoError(t, err)
	require.Contains(t, response.Content, "cannot wake you")
	require.Contains(t, response.Content, "job_output")
}

func TestMonitorToolRequiresSession(t *testing.T) {
	t.Parallel()

	monitors := pubsub.NewBroker[pubsub.MonitorEvent]()
	defer monitors.Shutdown()
	tool := NewMonitorTool(monitors, BackgroundJobs{})

	_, err := tool.Run(t.Context(), fantasy.ToolCall{
		ID:    "call-1",
		Name:  MonitorToolName,
		Input: `{"command":"echo test"}`,
	})
	require.ErrorContains(t, err, "session ID is required")
}

// toolResultMetadata returns the Monitor ID the tool reported.
func toolResultMetadata(t *testing.T, response fantasy.ToolResponse) string {
	t.Helper()
	var meta MonitorResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(response.Metadata), &meta))
	return meta.MonitorID
}
