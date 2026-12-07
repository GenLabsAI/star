package review

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitRepo creates a committed repository with one file and returns its
// directory.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "config", "user.email", "review@example.com")
	runGit(t, dir, "config", "user.name", "Review Test")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "a.go")
	runGit(t, dir, "commit", "-qm", "initial")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Review Test",
		"GIT_AUTHOR_EMAIL=review@example.com",
		"GIT_COMMITTER_NAME=Review Test",
		"GIT_COMMITTER_EMAIL=review@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func TestGitSourceChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := gitRepo(t)

	t.Run("clean tree", func(t *testing.T) {
		_, err := GitSource{Dir: dir}.Collect(ctx, Uncommitted())
		if !errors.Is(err, ErrNoChanges) {
			t.Fatalf("error = %v, want ErrNoChanges", err)
		}
	})

	t.Run("unstaged edit", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\nfunc A() { _ = missing }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		input, err := GitSource{Dir: dir}.Collect(ctx, Uncommitted())
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		if !strings.Contains(input.Text, "Unstaged changes") {
			t.Fatalf("text missing the unstaged section:\n%s", input.Text)
		}
		if !contains(input.Files, "a.go") {
			t.Fatalf("files = %v, want a.go", input.Files)
		}
	})

	t.Run("untracked file", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "new.go"), []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		input, err := GitSource{Dir: dir}.Collect(ctx, Uncommitted())
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		if !strings.Contains(input.Text, "New file: new.go") {
			t.Fatalf("text missing the new file:\n%s", input.Text)
		}
	})
}

func TestGitSourceTooLarge(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t)

	big := strings.Repeat("func B() {}\n", 400)
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"+big), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := GitSource{Dir: dir, Limit: 128}.Collect(context.Background(), Uncommitted())
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("error = %v, want *TooLargeError", err)
	}
	if tooLarge.Limit != 128 {
		t.Fatalf("limit = %d, want 128", tooLarge.Limit)
	}
	if !strings.Contains(err.Error(), "128 B") {
		t.Fatalf("message does not name the limit: %q", err.Error())
	}
}

func TestGitSourcePath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := gitRepo(t)

	input, err := GitSource{Dir: dir}.Collect(ctx, Path("a.go"))
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !strings.Contains(input.Text, "    1| package a") {
		t.Fatalf("text is not line-numbered:\n%s", input.Text)
	}

	_, err = GitSource{Dir: dir}.Collect(ctx, Path("missing.go"))
	if !errors.Is(err, ErrNoChanges) {
		t.Fatalf("missing path error = %v, want ErrNoChanges", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.go"), []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirInput, err := GitSource{Dir: dir}.Collect(ctx, Path("sub"))
	if err != nil {
		t.Fatalf("Collect dir: %v", err)
	}
	if !contains(dirInput.Files, "sub/b.go") {
		t.Fatalf("files = %v, want sub/b.go", dirInput.Files)
	}
}

func TestGitSourceRange(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := gitRepo(t)

	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\nfunc A() { println(1) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "commit", "-qam", "change")

	input, err := GitSource{Dir: dir}.Collect(ctx, Range("HEAD~1", "HEAD"))
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !strings.Contains(input.Text, "Changes in HEAD~1..HEAD") {
		t.Fatalf("text missing the range header:\n%s", input.Text)
	}
	if !strings.Contains(input.Text, "+func A() { println(1) }") {
		t.Fatalf("text missing the added line:\n%s", input.Text)
	}

	if _, err := (GitSource{Dir: dir}).Collect(ctx, Range("--output=/tmp/x", "HEAD")); err == nil {
		t.Fatal("Collect accepted a ref that looks like a flag")
	}
	if _, err := (GitSource{Dir: dir}).Collect(ctx, Range("HEAD", "HEAD")); !errors.Is(err, ErrNoChanges) {
		t.Fatalf("empty range error = %v, want ErrNoChanges", err)
	}
}

func TestParseCommand(t *testing.T) {
	t.Parallel()

	cases := []struct {
		input  string
		ok     bool
		mode   Mode
		target Target
	}{
		{"/review", true, ModeReview, Uncommitted()},
		{"  /review  ", true, ModeReview, Uncommitted()},
		{"/security-review", true, ModeSecurity, Uncommitted()},
		{"/review internal/review", true, ModeReview, Path("internal/review")},
		{"/review main..HEAD", true, ModeReview, Range("main", "HEAD")},
		{"/reviewer please", false, ModeReview, Target{}},
		{"/reviews", false, ModeReview, Target{}},
		{"review this", false, ModeReview, Target{}},
		{"", false, ModeReview, Target{}},
	}
	for _, tc := range cases {
		cmd, ok := ParseCommand(tc.input)
		if ok != tc.ok {
			t.Fatalf("ParseCommand(%q) ok = %v, want %v", tc.input, ok, tc.ok)
		}
		if !ok {
			continue
		}
		if cmd.Mode != tc.mode {
			t.Fatalf("ParseCommand(%q) mode = %q, want %q", tc.input, cmd.Mode, tc.mode)
		}
		if cmd.Target.Key() != tc.target.Key() {
			t.Fatalf("ParseCommand(%q) target = %q, want %q", tc.input, cmd.Target.Key(), tc.target.Key())
		}
	}
}

func TestFixPrompt(t *testing.T) {
	t.Parallel()

	prompt := FixPrompt(Finding{
		File:     "a.go",
		Line:     12,
		Severity: SeverityError,
		Message:  "the error is dropped",
		Fix:      "return err",
	})
	for _, want := range []string{"a.go:12", "the error is dropped", "return err", "make the smallest fix"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
