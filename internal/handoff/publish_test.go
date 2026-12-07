package handoff

// The branch transport and the shell applier, proven without a cloud
// account: a bundle is published to a bare repository, fetched by a second
// clone the way the cloud setup fetches it, applied with the POSIX script,
// and the two dirty trees are compared through git itself.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPublishAndShellApplyRoundTrip(t *testing.T) {
	t.Parallel()

	src, bare, base := dirtySourceRepo(t)

	var bundle bytes.Buffer
	m, err := Create(context.Background(), src, &bundle, Options{})
	require.NoError(t, err)
	require.Equal(t, base, m.Base)

	bundlePath := filepath.Join(t.TempDir(), "tree.bundle")
	require.NoError(t, os.WriteFile(bundlePath, bundle.Bytes(), 0o600))

	published, err := Publish(t.Context(), src, m, bundlePath, PublishOptions{RemoteURL: bare})
	require.NoError(t, err)
	require.Equal(t, "star/handoff/"+m.HandoffID, published.Branch)
	require.Equal(t, m.HandoffID, published.CloudRef.HandoffID)

	// The branch is content-addressed: publishing the same tree again is
	// a no-op, not a non-fast-forward rejection, and names the same commit.
	again, err := Publish(t.Context(), src, m, bundlePath, PublishOptions{RemoteURL: bare})
	require.NoError(t, err)
	require.Equal(t, published.Commit, again.Commit)

	target := cloneAt(t, bare, base)
	applyPublishedBranch(t, target, published.Branch)

	// git itself must agree, including the staged/unstaged split.
	require.Equal(t, gitOut(t, src, "status", "--porcelain=v1", "--untracked-files=all"),
		gitOut(t, target, "status", "--porcelain=v1", "--untracked-files=all"))
	require.Equal(t, gitOut(t, src, "diff", "--cached", "--name-status"),
		gitOut(t, target, "diff", "--cached", "--name-status"))

	// And so must the manifest, file by file.
	diffs, err := VerifyTree(m, target)
	require.NoError(t, err)
	require.Empty(t, diffs)

	// A second run is a no-op, not a dirty-target refusal.
	out, err := runShell(t, target, published.Branch)
	require.NoError(t, err)
	require.Contains(t, out, "already applied")
}

func TestShellApplyRefusesCorruptBundle(t *testing.T) {
	t.Parallel()

	src, bare, base := dirtySourceRepo(t)
	var bundle bytes.Buffer
	m, err := Create(context.Background(), src, &bundle, Options{})
	require.NoError(t, err)
	bundlePath := filepath.Join(t.TempDir(), "tree.bundle")
	data := bundle.Bytes()
	// Flip a byte inside tree.pack; the section digest must catch it
	// before any file is written.
	at := bytes.Index(data, []byte("tree.pack"))
	require.GreaterOrEqual(t, at, 0)
	// Inside the pack payload, past the tar header, so the container still
	// reads and the section digest is what refuses it.
	data[at+1024] ^= 0xff
	require.NoError(t, os.WriteFile(bundlePath, data, 0o600))

	published, err := Publish(t.Context(), src, m, bundlePath, PublishOptions{RemoteURL: bare})
	require.NoError(t, err)

	target := cloneAt(t, bare, base)
	out, err := runShell(t, target, published.Branch)
	require.Error(t, err)
	require.Contains(t, out, "digest does not match")
	require.Empty(t, strings.TrimSpace(gitOut(t, target, "status", "--porcelain", "--untracked-files=all")))
}

