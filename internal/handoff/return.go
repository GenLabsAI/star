package handoff

// The return trip: a working tree on the far machine comes back as a v1
// bundle.
//
// The far side (in practice a cloud runner) has no Star binary: it has git,
// tar and sh. So it publishes a *snapshot* -- two git trees, an untracked
// tar and a handful of text sidecars -- and this file rebuilds a regular v1
// bundle from it on the machine that does have Go. That keeps one verifier
// (Apply) for both directions and keeps the JSON/hash framing out of shell.
//
// The snapshot commit lives on refs/heads/star/handoff/<id>/return and
// carries the lease record (holder, epoch, expiry) the sender was given.
// The receiver checks that epoch against its own lease row before applying
// anything, so a bundle cannot rewrite its own ownership.

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ReturnDir is where the snapshot's sidecars live in the snapshot commit.
const ReturnDir = ".star/handoff"

// ErrNoReturn means the far side has not published a snapshot for this
// handoff yet. Waking the cloud session is what produces one.
var ErrNoReturn = errors.New("handoff: no return snapshot has been published")

// ErrNoCloudWork means the far side published a snapshot that is only the
// outbound tree: the machine was created for the wake-up and never held the
// session's work. It is a refusal, not a silent success.
var ErrNoCloudWork = errors.New("handoff: the cloud machine holds only the outbound tree")

// WakePrompt is the prompt that wakes a cloud session for the return trip.
// The work happens in the resume hook, before the model step; this text
// only exists so a turn is started at all, and it stays in the transcript
// because the user can never be tricked into thinking the model wrote the
// tree back by itself.
const WakePrompt = "Hand this session's working tree back to the laptop. Reply with OK; do not change any files."

// returnScript is the POSIX exporter that runs on the far side. It is
// embedded here so a published branch can carry it into the checkout's
// .git/star-handoff directory.
//
//go:embed return.sh
var returnScript []byte

// LeaseRecord is the ownership record that travels out of band with a
// bundle: inside the published branch commit, never inside the manifest.
type LeaseRecord struct {
	HandoffID string
	Holder    string
	Epoch     int64
	ExpiresAt int64
	// SessionID is the Star session that took the hold. The handoff id is
	// derived from the payload alone, so two sessions that hand off
	// byte-identical trees share an id, a branch and an epoch sequence;
	// only the session tells their claims apart. Empty on a sidecar
	// written before this field existed.
	SessionID string
}

// String renders the sidecar. With a session id it is five lines; a legacy
// record without one keeps the four-line shape an older reader parses.
func (l LeaseRecord) String() string {
	if l.SessionID == "" {
		return fmt.Sprintf("%s\n%s\n%d\n%d\n", l.HandoffID, l.Holder, l.Epoch, l.ExpiresAt)
	}
	return fmt.Sprintf("%s\n%s\n%d\n%d\n%s\n", l.HandoffID, l.Holder, l.Epoch, l.ExpiresAt, l.SessionID)
}

// ParseLeaseRecord reads the sidecar, accepting the four-line legacy shape.
func ParseLeaseRecord(b []byte) (LeaseRecord, error) {
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) != 4 && len(lines) != 5 {
		return LeaseRecord{}, fmt.Errorf("%w: lease sidecar has %d lines, want 4 or 5", ErrCorrupt, len(lines))
	}
	epoch, err := strconv.ParseInt(strings.TrimSpace(lines[2]), 10, 64)
	if err != nil {
		return LeaseRecord{}, fmt.Errorf("%w: lease epoch %q: %v", ErrCorrupt, lines[2], err)
	}
	expires, err := strconv.ParseInt(strings.TrimSpace(lines[3]), 10, 64)
	if err != nil {
		return LeaseRecord{}, fmt.Errorf("%w: lease expiry %q: %v", ErrCorrupt, lines[3], err)
	}
	if strings.TrimSpace(lines[0]) == "" || strings.TrimSpace(lines[1]) == "" {
		return LeaseRecord{}, fmt.Errorf("%w: lease sidecar has no handoff id or holder", ErrCorrupt)
	}
	rec := LeaseRecord{
		HandoffID: strings.TrimSpace(lines[0]),
		Holder:    strings.TrimSpace(lines[1]),
		Epoch:     epoch,
		ExpiresAt: expires,
	}
	if len(lines) == 5 {
		rec.SessionID = strings.TrimSpace(lines[4])
	}
	return rec, nil
}

