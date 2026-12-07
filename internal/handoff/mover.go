package handoff

// Mover is the product-side handoff: it bundles the session's tree,
// publishes it where a cloud machine can fetch it, and keeps the result
// until the next cloud turn picks it up. It also owns the return trip and
// the single-writer lease.
//
// It deliberately does not talk to the cloud API. The cloud leg already
// exists (internal/cloud) and only needs the reference; keeping the two
// apart means a handoff is testable without an account and a cloud turn is
// testable without a bundle.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/sessionruntime"
)

// Summary is what the TUI and the agent see after a handoff is published.
type Summary struct {
	HandoffID   string `json:"handoff_id"`
	Branch      string `json:"branch"`
	Base        string `json:"base"`
	SourceHost  string `json:"source_host"`
	Tracked     int    `json:"tracked"`
	Staged      int    `json:"staged"`
	Unstaged    int    `json:"unstaged"`
	Untracked   int    `json:"untracked"`
	Deleted     int    `json:"deleted"`
	Excluded    int    `json:"excluded_ignored"`
	BundleBytes int64  `json:"bundle_bytes"`
	// Epoch and ExpiresAt are the lease the cloud machine now holds, so
	// the UI can say who owns the tree and until when.
	Epoch     int64  `json:"epoch"`
	ExpiresAt int64  `json:"expires_at"`
	Holder    string `json:"holder"`
}

// ReturnSummary is what a return trip did.
type ReturnSummary struct {
	// HandoffID is the id of the bundle rebuilt from the far side's
	// snapshot. It is content-derived like every other bundle id.
	HandoffID string `json:"handoff_id"`
	// Commit is the far side's snapshot commit.
	Commit string `json:"snapshot_commit"`
	Branch string `json:"branch"`
	// Mode is "direct" when the laptop's tree was still exactly the
	// outbound tree, and "side" when it had diverged.
	Mode string `json:"mode"`
	// SideWorktree is where a diverged tree was checked out.
	SideWorktree string `json:"side_worktree,omitempty"`
	DiffPath     string `json:"diff_path,omitempty"`
	Diff         string `json:"diff,omitempty"`
	// Status is the far side's porcelain, captured with the snapshot.
	Status    string `json:"status"`
	Files     int    `json:"files"`
	Untracked int    `json:"untracked"`
	Deletions int    `json:"deletions"`
	Epoch     int64  `json:"epoch"`
}

// Prepared is a published bundle waiting for a cloud turn.
type Prepared struct {
	Ref        CloudRef
	Summary    Summary
	BundlePath string
	// Manifest is kept so a return trip can ask whether the local tree is
	// still exactly the outbound tree without re-reading the bundle.
	Manifest *Manifest
}

// MoverOptions wires a Mover to the process.
type MoverOptions struct {
	// WorkingDir resolves the tree to export for a session. It should
	// return the session's worktree when one exists, else the workspace.
	WorkingDir func(sessionID string) string
	// Runtime records where the session runs. Optional.
	Runtime *sessionruntime.Store
	// Leases is the single-writer lease. Optional only for tests and for
	// a mover that never publishes; a product mover always sets it.
	Leases *sessionruntime.LeaseStore
	// Token returns a GitHub credential for the push, or "". Optional:
	// a repository whose git already has credentials needs none.
	Token func(ctx context.Context) string
	// RemoteURL overrides the push URL. Empty pushes to origin.
	RemoteURL func() string
	// Note appends an attributable line to the session transcript after a
	// return trip. Optional.
	Note func(ctx context.Context, sessionID, text string)
	// Now overrides the clock, for tests.
	Now func() time.Time
}

// Mover publishes session trees to a branch for a cloud machine and brings
// them back.
type Mover struct {
	opts MoverOptions

	mu      sync.Mutex
	pending map[string]*Prepared
}

