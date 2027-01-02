package tools

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/shell"
)

const (
	JobKillToolName = "job_kill"
)

//go:embed job_kill.md
var jobKillDescription string

type JobKillParams struct {
	ShellID string `json:"shell_id"`
}

type JobKillResponseMetadata struct {
	ShellID     string `json:"shell_id"`
	Command     string `json:"command"`
	Description string `json:"description"`
	Instance    string `json:"instance,omitempty"`
}

func NewJobKillTool(jobs BackgroundJobs) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		JobKillToolName,
		jobKillDescription,
		func(ctx context.Context, params JobKillParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if params.ShellID == "" {
				return fantasy.NewTextErrorResponse("missing shell_id"), nil
			}

			bgManager := shell.GetBackgroundShellManager()

			scope, err := jobs.Scope(ctx)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			bgShell, ok := bgManager.Lookup(scope, params.ShellID)
			if !ok {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("background shell not found: %s", params.ShellID)), nil
			}

			metadata := JobKillResponseMetadata{
				ShellID:     params.ShellID,
				Command:     bgShell.Command,
				Description: bgShell.Description,
				Instance:    jobs.instance,
			}

			// Bound the wait on the turn's context: a job whose process tree
			// outlives the kill (a detached child holding its output pipe
			// open) would otherwise block this tool, and a tool that ignores
			// cancellation leaves the turn stuck with no way to stop it.
			err = bgManager.KillContext(ctx, params.ShellID)
			if err != nil && !errors.Is(err, shell.ErrJobStillRunning) {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}

			result := fmt.Sprintf("Background shell %s terminated successfully", params.ShellID)
			if err != nil {
				// The job was signalled; only its exit is unconfirmed. Reporting
				// this as a failure would send the model chasing a job it
				// cannot stop any harder.
				result = fmt.Sprintf("Background shell %s was signalled to stop; some of its processes have not exited yet", params.ShellID)
			}
			return fantasy.WithResponseMetadata(fantasy.NewTextResponse(result), metadata), nil
		},
	)
}
