package handoff

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ApplyStage names the points an apply reaches, so a caller (in practice a
// test) can fail it after the worktree has already been touched.
type ApplyStage string

// Apply stages.
const (
	// ApplyStageInstalled is after every rename and deletion, before the
	// index is restored and the tree verified. A failure here is exactly
	// the half-applied state a rollback has to recover from.
	ApplyStageInstalled ApplyStage = "installed"
)

// ApplyOptions tunes an apply.
type ApplyOptions struct {
	// Force applies onto a target that is not clean or not at the base
	// commit. It exists for recovery, not for the normal path.
	Force bool
	// ExpectID, when set, is an id learned out of band (a handoff record,
	// a branch name, a log line). The bundle must hash to it.
	ExpectID string
	// TempDir overrides the scratch directory.
	TempDir string
	// MaxBytes caps the total section bytes read from the bundle.
	MaxBytes int64
	// Hook runs at each stage. Tests use it to fail an apply after the
	// worktree has changed, which is the state a pre-image has to undo.
	Hook func(ApplyStage) error
}

// Report describes what an apply did.
type Report struct {
	HandoffID   string
	Base        string
	IndexTree   string
	Files       int
	Untracked   int
	Dirs        int
	Deletions   int
	Bytes       int64
	BundleBytes int64
	PackBytes   int64
	Warnings    []string
}

// Apply reads a bundle and writes it onto target.
//
// It is staged: every section digest, the manifest id, the target's
// cleanliness, the presence of the base commit and every object, and every
// file's content hash are checked while the tree is built in a scratch
// directory inside the target's own .git. Only after all of that is the tree
// moved into place, one rename per path. A corrupted bundle therefore never
// touches the worktree; a crash during the rename phase can leave some paths
// installed, which the report names.
func Apply(ctx context.Context, bundle io.Reader, target string, opts ApplyOptions) (*Report, error) {
	if opts.MaxBytes == 0 {
		opts.MaxBytes = 4 << 30
	}
	scratch, err := os.MkdirTemp(opts.TempDir, "handoff-apply-")
	if err != nil {
		return nil, fmt.Errorf("handoff: create scratch dir: %w", err)
	}
	defer os.RemoveAll(scratch)

	sections, manifestBody, bundleBytes, err := readBundle(bundle, scratch, opts.MaxBytes)
	if err != nil {
		return nil, err
	}
	if manifestBody == nil {
		return nil, fmt.Errorf("%w: bundle has no %s", ErrCorrupt, SectionManifest)
	}
	var m Manifest
	if err := json.Unmarshal(manifestBody, &m); err != nil {
		return nil, fmt.Errorf("%w: parse manifest: %w", ErrCorrupt, err)
	}
	if m.Version != FormatVersion {
		return nil, fmt.Errorf("%w: version %d, want %d", ErrUnsupported, m.Version, FormatVersion)
	}
	if err := m.VerifyID(); err != nil {
		return nil, err
	}
	if opts.ExpectID != "" && m.HandoffID != opts.ExpectID {
		return nil, fmt.Errorf("%w: expected id %s, bundle is %s", ErrCorrupt, opts.ExpectID, m.HandoffID)
	}
	if err := checkSections(&m, sections); err != nil {
		return nil, err
	}
	if err := checkPaths(&m); err != nil {
		return nil, err
	}

	r, err := openRepo(ctx, target)
	if err != nil {
		return nil, err
	}
	if m.Base != "" && !m.Full {
		if !r.hasObject(ctx, m.Base+"^{commit}") {
			return nil, fmt.Errorf("%w: %s does not contain %s", ErrBaseMismatch, r.dir, m.Base)
		}
		if head, err := r.head(ctx); err != nil {
			return nil, err
		} else if head != m.Base && !opts.Force {
			return nil, fmt.Errorf("%w: target HEAD is %q, bundle is a delta against %s", ErrBaseMismatch, head, m.Base)
		}
	}
	if !opts.Force {
		status, err := r.status(ctx)
		if err != nil {
			return nil, err
		}
		if status != "" {
			return nil, fmt.Errorf("%w:\n%s", ErrTargetDirty, indent(status, "  "))
		}
	}

	// Import the pack before touching the worktree. A thin pack is
	// completed from the base commit, which is why the target must have
	// it.
	if err := r.indexPack(ctx, filepath.Join(scratch, SectionPack)); err != nil {
		return nil, err
	}
	oids := make([]string, 0, len(m.Tracked)+2)
	oids = append(oids, m.IndexTree, m.WorktreeTree)
	for _, e := range m.Tracked {
		oids = append(oids, e.OID)
	}
	missing, err := r.missingObjects(ctx, oids)
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: pack is missing %d object(s): %s", ErrCorrupt, len(missing), strings.Join(firstN(missing, 5), ", "))
	}

	rep := &Report{
		HandoffID:   m.HandoffID,
		Base:        m.Base,
		IndexTree:   m.IndexTree,
		Files:       len(m.Tracked),
		Untracked:   len(m.Untracked),
		Dirs:        len(m.Dirs),
		Deletions:   len(m.Deleted),
		BundleBytes: bundleBytes,
		Warnings:    m.Warnings,
	}
	for _, e := range m.Tracked {
		rep.Bytes += e.Size
	}
	for _, e := range m.Untracked {
		rep.Bytes += e.Size
	}
	for _, s := range m.Sections {
		if s.Name == SectionPack {
			rep.PackBytes = s.Size
		}
	}

	// Build the whole tree in scratch, inside .git so the final renames
	// stay on one filesystem, verifying every byte on the way in.
	stage, err := os.MkdirTemp(r.gitDir, "handoff-stage-")
	if err != nil {
		return nil, fmt.Errorf("handoff: create stage dir: %w", err)
	}
	defer os.RemoveAll(stage)

	b, err := r.newBatch(ctx)
	if err != nil {
		return nil, fmt.Errorf("handoff: read objects: %w", err)
	}
	for _, e := range m.Tracked {
		if err := stageTracked(stage, e, func(w io.Writer) error {
			return b.with(e.OID, func(obj io.Reader, _ int64) error {
				_, err := io.Copy(w, obj)
				return err
			})
		}); err != nil {
			b.close()
			return rep, err
		}
	}
	b.close()
	if err := extractUntracked(filepath.Join(scratch, SectionUntracked), stage, &m); err != nil {
		return rep, err
	}

	// Nothing has touched the worktree yet. From here on it is renames.
	for _, d := range m.Dirs {
		abs := filepath.Join(r.dir, filepath.FromSlash(d.Path))
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return rep, fmt.Errorf("handoff: create %s: %w", d.Path, err)
		}
	}
	install := make([]Entry, 0, len(m.Tracked)+len(m.Untracked))
	install = append(install, m.Tracked...)
	install = append(install, m.Untracked...)
	for _, e := range install {
		src := filepath.Join(stage, filepath.FromSlash(e.Path))
		dst := filepath.Join(r.dir, filepath.FromSlash(e.Path))
		if info, err := os.Lstat(dst); err == nil && info.IsDir() {
			return rep, fmt.Errorf("handoff: %s is a directory on the target but a %s in the bundle", e.Path, e.Kind)
		}
		if err := os.Rename(src, dst); err != nil {
			return rep, fmt.Errorf("handoff: install %s: %w", e.Path, err)
		}
	}
	for _, p := range m.Deleted {
		if err := os.Remove(filepath.Join(r.dir, filepath.FromSlash(p))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return rep, fmt.Errorf("handoff: delete %s: %w", p, err)
		}
	}
	if opts.Hook != nil {
		if err := opts.Hook(ApplyStageInstalled); err != nil {
			return rep, err
		}
	}

	// Restore the staged/unstaged split: the index becomes the source's
	// index tree, so the far side sees the same split of changes.
	if _, err := r.git(ctx, nil, "read-tree", m.IndexTree); err != nil {
		return rep, fmt.Errorf("handoff: restore index: %w", err)
	}
	// Directory modes now, because a 0500 directory could not have been
	// written into.
	for _, d := range m.Dirs {
		abs := filepath.Join(r.dir, filepath.FromSlash(d.Path))
		if err := os.Chmod(abs, os.FileMode(d.Mode)); err != nil {
			return rep, fmt.Errorf("handoff: chmod %s: %w", d.Path, err)
		}
	}

	diffs, err := VerifyTree(&m, r.dir)
	if err != nil {
		return rep, err
	}
	if len(diffs) > 0 {
		return rep, fmt.Errorf("%w:\n%s", ErrVerify, indent(diffLines(diffs), "  "))
	}
	return rep, nil
}

