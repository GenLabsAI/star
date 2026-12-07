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
	"log/slog"
	"os"
	"path/filepath"
	"sort"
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
	// PreImage is the bundle of this tree as it was before an in-place
	// apply overwrote it. A failed apply is rolled back from it, and the
	// path stays available if the user wants the old bytes afterwards.
	PreImage string `json:"pre_image,omitempty"`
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

	// afterLease runs after a return has read the lease and before it
	// renews it. Tests use it to land a reclaim inside that window.
	afterLease func()
	// beforeApply runs inside the in-place apply, after the pre-image is
	// saved and before the local trees are re-read. Tests use it to change
	// the tree in the window the re-check exists to close.
	beforeApply func()
	// applyHook runs inside the in-place apply. Tests use it to fail the
	// apply after the worktree has been changed.
	applyHook func(ApplyStage) error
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
			SessionID: sessionID,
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

	// The branch and the lease are the state that matters; the runtime row
	// only labels the session. A publish that succeeded must not be
	// reported as a failure, because a retry is then refused with
	// "held by the cloud machine" for a handoff the user believes never
	// started.
	if m.opts.Runtime != nil {
		if err := m.opts.Runtime.SetHandoff(ctx, sessionID, manifest.HandoffID, sessionruntime.StateMoving); err != nil {
			slog.Warn("Published the handoff but failed to record it", "session", sessionID, "handoff", manifest.HandoffID, "error", err)
		} else if err := m.opts.Runtime.SetWhere(ctx, sessionID, sessionruntime.WhereCloud); err != nil {
			slog.Warn("Published the handoff but failed to record where it runs", "session", sessionID, "handoff", manifest.HandoffID, "error", err)
		}
	}
	return summary, nil
}

