package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/handoff"
	"github.com/charmbracelet/crush/internal/sessionruntime"
)

// handoffReturnTimeout bounds a whole return trip. A wake turn is a real
// model step on a possibly cold runner (measured at about a minute), the
// promptless attach probe costs up to a minute more, and the apply is local;
// three minutes covers the slow case. Without a bound, a runner that never
// ended its turn left "Bringing this session's working tree back…" on screen
// forever, which is exactly what the TUI click-through recorded.
const handoffReturnTimeout = 3 * time.Minute

// handoffSettleTimeout bounds the promptless attach attempt, so a runner that
// answers slowly still leaves time for the wake turn inside the overall
// budget.
const handoffSettleTimeout = 60 * time.Second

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

// AgentHandoffToLocal brings the cloud machine's tree back. It wakes the
// cloud session that holds the handoff, lets its resume step publish a
// snapshot, and applies that snapshot here.
//
// The trip is pinned to the machine session_runtime recorded for this
// session. A chat-affine cloud session whose orb was reaped comes back as a
// fresh one, and a fresh workspace answers every step and holds none of the
// session's work, so a substituted session is a named failure, never a
// prompt in a clean checkout.
//
// The trip is bounded and cancellable. It ends in one of three ways: the
// tree is applied, a reason is returned, or it times out. A tree that still
// matches the outbound manifest is applied directly; a tree the user changed
// since the handoff goes to a side worktree and is never written over the
// local edits.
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
	target, err := w.handoffReturnTarget(ctx, sessionID, lease)
	if err != nil {
		return handoff.ReturnSummary{}, err
	}

	opts, err := w.handbackRunOptions(ctx, sessionID)
	if err != nil {
		return handoff.ReturnSummary{}, err
	}
	// Pin both triggers to the recorded machine. RunCloudSession and
	// SettleCloudSession refuse a different session id before a prompt is
	// sent, so the substitution cannot turn into work in a fresh checkout.
	opts.ExpectCloudSession = target

	runCtx, cancel := context.WithTimeout(ctx, handoffReturnTimeout)
	defer cancel()
	// Registering the cancel is what makes esc work: the TUI cancels a
	// handoff return through AgentCancel, exactly like a cloud turn.
	w.trackCloudRun(sessionID, cancel)
	defer w.untrackCloudRun(sessionID, cancel)

	client := cloud.NewClient(opts.BaseURL, opts.UserToken, os.Getenv("DECA_AGENT_WORKER_TOKEN"))

	// Cheapest trigger first: attach with the resume script and no prompt,
	// so the hook snapshots the tree without a model step. The snapshot
	// that existed before the attach is from an earlier wake, so only a
	// new commit counts as proof the hook ran. A runner that will not run
	// the hook promptless costs one wasted attach, not a turn.
	before := w.app.Handoffs.ReturnCommit(runCtx, sessionID)
	settleCtx, cancelSettle := context.WithTimeout(runCtx, handoffSettleTimeout)
	settleErr := client.SettleCloudSession(settleCtx, opts, sessionID)
	cancelSettle()
	if settleErr == nil {
		if after := w.app.Handoffs.ReturnCommit(runCtx, sessionID); after != "" && after != before {
			return w.app.Handoffs.MoveToLocal(runCtx, sessionID)
		}
	} else if errors.Is(settleErr, cloud.ErrCloudSessionGone) {
		return handoff.ReturnSummary{}, returnTargetError(settleErr, lease)
	}

	wakeErr := client.RunCloudSession(runCtx, w.app.Messages, w.app.RunCompletions(), sessionID, handoff.WakePrompt, nil, opts)
	if errors.Is(wakeErr, cloud.ErrCloudSessionGone) {
		return handoff.ReturnSummary{}, returnTargetError(wakeErr, lease)
	}
	switch {
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return handoff.ReturnSummary{}, fmt.Errorf("Bring Back timed out after %s: the cloud machine did not finish the wake turn or publish a return snapshot. Nothing was applied here; your local tree is unchanged. Try again, or Reclaim to keep this laptop's copy", handoffReturnTimeout)
	case errors.Is(runCtx.Err(), context.Canceled):
		return handoff.ReturnSummary{}, fmt.Errorf("Bring Back canceled before a return snapshot was applied. Your local tree is unchanged; the cloud machine still holds handoff %s", shortHandoff(lease.HandoffID))
	case wakeErr != nil:
		return handoff.ReturnSummary{}, fmt.Errorf("Failed to wake the cloud machine for the return snapshot: %w", wakeErr)
	}
	after := w.app.Handoffs.ReturnCommit(runCtx, sessionID)
	if after == "" || after == before {
		return handoff.ReturnSummary{}, fmt.Errorf("The cloud machine finished the wake turn but published no return snapshot for handoff %s. Either its tree is still the copy already on this laptop, or the machine was recreated and never held this session (a fresh workspace is not this session's tree, and its setup step now refuses to publish the outbound bundle), or its git credential could not push the snapshot (the runner's token is read-only by default). Nothing was applied here; your local tree is unchanged", shortHandoff(lease.HandoffID))
	}
	return w.app.Handoffs.MoveToLocal(runCtx, sessionID)
}

// handoffReturnTarget names the cloud session that must serve a return trip:
// the one session_runtime recorded when the handoff's cloud turn ran. The
// same record has to agree that this is the handoff it holds; when the two
// disagree there is no machine to trust, so the trip refuses instead of
// waking whatever the chat happens to resolve to.
func (w *AppWorkspace) handoffReturnTarget(ctx context.Context, sessionID string, lease sessionruntime.Lease) (string, error) {
	if w.app.SessionRuntime == nil {
		return "", nil
	}
	rt, err := w.app.SessionRuntime.Get(ctx, sessionID)
	if errors.Is(err, sessionruntime.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("Failed to read where this session runs: %w", err)
	}
	if rt.HandoffID != "" && lease.HandoffID != "" && rt.HandoffID != lease.HandoffID {
		return "", fmt.Errorf("Refusing to bring back handoff %s: this session's record says the cloud machine holds handoff %s", shortHandoff(lease.HandoffID), shortHandoff(rt.HandoffID))
	}
	return strings.TrimSpace(rt.CloudSessionID), nil
}

// returnTargetError turns a substituted cloud session into what the user can
// act on: the tree is still on its branch, and there are exactly two ways
// forward.
func returnTargetError(err error, lease sessionruntime.Lease) error {
	return fmt.Errorf("Bring Back could not attach to the cloud session that holds handoff %s: %w. Run Hand Off to Cloud to publish this laptop's tree to a new cloud machine, or Reclaim to keep editing here; nothing was applied", shortHandoff(lease.HandoffID), err)
}

// shortHandoff trims a handoff id for a one-line error or status row.
func shortHandoff(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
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
