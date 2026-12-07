// Package handoff moves a dirty working tree between two machines as a
// binary bundle.
//
// A bundle is an uncompressed tar with three sections: a git pack holding
// the objects of the source's staged and working trees (thin, so unchanged
// files cost nothing), a tar of the untracked files and directory modes, and
// a manifest carrying a sha256 for every file and for each section. The
// bundle is addressed by a content-derived handoff_id, so both sides can
// name the same payload without trusting the wire.
//
// The split this serves is the one the local/cloud design proposes: a
// session has a transcript (moves verbatim), context (derived, rehydrated
// on the far side) and environment (recreated, never moved). This package
// moves only the working tree: file contents, modes, and the staged versus
// unstaged split. It does not move history, and it deliberately leaves
// gitignored files behind.
package handoff

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// FormatVersion is the manifest schema version this package writes. A
// reader refuses any other version rather than guessing.
const FormatVersion = 1

// Bundle section names, in the order they are written.
const (
	// SectionPack holds the git objects of the working tree and the index.
	SectionPack = "tree.pack"
	// SectionUntracked holds a tar of untracked files and every directory
	// mode worth restoring.
	SectionUntracked = "untracked.tar"
	// SectionManifest is the JSON manifest, written last because it
	// describes the sections before it.
	SectionManifest = "manifest.json"
)

// idPrefix marks a handoff id in logs and branch names.
const idPrefix = "ho_"

// Sentinel errors. Callers match these with errors.Is; the wrapped text
// names the files or commits involved.
var (
	// ErrCorrupt means the bundle failed verification: a section digest,
	// a file hash, the manifest id or the manifest itself did not check
	// out.
	ErrCorrupt = errors.New("handoff: bundle is corrupt")
	// ErrUnsupported means the bundle was written by a format version
	// this package does not understand.
	ErrUnsupported = errors.New("handoff: unsupported bundle format")
	// ErrTargetDirty means the far side already has uncommitted work.
	ErrTargetDirty = errors.New("handoff: target worktree is dirty")
	// ErrTargetNotRepo means the far side is not a git worktree.
	ErrTargetNotRepo = errors.New("handoff: target is not a git worktree")
	// ErrBaseMismatch means the far side lacks the commit the bundle is a
	// delta against.
	ErrBaseMismatch = errors.New("handoff: target does not have the base commit")
	// ErrConcurrentChange means the source tree moved while it was being
	// bundled, so the bundle describes no single point in time.
	ErrConcurrentChange = errors.New("handoff: source tree changed while bundling")
	// ErrVerify means a tree was written but does not match the manifest.
	ErrVerify = errors.New("handoff: tree does not match manifest")
	// ErrTreeChanged means the local tree moved between the moment a
	// return compared it with the outbound tree and the moment it was
	// about to be overwritten.
	ErrTreeChanged = errors.New("handoff: local tree changed before the apply")
	// ErrSideWorktreeNotOwned means a directory at the side worktree path
	// exists but this code did not record creating it.
	ErrSideWorktreeNotOwned = errors.New("handoff: side worktree was not created by this handoff")
	// ErrSideWorktreeDirty means the recorded side worktree holds changes
	// that have not been reconciled.
	ErrSideWorktreeDirty = errors.New("handoff: side worktree holds unreconciled work")
)

// Kind is the kind of filesystem object a bundle entry describes.
type Kind string

// Entry kinds.
const (
	KindFile    Kind = "file"
	KindSymlink Kind = "symlink"
	KindDir     Kind = "dir"
)

// Entry is one file, symlink or directory in a bundle.
type Entry struct {
	// Path is slash-separated and relative to the worktree root.
	Path string `json:"path"`
	// Kind is the kind of object on disk.
	Kind Kind `json:"kind"`
	// Mode is the permission bits actually on disk, not git's
	// approximation of them. A 0600 secret and a 0644 file are both
	// 100644 to git; here they stay distinct.
	Mode uint32 `json:"mode"`
	// Size is the number of content bytes.
	Size int64 `json:"size"`
	// SHA256 is the hex digest of the content (for a symlink, of its
	// target string).
	SHA256 string `json:"sha256"`
	// OID is the git blob id of a tracked file or symlink. Empty for
	// untracked entries, which travel in the untracked tar instead.
	OID string `json:"oid,omitempty"`
}

// Section is one payload section of a bundle, with the digest the far side
// checks before reading it.
type Section struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Source records where and when a bundle was cut. It is informational: it
// is deliberately not part of the handoff id, because the id names the
// payload, not the machine that produced it.
type Source struct {
	Hostname string `json:"hostname,omitempty"`
	User     string `json:"user,omitempty"`
	Worktree string `json:"worktree,omitempty"`
	Git      string `json:"git,omitempty"`
}

// Stats is a summary of the dirty state a bundle carries.
type Stats struct {
	Tracked   int   `json:"tracked"`
	Staged    int   `json:"staged"`
	Unstaged  int   `json:"unstaged"`
	Untracked int   `json:"untracked"`
	Deleted   int   `json:"deleted"`
	Dirs      int   `json:"dirs"`
	Ignored   int   `json:"ignored_skipped"`
	Bytes     int64 `json:"bytes"`
	Bundle    int64 `json:"bundle_bytes"`
	Pack      int64 `json:"pack_bytes"`
	Untarred  int64 `json:"untracked_bytes"`
}