// NewMover builds a mover. A mover with no WorkingDir callback is valid but
// refuses every move, which is what a remote workspace should get.
func NewMover(opts MoverOptions) *Mover {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Mover{opts: opts, pending: make(map[string]*Prepared)}
}

func (m *Mover) now() time.Time {
	if m.opts.Now != nil {
		return m.opts.Now()
	}
	return time.Now()
}

// MoveToCloud exports the session's dirty tree, publishes it on the
// repository, records the handoff on the session, and returns what travels.
// It does not start a cloud turn: the next prompt for the session does,
// with the published reference attached.
//
// The lease is taken before the first file is hashed. If another holder is
// active -- in practice the cloud machine, because a previous handoff has
// not come back -- this refuses instead of overwriting work that side has
// not returned.
func (m *Mover) MoveToCloud(ctx context.Context, sessionID string) (Summary, error) {
	if m == nil || m.opts.WorkingDir == nil {
		return Summary{}, fmt.Errorf("Handoff needs a local workspace")
	}
	if strings.TrimSpace(sessionID) == "" {
		return Summary{}, fmt.Errorf("Handoff needs a session")
	}
	dir := strings.TrimSpace(m.opts.WorkingDir(sessionID))
	if dir == "" {
		return Summary{}, fmt.Errorf("Cannot find the working tree for this session")
	}

	var lease sessionruntime.Lease
	holder := sessionruntime.LocalHolder()
	if m.opts.Leases != nil {
		var err error
		lease, err = m.opts.Leases.Acquire(ctx, sessionID, holder, sessionruntime.LeaseTTL(0))
		if err != nil {
			return Summary{}, err
		}
	}
	cleanup := func() {
		if m.opts.Leases != nil && lease.Epoch != 0 {
			_ = m.opts.Leases.Release(ctx, sessionID, holder, lease.Epoch)
		}
	}

	tmp, err := os.MkdirTemp("", "star-handoff-")
	if err != nil {
		cleanup()
		return Summary{}, fmt.Errorf("Failed to create the handoff directory: %w", err)
	}
	bundlePath := filepath.Join(tmp, "tree.bundle")
	f, err := os.Create(bundlePath)
	if err != nil {
		_ = os.RemoveAll(tmp)
		cleanup()
		return Summary{}, fmt.Errorf("Failed to create the handoff bundle: %w", err)
	}
	manifest, createErr := Create(ctx, dir, f, Options{})
	closeErr := f.Close()
	if createErr != nil {
		_ = os.RemoveAll(tmp)
		cleanup()
		return Summary{}, fmt.Errorf("Failed to bundle the working tree: %w", createErr)
	}
	if closeErr != nil {
		_ = os.RemoveAll(tmp)
		cleanup()
		return Summary{}, fmt.Errorf("Failed to write the handoff bundle: %w", closeErr)
	}

	// Ownership moves to the cloud machine at the same epoch: nothing the
	// origin already sent becomes stale, and a second local handoff is
	// refused until this one comes back or is reclaimed.
	cloudHolder := sessionruntime.CloudHolder(manifest.HandoffID)
	ttl := sessionruntime.LeaseTTL(bundleSizeOf(bundlePath))
	var leaseRecord LeaseRecord
	if m.opts.Leases != nil {
		transferred, err := m.opts.Leases.Transfer(ctx, sessionID, cloudHolder, lease.Epoch, ttl, sessionruntime.Handoff{
			HandoffID:    manifest.HandoffID,
			Branch:       BranchPrefix + manifest.HandoffID,
			Base:         manifest.Base,
			IndexTree:    manifest.IndexTree,
			WorktreeTree: manifest.WorktreeTree,
		})
		if err != nil {
			_ = os.RemoveAll(tmp)
			cleanup()
			return Summary{}, err
		}
		lease = transferred
		leaseRecord = LeaseRecord{
			HandoffID: manifest.HandoffID,
			Holder:    cloudHolder,
			Epoch:     transferred.Epoch,
			ExpiresAt: transferred.ExpiresAt,
		}
	}

	opts := PublishOptions{Lease: leaseRecord}
	if m.opts.RemoteURL != nil {
		opts.RemoteURL = m.opts.RemoteURL()
	}
	if m.opts.Token != nil {
		opts.Token = m.opts.Token(ctx)
	}
	published, err := Publish(ctx, dir, manifest, bundlePath, opts)
	if err != nil {
		_ = os.RemoveAll(tmp)
		if m.opts.Leases != nil && lease.Epoch != 0 {
			_ = m.opts.Leases.Release(ctx, sessionID, sessionruntime.CloudHolder(manifest.HandoffID), lease.Epoch)
		}
		return Summary{}, err
	}

	summary := Summary{
		HandoffID:   manifest.HandoffID,
		Branch:      published.Branch,
		Base:        manifest.Base,
		SourceHost:  manifest.Source.Hostname,
		Tracked:     manifest.Stats.Tracked,
		Staged:      manifest.Stats.Staged,
		Unstaged:    manifest.Stats.Unstaged,
		Untracked:   manifest.Stats.Untracked,
		Deleted:     manifest.Stats.Deleted,
		Excluded:    manifest.Stats.Ignored,
		BundleBytes: published.BundleBytes,
		Epoch:       leaseRecord.Epoch,
		ExpiresAt:   leaseRecord.ExpiresAt,
		Holder:      cloudHolder,
	}

	prepared := &Prepared{Ref: published.CloudRef, Summary: summary, BundlePath: bundlePath, Manifest: manifest}
	m.mu.Lock()
	if old := m.pending[sessionID]; old != nil && old.BundlePath != "" {
		_ = os.RemoveAll(filepath.Dir(old.BundlePath))
	}
	m.pending[sessionID] = prepared
	m.mu.Unlock()

	if m.opts.Runtime != nil {
		if err := m.opts.Runtime.SetHandoff(ctx, sessionID, manifest.HandoffID, sessionruntime.StateMoving); err != nil {
			return summary, err
		}
		if err := m.opts.Runtime.SetWhere(ctx, sessionID, sessionruntime.WhereCloud); err != nil {
			return summary, err
		}
	}
	return summary, nil
}