// readBundle splits a bundle into its sections on disk and its manifest.
func readBundle(src io.Reader, scratch string, maxBytes int64) (map[string]Section, []byte, int64, error) {
	tr := tar.NewReader(src)
	sections := make(map[string]Section, 2)
	var manifest []byte
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, 0, fmt.Errorf("%w: read bundle: %w", ErrCorrupt, err)
		}
		total += hdr.Size
		if total > maxBytes {
			return nil, nil, 0, fmt.Errorf("%w: bundle is larger than the %d byte cap", ErrCorrupt, maxBytes)
		}
		switch hdr.Name {
		case SectionManifest:
			if hdr.Size > 64<<20 {
				return nil, nil, 0, fmt.Errorf("%w: manifest is %d bytes", ErrCorrupt, hdr.Size)
			}
			if manifest, err = io.ReadAll(tr); err != nil {
				return nil, nil, 0, fmt.Errorf("%w: read manifest: %w", ErrCorrupt, err)
			}
		case SectionPack, SectionUntracked:
			path := filepath.Join(scratch, hdr.Name)
			f, err := os.Create(path)
			if err != nil {
				return nil, nil, 0, err
			}
			h := sha256.New()
			n, err := io.Copy(io.MultiWriter(f, h), tr)
			closeErr := f.Close()
			if err != nil {
				return nil, nil, 0, fmt.Errorf("%w: read %s: %w", ErrCorrupt, hdr.Name, err)
			}
			if closeErr != nil {
				return nil, nil, 0, closeErr
			}
			sections[hdr.Name] = Section{Name: hdr.Name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}
		default:
			// Unknown sections are ignored so a newer writer can add one
			// without breaking this reader.
		}
	}
	return sections, manifest, total, nil
}

