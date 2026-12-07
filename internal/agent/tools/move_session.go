package tools

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"charm.land/fantasy"

	"github.com/charmbracelet/crush/internal/handoff"
	"github.com/charmbracelet/crush/internal/permission"
)

//go:embed move_session.md
var moveSessionDescription string

const MoveSessionToolName = "move_session"

// MoveSessionParams holds the parameters for the move_session tool.
type MoveSessionParams struct {
	// Destination is where the session's next turns run.
	Destination string `json:"destination" description:"Where to move the session: \\\"cloud\\\". Moving back to this laptop is not available yet."`
}

// SessionMover publishes a session's working tree for another machine.
type SessionMover interface {
	MoveToCloud(ctx context.Context, sessionID string) (handoff.Summary, error)
}

// NewMoveSessionTool creates the move_session tool. It goes through the
// permission engine because it uploads the user's uncommitted work and
// changes where code executes.
func NewMoveSessionTool(permissions permission.Service, workingDir string, mover SessionMover) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		MoveSessionToolName,
		moveSessionDescription,
		func(ctx context.Context, params MoveSessionParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			sessionID := GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.NewTextErrorResponse("session ID is required for move_session"), nil
			}
			destination := strings.ToLower(strings.TrimSpace(params.Destination))
			if destination == "" {
				destination = "cloud"
			}
			if destination != "cloud" {
				return fantasy.NewTextErrorResponse("move_session currently supports destination \"cloud\"; moving back to the laptop is not available yet"), nil
			}
			if permissions != nil {
				allowed, err := permissions.Request(ctx, permission.CreatePermissionRequest{
					SessionID:   sessionID,
					Path:        workingDir,
					ToolCallID:  call.ID,
					ToolName:    MoveSessionToolName,
					Action:      "handoff",
					Description: "Move this session to a cloud machine (publishes its uncommitted and untracked files)",
					Params:      params,
				})
				if err != nil {
					return fantasy.ToolResponse{}, err
				}
				if !allowed {
					return NewPermissionDeniedResponse(ctx), nil
				}
			}
			if mover == nil {
				return fantasy.NewTextErrorResponse("Handoff needs a local workspace"), nil
			}
			summary, err := mover.MoveToCloud(ctx, sessionID)
			if err != nil {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("Failed to move the session: %v", err)), nil
			}
			return fantasy.NewTextResponse(fmt.Sprintf(
				"Moved this session to the cloud. Published handoff %s on branch %s: %d tracked files, %d staged, %d untracked, %d deleted, %d gitignored paths left behind. The next prompt for this session runs on the cloud machine from exactly this working tree; the transcript stays here. The agent there is told to run `git status` before changing anything.",
				summary.HandoffID, summary.Branch, summary.Tracked, summary.Staged,
				summary.Untracked, summary.Deleted, summary.Excluded,
			)), nil
		},
	)
}
