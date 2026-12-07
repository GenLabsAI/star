package workspace

import (
	"context"
	"fmt"

	"github.com/charmbracelet/crush/internal/handoff"
)

// AgentHandoffToCloud bundles the session's working tree, publishes it for a
// cloud machine and records the handoff. The next prompt for the session
// starts on the cloud machine from exactly that tree.
//
// It is a workspace capability rather than part of the base Workspace
// interface, for the same reason cloud turns are: a remote workspace has no
// local tree to export, so it does not implement it and the TUI probes by
// type assertion.
func (w *AppWorkspace) AgentHandoffToCloud(ctx context.Context, sessionID string) (handoff.Summary, error) {
	if w.app == nil || w.app.Handoffs == nil {
		return handoff.Summary{}, fmt.Errorf("Handoff needs a local workspace")
	}
	return w.app.Handoffs.MoveToCloud(ctx, sessionID)
}