// checkSections compares the manifest's section digests with what actually
// arrived.
func checkSections(m *Manifest, got map[string]Section) error {
	for _, want := range []string{SectionPack, SectionUntracked} {
		have, ok := got[want]
		if !ok {
			return fmt.Errorf("%w: bundle has no %s", ErrCorrupt, want)
		}
		declared, ok := m.Section(want)
		if !ok {
			return fmt.Errorf("%w: manifest does not describe %s", ErrCorrupt, want)
		}
		if have.Size != declared.Size {
			return fmt.Errorf("%w: %s is %d bytes, manifest says %d", ErrCorrupt, want, have.Size, declared.Size)
		}
		if have.SHA256 != declared.SHA256 {
			return fmt.Errorf("%w: %s hashes to %s, manifest says %s", ErrCorrupt, want, shortHash(have.SHA256), shortHash(declared.SHA256))
		}
	}
	return nil
}

// checkPaths validates every path in the manifest before anything is
// written, including that no entry lives underneath a symlink the bundle
// itself would create.
func checkPaths(m *Manifest) error {
	seen := make(map[string]Kind, len(m.Tracked)+len(m.Untracked)+len(m.Dirs))
	add := func(e Entry) error {
		if _, err := cleanRel(e.Path); err != nil {
			return err
		}
		if prev, ok := seen[e.Path]; ok {
			return fmt.Errorf("%w: %s appears twice (%s and %s)", ErrCorrupt, e.Path, prev, e.Kind)
		}
		seen[e.Path] = e.Kind
		return nil
	}
	for _, e := range m.Tracked {
		if err := add(e); err != nil {
			return err
		}
	}
	for _, e := range m.Untracked {
		if err := add(e); err != nil {
			return err
		}
	}
	for _, e := range m.Dirs {
		if err := add(e); err != nil {
			return err
		}
	}
	for _, p := range m.Deleted {
		if _, err := cleanRel(p); err != nil {
			return err
		}
		if _, ok := seen[p]; ok {
			return fmt.Errorf("%w: %s is both deleted and carried", ErrCorrupt, p)
		}
	}
	for p, kind := range seen {
		if kind != KindSymlink {
			continue
		}
		for other := range seen {
			if strings.HasPrefix(other, p+"/") {
				return fmt.Errorf("%w: %s lives under the symlink %s", ErrCorrupt, other, p)
			}
		}
	}
	return nil
}

