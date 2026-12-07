package review

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// MaxDiffBytes is the most input a review sends to the model. A
	// target bigger than this is refused with *TooLargeError rather than
	// truncated: a silently truncated review would report "no findings"
	// for the half it never saw.
	MaxDiffBytes = 200 * 1024
	// MaxFiles caps how many files a directory review collects.
	MaxFiles = 200
	// maxFileBytes skips single files too large to be useful evidence.
	maxFileBytes = 256 * 1024
	// maxUntrackedFiles caps untracked files added to a changes review.
	maxUntrackedFiles = 40
)

// Input is the collected target text handed to the model.
type Input struct {
	// Text is the diff or numbered file content.
	Text string
	// Files lists the repository-relative paths included.
	Files []string
	// Label names the target for the prompt.
	Label string
}

// Source collects a target's text. Tests use a fake; GitSource is the real
// implementation.
type Source interface {
	Collect(ctx context.Context, t Target) (Input, error)
}

// GitSource reads git state in Dir. It never writes: every command is a
// read-only query with optional locks disabled.
type GitSource struct {
	Dir string
	// Limit overrides MaxDiffBytes when non-zero.
	Limit int
}

func (s GitSource) limit() int {
	if s.Limit > 0 {
		return s.Limit
	}
	return MaxDiffBytes
}

// Collect reads the target and refuses anything over the limit.
func (s GitSource) Collect(ctx context.Context, t Target) (Input, error) {
	if s.Dir == "" {
		return Input{}, errors.New("review has no working directory")
	}
	var (
		input Input
		err   error
	)
	switch t.Kind {
	case TargetRange:
		input, err = s.collectRange(ctx, t)
	case TargetPath:
		input, err = s.collectPath(ctx, t)
	default:
		input, err = s.collectChanges(ctx)
	}
	if err != nil {
		return Input{}, err
	}
	if len(input.Text) > s.limit() {
		return Input{}, &TooLargeError{
			Bytes: len(input.Text),
			Limit: s.limit(),
			Label: t.Label(),
		}
	}
	return input, nil
}

// collectChanges gathers staged and unstaged changes plus untracked files.
func (s GitSource) collectChanges(ctx context.Context) (Input, error) {
	status, err := s.git(ctx, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return Input{}, err
	}
	if strings.TrimSpace(status) == "" {
		return Input{}, fmt.Errorf("%w: the working tree is clean", ErrNoChanges)
	}

	var b strings.Builder
	files := map[string]bool{}
	b.WriteString("Review these uncommitted changes.\n")

	staged, err := s.git(ctx, "diff", "--cached", "--no-color", "--no-ext-diff")
	if err != nil {
		return Input{}, err
	}
	if strings.TrimSpace(staged) != "" {
		b.WriteString("\n=== Staged changes ===\n")
		b.WriteString(staged)
		collectDiffFiles(files, staged)
	}

	unstaged, err := s.git(ctx, "diff", "--no-color", "--no-ext-diff")
	if err != nil {
		return Input{}, err
	}
	if strings.TrimSpace(unstaged) != "" {
		b.WriteString("\n=== Unstaged changes ===\n")
		b.WriteString(unstaged)
		collectDiffFiles(files, unstaged)
	}

	untracked, err := s.git(ctx, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return Input{}, err
	}
	added := 0
	for _, name := range strings.Split(strings.TrimSpace(untracked), "\n") {
		name = strings.TrimSpace(name)
		if name == "" || added >= maxUntrackedFiles {
			continue
		}
		content, err := s.numberedFile(name)
		if err != nil {
			continue
		}
		b.WriteString("\n=== New file: " + name + " ===\n")
		b.WriteString(content)
		files[name] = true
		added++
	}

	return Input{Text: b.String(), Files: sortedKeys(files), Label: "uncommitted changes"}, nil
}

