package handoff

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// emptyTree is git's id for an empty tree, used when the source has no
// commits yet.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// inheritedGitVars are dropped from the environment so a bundler started
// from inside a git hook or a worktree cannot be redirected at another
// repository.
var inheritedGitVars = []string{
	"GIT_DIR",
	"GIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_NAMESPACE",
}

// gitConfig is applied to every invocation. It makes the output we parse
// independent of the user's configuration: paths unquoted, no line-ending
// translation, mode changes visible, no user hooks firing during our
// plumbing.
var gitConfig = []string{
	"-c", "core.quotepath=false",
	"-c", "core.autocrlf=false",
	"-c", "core.safecrlf=false",
	"-c", "core.fileMode=true",
	"-c", "core.hooksPath=",
	"-c", "advice.detachedHead=false",
	"-c", "pack.threads=0",
}

// gitEnv is the environment every git child gets.
func gitEnv(extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		drop := false
		for _, name := range inheritedGitVars {
			if strings.HasPrefix(kv, name+"=") {
				drop = true
				break
			}
		}
		if !drop {
			env = append(env, kv)
		}
	}
	env = append(env,
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
		"LC_ALL=C",
	)
	return append(env, extra...)
}

// gitRepo is a worktree the package operates on.
type gitRepo struct {
	dir    string
	gitDir string
}

// openRepo resolves a path to a git worktree.
func openRepo(ctx context.Context, dir string) (*gitRepo, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("%w: empty path", ErrTargetNotRepo)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	out, err := runGit(ctx, abs, nil, nil, nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrTargetNotRepo, abs, err)
	}
	return &gitRepo{dir: abs, gitDir: strings.TrimSpace(string(out))}, nil
}

// git runs a git command and returns its trimmed stdout.
func (r *gitRepo) git(ctx context.Context, env []string, args ...string) (string, error) {
	out, err := runGit(ctx, r.dir, env, nil, nil, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\n"), nil
}

// gitBytes runs a git command and returns raw stdout.
func (r *gitRepo) gitBytes(ctx context.Context, env []string, args ...string) ([]byte, error) {
	return runGit(ctx, r.dir, env, nil, nil, args...)
}

// gitStream runs a git command with a caller-supplied stdin and stdout.
func (r *gitRepo) gitStream(ctx context.Context, env []string, stdin io.Reader, stdout io.Writer, args ...string) error {
	_, err := runGit(ctx, r.dir, env, stdin, stdout, args...)
	return err
}

// runGit is the single place a git child is started.
func runGit(ctx context.Context, dir string, env []string, stdin io.Reader, stdout io.Writer, args ...string) ([]byte, error) {
	full := append(append([]string{}, gitConfig...), args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = gitEnv(env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdin = stdin
	var out bytes.Buffer
	if stdout != nil {
		cmd.Stdout = stdout
	} else {
		cmd.Stdout = &out
	}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}

// head returns the current commit, or "" when the repository has no commits.
func (r *gitRepo) head(ctx context.Context) (string, error) {
	out, err := r.git(ctx, nil, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(out), nil
}

// writeTree writes the tree for the repository's real index.
func (r *gitRepo) writeTree(ctx context.Context) (string, error) {
	out, err := r.git(ctx, nil, "write-tree")
	if err != nil {
		return "", err
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return emptyTree, nil
	}
	return out, nil
}

// worktreeTree stages the working tree's tracked changes into a scratch
// index and writes the resulting tree. The scratch index is a copy of the
// real one, so the staged/unstaged split stays recoverable and the source's
// index is never touched.
func (r *gitRepo) worktreeTree(ctx context.Context, scratchDir string) (string, error) {
	idx := filepath.Join(scratchDir, "index")
	if err := copyFile(filepath.Join(r.gitDir, "index"), idx); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("handoff: copy index: %w", err)
	}
	env := []string{"GIT_INDEX_FILE=" + idx}
	// -u updates tracked paths only: untracked files travel in their own
	// tar, so they must not leak into the tree.
	if _, err := r.git(ctx, env, "add", "--update", "--", "."); err != nil {
		// An empty repository has no pathspec to add.
		if !strings.Contains(err.Error(), "did not match any files") {
			return "", fmt.Errorf("handoff: stage working tree: %w", err)
		}
	}
	out, err := r.git(ctx, env, "write-tree")
	if err != nil {
		return "", fmt.Errorf("handoff: write working tree: %w", err)
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return emptyTree, nil
	}
	return out, nil
}

// treeEntry is one line of git ls-tree.
type treeEntry struct {
	Mode string
	Type string
	OID  string
	Path string
}

// lsTree lists a tree recursively.
func (r *gitRepo) lsTree(ctx context.Context, tree string) ([]treeEntry, error) {
	if tree == "" {
		tree = emptyTree
	}
	out, err := r.gitBytes(ctx, nil, "ls-tree", "-r", "-z", tree)
	if err != nil {
		return nil, err
	}
	var entries []treeEntry
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, fmt.Errorf("%w: unparseable ls-tree record %q", ErrCorrupt, rec)
		}
		meta := strings.Fields(string(rec[:tab]))
		if len(meta) != 3 {
			return nil, fmt.Errorf("%w: unparseable ls-tree record %q", ErrCorrupt, rec)
		}
		entries = append(entries, treeEntry{Mode: meta[0], Type: meta[1], OID: meta[2], Path: string(rec[tab+1:])})
	}
	return entries, nil
}

// treePaths returns the path set of a tree.
func (r *gitRepo) treePaths(ctx context.Context, tree string) (map[string]struct{}, error) {
	entries, err := r.lsTree(ctx, tree)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		paths[e.Path] = struct{}{}
	}
	return paths, nil
}

