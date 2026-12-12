package workspace

import (
	"context"
	"fmt"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/handoff"
	"github.com/charmbracelet/crush/internal/sessionruntime"
)

// AgentHandoffToCloud bundles the session's working tree, publishes it for a
// cloud machine and records the handoff. The next prompt for the session
// starts on the cloud machine from exactly that tree.
//
// It refuses while the cloud machine still holds the tree: a second handoff
// would overwrite work the far side has not handed back.
//
// It is a workspace capability rather than part of the base Workspace
// interface, for the same reason cloud turns are: a remote workspace has no
// local tree to export, so it does not implement it and the TUI probes by
// type assertion.
func (w *AppWorkspace) AgentHandoffToCloud(ctx context.Context, sessionID string) (handoff.Summary, error) {
	if w.app == nil || w.app.Handoffs == nil {
		return handoff.Summary{}, fmt.Errorf("Handoff needs a local workspace")
	}
	// Refuse before anything is published when the conversation cannot
	// travel whole: a move that arrived without its earlier turns would
	// look seamless and be a lie.
	if w.app.Messages != nil {
		if _, _, err := cloud.TranscriptSeed(ctx, w.app.Messages, sessionID); err != nil {
			return handoff.Summary{}, err
		}
	}
	return w.app.Handoffs.MoveToCloud(ctx, sessionID)
}

// SessionLease returns the session's ownership record, so the UI can name
// the holder and the expiry instead of guessing from the location badge.
func (w *AppWorkspace) SessionLease(ctx context.Context, sessionID string) (sessionruntime.Lease, error) {
	if w.app == nil || w.app.Handoffs == nil {
		return sessionruntime.Lease{}, sessionruntime.ErrLeaseNotFound
	}
	return w.app.Handoffs.Lease(ctx, sessionID)
}
