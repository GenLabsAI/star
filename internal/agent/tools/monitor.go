package tools

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/shell"
)

const (
	MonitorToolName = "monitor"
)

// monitorOutputTail is how much of a watched command's output is kept for
// the thread line and for the exit report.
const monitorOutputTail = 2000

//go:embed monitor.md
var monitorDescription string

type MonitorParams struct {
	Command     string `json:"command" description:"The background command to execute"`
	Description string `json:"description" description:"A brief description of what the monitor does"`
	WorkingDir  string `json:"working_dir,omitempty" description:"Optional working directory"`
}

type MonitorResponseMetadata struct {
	MonitorID   string `json:"monitor_id"`
	Command     string `json:"command"`
	Description string `json:"description"`
}

// NewMonitorTool creates a tool that starts a background command, reports its
// state on the monitor broker for the transcript line, and reports the exit
// back to the agent as a background job report.
//
// The report is the same one a background bash job sends, so a session that
// is already busy folds it into the running turn instead of losing it.
func NewMonitorTool(monitors pubsub.Publisher[pubsub.MonitorEvent], jobs BackgroundJobs) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		MonitorToolName,
		monitorDescription,
		func(ctx context.Context, params MonitorParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			sessionID := GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.ToolResponse{}, fmt.Errorf("session ID is required for monitor")
			}
			if params.Command == "" {
				return fantasy.ToolResponse{}, fmt.Errorf("missing command")
			}

			// Resolve the job scope first, so a run that cannot report the
			// exit says so before it starts anything.
			scope, err := jobs.Scope(ctx)
			if err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("Star cannot watch this command: %w", err)
			}

			bgManager := shell.GetBackgroundShellManager()

			// Start the process in the background. The context is detached
			// from the turn on purpose: the command keeps running after the
			// turn that started it ends.
			bgShell, err := bgManager.Start(context.Background(), scope, &shell.Options{WorkingDir: params.WorkingDir}, params.Command, params.Description, config.DefaultMaxBackgroundJobs)
			if err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("Star cannot watch this command: %w", err)
			}

			started := time.Now()
			monitors.Publish(pubsub.CreatedEvent, pubsub.MonitorEvent{
				SessionID:   sessionID,
				ToolCallID:  call.ID,
				MonitorID:   bgShell.ID,
				Command:     params.Command,
				Description: params.Description,
				Started:     started,
			})

			// Report the exit to the agent exactly as a background job does.
			jobs.watch(scope, bgShell)

			// Keep the transcript line's output up to date until it exits.
			go streamMonitorOutput(bgShell, sessionID, call.ID, started, monitors)

			metadata := MonitorResponseMetadata{
				MonitorID:   bgShell.ID,
				Command:     params.Command,
				Description: params.Description,
			}

			var msg string
			if jobs.Reports() {
				msg = fmt.Sprintf("Star is now watching monitor %s for command `%s`.\nThe thread shows Star is monitoring a command.\nWhen it exits, Star wakes you with its exit status and output; you do not need to poll. Use `job_kill` with ID %s to stop it.", bgShell.ID, params.Command, bgShell.ID)
			} else {
				msg = fmt.Sprintf("Star is now watching monitor %s for command `%s`.\nThis run cannot wake you when it exits, so tell the user that plainly; check it with `job_output` and ID %s instead. Use `job_kill` with the same ID to stop it.", bgShell.ID, params.Command, bgShell.ID)
			}

			return fantasy.WithResponseMetadata(fantasy.NewTextResponse(msg), metadata), nil
		},
	)
}

// streamMonitorOutput reports a watched command's output to the transcript
// line, and reports its exit there too. The agent is woken by the job report
// that jobs.watch arranges, not by these events.
func streamMonitorOutput(bgShell *shell.BackgroundShell, sessionID, toolCallID string, started time.Time, monitors pubsub.Publisher[pubsub.MonitorEvent]) {
	const reportInterval = 2 * time.Second

	lastReported := ""
	lastReportAt := time.Time{}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			stdout, stderr, done, exitErr := bgShell.GetOutput()
			combined := stdout
			if stderr != "" {
				if combined != "" && !strings.HasSuffix(combined, "\n") {
					combined += "\n"
				}
				combined += stderr
			}
			output := tail(combined, monitorOutputTail)

			// Report progress at a readable rate; the line recomputes
			// the elapsed time itself, so output is all that changes.
			if output != lastReported && (done || time.Since(lastReportAt) >= reportInterval) {
				monitors.Publish(pubsub.UpdatedEvent, pubsub.MonitorEvent{
					SessionID:  sessionID,
					ToolCallID: toolCallID,
					MonitorID:  bgShell.ID,
					Started:    started,
					Output:     output,
				})
				lastReported = output
				lastReportAt = time.Now()
			}

			// Stop polling when the process exited.
			if !done {
				continue
			}

			status := ""
			if exitErr != nil {
				status = shell.Describe(exitErr)
			}
			monitors.Publish(pubsub.UpdatedEvent, pubsub.MonitorEvent{
				SessionID:  sessionID,
				ToolCallID: toolCallID,
				MonitorID:  bgShell.ID,
				Started:    started,
				Done:       true,
				ExitStatus: status,
				Output:     output,
			})
			return
		}
	}
}

// tail returns the last max bytes of s, starting on a line boundary when one
// is available.
func tail(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	s = s[len(s)-max:]
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return "…\n" + s
}
