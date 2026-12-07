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
	// Destination is where the session's next turns run, or "reclaim" to
	// take the tree back without importing the far side's copy.
	Destination string `json:"destination" description:"Where to move the session's working tree: \"cloud\", \"local\" (back to this machine), or \"reclaim\" (stop the cloud machine from writing it; any in-flight bundle is refused)."`
}

// SessionMover publishes a session's working tree for another machine and
// brings it back.
type SessionMover interface {
	MoveToCloud(ctx context.Context, sessionID string) (handoff.Summary, error)
	MoveToLocal(ctx context.Context, sessionID string) (handoff.ReturnSummary, error)
	ReclaimTree(ctx context.Context, sessionID string) error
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
			switch destination {
			case "cloud", "local", "reclaim":
			default:
				return fantasy.NewTextErrorResponse("move_session supports destination \"cloud\", \"local\" or \"reclaim\""), nil
			}
			if permissions != nil {
				action := "handoff"
				description := "Move this session to a cloud machine (publishes its uncommitted and untracked files)"
				switch destination {
				case "local":
					action = "handoff"
					description = "Bring this session's working tree back from the cloud machine"
				case "reclaim":
					action = "reclaim"
					description = "Reclaim this session's working tree, refusing any in-flight cloud bundle"
				}
				allowed, err := permissions.Request(ctx, permission.CreatePermissionRequest{
					SessionID:   sessionID,
					Path:        workingDir,
					ToolCallID:  call.ID,
					ToolName:    MoveSessionToolName,
					Action:      action,
					Description: description,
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
			if destination == "reclaim" {
				if err := mover.ReclaimTree(ctx, sessionID); err != nil {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("Failed to reclaim the working tree: %v", err)), nil
				}
				return fantasy.NewTextResponse("Reclaimed this session's working tree on this machine. Any cloud copy is stale and will be refused; the local edits were left exactly as they were."), nil
			}
			if destination == "local" {
				summary, err := mover.MoveToLocal(ctx, sessionID)
				if err != nil {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("Failed to bring the working tree back: %v", err)), nil
				}
				if summary.Mode == "side" {
					return fantasy.NewTextResponse(fmt.Sprintf(
						"The cloud machine's tree (handoff %s) was not applied to the session tree: the local tree had diverged, so its %d tracked files, %d untracked files and %d deletions are in the side worktree %s and your local edits were left alone. `git status` in the session tree still shows your own edits, and the cloud machine still holds the handoff until you reconcile that worktree or reclaim.",
						summary.HandoffID, summary.Files, summary.Untracked, summary.Deletions, summary.SideWorktree,
					)), nil
				}
				return fantasy.NewTextResponse(fmt.Sprintf(
					"Brought the session's working tree back from the cloud machine (handoff %s): %d tracked files, %d untracked, %d deletions applied directly into the session's working tree. `git status` there now matches the cloud machine.",
					summary.HandoffID, summary.Files, summary.Untracked, summary.Deletions,
				)), nil
			}
			summary, err := mover.MoveToCloud(ctx, sessionID)
			if err != nil {
				if handoff.IsLeaseError(err) {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("Refused: %v", err)), nil
				}
				return fantasy.NewTextErrorResponse(fmt.Sprintf("Failed to move the session: %v", err)), nil
			}
			return fantasy.NewTextResponse(fmt.Sprintf(
				"Moved this session to the cloud. Published handoff %s on branch %s: %d tracked files, %d staged, %d untracked, %d deleted, %d gitignored paths left behind. The cloud machine holds the working tree (lease epoch %d) until the handoff comes back or is reclaimed. The next prompt for this session runs there from exactly this working tree; the transcript stays here.",
				summary.HandoffID, summary.Branch, summary.Tracked, summary.Staged,
				summary.Untracked, summary.Deleted, summary.Excluded, summary.Epoch,
			)), nil
		},
	)
}
