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

// monitorOutputTail is how much of a watched command's output is kept for the
// toast and for the wakeup prompt.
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
// progress on the monitor broker for the TUI, and wakes the agent once when
// the command exits.
//
// The wakeup is hidden: the model gets the command's result as context for a
// new turn, and the transcript does not show it as a message the user wrote.
func NewMonitorTool(wakeups pubsub.Publisher[pubsub.WakeupEvent], monitors pubsub.Publisher[pubsub.MonitorEvent]) fantasy.AgentTool {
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

			bgManager := shell.GetBackgroundShellManager()

			// Start the process in the background.
			bgShell, err := bgManager.Start(context.Background(), shell.JobScope{Session: sessionID}, &shell.Options{WorkingDir: params.WorkingDir}, params.Command, params.Description, config.DefaultMaxBackgroundJobs)
			if err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("failed to start monitor: %w", err)
			}

			started := time.Now()
			monitors.Publish(pubsub.CreatedEvent, pubsub.MonitorEvent{
				SessionID:   sessionID,
				MonitorID:   bgShell.ID,
				Command:     params.Command,
				Description: params.Description,
				Started:     started,
			})

			// Watch the process and wake the agent once it exits.
			go streamMonitorOutput(bgShell, sessionID, started, wakeups, monitors)

			metadata := MonitorResponseMetadata{
				MonitorID:   bgShell.ID,
				Command:     params.Command,
				Description: params.Description,
			}

			msg := fmt.Sprintf("Star is now watching monitor %s for command `%s`.\nYou will be woken with its result when it exits.\nUse `job_kill` with ID %s to stop it.", bgShell.ID, params.Command, bgShell.ID)

			return fantasy.WithResponseMetadata(fantasy.NewTextResponse(msg), metadata), nil
		},
	)
}

// streamMonitorOutput reports a watched command's output to the TUI and wakes
// the agent when the command exits. New output does not wake the agent: only
// the exit does, so the user can keep talking to the agent while a server is
// being watched.
func streamMonitorOutput(bgShell *shell.BackgroundShell, sessionID string, started time.Time, wakeups pubsub.Publisher[pubsub.WakeupEvent], monitors pubsub.Publisher[pubsub.MonitorEvent]) {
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

			// Report progress at a readable rate; the toast recomputes the
			// elapsed time itself, so output is all that changes.
			if output != lastReported && (done || time.Since(lastReportAt) >= reportInterval) {
				monitors.Publish(pubsub.UpdatedEvent, pubsub.MonitorEvent{
					SessionID: sessionID,
					MonitorID: bgShell.ID,
					Started:   started,
					Output:    output,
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
				status = exitErr.Error()
			}
			monitors.Publish(pubsub.UpdatedEvent, pubsub.MonitorEvent{
				SessionID:  sessionID,
				MonitorID:  bgShell.ID,
				Started:    started,
				Done:       true,
				ExitStatus: status,
				Output:     output,
			})

			// One hidden wakeup carries the result: the model sees it, the
			// transcript does not show it in the user's voice.
			wakeups.Publish(pubsub.UpdatedEvent, pubsub.WakeupEvent{
				SessionID: sessionID,
				Reason:    fmt.Sprintf("Monitor %s exited", bgShell.ID),
				Prompt:    exitPrompt(bgShell.ID, bgShell.Command, status, output),
				Hidden:    true,
			})
			return
		}
	}
}

// exitPrompt is the hidden user message the agent is woken with. It is plain
// text, because it may still be shown by clients that render hidden messages.
func exitPrompt(id, command, status, output string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Star's monitor %s finished.\n", id)
	fmt.Fprintf(&b, "Command: %s\n", command)
	if status == "" {
		b.WriteString("Exit: finished cleanly\n")
	} else {
		fmt.Fprintf(&b, "Exit: %s\n", status)
	}
	if output == "" {
		b.WriteString("Output: (none)\n")
	} else {
		b.WriteString("Recent output:\n")
		b.WriteString(output)
		b.WriteString("\n")
	}
	b.WriteString("Tell the user the command exited and what it printed.")
	return b.String()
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