// MoveToLocal brings the far side's tree back.
//
// It takes the lease, checks the snapshot's epoch against it, rebuilds a
// normal v1 bundle and applies it. When the local tree is still exactly the
// outbound tree the apply is direct; otherwise the bundle is checked out in
// a side worktree and never overwrites the local edits.
func (m *Mover) MoveToLocal(ctx context.Context, sessionID string) (ReturnSummary, error) {
	if m == nil || m.opts.WorkingDir == nil {
		return ReturnSummary{}, fmt.Errorf("Handoff needs a local workspace")
	}
	if m.opts.Leases == nil {
		return ReturnSummary{}, fmt.Errorf("Handoff needs the ownership lease")
	}
	dir := strings.TrimSpace(m.opts.WorkingDir(sessionID))
	if dir == "" {
		return ReturnSummary{}, fmt.Errorf("Cannot find the working tree for this session")
	}
	lease, err := m.opts.Leases.Get(ctx, sessionID)
	if err != nil {
		return ReturnSummary{}, err
	}
	if !sessionruntime.IsCloudHolder(lease.Holder) {
		return ReturnSummary{}, fmt.Errorf("This session's working tree is already here; there is nothing to bring back")
	}
	if !lease.Active(m.now()) {
		return ReturnSummary{}, fmt.Errorf("%w: the cloud machine's hold on this tree lapsed; reclaim it, then try again", sessionruntime.ErrLeaseExpired)
	}
	// The row is the authority and this side owns it: a handback is proof
	// the holder is alive, so extend the hold while the transfer happens.
	// The sidecar can only be older than the row (a renewal the cloud
	// cannot see), so the snapshot's own expiry is not re-checked here.
	if renewed, err := m.opts.Leases.Renew(ctx, sessionID, lease.Holder, lease.Epoch, sessionruntime.LeaseTTL(0)); err == nil {
		lease = renewed
	}

	commit, err := FetchReturn(ctx, dir, lease.HandoffID)
	if err != nil {
		return ReturnSummary{}, fmt.Errorf("%w: no snapshot for %s reached the repository (%v). Wake the cloud session once so its resume step snapshots the tree; if that already happened, the cloud machine's git credential cannot push", ErrNoReturn, lease.HandoffID, err)
	}
	snap, err := ReadReturnSnapshot(ctx, dir, commit)
	if err != nil {
		return ReturnSummary{}, err
	}
	// The snapshot has to describe the handoff this session holds. The
	// branch name comes from the lease, but the commit's own sidecar is
	// what the bundle is rebuilt from, so a cross-wired or corrupt branch
	// is refused rather than applied.
	if snap.HandoffID != lease.HandoffID {
		return ReturnSummary{}, fmt.Errorf("%w: the snapshot names handoff %s, this session holds %s", ErrCorrupt, snap.HandoffID, lease.HandoffID)
	}
	// A snapshot from a checkout created for this wake-up carries only the
	// outbound bundle. Applying it would report the laptop's own copy as
	// the cloud machine's work, and a user reading the success toast would
	// believe their cloud edits came home when the machine never had them.
	if snap.OutboundOnly {
		return ReturnSummary{}, fmt.Errorf("%w: the cloud machine's tree is exactly the copy already on this laptop, so there is no cloud work to bring back", ErrNoCloudWork)
	}
	if !returnEpochCurrent(lease.Epoch, snap.Lease.Epoch) {
		return ReturnSummary{}, fmt.Errorf("%w: snapshot epoch %d, session epoch %d", sessionruntime.ErrLeaseStale, snap.Lease.Epoch, lease.Epoch)
	}
	if snap.Lease.Holder != lease.Holder {
		return ReturnSummary{}, fmt.Errorf("%w: snapshot holder %q, session holder %q", sessionruntime.ErrLeaseHeld, snap.Lease.Holder, lease.Holder)
	}

	bundle, manifest, err := BuildReturnBundle(ctx, dir, snap)
	if err != nil {
		return ReturnSummary{}, err
	}

	// Divergence is a manifest comparison, not git status: an untracked
	// file created locally after the handoff is still a divergence.
	head, indexTree, worktreeTree, err := LocalTrees(ctx, dir)
	if err != nil {
		return ReturnSummary{}, err
	}
	direct := head == lease.Base && indexTree == lease.IndexTree && worktreeTree == lease.WorktreeTree

	summary := ReturnSummary{
		HandoffID: manifest.HandoffID,
		Commit:    commit,
		Branch:    snap.Branch,
		Status:    strings.TrimRight(snap.Status, "\n"),
		Files:     manifest.Stats.Tracked,
		Untracked: manifest.Stats.Untracked,
		Deletions: manifest.Stats.Deleted,
		Epoch:     lease.Epoch,
	}
	readOpts := ApplyOptions{ExpectID: manifest.HandoffID}
	if direct {
		summary.Mode = "direct"
		// The local tree is the exported tree, so it is dirty by
		// definition and Apply's clean check does not apply. Force is
		// safe here only because the trees were compared above.
		readOpts.Force = true
		if _, err := Apply(ctx, bytes.NewReader(bundle), dir, readOpts); err != nil {
			return summary, err
		}
	} else {
		summary.Mode = "side"
		side, err := AddSideWorktree(ctx, dir, sessionID, manifest.HandoffID, lease.Base)
		if err != nil {
			return summary, err
		}
		summary.SideWorktree = side
		if _, err := Apply(ctx, bytes.NewReader(bundle), side, readOpts); err != nil {
			return summary, err
		}
		summary.Diff = TreeDiff(ctx, dir, side, 240)
		if summary.Diff != "" {
			path := SideWorktreeDiffPath(side)
			if werr := os.WriteFile(path, []byte(summary.Diff), 0o644); werr == nil {
				summary.DiffPath = path
			}
		}
	}

	if m.opts.Runtime != nil {
		if err := m.opts.Runtime.SetLocalHandoff(ctx, sessionID, manifest.HandoffID); err != nil {
			return summary, err
		}
	}
	// The tree is home: release the cloud machine's hold so the laptop can
	// publish again.
	if err := m.opts.Leases.Release(ctx, sessionID, lease.Holder, lease.Epoch); err != nil {
		return summary, err
	}
	if m.opts.Note != nil {
		where := "directly into the session tree"
		if summary.Mode == "side" {
			where = "into the side worktree " + summary.SideWorktree + " (your local edits were left alone)"
		}
		m.opts.Note(ctx, sessionID, fmt.Sprintf("Picked up work from the cloud machine (handoff `%s`) %s.", summary.HandoffID, where))
	}
	return summary, nil
}