// ReturnPrefix is the branch namespace return snapshots live under. It is
// separate from BranchPrefix because git cannot hold both
// refs/heads/star/handoff/<id> and a ref underneath it.
const ReturnPrefix = "star/return/"

// ReturnBranch is the branch a return snapshot is published on.
func ReturnBranch(handoffID string) string {
	return ReturnPrefix + handoffID
}

// ReturnScript is the exporter that travels to the far side. It is written
// into the checkout's .git/star-handoff so it never appears in git status.
func ReturnScript() []byte { return returnScript }

// ReturnSnapshot is the far side's picture of its working tree.
type ReturnSnapshot struct {
	Commit       string
	Branch       string
	HandoffID    string
	Base         string
	IndexTree    string
	WorktreeTree string
	Status       string
	Lease        LeaseRecord
	// OutboundOnly means the machine that took the snapshot was created for
	// this wake-up and holds nothing but the outbound bundle. Applying it
	// would name the laptop's own copy as the cloud machine's work, so the
	// return trip refuses it with a named reason instead.
	OutboundOnly bool
}

// FetchReturn fetches the newest return snapshot for a handoff and returns
// its commit.
func FetchReturn(ctx context.Context, worktree, handoffID string) (string, error) {
	r, err := openRepo(ctx, worktree)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(handoffID) == "" {
		return "", fmt.Errorf("%w: no handoff id to fetch", ErrNoReturn)
	}
	ref := ReturnBranch(handoffID)
	if _, err := r.git(ctx, nil, "fetch", "--quiet", "origin",
		"+refs/heads/"+ref+":refs/remotes/origin/"+ref); err != nil {
		return "", fmt.Errorf("%w: %v", ErrNoReturn, err)
	}
	out, err := r.git(ctx, nil, "rev-parse", "--verify", "refs/remotes/origin/"+ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrNoReturn, err)
	}
	return strings.TrimSpace(out), nil
}