// stageTracked writes one tracked file or symlink into the stage tree,
// checking its content hash on the way in.
func stageTracked(stage string, e Entry, read func(io.Writer) error) error {
	abs := filepath.Join(stage, filepath.FromSlash(e.Path))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return fmt.Errorf("handoff: create parent of %s: %w", e.Path, err)
	}
	if e.Kind == KindSymlink {
		var buf strings.Builder
		if err := read(&buf); err != nil {
			return err
		}
		if got := hashBytes([]byte(buf.String())); got != e.SHA256 {
			return fmt.Errorf("%w: %s target hashes to %s, manifest says %s", ErrCorrupt, e.Path, shortHash(got), shortHash(e.SHA256))
		}
		if err := os.Symlink(buf.String(), abs); err != nil {
			return fmt.Errorf("handoff: symlink %s: %w", e.Path, err)
		}
		return nil
	}
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("handoff: create %s: %w", e.Path, err)
	}
	h := sha256.New()
	err = read(io.MultiWriter(f, h))
	if err == nil && hex.EncodeToString(h.Sum(nil)) != e.SHA256 {
		err = fmt.Errorf("%w: %s hashes to %s, manifest says %s", ErrCorrupt, e.Path, shortHash(hex.EncodeToString(h.Sum(nil))), shortHash(e.SHA256))
	}
	if err == nil {
		err = f.Chmod(os.FileMode(e.Mode))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// extractUntracked writes the untracked tar into the stage tree, verifying
// every entry against the manifest, and refuses a tar whose contents do not
// match it exactly.
func extractUntracked(tarPath, stage string, m *Manifest) error {
	want := make(map[string]Entry, len(m.Untracked))
	for _, e := range m.Untracked {
		want[e.Path] = e
	}
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: read untracked tar: %w", ErrCorrupt, err)
		}
		name, err := cleanRel(hdr.Name)
		if err != nil {
			return err
		}
		e, ok := want[name]
		if !ok {
			return fmt.Errorf("%w: untracked tar has %s, manifest does not", ErrCorrupt, name)
		}
		delete(want, name)
		abs := filepath.Join(stage, filepath.FromSlash(name))
		switch hdr.Typeflag {
		case tar.TypeDir:
			// Directories come from the manifest, with their modes.
			continue
		case tar.TypeSymlink:
			if got := hashBytes([]byte(hdr.Linkname)); got != e.SHA256 {
				return fmt.Errorf("%w: %s target hashes to %s, manifest says %s", ErrCorrupt, name, shortHash(got), shortHash(e.SHA256))
			}
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, abs); err != nil {
				return fmt.Errorf("handoff: symlink %s: %w", name, err)
			}
		case tar.TypeReg:
			if hdr.Size != e.Size {
				return fmt.Errorf("%w: %s is %d bytes in the tar, manifest says %d", ErrCorrupt, name, hdr.Size, e.Size)
			}
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(abs, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
			if err != nil {
				return fmt.Errorf("handoff: create %s: %w", name, err)
			}
			h := sha256.New()
			_, copyErr := io.Copy(io.MultiWriter(out, h), tr)
			if copyErr == nil && hex.EncodeToString(h.Sum(nil)) != e.SHA256 {
				copyErr = fmt.Errorf("%w: %s hashes to %s, manifest says %s", ErrCorrupt, name, shortHash(hex.EncodeToString(h.Sum(nil))), shortHash(e.SHA256))
			}
			if copyErr == nil {
				copyErr = out.Chmod(os.FileMode(e.Mode))
			}
			if cerr := out.Close(); copyErr == nil {
				copyErr = cerr
			}
			if copyErr != nil {
				return copyErr
			}
		default:
			return fmt.Errorf("%w: untracked tar entry %s has unsupported type %q", ErrCorrupt, name, string(hdr.Typeflag))
		}
	}
	if len(want) > 0 {
		names := make([]string, 0, len(want))
		for p := range want {
			names = append(names, p)
		}
		return fmt.Errorf("%w: untracked tar is missing %s", ErrCorrupt, strings.Join(firstN(names, 5), ", "))
	}
	return nil
}

// diffLines renders diffs as lines.
func diffLines(diffs []Diff) string {
	lines := make([]string, 0, len(diffs))
	for _, d := range diffs {
		lines = append(lines, d.String())
	}
	return strings.Join(lines, "\n")
}

// indent prefixes every line of s.
func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}
