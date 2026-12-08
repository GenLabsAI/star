package handoff

// Mover is the product-side handoff: it bundles the session's tree,
// publishes it where a cloud machine can fetch it, and keeps the result
// until the next cloud turn picks it up.
//
// It deliberately does not talk to the cloud API. The cloud leg already
// exists (internal/cloud) and only needs the reference; keeping the two
// apart means a handoff is testable without an account and a cloud turn is
// testable without a bundle.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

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
}

// Prepared is a published bundle waiting for a cloud turn.
type Prepared struct {
	Ref        CloudRef
	Summary    Summary
	BundlePath string
}

// MoverOptions wires a Mover to the process.
type MoverOptions struct {
	// WorkingDir resolves the tree to export for a session. It should
	// return the session's worktree when one exists, else the workspace.
	WorkingDir func(sessionID string) string
	// Runtime records where the session runs. Optional.
	Runtime *sessionruntime.Store
	// Token returns a GitHub credential for the push, or "". Optional:
	// a repository whose git already has credentials needs none.
	Token func(ctx context.Context) string
	// RemoteURL overrides the push URL. Empty pushes to origin.
	RemoteURL func() string
}

// Mover publishes session trees to a branch for a cloud machine.
type Mover struct {
	opts MoverOptions

	mu      sync.Mutex
	pending map[string]*Prepared
}

// NewMover builds a mover. A mover with no WorkingDir callback is valid but
// refuses every move, which is what a remote workspace should get.
func NewMover(opts MoverOptions) *Mover {
	return &Mover{opts: opts, pending: make(map[string]*Prepared)}
}

// MoveToCloud exports the session's dirty tree, publishes it on the
// repository, records the handoff on the session, and returns what travels.
// It does not start a cloud turn: the next prompt for the session does,
// with the published reference attached.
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

	tmp, err := os.MkdirTemp("", "star-handoff-")
	if err != nil {
		return Summary{}, fmt.Errorf("Failed to create the handoff directory: %w", err)
	}
	bundlePath := filepath.Join(tmp, "tree.bundle")
	f, err := os.Create(bundlePath)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return Summary{}, fmt.Errorf("Failed to create the handoff bundle: %w", err)
	}
	manifest, createErr := Create(ctx, dir, f, Options{})
	closeErr := f.Close()
	if createErr != nil {
		_ = os.RemoveAll(tmp)
		return Summary{}, fmt.Errorf("Failed to bundle the working tree: %w", createErr)
	}
	if closeErr != nil {
		_ = os.RemoveAll(tmp)
		return Summary{}, fmt.Errorf("Failed to write the handoff bundle: %w", closeErr)
	}

	opts := PublishOptions{}
	if m.opts.RemoteURL != nil {
		opts.RemoteURL = m.opts.RemoteURL()
	}
	if m.opts.Token != nil {
		opts.Token = m.opts.Token(ctx)
	}
	published, err := Publish(ctx, dir, manifest, bundlePath, opts)
	if err != nil {
		_ = os.RemoveAll(tmp)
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
	}

	prepared := &Prepared{Ref: published.CloudRef, Summary: summary, BundlePath: bundlePath}
	m.mu.Lock()
	if old := m.pending[sessionID]; old != nil && old.BundlePath != "" {
		_ = os.RemoveAll(filepath.Dir(old.BundlePath))
	}
	m.pending[sessionID] = prepared
	m.mu.Unlock()

	if m.opts.Runtime != nil {
		// The handoff row is also the move: the session now runs in the
		// cloud, and there is no write that moves it back.
		if err := m.opts.Runtime.SetHandoff(ctx, sessionID, manifest.HandoffID, sessionruntime.StateMoving); err != nil {
			return summary, err
		}
	}
	return summary, nil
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