// ReadReturnSnapshot reads and validates the snapshot's metadata without
// touching the worktree.
func ReadReturnSnapshot(ctx context.Context, worktree, commit string) (*ReturnSnapshot, error) {
	r, err := openRepo(ctx, worktree)
	if err != nil {
		return nil, err
	}
	read := func(name string) ([]byte, error) {
		b, err := r.gitBytes(ctx, nil, "show", commit+":"+ReturnDir+"/"+name)
		if err != nil {
			return nil, fmt.Errorf("%w: snapshot has no %s: %v", ErrCorrupt, name, err)
		}
		return b, nil
	}
	field := func(name string) (string, error) {
		b, err := read(name)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	snap := &ReturnSnapshot{Commit: commit}
	if snap.HandoffID, err = field("handoff_id"); err != nil {
		return nil, err
	}
	if snap.Base, err = field("base"); err != nil {
		return nil, err
	}
	if snap.IndexTree, err = field("index_tree"); err != nil {
		return nil, err
	}
	if snap.WorktreeTree, err = field("worktree_tree"); err != nil {
		return nil, err
	}
	status, err := read("status.txt")
	if err != nil {
		return nil, err
	}
	snap.Status = string(status)
	lease, err := read("lease")
	if err != nil {
		return nil, err
	}
	if snap.Lease, err = ParseLeaseRecord(lease); err != nil {
		return nil, err
	}
	if snap.Lease.HandoffID != snap.HandoffID {
		return nil, fmt.Errorf("%w: snapshot is %s but its lease names %s",
			ErrCorrupt, snap.HandoffID, snap.Lease.HandoffID)
	}
	if flag, ferr := field("outbound_only"); ferr == nil {
		snap.OutboundOnly = strings.TrimSpace(flag) == "1"
	}
	// The two trees live in the snapshot's pack, which is a blob in this
	// commit; git does not import it by fetching. BuildReturnBundle
	// imports it before reading them, so only the base is checked here.
	if snap.IndexTree == "" || snap.WorktreeTree == "" {
		return nil, fmt.Errorf("%w: snapshot has no trees", ErrCorrupt)
	}
	if snap.Base != "" && !r.hasObject(ctx, snap.Base+"^{commit}") {
		return nil, fmt.Errorf("%w: target does not have base %s", ErrBaseMismatch, snap.Base)
	}
	snap.Branch = ReturnBranch(snap.HandoffID)
	return snap, nil
}

// BuildReturnBundle turns a snapshot into a normal v1 bundle and its
// manifest, hashing every blob and untracked entry on the way.
func BuildReturnBundle(ctx context.Context, worktree string, snap *ReturnSnapshot) ([]byte, *Manifest, error) {
	r, err := openRepo(ctx, worktree)
	if err != nil {
		return nil, nil, err
	}
	pack, err := r.gitBytes(ctx, nil, "show", snap.Commit+":"+ReturnDir+"/"+SectionPack)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: snapshot has no pack: %v", ErrCorrupt, err)
	}
	untarred, err := r.gitBytes(ctx, nil, "show", snap.Commit+":"+ReturnDir+"/"+SectionUntracked)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: snapshot has no untracked tar: %v", ErrCorrupt, err)
	}
	// Import the snapshot's pack before reading its trees. This only adds
	// objects; it changes no file, exactly like the apply path.
	packFile, err := os.CreateTemp("", "star-return-pack-")
	if err != nil {
		return nil, nil, err
	}
	packPath := packFile.Name()
	defer os.Remove(packPath)
	if _, err := packFile.Write(pack); err != nil {
		packFile.Close()
		return nil, nil, err
	}
	if err := packFile.Close(); err != nil {
		return nil, nil, err
	}
	if err := r.indexPack(ctx, packPath); err != nil {
		return nil, nil, err
	}
	modesBody, err := r.gitBytes(ctx, nil, "show", snap.Commit+":"+ReturnDir+"/modes.tsv")
	if err != nil {
		return nil, nil, fmt.Errorf("%w: snapshot has no modes: %v", ErrCorrupt, err)
	}
	modes, err := parseModes(modesBody)
	if err != nil {
		return nil, nil, err
	}

	m := &Manifest{
		Version:      FormatVersion,
		Base:         snap.Base,
		IndexTree:    snap.IndexTree,
		WorktreeTree: snap.WorktreeTree,
		Source: Source{
			Hostname: "cloud",
			Worktree: snap.Branch,
		},
	}

	entries, err := r.lsTree(ctx, snap.WorktreeTree)
	if err != nil {
		return nil, nil, err
	}
	b, err := r.newBatch(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, te := range entries {
		kind, ok := kindForGitMode(te.Mode)
		if !ok {
			m.Warnings = append(m.Warnings, fmt.Sprintf("skipped %s (git mode %s is not a file or symlink)", te.Path, te.Mode))
			continue
		}
		mode, ok := modes[te.Path]
		if !ok {
			b.close()
			return nil, nil, fmt.Errorf("%w: snapshot has no mode for %s", ErrCorrupt, te.Path)
		}
		e := Entry{Path: te.Path, Kind: kind, Mode: mode, OID: te.OID}
		err := b.with(te.OID, func(obj io.Reader, size int64) error {
			if kind == KindSymlink {
				var target strings.Builder
				if _, err := io.Copy(&target, obj); err != nil {
					return err
				}
				e.SHA256 = hashBytes([]byte(target.String()))
				e.Size = int64(target.Len())
				return nil
			}
			h := sha256.New()
			n, err := io.Copy(h, obj)
			if err != nil {
				return err
			}
			e.SHA256 = hex.EncodeToString(h.Sum(nil))
			e.Size = n
			if size >= 0 && n != size {
				return fmt.Errorf("%w: %s is %d bytes, git said %d", ErrCorrupt, te.Path, n, size)
			}
			return nil
		})
		if err != nil {
			b.close()
			return nil, nil, err
		}
		m.Tracked = append(m.Tracked, e)
	}
	b.close()
	sort.Slice(m.Tracked, func(i, j int) bool { return m.Tracked[i].Path < m.Tracked[j].Path })

	untracked, err := parseUntrackedTar(untarred, modes)
	if err != nil {
		return nil, nil, err
	}
	m.Untracked = untracked
	sort.Slice(m.Untracked, func(i, j int) bool { return m.Untracked[i].Path < m.Untracked[j].Path })

	if dirsBody, err := r.gitBytes(ctx, nil, "show", snap.Commit+":"+ReturnDir+"/dirs.tsv"); err == nil {
		if m.Dirs, err = parseDirs(dirsBody); err != nil {
			return nil, nil, err
		}
	}
	if deletedBody, err := r.gitBytes(ctx, nil, "show", snap.Commit+":"+ReturnDir+"/deleted.txt"); err == nil {
		m.Deleted = parseLines(deletedBody)
	}

	// The snapshot's porcelain describes the trees this bundle rebuilds, so
	// carry it the same way an outbound bundle carries its own.
	m.Status = strings.TrimRight(snap.Status, "\n")
	m.Sections = []Section{
		{Name: SectionPack, Size: int64(len(pack)), SHA256: hashBytes(pack)},
		{Name: SectionUntracked, Size: int64(len(untarred)), SHA256: hashBytes(untarred)},
	}
	fillStats(m)
	id, err := ComputeID(m)
	if err != nil {
		return nil, nil, err
	}
	m.HandoffID = id
	m.Stats.Bundle = packSize(m)

	var out bytes.Buffer
	if err := writeContainerFromBytes(&out, pack, untarred, m); err != nil {
		return nil, nil, err
	}
	return out.Bytes(), m, nil
}