// returnEpochCurrent reports whether a snapshot's lease epoch still
// describes the hold this machine granted. The far side snapshots one
// epoch past the handoff it was given (the tree it saw is the one after
// the hold began), so both the handed-out epoch and the one past it are
// current; anything else is a superseded or foreign hold and is refused.
func returnEpochCurrent(sessionEpoch, snapshotEpoch int64) bool {
	return snapshotEpoch == sessionEpoch || snapshotEpoch == sessionEpoch+1
}

// ReturnCommit returns the newest return snapshot commit for the session's
// handoff, or "" when there is none. It never applies anything. A caller
// that is about to ask the cloud side to snapshot compares the commit
// before and after: an unchanged commit means no snapshot was taken, and a
// snapshot from an earlier wake is never mistaken for a fresh one.
func (m *Mover) ReturnCommit(ctx context.Context, sessionID string) string {
	if m == nil || m.opts.Leases == nil || m.opts.WorkingDir == nil {
		return ""
	}
	lease, err := m.opts.Leases.Get(ctx, sessionID)
	if err != nil || lease.HandoffID == "" {
		return ""
	}
	dir := strings.TrimSpace(m.opts.WorkingDir(sessionID))
	if dir == "" {
		return ""
	}
	commit, err := FetchReturn(ctx, dir, lease.HandoffID)
	if err != nil {
		return ""
	}
	return commit
}