// untracked lists files git does not track and does not ignore.
func (r *gitRepo) untracked(ctx context.Context) ([]string, error) {
	out, err := r.gitBytes(ctx, nil, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	return splitZ(out), nil
}

// ignored lists ignored paths, collapsing directories so a node_modules
// tree costs one line instead of a hundred thousand.
func (r *gitRepo) ignored(ctx context.Context) ([]string, error) {
	out, err := r.gitBytes(ctx, nil, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	return splitZ(out), nil
}

// changedPaths returns the paths that differ between two trees.
func (r *gitRepo) changedPaths(ctx context.Context, a, b string) ([]string, error) {
	if a == "" {
		a = emptyTree
	}
	if b == "" {
		b = emptyTree
	}
	out, err := r.gitBytes(ctx, nil, "diff-tree", "-r", "-z", "--no-commit-id", "--name-only", a, b)
	if err != nil {
		return nil, err
	}
	return splitZ(out), nil
}

// status returns git's porcelain view of the worktree, which is how the
// applier detects a far side that is already dirty.
func (r *gitRepo) status(ctx context.Context) (string, error) {
	out, err := r.gitBytes(ctx, nil, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	// Turn NUL-separated records into one per line for error messages.
	records := splitZ(out)
	lines := make([]string, 0, len(records))
	for _, rec := range records {
		lines = append(lines, strings.ReplaceAll(rec, "\n", " "))
	}
	return strings.Join(lines, "\n"), nil
}

// hasObject reports whether an object (or commit-ish) resolves.
func (r *gitRepo) hasObject(ctx context.Context, rev string) bool {
	_, err := r.git(ctx, nil, "cat-file", "-e", rev)
	return err == nil
}

// indexPack imports a pack written by the source. A thin pack is completed
// from objects the target already has, which is exactly the requirement
// that the target hold the base commit.
func (r *gitRepo) indexPack(ctx context.Context, packPath string) error {
	f, err := os.Open(packPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := r.gitStream(ctx, nil, f, io.Discard, "index-pack", "--fix-thin", "--stdin"); err != nil {
		return fmt.Errorf("%w: import pack (the target must already have the base commit): %w", ErrCorrupt, err)
	}
	return nil
}

// batch reads objects by id without a process per object.
type batch struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
}

// newBatch starts a git cat-file --batch in the repository.
func (r *gitRepo) newBatch(ctx context.Context) (*batch, error) {
	cmd := exec.CommandContext(ctx, "git", append(append([]string{}, gitConfig...), "cat-file", "--batch")...)
	cmd.Dir = r.dir
	cmd.Env = gitEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &batch{cmd: cmd, stdin: stdin, stdout: bufio.NewReaderSize(stdout, 1<<16)}, nil
}

// with streams one object's content into fn.
func (b *batch) with(oid string, fn func(io.Reader, int64) error) error {
	if _, err := fmt.Fprintf(b.stdin, "%s\n", oid); err != nil {
		return err
	}
	header, err := b.stdout.ReadString('\n')
	if err != nil {
		return err
	}
	header = strings.TrimSuffix(header, "\n")
	fields := strings.Fields(header)
	if len(fields) == 2 && fields[1] == "missing" {
		return fmt.Errorf("%w: object %s is absent after importing the pack", ErrCorrupt, oid)
	}
	if len(fields) != 3 {
		return fmt.Errorf("%w: unparseable cat-file header %q", ErrCorrupt, header)
	}
	size, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil {
		return fmt.Errorf("%w: unparseable cat-file size %q", ErrCorrupt, header)
	}
	if err := fn(io.LimitReader(b.stdout, size), size); err != nil {
		return err
	}
	if _, err := b.stdout.Discard(1); err != nil { // trailing newline
		return err
	}
	return nil
}

// close shuts the batch process down.
func (b *batch) close() {
	_ = b.stdin.Close()
	_ = b.cmd.Wait()
}

// missingObjects returns the ids git cannot resolve.
func (r *gitRepo) missingObjects(ctx context.Context, oids []string) ([]string, error) {
	uniq := make(map[string]struct{}, len(oids))
	ordered := make([]string, 0, len(oids))
	for _, oid := range oids {
		if oid == "" {
			continue
		}
		if _, ok := uniq[oid]; ok {
			continue
		}
		uniq[oid] = struct{}{}
		ordered = append(ordered, oid)
	}
	if len(ordered) == 0 {
		return nil, nil
	}
	in := strings.NewReader(strings.Join(ordered, "\n") + "\n")
	out, err := runGit(ctx, r.dir, nil, in, nil, "cat-file", "--batch-check")
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if strings.HasSuffix(line, " missing") {
			missing = append(missing, strings.Fields(line)[0])
		}
	}
	return missing, nil
}

// splitZ splits NUL-separated git output.
func splitZ(b []byte) []string {
	var out []string
	for _, rec := range bytes.Split(b, []byte{0}) {
		if len(rec) > 0 {
			out = append(out, string(rec))
		}
	}
	return out
}

// copyFile copies src to dst, creating dst if needed.
func copyFile(src, dst string) error {
	s, err := os.Open(src)
	if err != nil {
		return err
	}
	defer s.Close()
	d, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(d, s); err != nil {
		d.Close()
		return err
	}
	return d.Close()
}