// LocalTrees returns the local HEAD and the two tree hashes a bundle of
// this worktree would carry. Comparing them with the outbound lease is how
// the return trip decides between a direct apply and a side worktree.
func LocalTrees(ctx context.Context, worktree string) (head, indexTree, worktreeTree string, err error) {
	r, err := openRepo(ctx, worktree)
	if err != nil {
		return "", "", "", err
	}
	if head, err = r.head(ctx); err != nil {
		return "", "", "", err
	}
	if indexTree, err = r.writeTree(ctx); err != nil {
		return "", "", "", err
	}
	scratch, err := os.MkdirTemp("", "handoff-compare-")
	if err != nil {
		return "", "", "", err
	}
	defer os.RemoveAll(scratch)
	if worktreeTree, err = r.worktreeTree(ctx, scratch); err != nil {
		return "", "", "", err
	}
	return head, indexTree, worktreeTree, nil
}

// AddSideWorktree checks a return bundle out beside the session's worktree
// instead of over it. The path is under .crush, which is gitignored, so the
// user's own tree is untouched and still shows the same status it did
// before the handoff came back.
func AddSideWorktree(ctx context.Context, worktree, sessionID, handoffID, base string) (string, error) {
	r, err := openRepo(ctx, worktree)
	if err != nil {
		return "", err
	}
	name := sanitizeSegment(sessionID)
	dir := filepath.Join(r.dir, ".crush", "handoffs", name, sanitizeSegment(handoffID))
	// The product repo ignores .crush, but a project might not. Exclude the
	// handoff scratch directory locally so a side worktree never changes
	// the status the user is looking at.
	if err := excludeFromStatus(r.gitDir, ".crush/handoffs/"); err != nil {
		return "", err
	}
	record := sideWorktreeRecordPath(r.gitDir, sessionID, handoffID)
	if _, statErr := os.Stat(dir); statErr == nil {
		// A side worktree can hold cloud work the user has not reconciled,
		// so replacing it is only safe when every fact says this code owns
		// it: it recorded this exact path, git still lists it as a linked
		// worktree, and nothing in it has changed. Anything else is left
		// alone and named.
		if err := removeOwnedSideWorktree(ctx, r, dir, record); err != nil {
			return "", err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", fmt.Errorf("handoff: inspect the side worktree path: %w", statErr)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", fmt.Errorf("handoff: create handoff directory: %w", err)
	}
	if _, err := r.git(ctx, nil, "worktree", "add", "--detach", dir, base); err != nil {
		return "", fmt.Errorf("handoff: create the side worktree: %w", err)
	}
	if err := writeSideWorktreeRecord(record, dir); err != nil {
		// A worktree this code cannot record is one it can never safely
		// clean up, so take it back out now.
		_, _ = r.git(ctx, nil, "worktree", "remove", dir)
		return "", fmt.Errorf("handoff: record the side worktree: %w", err)
	}
	return dir, nil
}

// sideWorktreeRecordPath is where AddSideWorktree records the exact path it
// created. The cleanup refuses any path that does not match a record, so a
// directory this code did not create can never be removed by it.
func sideWorktreeRecordPath(gitDir, sessionID, handoffID string) string {
	name := sanitizeSegment(sessionID) + "-" + sanitizeSegment(handoffID)
	return filepath.Join(gitDir, "star-handoff", "side-worktrees", name)
}

// writeSideWorktreeRecord writes the record through a temp file and a
// rename, so a concurrent reader sees either the old record or the new one.
func writeSideWorktreeRecord(record, dir string) error {
	if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
		return err
	}
	tmp := record + ".tmp"
	if err := os.WriteFile(tmp, []byte(filepath.Clean(dir)+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, record)
}

// removeOwnedSideWorktree removes a side worktree only when the record names
// this path, git lists it as a linked worktree, and it is clean. Every other
// case is a named refusal: the directory may hold work the user has not
// reconciled to the session tree.
func removeOwnedSideWorktree(ctx context.Context, r *gitRepo, dir, record string) error {
	body, err := os.ReadFile(record)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s exists but no Star handoff recorded creating it; refusing to remove it", ErrSideWorktreeNotOwned, dir)
		}
		return fmt.Errorf("handoff: read the side worktree record: %w", err)
	}
	recorded := filepath.Clean(strings.TrimSpace(string(body)))
	if recorded != filepath.Clean(dir) {
		return fmt.Errorf("%w: %s is not the path this handoff recorded (%s); refusing to remove it", ErrSideWorktreeNotOwned, dir, recorded)
	}
	linked, err := linkedWorktrees(ctx, r)
	if err != nil {
		return err
	}
	if _, ok := linked[filepath.Clean(dir)]; !ok {
		return fmt.Errorf("%w: git does not list %s as a linked worktree; refusing to remove it", ErrSideWorktreeNotOwned, dir)
	}
	out, err := runGit(ctx, dir, nil, nil, nil, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return fmt.Errorf("handoff: read the side worktree status: %w", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		return fmt.Errorf("%w: %s holds work from the previous return that has not been reconciled; refusing to remove it. Move or delete it yourself, then run Bring Back again", ErrSideWorktreeDirty, dir)
	}
	if _, err := r.git(ctx, nil, "worktree", "remove", dir); err != nil {
		return fmt.Errorf("handoff: remove the side worktree: %w", err)
	}
	_ = os.Remove(record)
	return nil
}