// Reclaim takes the working tree back on this machine without importing
// anything, and bumps the lease epoch so any bundle already in flight is
// refused instead of overwriting the local edits.
func (m *Mover) Reclaim(ctx context.Context, sessionID string) (sessionruntime.Lease, error) {
	if m == nil || m.opts.Leases == nil {
		return sessionruntime.Lease{}, fmt.Errorf("Handoff needs the ownership lease")
	}
	lease, err := m.opts.Leases.Reclaim(ctx, sessionID, sessionruntime.LocalHolder())
	if err != nil {
		return sessionruntime.Lease{}, err
	}
	m.Clear(sessionID)
	if m.opts.Runtime != nil {
		if err := m.opts.Runtime.SetWhere(ctx, sessionID, sessionruntime.WhereLocal); err != nil {
			return lease, err
		}
	}
	if m.opts.Note != nil {
		m.opts.Note(ctx, sessionID, fmt.Sprintf("Reclaimed this session's working tree on this machine (epoch %d). Any cloud copy of it is now stale and will be refused.", lease.Epoch))
	}
	return lease, nil
}

// RenewLease extends a cloud hold while that machine is actually taking
// turns. Without it the lease would expire after the TTL even though the
// holder is alive and working; with it the expiry means "the holder stopped
// talking to us", which is what it should mean.
func (m *Mover) RenewLease(ctx context.Context, sessionID string) {
	if m == nil || m.opts.Leases == nil || sessionID == "" {
		return
	}
	lease, err := m.opts.Leases.Get(ctx, sessionID)
	if err != nil || !sessionruntime.IsCloudHolder(lease.Holder) || !lease.Active(m.now()) {
		return
	}
	_, _ = m.opts.Leases.Renew(ctx, sessionID, lease.Holder, lease.Epoch, sessionruntime.LeaseTTL(0))
}

