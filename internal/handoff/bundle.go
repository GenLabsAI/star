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
	"os/user"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Stage names the points a bundler reaches, so a caller (in practice a test
// or a harness) can move the tree mid-bundle and watch the stability check
// notice.
type Stage string

// Bundling stages.
const (
	// StageIndexed is after both trees are built and every tracked blob
	// has been checked against the disk, before the pack is written.
	StageIndexed Stage = "indexed"
	// StagePacked is after the pack and the untracked tar are written,
	// before the stability check.
	StagePacked Stage = "packed"
)

// Options tunes a bundle.
type Options struct {
	// Full writes a self-contained pack instead of a delta against the
	// base commit. Bigger, but the far side does not need the base.
	Full bool
	// AllowUnstable skips the post-bundle stability check, accepting that
	// the bundle may describe a tree that changed underneath it.
	AllowUnstable bool
	// TempDir overrides the scratch directory.
	TempDir string
	// Hook runs at each stage. Tests use it to move the tree mid-bundle.
	Hook func(Stage) error
}

// Create bundles the dirty working tree at worktree into dst and returns the
// manifest that describes it.
func Create(ctx context.Context, worktree string, dst io.Writer, opts Options) (*Manifest, error) {
	if opts.Hook == nil {
		opts.Hook = func(Stage) error { return nil }
	}
	r, err := openRepo(ctx, worktree)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(opts.TempDir, "handoff-bundle-")
	if err != nil {
		return nil, fmt.Errorf("handoff: create scratch dir: %w", err)
	}
	defer os.RemoveAll(tmp)

	base, err := r.head(ctx)
	if err != nil {
		return nil, err
	}
	baseTree := ""
	if base != "" {
		if baseTree, err = r.git(ctx, nil, "rev-parse", base+"^{tree}"); err != nil {
			return nil, err
		}
	}
	indexTree, err := r.writeTree(ctx)
	if err != nil {
		return nil, err
	}
	worktreeTree, err := r.worktreeTree(ctx, tmp)
	if err != nil {
		return nil, err
	}

	wtEntries, err := r.lsTree(ctx, worktreeTree)
	if err != nil {
		return nil, err
	}
	wtPaths, err := r.treePaths(ctx, worktreeTree)
	if err != nil {
		return nil, err
	}
	idxPaths, err := r.treePaths(ctx, indexTree)
	if err != nil {
		return nil, err
	}
	basePaths, err := r.treePaths(ctx, baseTree)
	if err != nil {
		return nil, err
	}

	m := &Manifest{
		Version:      FormatVersion,
		Base:         base,
		Full:         opts.Full,
		IndexTree:    indexTree,
		WorktreeTree: worktreeTree,
	}
	m.Source = sourceOf(r.dir)

	// Tracked files and symlinks: git tells us which paths, the disk tells
	// us the bytes, the mode and the size.
	state := make(map[string]statKey, len(wtEntries))
	unstable := make([]string, 0, 4)
	for _, te := range wtEntries {
		kind, ok := kindForGitMode(te.Mode)
		if !ok {
			// Gitlinks and anything exotic cannot be carried by a bundle
			// of files; say so instead of silently dropping them.
			m.Warnings = append(m.Warnings, fmt.Sprintf("skipped %s (git mode %s is not a file, symlink or directory)", te.Path, te.Mode))
			continue
		}
		abs := filepath.Join(r.dir, filepath.FromSlash(te.Path))
		info, err := os.Lstat(abs)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("%w: %s is in the tree but not on disk", ErrConcurrentChange, te.Path)
			}
			return nil, fmt.Errorf("handoff: stat %s: %w", te.Path, err)
		}
		entry := Entry{
			Path: te.Path,
			Kind: kind,
			Mode: uint32(info.Mode().Perm()),
			Size: info.Size(),
			OID:  te.OID,
		}
		switch kind {
		case KindFile:
			sum, size, err := hashFile(abs)
			if err != nil {
				return nil, fmt.Errorf("handoff: hash %s: %w", te.Path, err)
			}
			entry.SHA256, entry.Size = sum, size
		case KindSymlink:
			target, err := os.Readlink(abs)
			if err != nil {
				return nil, fmt.Errorf("handoff: readlink %s: %w", te.Path, err)
			}
			entry.SHA256, entry.Size = hashBytes([]byte(target)), int64(len(target))
		}
		state[te.Path] = statKeyOf(info)
		m.Tracked = append(m.Tracked, entry)
	}
	sort.Slice(m.Tracked, func(i, j int) bool { return m.Tracked[i].Path < m.Tracked[j].Path })

	// The blobs git wrote must be the bytes we hashed. This is the first
	// half of the race answer: if the tree moved while git was staging it,
	// the bundle would otherwise carry a file nobody ever saw.
	if bad, err := r.checkBlobs(ctx, m.Tracked); err != nil {
		return nil, err
	} else if len(bad) > 0 {
		if !opts.AllowUnstable {
			return nil, fmt.Errorf("%w: %s", ErrConcurrentChange, strings.Join(bad, ", "))
		}
		unstable = append(unstable, bad...)
	}

	// Deletions: anything the base or the index knows that the worktree no
	// longer has. This covers plain unstaged deletions and staged ones.
	deleted := make(map[string]struct{})
	for _, set := range []map[string]struct{}{basePaths, idxPaths} {
		for p := range set {
			if _, ok := wtPaths[p]; ok {
				continue
			}
			if isGitlink(m, p) {
				continue
			}
			deleted[p] = struct{}{}
		}
	}
	for p := range deleted {
		m.Deleted = append(m.Deleted, p)
	}
	sort.Strings(m.Deleted)

	// Untracked files and every directory mode, with ignored paths left
	// where they are.
	ignored, err := r.ignored(ctx)
	if err != nil {
		return nil, err
	}
	m.IgnoredSkipped = append([]string{}, firstN(ignored, 20)...)
	m.Stats.Ignored = countIgnored(ignored)
	untrackedPaths, err := r.untracked(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range untrackedPaths {
		abs := filepath.Join(r.dir, filepath.FromSlash(p))
		info, err := os.Lstat(abs)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				unstable = append(unstable, p)
				continue
			}
			return nil, fmt.Errorf("handoff: stat %s: %w", p, err)
		}
		entry := Entry{Path: p, Mode: uint32(info.Mode().Perm()), Size: info.Size()}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(abs)
			if err != nil {
				return nil, fmt.Errorf("handoff: readlink %s: %w", p, err)
			}
			entry.Kind, entry.SHA256 = KindSymlink, hashBytes([]byte(target))
			entry.Size = int64(len(target))
		case info.Mode().IsRegular():
			sum, size, err := hashFile(abs)
			if err != nil {
				return nil, fmt.Errorf("handoff: hash %s: %w", p, err)
			}
			entry.Kind, entry.SHA256, entry.Size = KindFile, sum, size
		default:
			m.Warnings = append(m.Warnings, fmt.Sprintf("skipped untracked %s (mode %s)", p, info.Mode().Type()))
			continue
		}
		state[p] = statKeyOf(info)
		m.Untracked = append(m.Untracked, entry)
	}
	sort.Slice(m.Untracked, func(i, j int) bool { return m.Untracked[i].Path < m.Untracked[j].Path })

	m.Dirs, err = r.dirEntries(ignored)
	if err != nil {
		return nil, err
	}
	// How much of the dirty state is staged versus only in the worktree,
	// for the summary; the split itself travels as the index tree.
	if staged, err := r.changedPaths(ctx, baseTree, indexTree); err == nil {
		m.Stats.Staged = len(staged)
	} else {
		return nil, err
	}
	if unstaged, err := r.changedPaths(ctx, indexTree, worktreeTree); err == nil {
		m.Stats.Unstaged = len(unstaged)
	} else {
		return nil, err
	}

	// Payload: the pack and the untracked tar.
	if err := opts.Hook(StageIndexed); err != nil {
		return nil, err
	}
	// Git applies revision exclusions (^base) to commit walks only: a
	// bare tree tip re-lists every blob under it. Wrapping each tree in a
	// throwaway commit, with a fixed identity and date so it is
	// deterministic, is what makes the pack a delta instead of a copy.
	wtCommit, err := r.syntheticCommit(ctx, worktreeTree, base, "handoff: working tree")
	if err != nil {
		return nil, err
	}
	idxCommit, err := r.syntheticCommit(ctx, indexTree, base, "handoff: index")
	if err != nil {
		return nil, err
	}
	packPath := filepath.Join(tmp, SectionPack)
	packSection, err := r.writePack(ctx, packPath, wtCommit, idxCommit, base, opts)
	if err != nil {
		return nil, err
	}
	m.Sections = append(m.Sections, packSection)
	tarPath := filepath.Join(tmp, SectionUntracked)
	tarSection, err := writeUntrackedTar(tarPath, r.dir, m.Untracked)
	if err != nil {
		return nil, err
	}
	m.Sections = append(m.Sections, tarSection)

	if err := opts.Hook(StagePacked); err != nil {
		return nil, err
	}

	// Stability: the tree must still be the tree we hashed.
	if !opts.AllowUnstable {
		changed, err := r.changedSince(ctx, m, state)
		if err != nil {
			return nil, err
		}
		if len(changed) > 0 {
			return nil, fmt.Errorf("%w: %s", ErrConcurrentChange, strings.Join(changed, ", "))
		}
	} else {
		m.Warnings = append(m.Warnings, "stability check skipped: the bundle may describe a tree that moved")
	}
	if len(unstable) > 0 {
		m.Warnings = append(m.Warnings, "files changed during staging: "+strings.Join(unstable, ", "))
	}

	// The status is the applier's expected final state, so it has to describe
	// the trees this bundle carries. Capturing it here, after the stability
	// check proved nothing moved, is the last point at which the bundle and
	// the status are known to be one state; a publish that read status later
	// could ship an expectation the bundle cannot produce. This is the text
	// form (not r.status, which is NUL-separated), including git's quoting of
	// paths with spaces, because apply.sh compares it byte for byte.
	status, err := r.git(ctx, nil, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	m.Status = status

	fillStats(m)
	id, err := ComputeID(m)
	if err != nil {
		return nil, err
	}
	m.HandoffID = id
	m.Stats.Bundle = packSize(m)
	if err := writeContainer(dst, packPath, tarPath, m); err != nil {
		return nil, err
	}
	return m, nil
}