// linkedWorktrees lists the paths git reports as worktrees of this
// repository, including the main checkout.
func linkedWorktrees(ctx context.Context, r *gitRepo) (map[string]struct{}, error) {
	out, err := r.git(ctx, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("handoff: list worktrees: %w", err)
	}
	paths := make(map[string]struct{})
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			paths[filepath.Clean(p)] = struct{}{}
		}
	}
	return paths, nil
}

// sideWorktreeRecordFor finds the record naming dir, if one exists.
func sideWorktreeRecordFor(gitDir, dir string) (string, bool) {
	matches, err := filepath.Glob(filepath.Join(gitDir, "star-handoff", "side-worktrees", "*"))
	if err != nil {
		return "", false
	}
	for _, record := range matches {
		body, err := os.ReadFile(record)
		if err != nil {
			continue
		}
		if filepath.Clean(strings.TrimSpace(string(body))) == filepath.Clean(dir) {
			return record, true
		}
	}
	return "", false
}

// excludeFromStatus adds a pattern to .git/info/exclude when it is not
// already there. The file is local to the checkout and never commits.
func excludeFromStatus(gitDir, pattern string) error {
	path := filepath.Join(gitDir, "info", "exclude")
	body, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("handoff: read git exclude: %w", err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if strings.TrimSpace(line) == pattern {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("handoff: open git exclude: %w", err)
	}
	defer f.Close()
	if len(body) > 0 && !bytes.HasSuffix(body, []byte("\n")) {
		if _, err := f.WriteString("\n"); err != nil {
			return err
		}
	}
	_, err = f.WriteString(pattern + "\n")
	return err
}

// RemoveSideWorktree removes a worktree created by AddSideWorktree. A path
// this code did not record is left alone: the function never guesses.
func RemoveSideWorktree(ctx context.Context, worktree, dir string) {
	r, err := openRepo(ctx, worktree)
	if err != nil {
		return
	}
	record, ok := sideWorktreeRecordFor(r.gitDir, dir)
	if !ok {
		return
	}
	_ = removeOwnedSideWorktree(ctx, r, dir, record)
}

// TreeDiff renders a bounded unified diff between two directories, for the
// user who has to reconcile a diverged tree. The full text is written
// beside the side worktree by the caller.
func TreeDiff(ctx context.Context, left, right string, maxLines int) string {
	ls, err := TakeSnapshot(left)
	if err != nil {
		return ""
	}
	rs, err := TakeSnapshot(right)
	if err != nil {
		return ""
	}
	var paths []string
	seen := make(map[string]struct{})
	for _, d := range CompareSnapshots(ls, rs) {
		if _, ok := seen[d.Path]; ok {
			continue
		}
		seen[d.Path] = struct{}{}
		paths = append(paths, d.Path)
	}
	sort.Strings(paths)
	var out strings.Builder
	lines := 0
	for _, p := range paths {
		if lines >= maxLines {
			out.WriteString("\n[diff truncated]\n")
			break
		}
		a := filepath.Join(left, filepath.FromSlash(p))
		b := filepath.Join(right, filepath.FromSlash(p))
		cmd := exec.CommandContext(ctx, "git", "-c", "core.quotepath=false",
			"diff", "--no-index", "--no-color", "--no-ext-diff", "--", a, b)
		body, _ := cmd.Output() // exit status 1 means "differs", which is fine
		for _, line := range strings.Split(strings.TrimRight(string(body), "\n"), "\n") {
			if line == "" {
				continue
			}
			out.WriteString(line + "\n")
			lines++
			if lines >= maxLines {
				break
			}
		}
	}
	return out.String()
}

// parseModes reads "path<TAB>mode" lines.
func parseModes(body []byte) (map[string]uint32, error) {
	out := make(map[string]uint32)
	for _, line := range strings.Split(string(body), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		tab := strings.LastIndexByte(line, '\t')
		if tab < 0 {
			return nil, fmt.Errorf("%w: unparseable mode line %q", ErrCorrupt, line)
		}
		p := line[:tab]
		if _, err := cleanRel(p); err != nil {
			return nil, err
		}
		mode, err := strconv.ParseUint(line[tab+1:], 8, 32)
		if err != nil {
			return nil, fmt.Errorf("%w: unparseable mode for %s: %v", ErrCorrupt, p, err)
		}
		out[p] = uint32(mode)
	}
	return out, nil
}

// parseDirs reads "path<TAB>mode" lines into directory entries.
func parseDirs(body []byte) ([]Entry, error) {
	modes, err := parseModes(body)
	if err != nil {
		return nil, err
	}
	dirs := make([]Entry, 0, len(modes))
	for p, mode := range modes {
		dirs = append(dirs, Entry{Path: p, Kind: KindDir, Mode: mode})
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Path < dirs[j].Path })
	return dirs, nil
}