// collectRange gathers a commit range's diff.
func (s GitSource) collectRange(ctx context.Context, t Target) (Input, error) {
	if err := validRef(t.Base); err != nil {
		return Input{}, fmt.Errorf("invalid base ref %q: %w", t.Base, err)
	}
	if err := validRef(t.Head); err != nil {
		return Input{}, fmt.Errorf("invalid head ref %q: %w", t.Head, err)
	}
	diff, err := s.git(ctx, "diff", t.Base+".."+t.Head, "--no-color", "--no-ext-diff")
	if err != nil {
		return Input{}, err
	}
	if strings.TrimSpace(diff) == "" {
		return Input{}, fmt.Errorf("%w: %s is empty", ErrNoChanges, t.Label())
	}
	files := map[string]bool{}
	collectDiffFiles(files, diff)
	return Input{
		Text:  "Review these changes.\n\n=== Changes in " + t.Label() + " ===\n" + diff,
		Files: sortedKeys(files),
		Label: t.Label(),
	}, nil
}

// collectPath gathers a file or every text file under a directory.
func (s GitSource) collectPath(ctx context.Context, t Target) (Input, error) {
	root := filepath.Join(s.Dir, t.Path)
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Input{}, fmt.Errorf("%w: %s does not exist", ErrNoChanges, t.Path)
		}
		return Input{}, err
	}

	var files []string
	if info.IsDir() {
		walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if d.Name() == ".git" || d.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || len(files) >= MaxFiles {
				return nil
			}
			rel, err := filepath.Rel(s.Dir, path)
			if err != nil {
				return nil
			}
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if walkErr != nil {
			return Input{}, walkErr
		}
	} else {
		files = []string{filepath.ToSlash(t.Path)}
	}
	if len(files) == 0 {
		return Input{}, fmt.Errorf("%w: no files under %s", ErrNoChanges, t.Path)
	}
	sort.Strings(files)

	var b strings.Builder
	b.WriteString("Review these files.\n")
	included := make([]string, 0, len(files))
	for _, name := range files {
		content, err := s.numberedFile(name)
		if err != nil {
			continue
		}
		b.WriteString("\n=== File: " + name + " ===\n")
		b.WriteString(content)
		included = append(included, name)
	}
	if len(included) == 0 {
		return Input{}, fmt.Errorf("%w: no readable files under %s", ErrNoChanges, t.Path)
	}
	return Input{Text: b.String(), Files: included, Label: t.Path}, nil
}

// numberedFile reads a file and prefixes each line with its number, so the
// model can cite lines without counting. Binary and oversized files are
// skipped.
func (s GitSource) numberedFile(rel string) (string, error) {
	path := filepath.Join(s.Dir, filepath.FromSlash(rel))
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > maxFileBytes {
		return "", fmt.Errorf("%s is too large", rel)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(data[:min(len(data), 512)], 0) >= 0 {
		return "", fmt.Errorf("%s looks binary", rel)
	}
	var b strings.Builder
	for i, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		fmt.Fprintf(&b, "%5d| %s\n", i+1, line)
	}
	return b.String(), nil
}

// git runs a read-only git command in the source directory.
func (s GitSource) git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = s.Dir
	// GIT_OPTIONAL_LOCKS=0 keeps a status/diff from taking the index lock,
	// so a review cannot disturb a concurrent git operation.
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=cat")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

// validRef rejects refs that could be read as flags or invoke a shell.
func validRef(ref string) error {
	if ref == "" {
		return errors.New("empty ref")
	}
	if strings.HasPrefix(ref, "-") {
		return errors.New("ref starts with a dash")
	}
	for _, r := range ref {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '/', r == '-', r == '_', r == '~', r == '^', r == '@', r == '{', r == '}':
		default:
			return fmt.Errorf("unexpected character %q", r)
		}
	}
	return nil
}

// collectDiffFiles reads the b/ path of every diff header.
func collectDiffFiles(set map[string]bool, diff string) {
	for _, line := range strings.Split(diff, "\n") {
		if !strings.HasPrefix(line, "+++ ") {
			continue
		}
		name := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
		name = strings.TrimPrefix(name, "b/")
		if name == "" || name == "/dev/null" {
			continue
		}
		set[name] = true
	}
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