// ReclaimTree is Reclaim for callers that only need success or failure.
func (m *Mover) ReclaimTree(ctx context.Context, sessionID string) error {
	_, err := m.Reclaim(ctx, sessionID)
	return err
}

// Lease returns the session's ownership record.
func (m *Mover) Lease(ctx context.Context, sessionID string) (sessionruntime.Lease, error) {
	if m == nil || m.opts.Leases == nil {
		return sessionruntime.Lease{}, sessionruntime.ErrLeaseNotFound
	}
	return m.opts.Leases.Get(ctx, sessionID)
}

// CloudRef rebuilds the published reference from the durable lease record,
// so a restarted Star can still attach the handoff to the next cloud turn.
func (m *Mover) CloudRef(ctx context.Context, sessionID string) (CloudRef, bool) {
	if m == nil {
		return CloudRef{}, false
	}
	m.mu.Lock()
	prepared := m.pending[sessionID]
	m.mu.Unlock()
	if prepared != nil {
		return prepared.Ref, true
	}
	if m.opts.Leases == nil || m.opts.WorkingDir == nil {
		return CloudRef{}, false
	}
	lease, err := m.opts.Leases.Get(ctx, sessionID)
	if err != nil || lease.HandoffID == "" || lease.Branch == "" {
		return CloudRef{}, false
	}
	dir := m.opts.WorkingDir(sessionID)
	repoURL := ""
	if m.opts.RemoteURL != nil {
		repoURL = m.opts.RemoteURL()
	}
	if repoURL == "" {
		if r, err := openRepo(ctx, dir); err == nil {
			repoURL, _ = r.git(ctx, nil, "remote", "get-url", "origin")
		}
	}
	if repoURL == "" {
		return CloudRef{}, false
	}
	return CloudRef{
		HandoffID:  lease.HandoffID,
		Branch:     lease.Branch,
		Base:       lease.Base,
		IndexTree:  lease.IndexTree,
		RepoURL:    repoURL,
		SourceHost: sessionruntime.MachineLabel(),
	}, true
}

// Pending returns the published bundle a cloud turn should attach, if any.
func (m *Mover) Pending(sessionID string) (Prepared, bool) {
	if m == nil {
		return Prepared{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	prepared := m.pending[sessionID]
	if prepared == nil {
		return Prepared{}, false
	}
	return *prepared, true
}

// Clear forgets a published bundle, e.g. when the session is deleted.
func (m *Mover) Clear(sessionID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	prepared := m.pending[sessionID]
	delete(m.pending, sessionID)
	m.mu.Unlock()
	if prepared != nil && prepared.BundlePath != "" {
		_ = os.RemoveAll(filepath.Dir(prepared.BundlePath))
	}
}

// Forget removes every durable trace of a deleted session's handoff.
func (m *Mover) Forget(ctx context.Context, sessionID string) {
	m.Clear(sessionID)
	if m != nil && m.opts.Leases != nil {
		_ = m.opts.Leases.Delete(ctx, sessionID)
	}
}

// bundleSizeOf reports a bundle file's size, or zero when it cannot be
// read. The size only tunes the lease expiry.
func bundleSizeOf(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// IsLeaseError reports whether err is one of the ownership refusals the UI
// should explain rather than label as a crash.
func IsLeaseError(err error) bool {
	return errors.Is(err, sessionruntime.ErrLeaseHeld) ||
		errors.Is(err, sessionruntime.ErrLeaseStale) ||
		errors.Is(err, sessionruntime.ErrLeaseExpired) ||
		errors.Is(err, sessionruntime.ErrLeaseNotFound)
}