// parseLines reads non-empty lines.
func parseLines(body []byte) []string {
	var out []string
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	sort.Strings(out)
	return out
}

// parseUntrackedTar hashes the untracked payload while it is still in
// memory, so the manifest describes exactly the bytes that will be applied.
func parseUntrackedTar(body []byte, modes map[string]uint32) ([]Entry, error) {
	tr := tar.NewReader(bytes.NewReader(body))
	var out []Entry
	seen := make(map[string]struct{})
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: read untracked tar: %v", ErrCorrupt, err)
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		p, err := cleanRel(hdr.Name)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[p]; ok {
			return nil, fmt.Errorf("%w: %s appears twice", ErrCorrupt, p)
		}
		seen[p] = struct{}{}
		mode, ok := modes[p]
		if !ok {
			mode = uint32(hdr.Mode) & 0o777
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			out = append(out, Entry{
				Path: p, Kind: KindSymlink, Mode: mode,
				Size: int64(len(hdr.Linkname)), SHA256: hashBytes([]byte(hdr.Linkname)),
			})
		case tar.TypeReg:
			h := sha256.New()
			n, err := io.Copy(h, tr)
			if err != nil {
				return nil, fmt.Errorf("%w: read untracked %s: %v", ErrCorrupt, p, err)
			}
			if n != hdr.Size {
				return nil, fmt.Errorf("%w: untracked %s is %d bytes, header says %d", ErrCorrupt, p, n, hdr.Size)
			}
			out = append(out, Entry{
				Path: p, Kind: KindFile, Mode: mode,
				Size: n, SHA256: hex.EncodeToString(h.Sum(nil)),
			})
		default:
			return nil, fmt.Errorf("%w: untracked entry %s has unsupported type %q", ErrCorrupt, p, string(hdr.Typeflag))
		}
	}
	return out, nil
}

// writeContainerFromBytes writes a v1 container from in-memory sections.
func writeContainerFromBytes(dst io.Writer, pack, untarred []byte, m *Manifest) error {
	tw := tar.NewWriter(dst)
	for _, section := range []struct {
		name string
		body []byte
	}{
		{SectionPack, pack},
		{SectionUntracked, untarred},
	} {
		hdr := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     section.name,
			Mode:     0o644,
			Size:     int64(len(section.body)),
			Format:   tar.FormatGNU,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if _, err := tw.Write(section.body); err != nil {
			return err
		}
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

// sanitizeSegment keeps a session or handoff id usable as a directory name.
func sanitizeSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "handoff"
	}
	return b.String()
}

// SideWorktreeDiffPath is where the full reconciliation diff is written.
func SideWorktreeDiffPath(sideDir string) string {
	return sideDir + ".diff"
}