// Manifest is the index of a bundle: what the far side applies, and the
// hashes it verifies afterwards.
type Manifest struct {
	Version   int    `json:"version"`
	HandoffID string `json:"handoff_id"`
	Source    Source `json:"source"`
	// Base is the commit both sides share. The pack is a delta against
	// it; an empty Base means the source had no commits yet.
	Base string `json:"base_commit,omitempty"`
	// Full marks a self-contained pack: the target does not need the base
	// commit, at the cost of carrying every unchanged byte.
	Full bool `json:"full_pack,omitempty"`
	// IndexTree is the source index as a git tree, so the far side can
	// restore which changes were staged.
	IndexTree string `json:"index_tree"`
	// WorktreeTree is the tracked working tree as a git tree.
	WorktreeTree string `json:"worktree_tree"`
	// Tracked is every file and symlink that exists in the worktree and
	// is tracked (in the index or in the index tree).
	Tracked []Entry `json:"tracked"`
	// Deleted lists tracked paths that are absent from the worktree, so
	// the far side removes them.
	Deleted []string `json:"deleted"`
	// Untracked lists files and symlinks that git does not track, carried
	// in the untracked tar.
	Untracked []Entry `json:"untracked"`
	// Dirs lists every directory worth restoring a mode for, including
	// empty ones.
	Dirs []Entry `json:"dirs"`
	// IgnoredSkipped names some of the gitignored paths left behind, so
	// their absence is visible rather than silent.
	IgnoredSkipped []string  `json:"ignored_skipped,omitempty"`
	Sections       []Section `json:"sections"`
	Stats          Stats     `json:"stats"`
	// Status is the porcelain of the working tree this manifest describes,
	// captured while the tree was being read. A publish ships it as
	// status.txt so the far side verifies its result against the tree the
	// bundle actually carries, not a later reading of the source. It is
	// derived from the trees, so it is not part of the handoff id.
	Status string `json:"status,omitempty"`
	// Warnings are things the bundler noticed but did not fail on.
	Warnings []string `json:"warnings,omitempty"`
}

// digestView is the part of a manifest the handoff id is derived from: the
// payload and the trees it rebuilds, nothing about the machine or the clock.
// The same dirty tree bundled twice yields the same id.
type digestView struct {
	Version      int       `json:"version"`
	Base         string    `json:"base_commit"`
	Full         bool      `json:"full_pack"`
	IndexTree    string    `json:"index_tree"`
	WorktreeTree string    `json:"worktree_tree"`
	Tracked      []Entry   `json:"tracked"`
	Deleted      []string  `json:"deleted"`
	Untracked    []Entry   `json:"untracked"`
	Dirs         []Entry   `json:"dirs"`
	Sections     []Section `json:"sections"`
}

// ComputeID derives the content address of a manifest. It covers the
// payload, not the provenance: two machines that bundle the same dirty tree
// agree on the id, and any change to a file, a mode or a section digest
// changes it.
func ComputeID(m *Manifest) (string, error) {
	view := digestView{
		Version:      m.Version,
		Base:         m.Base,
		Full:         m.Full,
		IndexTree:    m.IndexTree,
		WorktreeTree: m.WorktreeTree,
		Tracked:      m.Tracked,
		Deleted:      m.Deleted,
		Untracked:    m.Untracked,
		Dirs:         m.Dirs,
		Sections:     m.Sections,
	}
	b, err := json.Marshal(view)
	if err != nil {
		return "", fmt.Errorf("handoff: encode manifest for id: %w", err)
	}
	sum := sha256.Sum256(b)
	return idPrefix + hex.EncodeToString(sum[:16]), nil
}

// VerifyID recomputes the handoff id and compares it to the manifest's. A
// manifest cannot authenticate itself, but because the id is derived from
// every field that matters, a recomputation catches a manifest that was
// edited in flight as long as the expected id came from somewhere else (a
// log line, a branch name, the handoff record).
func (m *Manifest) VerifyID() error {
	want, err := ComputeID(m)
	if err != nil {
		return err
	}
	if want != m.HandoffID {
		return fmt.Errorf("%w: handoff_id is %s but the payload hashes to %s", ErrCorrupt, m.HandoffID, want)
	}
	return nil
}

// ReadManifest returns the manifest of a bundle without applying it, so a
// far side can inspect an id, a base commit or a file list before deciding
// to take the bundle at all.
func ReadManifest(r io.Reader) (*Manifest, error) {
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: read bundle: %w", ErrCorrupt, err)
		}
		if hdr.Name != SectionManifest {
			continue
		}
		if hdr.Size > 64<<20 {
			return nil, fmt.Errorf("%w: manifest is %d bytes", ErrCorrupt, hdr.Size)
		}
		var m Manifest
		if err := json.NewDecoder(io.LimitReader(tr, hdr.Size)).Decode(&m); err != nil {
			return nil, fmt.Errorf("%w: parse manifest: %w", ErrCorrupt, err)
		}
		if m.Version != FormatVersion {
			return nil, fmt.Errorf("%w: version %d, want %d", ErrUnsupported, m.Version, FormatVersion)
		}
		return &m, nil
	}
	return nil, fmt.Errorf("%w: bundle has no %s", ErrCorrupt, SectionManifest)
}

// Section returns the section digest recorded for a name.
func (m *Manifest) Section(name string) (Section, bool) {
	for _, s := range m.Sections {
		if s.Name == name {
			return s, true
		}
	}
	return Section{}, false
}

// Paths returns every path the bundle controls, for reporting.
func (m *Manifest) Paths() []string {
	out := make([]string, 0, len(m.Tracked)+len(m.Untracked)+len(m.Deleted)+len(m.Dirs))
	for _, e := range m.Tracked {
		out = append(out, e.Path)
	}
	for _, e := range m.Untracked {
		out = append(out, e.Path)
	}
	for _, e := range m.Dirs {
		out = append(out, e.Path)
	}
	out = append(out, m.Deleted...)
	return out
}