func runShell(t *testing.T, target, branch string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	git(t, target, "fetch", "--quiet", "origin", "refs/heads/"+branch+":refs/remotes/origin/"+branch)
	archive := exec.Command("git", "-C", target, "archive", "--format=tar", "refs/remotes/origin/"+branch, ".star/handoff")
	archive.Env = cleanGitEnv()
	var buf bytes.Buffer
	archive.Stdout = &buf
	require.NoError(t, archive.Run())
	untar := exec.Command("tar", "-x", "-C", dir)
	untar.Stdin = &buf
	require.NoError(t, untar.Run())

	cmd := exec.Command("sh", filepath.Join(dir, ".star/handoff/apply.sh"), filepath.Join(dir, ".star/handoff/bundle.tar"), target)
	cmd.Env = cleanGitEnv()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func applyPublishedBranch(t *testing.T, target, branch string) {
	t.Helper()
	out, err := runShell(t, target, branch)
	require.NoErrorf(t, err, "applier output:\n%s", out)
	require.Contains(t, out, "applied "+branch[len(BranchPrefix):])
}

func dirtySourceRepo(t *testing.T) (src, bare, base string) {
	t.Helper()
	src = t.TempDir()
	git(t, src, "init", "-q", "-b", "main")
	git(t, src, "config", "user.email", "proof@star.test")
	git(t, src, "config", "user.name", "Star Proof")
	write := func(path, body string) {
		full := filepath.Join(src, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}
	write(".gitignore", "build/\ndebug.log\n")
	write("README.md", "base readme\n")
	write("src/main.go", "package main\n\nfunc main() {}\n")
	write("extra.txt", "staged deletion\n")
	write("keep.txt", "mode change\n")
	git(t, src, "add", "-A")
	git(t, src, "commit", "-q", "-m", "base")
	base = strings.TrimSpace(gitOut(t, src, "rev-parse", "HEAD"))

	bare = filepath.Join(t.TempDir(), "remote.git")
	git(t, filepath.Dir(bare), "init", "-q", "--bare", "-b", "main", bare)
	git(t, src, "remote", "add", "origin", bare)
	git(t, src, "push", "-q", "origin", "main")

	// Unstaged edit, staged addition, staged deletion, unstaged deletion.
	write("src/main.go", "package main\n\nfunc main() { println(\"dirty\") }\n")
	write("staged/new.txt", "staged addition\n")
	write("staged note with space.md", "staged, and the path has a space\n")
	git(t, src, "add", "staged/new.txt", "staged note with space.md")
	git(t, src, "rm", "-q", "extra.txt")
	require.NoError(t, os.Remove(filepath.Join(src, "README.md")))
	require.NoError(t, os.Chmod(filepath.Join(src, "keep.txt"), 0o600))

	// Untracked: nested file, executable, hidden mode, symlink, empty dir.
	write("notes/nested.md", "untracked notes\n")
	write("notes/with space.txt", "untracked, and the path has a space\n")
	write("scripts/run.sh", "#!/bin/sh\necho hi\n")
	require.NoError(t, os.Chmod(filepath.Join(src, "scripts/run.sh"), 0o755))
	write("secret.txt", "0600\n")
	require.NoError(t, os.Chmod(filepath.Join(src, "secret.txt"), 0o600))
	require.NoError(t, os.Symlink("src/main.go", filepath.Join(src, "main.link")))
	require.NoError(t, os.MkdirAll(filepath.Join(src, "empty", "dir"), 0o700))
	// Ignored on purpose: stays behind.
	write("build/out.o", "object\n")
	return src, bare, base
}

func cloneAt(t *testing.T, bare, base string) string {
	t.Helper()
	target := filepath.Join(t.TempDir(), "target")
	git(t, filepath.Dir(target), "clone", "-q", bare, target)
	git(t, target, "checkout", "-q", "--detach", base)
	return target
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = cleanGitEnv()
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "git %s:\n%s", strings.Join(args, " "), out)
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = cleanGitEnv()
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "git %s:\n%s", strings.Join(args, " "), out)
	return string(out)
}

// TestPublishClearsTheStaleReturnBranchWithTokenAuth is S2: the delete push
// that clears a previous hold's snapshot has to carry the same credential
// helper as the branch push. With a token as the only credential, a delete
// built from literals fails at Debug level and the old snapshot survives to
// be replayed by a recreated orb.
func TestPublishClearsTheStaleReturnBranchWithTokenAuth(t *testing.T) {
	src, bare, base := dirtySourceRepo(t)
	var bundle bytes.Buffer
	m, err := Create(context.Background(), src, &bundle, Options{})
	require.NoError(t, err)
	bundlePath := filepath.Join(t.TempDir(), "tree.bundle")
	require.NoError(t, os.WriteFile(bundlePath, bundle.Bytes(), 0o600))

	// A snapshot from an earlier hold of the same content is already on
	// the return branch.
	git(t, bare, "update-ref", "refs/heads/"+ReturnBranch(m.HandoffID), base)

	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "argv.log")
	shim := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + logPath + "\nexec " + realGit + " \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, err = Publish(t.Context(), src, m, bundlePath, PublishOptions{RemoteURL: bare, Token: "test-token"})
	require.NoError(t, err)

	refs := gitOut(t, bare, "for-each-ref", "--format=%(refname)", "refs/heads/"+ReturnBranch(m.HandoffID))
	require.Empty(t, strings.TrimSpace(refs), "the previous hold's snapshot must be cleared")

	body, err := os.ReadFile(logPath)
	require.NoError(t, err)
	var deletes []string
	for _, line := range strings.Split(string(body), "\n") {
		if strings.Contains(line, ":refs/heads/"+ReturnBranch(m.HandoffID)) {
			deletes = append(deletes, line)
		}
	}
	require.Len(t, deletes, 1, "exactly one push should delete the stale branch")
	require.Contains(t, deletes[0], "credential.helper",
		"the delete push must use the same credential as the branch push")
}

func cleanGitEnv() []string {
	env := []string{}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_DATE=2000-01-01T00:00:00Z",
		"GIT_COMMITTER_DATE=2000-01-01T00:00:00Z",
		"LC_ALL=C",
	)
}
