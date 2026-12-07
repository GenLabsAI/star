package workspace

import (
	"context"
	"fmt"
	"os"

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
	return w.app.Handoffs.MoveToCloud(ctx, sessionID)
}

// AgentHandoffToLocal brings the cloud machine's tree back. It asks the
// cloud runner to run its resume step without a prompt (no model call); if
// that runner will not run the hook promptless, it wakes the session once
// instead. Either way the snapshot is what gets applied.
//
// A tree that still matches the outbound manifest is applied directly. A
// tree the user changed since the handoff goes to a side worktree and is
// never written over the local edits.
func (w *AppWorkspace) AgentHandoffToLocal(ctx context.Context, sessionID string) (handoff.ReturnSummary, error) {
	if w.app == nil || w.app.Handoffs == nil {
		return handoff.ReturnSummary{}, fmt.Errorf("Handoff needs a local workspace")
	}
	if sessionID == "" {
		return handoff.ReturnSummary{}, fmt.Errorf("Handoff needs a session")
	}
	lease, err := w.app.Handoffs.Lease(ctx, sessionID)
	if err != nil {
		return handoff.ReturnSummary{}, err
	}
	if !sessionruntime.IsCloudHolder(lease.Holder) {
		return handoff.ReturnSummary{}, fmt.Errorf("This session's working tree is already on this machine")
	}
	if w.AgentIsCloudSessionBusy(sessionID) {
		return handoff.ReturnSummary{}, fmt.Errorf("A cloud turn is already running; let it finish, then bring the tree back")
	}

	opts, err := w.handbackRunOptions(ctx, sessionID)
	if err != nil {
		return handoff.ReturnSummary{}, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	w.trackCloudRun(sessionID, cancel)
	client := cloud.NewClient(opts.BaseURL, opts.UserToken, os.Getenv("DECA_AGENT_WORKER_TOKEN"))
	defer w.untrackCloudRun(sessionID, cancel)

	// Cheapest trigger first: attach with the resume script and no prompt,
	// so the hook snapshots the tree without a model step. The snapshot
	// that existed before the attach is from an earlier wake, so only a
	// new commit counts as proof the hook ran. A runner that will not run
	// the hook promptless costs one wasted attach, not a turn.
	before := w.app.Handoffs.ReturnCommit(ctx, sessionID)
	if serr := client.SettleCloudSession(runCtx, opts, sessionID); serr == nil {
		if after := w.app.Handoffs.ReturnCommit(ctx, sessionID); after != "" && after != before {
			return w.app.Handoffs.MoveToLocal(ctx, sessionID)
		}
	}
	err = client.RunCloudSession(runCtx, w.app.Messages, w.app.RunCompletions(), sessionID, handoff.WakePrompt, nil, opts)
	if err != nil {
		return handoff.ReturnSummary{}, fmt.Errorf("Failed to wake the cloud machine for the return snapshot: %w", err)
	}
	return w.app.Handoffs.MoveToLocal(ctx, sessionID)
}

// AgentReclaimHandoff takes the working tree back without importing the
// cloud machine's copy and bumps the lease epoch, so a bundle already in
// flight is refused instead of overwriting the local edits.
func (w *AppWorkspace) AgentReclaimHandoff(ctx context.Context, sessionID string) error {
	if w.app == nil || w.app.Handoffs == nil {
		return nil
	}
	if sessionID == "" {
		return nil
	}
	_, err := w.app.Handoffs.Reclaim(ctx, sessionID)
	return err
}

// SessionLease returns the session's ownership record, so the UI can name
// the holder and the expiry instead of guessing from the location badge.
func (w *AppWorkspace) SessionLease(ctx context.Context, sessionID string) (sessionruntime.Lease, error) {
	if w.app == nil || w.app.Handoffs == nil {
		return sessionruntime.Lease{}, sessionruntime.ErrLeaseNotFound
	}
	return w.app.Handoffs.Lease(ctx, sessionID)
}
