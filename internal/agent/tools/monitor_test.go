package tools

import (
	"encoding/json"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

type monitorReport struct {
	sessionID string
	job       *shell.BackgroundShell
}

// TestMonitorToolShowsStatusAndReportsExit pins the monitor channel: progress
// goes to the monitor broker for the transcript line, and the exit reaches
// the agent exactly once as a background job report, the same path a finished
// bash job takes. Output lines must never become agent turns.
func TestMonitorToolShowsStatusAndReportsExit(t *testing.T) {
	t.Parallel()

	monitors := pubsub.NewBroker[pubsub.MonitorEvent]()
	defer monitors.Shutdown()
	events := monitors.Subscribe(t.Context())

	reports := make(chan monitorReport, 2)
	jobs := NewBackgroundJobs(new(int), nil, nil).WithReports(func(sessionID string, job *shell.BackgroundShell) {
		reports <- monitorReport{sessionID: sessionID, job: job}
	})

	tool := NewMonitorTool(monitors, jobs)
	ctx := sessionCtx(t, "session-1")
	response, err := tool.Run(ctx, fantasy.ToolCall{
		ID:    "call-1",
		Name:  MonitorToolName,
		Input: `{"command":"printf 'first\nsecond\n'","description":"test monitor"}`,
	})
	require.NoError(t, err)
	require.Contains(t, response.Content, "Star is now watching monitor")
	require.Contains(t, response.Content, `The transcript shows "Star is monitoring a command"`)
	require.Contains(t, response.Content, "Star wakes you")
	require.NotContains(t, response.Content, "<monitor")

	var meta MonitorResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(response.Metadata), &meta))
	require.NotEmpty(t, meta.MonitorID)
	t.Cleanup(func() { _ = shell.GetBackgroundShellManager().Kill(t.Context(), meta.MonitorID) })

	// The first monitor event names the call, so the transcript line can
	// update in place.
	select {
	case ev := <-events:
		require.False(t, ev.Payload.Done)
		require.Equal(t, "session-1", ev.Payload.SessionID)
		require.Equal(t, "call-1", ev.Payload.ToolCallID)
		require.Equal(t, "printf 'first\nsecond\n'", ev.Payload.Command)
		require.Equal(t, "test monitor", ev.Payload.Description)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the monitor start event")
	}

	// The exit is reported once, to the session the monitor belongs to.
	var report monitorReport
	select {
	case report = <-reports:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the exit report")
	}
	require.Equal(t, "session-1", report.sessionID)
	require.Equal(t, meta.MonitorID, report.job.ID)
	require.Contains(t, report.job.Command, "printf")
	select {
	case extra := <-reports:
		t.Fatalf("unexpected second report: %+v", extra)
	case <-time.After(700 * time.Millisecond):
	}

	// The last monitor event reports the exit for the transcript line, with
	// the real status and output and no XML.
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-events:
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
	jobs := NewBackgroundJobs(new(int), nil, nil).WithReports(func(_ string, job *shell.BackgroundShell) {
		finished <- job
	})

	tool := NewMonitorTool(monitors, jobs)
	_, err := tool.Run(sessionCtx(t, "session-1"), fantasy.ToolCall{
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

	tool := NewMonitorTool(monitors, NewBackgroundJobs(new(int), nil, nil))
	response, err := tool.Run(sessionCtx(t, "session-1"), fantasy.ToolCall{
		ID:    "call-3",
		Name:  MonitorToolName,
		Input: `{"command":"sleep 30","description":"no report"}`,
	})
	require.NoError(t, err)
	require.Contains(t, response.Content, "cannot wake you")
	require.Contains(t, response.Content, "job_output")

	var meta MonitorResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(response.Metadata), &meta))
	t.Cleanup(func() { _ = shell.GetBackgroundShellManager().Kill(t.Context(), meta.MonitorID) })
}

func TestMonitorToolRequiresSession(t *testing.T) {
	t.Parallel()

	monitors := pubsub.NewBroker[pubsub.MonitorEvent]()
	defer monitors.Shutdown()
	tool := NewMonitorTool(monitors, NewBackgroundJobs(new(int), nil, nil))

	_, err := tool.Run(t.Context(), fantasy.ToolCall{
		ID:    "call-1",
		Name:  MonitorToolName,
		Input: `{"command":"echo test"}`,
	})
	require.ErrorContains(t, err, "session ID is required")
}