// MoveToLocal brings the far side's tree back.
//
// It takes the lease, checks the snapshot's epoch against it, rebuilds a
// normal v1 bundle and applies it. When the local tree is still exactly the
// outbound tree the apply is direct; otherwise the bundle is checked out in
// a side worktree and never overwrites the local edits. A side-mode return
// keeps the cloud machine's hold: the session's tree is still the user's and
// nothing has been reconciled, so marking it local would be a false home.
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
	if m.opts.afterLease != nil {
		m.opts.afterLease()
	}
	// The row is the authority and this side owns it: a handback is proof
	// the holder is alive, so extend the hold while the transfer happens.
	// The sidecar can only be older than the row (a renewal the cloud
	// cannot see), so the snapshot's own expiry is not re-checked here.
	//
	// A failure here is not noise: it means the row no longer says
	// "cloud holds this at epoch E". Reclaim is the common cause, and
	// continuing would install a tree the user reclaimed, silently
	// undoing the reclaim. The refusal is the point.
	renewed, err := m.opts.Leases.Renew(ctx, sessionID, lease.Holder, lease.Epoch, sessionruntime.LeaseTTL(0))
	if err != nil {
		return ReturnSummary{}, fmt.Errorf("Refusing to apply the return: %w. Nothing was applied here; your local tree is unchanged", err)
	}
	lease = renewed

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
	// The lease identity is the session, not the content id. The id is
	// derived from the payload alone, so two sessions that handed off
	// byte-identical trees share the handoff id, the branch and the epoch
	// sequence. Without this check one session's Bring Back accepts the
	// other's cloud tree and reports it as its own.
	if snap.Lease.SessionID != sessionID {
		return ReturnSummary{}, fmt.Errorf("%w: the snapshot belongs to session %q, this session is %q; the cloud copy was published for a different session, so it is not applied", sessionruntime.ErrLeaseHeld, snap.Lease.SessionID, sessionID)
	}
	// A snapshot from a checkout created for this wake-up carries only the
	// outbound bundle. Applying it would report the laptop's own copy as
	// the cloud machine's work, and a user reading the success toast would
	// believe their cloud edits came home when the machine never had them.
	if snap.OutboundOnly {
		return ReturnSummary{}, fmt.Errorf("%w: the cloud machine's tree is exactly the copy already on this laptop, so there is no cloud work to bring back", ErrNoCloudWork)
	}
	if !returnEpochCurrent(lease.Epoch, snap.Lease.Epoch) {
		return ReturnSummary{}, fmt.Errorf("%w: snapshot epoch %d, session epoch %d; wake the cloud machine once so it snapshots this hold", sessionruntime.ErrLeaseStale, snap.Lease.Epoch, lease.Epoch)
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
	if m.opts.applyHook != nil {
		readOpts.Hook = m.opts.applyHook
	}
	if direct {
		summary.Mode = "direct"
		// The local tree is the exported tree, so it is dirty by
		// definition and Apply's clean check does not apply. Force is
		// safe here only because the trees were compared above *and*
		// because this tree is saved before the first rename: a failure
		// or a deadline after the first overwrite is recoverable, not
		// a half-cloud tree with the user's bytes gone.
		pre, preManifest, err := m.savePreImage(ctx, dir, manifest.HandoffID)
		if err != nil {
			return summary, fmt.Errorf("Refusing to bring the tree back over this one: could not save a copy of it first (%w)", err)
		}
		summary.PreImage = pre
		if m.opts.beforeApply != nil {
			m.opts.beforeApply()
		}
		// The comparison above is only as good as the moment it ran. A
		// concurrent edit, a build or another process can change the tree
		// in the time the fetch and the pre-image took, and a Force apply
		// cannot notice: the result matches the manifest exactly. Re-read
		// the trees immediately before the install loop and refuse by name
		// if they moved, rather than recover a loss the pre-image only
		// makes possible to undo.
		headNow, indexNow, worktreeNow, err := LocalTrees(ctx, dir)
		if err != nil {
			return summary, err
		}
		if headNow != head || indexNow != indexTree || worktreeNow != worktreeTree {
			return summary, fmt.Errorf("%w: the session tree changed after it was compared with the outbound tree, so applying the cloud tree would overwrite that change. Nothing was applied here; your local tree is unchanged. Run Bring Back again to reconcile", ErrTreeChanged)
		}
		readOpts.Force = true
		if _, err := Apply(ctx, bytes.NewReader(bundle), dir, readOpts); err != nil {
			return summary, m.rollback(ctx, dir, pre, preManifest, manifest, err)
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

	// Only a direct return puts the cloud tree in the session's own tree. A
	// side-mode return leaves the local tree exactly as it was and the cloud
	// copy in a side worktree, so the session must not claim the work is
	// home: neither the lease nor the runtime row would be true, and a
	// second Hand Off to Cloud would publish the laptop's tree while the
	// cloud work was still unreconciled.
	if summary.Mode == "direct" {
		if m.opts.Runtime != nil {
			if err := m.opts.Runtime.SetLocalHandoff(ctx, sessionID, manifest.HandoffID); err != nil {
				return summary, err
			}
		}
		// The tree is home: release the cloud machine's hold so the laptop
		// can publish again.
		if err := m.opts.Leases.Release(ctx, sessionID, lease.Holder, lease.Epoch); err != nil {
			return summary, err
		}
	}
	if m.opts.Note != nil {
		if summary.Mode == "side" {
			m.opts.Note(ctx, sessionID, fmt.Sprintf("The cloud machine's tree for handoff `%s` was not applied to the session tree: it is in the side worktree %s because the local tree had diverged. Your local edits were left alone, and the cloud machine still holds the handoff until you reconcile it or reclaim.", summary.HandoffID, summary.SideWorktree))
		} else {
			m.opts.Note(ctx, sessionID, fmt.Sprintf("Picked up work from the cloud machine (handoff `%s`) directly into the session tree.", summary.HandoffID))
		}
	}
	return summary, nil
}

// returnEpochCurrent reports whether a snapshot's lease epoch is the one
// that describes this hold. return.sh stamps every snapshot exactly one
// past the hold it was given, because the tree it saw is the tree after the
// hold began. Nothing else is current: an epoch equal to the session's own
// can only belong to a *previous* hold of the same content (a snapshot the
// old clear never removed), so accepting it is how a predecessor's tree
// gets applied as this hold's return.
func returnEpochCurrent(sessionEpoch, snapshotEpoch int64) bool {
	return snapshotEpoch == sessionEpoch+1
}

// preImageKeep is how many pre-images a checkout keeps. One is written per
// in-place apply; the newest few recover a mistake without letting a
// long-lived checkout grow forever.
const preImageKeep = 5

// savePreImage writes the current dirty tree to a bundle inside .git before
// an in-place apply replaces it. It is the recovery point every overwriting
// path needs: without it, a failure after the first rename leaves a
// half-applied tree and the bytes that were there are gone.
func (m *Mover) savePreImage(ctx context.Context, dir, handoffID string) (string, *Manifest, error) {
	r, err := openRepo(ctx, dir)
	if err != nil {
		return "", nil, err
	}
	keep := filepath.Join(r.gitDir, "star-handoff")
	if err := os.MkdirAll(keep, 0o755); err != nil {
		return "", nil, err
	}
	path := filepath.Join(keep, fmt.Sprintf("pre-apply-%d-%s.tar", m.now().UnixNano(), sanitizeSegment(handoffID)))
	f, err := os.Create(path)
	if err != nil {
		return "", nil, err
	}
	manifest, createErr := Create(ctx, dir, f, Options{})
	closeErr := f.Close()
	if createErr != nil || closeErr != nil {
		_ = os.Remove(path)
		if createErr != nil {
			return "", nil, createErr
		}
		return "", nil, closeErr
	}
	prunePreImages(keep)
	return path, manifest, nil
}

// prunePreImages keeps the newest pre-apply bundles. The names start with
// nanoseconds, so lexical order is age order.
func prunePreImages(dir string) {
	matches, err := filepath.Glob(filepath.Join(dir, "pre-apply-*.tar"))
	if err != nil || len(matches) <= preImageKeep {
		return
	}
	sort.Strings(matches)
	for _, old := range matches[:len(matches)-preImageKeep] {
		_ = os.Remove(old)
	}
}

// rollback restores the pre-image after a failed in-place apply and returns
// the error the user should see. The restore runs on a context the caller's
// cancellation cannot cut short: the apply may have failed *because* ctx
// expired, and the bytes on disk still have to come back.
func (m *Mover) rollback(ctx context.Context, dir, preImage string, preManifest, applied *Manifest, applyErr error) error {
	if preImage == "" {
		return fmt.Errorf("%w. No copy of the previous tree was saved, so check the paths the failure names before continuing", applyErr)
	}
	f, openErr := os.Open(preImage)
	if openErr == nil {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		// The failed apply may have created paths the pre-image does not
		// know about. Remove them first, or the restored tree would be the
		// old tree plus part of the cloud one.
		removeExtraPaths(dir, applied, preManifest)
		_, rerr := Apply(rctx, f, dir, ApplyOptions{Force: true})
		cancel()
		_ = f.Close()
		if rerr == nil {
			return fmt.Errorf("%w. The tree was rolled back from the copy saved before the apply (%s), so nothing was lost", applyErr, preImage)
		}
		openErr = rerr
	}
	return fmt.Errorf("%w. The copy saved before the apply could not be restored automatically (%v); it is at %s and holds the tree as it was", applyErr, openErr, preImage)
}

// removeExtraPaths deletes every path the interrupted apply could have
// created that the pre-image does not contain. Files go first (deepest
// first), then directories, so a directory emptied by the file pass can be
// removed whole.
func removeExtraPaths(dir string, applied, pre *Manifest) {
	if applied == nil {
		return
	}
	known := make(map[string]struct{}, len(pre.Tracked)+len(pre.Untracked)+len(pre.Dirs))
	for _, group := range [][]Entry{pre.Tracked, pre.Untracked, pre.Dirs} {
		for _, e := range group {
			known[e.Path] = struct{}{}
		}
	}
	var files, dirs []string
	for _, group := range [][]Entry{applied.Tracked, applied.Untracked} {
		for _, e := range group {
			if _, ok := known[e.Path]; !ok {
				files = append(files, e.Path)
			}
		}
	}
	for _, e := range applied.Dirs {
		if _, ok := known[e.Path]; !ok {
			dirs = append(dirs, e.Path)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	for _, p := range files {
		_ = os.Remove(filepath.Join(dir, filepath.FromSlash(p)))
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, p := range dirs {
		_ = os.RemoveAll(filepath.Join(dir, filepath.FromSlash(p)))
	}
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