// sourceOf records the machine, for the transcript only.
func sourceOf(worktree string) Source {
	host, _ := os.Hostname()
	s := Source{Hostname: host, Worktree: worktree}
	if u, err := user.Current(); err == nil {
		s.User = u.Username
	}
	out, err := runGit(context.Background(), worktree, nil, nil, nil, "version")
	if err == nil {
		s.Git = strings.TrimSpace(string(out))
	}
	return s
}

// kindForGitMode maps a git tree mode to a bundle kind.
func kindForGitMode(mode string) (Kind, bool) {
	switch mode {
	case "100644", "100755":
		return KindFile, true
	case "120000":
		return KindSymlink, true
	default:
		return "", false
	}
}

// checkBlobs hashes every object the trees refer to and compares it with
// what the disk held a moment earlier.
func (r *gitRepo) checkBlobs(ctx context.Context, entries []Entry) ([]string, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	b, err := r.newBatch(ctx)
	if err != nil {
		return nil, fmt.Errorf("handoff: read objects: %w", err)
	}
	defer b.close()
	var bad []string
	for _, e := range entries {
		if e.OID == "" {
			continue
		}
		h := sha256.New()
		err := b.with(e.OID, func(rd io.Reader, _ int64) error {
			_, err := io.Copy(h, rd)
			return err
		})
		if err != nil {
			return nil, err
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != e.SHA256 {
			bad = append(bad, e.Path)
		}
	}
	return bad, nil
}

// dirEntries records every directory worth restoring a mode for. Ignored
// directories are pruned so a node_modules tree costs one stat, not a walk.
func (r *gitRepo) dirEntries(ignored []string) ([]Entry, error) {
	prune := make(map[string]struct{}, len(ignored))
	for _, p := range ignored {
		prune[strings.TrimSuffix(p, "/")] = struct{}{}
	}
	var dirs []Entry
	err := filepath.WalkDir(r.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(r.dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if rel == ".git" || strings.HasPrefix(rel, ".git/") {
			return fs.SkipDir
		}
		if !d.IsDir() {
			return nil
		}
		if _, ok := prune[rel]; ok {
			return fs.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		dirs = append(dirs, Entry{Path: rel, Kind: KindDir, Mode: uint32(info.Mode().Perm())})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("handoff: walk worktree: %w", err)
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Path < dirs[j].Path })
	return dirs, nil
}

// syntheticCommit wraps a tree in a commit so pack-objects can use
// revision semantics on it. It is deterministic: same tree, same parent,
// same bytes. The commit is a packing device, not part of the handoff.
func (r *gitRepo) syntheticCommit(ctx context.Context, tree, parent, message string) (string, error) {
	env := []string{
		"GIT_AUTHOR_NAME=handoff",
		"GIT_AUTHOR_EMAIL=handoff@example.invalid",
		"GIT_COMMITTER_NAME=handoff",
		"GIT_COMMITTER_EMAIL=handoff@example.invalid",
		"GIT_AUTHOR_DATE=@0 +0000",
		"GIT_COMMITTER_DATE=@0 +0000",
	}
	args := []string{"commit-tree", tree, "-m", message}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	out, err := r.git(ctx, env, args...)
	if err != nil {
		return "", fmt.Errorf("handoff: wrap tree %s: %w", tree, err)
	}
	return strings.TrimSpace(out), nil
}

// writePack writes the objects of the two trees, delta-compressed against
// the base commit unless a full pack was asked for.
func (r *gitRepo) writePack(ctx context.Context, dst, worktreeTree, indexTree, base string, opts Options) (Section, error) {
	revs := worktreeTree + "\n" + indexTree + "\n"
	args := []string{"pack-objects", "--revs", "--stdout", "--quiet"}
	if !opts.Full {
		if base != "" {
			revs += "^" + base + "\n"
		}
		args = append(args, "--thin")
	}
	f, err := os.Create(dst)
	if err != nil {
		return Section{}, err
	}
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(f, h)}
	if err := r.gitStream(ctx, nil, strings.NewReader(revs), cw, args...); err != nil {
		f.Close()
		return Section{}, fmt.Errorf("handoff: write pack: %w", err)
	}
	if err := f.Close(); err != nil {
		return Section{}, err
	}
	return Section{Name: SectionPack, Size: cw.n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// writeUntrackedTar writes the untracked payload as a deterministic tar.
func writeUntrackedTar(dst, root string, entries []Entry) (Section, error) {
	f, err := os.Create(dst)
	if err != nil {
		return Section{}, err
	}
	defer f.Close()
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(f, h)}
	tw := tar.NewWriter(cw)
	for _, e := range entries {
		abs := filepath.Join(root, filepath.FromSlash(e.Path))
		switch e.Kind {
		case KindSymlink:
			target, err := os.Readlink(abs)
			if err != nil {
				return Section{}, fmt.Errorf("handoff: readlink %s: %w", e.Path, err)
			}
			hdr := &tar.Header{
				Typeflag: tar.TypeSymlink,
				Name:     e.Path,
				Linkname: target,
				Mode:     0o777,
				Format:   tar.FormatGNU,
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return Section{}, fmt.Errorf("handoff: tar %s: %w", e.Path, err)
			}
		case KindFile:
			hdr := &tar.Header{
				Typeflag: tar.TypeReg,
				Name:     e.Path,
				Mode:     int64(e.Mode),
				Size:     e.Size,
				Format:   tar.FormatGNU,
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return Section{}, fmt.Errorf("handoff: tar %s: %w", e.Path, err)
			}
			src, err := os.Open(abs)
			if err != nil {
				return Section{}, fmt.Errorf("handoff: open %s: %w", e.Path, err)
			}
			n, err := io.Copy(tw, src)
			src.Close()
			if err != nil {
				// A file that grew or shrank while we copied it shows up
				// here as a tar length error.
				return Section{}, fmt.Errorf("%w: %s while writing the untracked tar (%v)", ErrConcurrentChange, e.Path, err)
			}
			if n != e.Size {
				return Section{}, fmt.Errorf("%w: %s changed size while bundling (%d -> %d)", ErrConcurrentChange, e.Path, e.Size, n)
			}
		default:
			return Section{}, fmt.Errorf("handoff: unexpected untracked kind %q for %s", e.Kind, e.Path)
		}
	}
	if err := tw.Close(); err != nil {
		return Section{}, err
	}
	return Section{Name: SectionUntracked, Size: cw.n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// writeContainer writes the bundle: pack, untracked tar, manifest.
func writeContainer(dst io.Writer, packPath, tarPath string, m *Manifest) error {
	tw := tar.NewWriter(dst)
	if err := appendFile(tw, SectionPack, packPath); err != nil {
		return err
	}
	if err := appendFile(tw, SectionUntracked, tarPath); err != nil {
		return err
	}
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	hdr := &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     SectionManifest,
		Mode:     0o644,
		Size:     int64(len(body)),
		Format:   tar.FormatGNU,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if _, err := tw.Write(body); err != nil {
		return err
	}
	return tw.Close()
}

// appendFile copies a scratch section into the container.
func appendFile(tw *tar.Writer, name, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	hdr := &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Mode:     0o644,
		Size:     info.Size(),
		Format:   tar.FormatGNU,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

// changedSince re-checks every path a bundle claims to carry and reports
// the ones that moved, disappeared or appeared while it was being written.
func (r *gitRepo) changedSince(ctx context.Context, m *Manifest, state map[string]statKey) ([]string, error) {
	var changed []string
	for p, was := range state {
		abs := filepath.Join(r.dir, filepath.FromSlash(p))
		info, err := os.Lstat(abs)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				changed = append(changed, p+" (removed)")
				continue
			}
			return nil, err
		}
		if now := statKeyOf(info); now != was {
			changed = append(changed, p)
		}
	}
	// A file that appeared during the bundle is a change too.
	untracked, err := r.untracked(ctx)
	if err != nil {
		return nil, err
	}
	known := make(map[string]struct{}, len(m.Untracked))
	for _, e := range m.Untracked {
		known[e.Path] = struct{}{}
	}
	for _, p := range untracked {
		if _, ok := known[p]; !ok {
			changed = append(changed, p+" (appeared)")
		}
	}
	sort.Strings(changed)
	return changed, nil
}

// fillStats summarises what the bundle carries.
func fillStats(m *Manifest) {
	m.Stats.Tracked = len(m.Tracked)
	m.Stats.Untracked = len(m.Untracked)
	m.Stats.Deleted = len(m.Deleted)
	m.Stats.Dirs = len(m.Dirs)
	for _, e := range m.Tracked {
		m.Stats.Bytes += e.Size
	}
	for _, e := range m.Untracked {
		m.Stats.Bytes += e.Size
	}
	for _, s := range m.Sections {
		switch s.Name {
		case SectionPack:
			m.Stats.Pack = s.Size
		case SectionUntracked:
			m.Stats.Untarred = s.Size
		}
	}
}

// packSize is the payload size, the number that matters for transport.
func packSize(m *Manifest) int64 {
	var n int64
	for _, s := range m.Sections {
		n += s.Size
	}
	return n
}

// isGitlink reports whether a path was skipped as a submodule.
func isGitlink(m *Manifest, p string) bool {
	for _, w := range m.Warnings {
		if strings.Contains(w, "("+p+" ") || strings.Contains(w, " "+p+" ") {
			return true
		}
	}
	return false
}

// countIgnored counts ignored paths, with a collapsed directory counting as
// one path.
func countIgnored(paths []string) int { return len(paths) }

// firstN returns at most n paths.
func firstN(paths []string, n int) []string {
	if len(paths) <= n {
		return paths
	}
	return paths[:n]
}

// statKey is the cheap fingerprint used to notice a file moving under the
// bundler.
type statKey struct {
	Size  int64
	Mode  uint32
	Mtime int64
}

// statKeyOf fingerprints a file.
func statKeyOf(info os.FileInfo) statKey {
	return statKey{Size: info.Size(), Mode: uint32(info.Mode()), Mtime: info.ModTime().UnixNano()}
}

// countWriter counts bytes written through it.
type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// tarTime is the zero timestamp used in bundle headers, so a bundle is a
// function of the tree and not of the clock.
func tarTime() time.Time { return time.Unix(0, 0).UTC() }

// cleanRel validates a bundle path: relative, no traversal, no .git.
func cleanRel(p string) (string, error) {
	if p == "" || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: empty or NUL path", ErrCorrupt)
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		return "", fmt.Errorf("%w: absolute path %q", ErrCorrupt, p)
	}
	clean := path.Clean(p)
	if clean != p {
		return "", fmt.Errorf("%w: path %q is not clean", ErrCorrupt, p)
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".." || part == "." || part == "" {
			return "", fmt.Errorf("%w: path %q escapes the worktree", ErrCorrupt, p)
		}
	}
	lower := strings.ToLower(clean)
	if lower == ".git" || strings.HasPrefix(lower, ".git/") {
		return "", fmt.Errorf("%w: path %q touches .git", ErrCorrupt, p)
	}
	return clean, nil
}
