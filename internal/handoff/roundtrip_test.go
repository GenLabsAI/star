package handoff

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// fixture is a source repository with the kind of dirty tree a working
// session actually has.
type fixture struct {
	src  string
	base string
}

func TestRoundTripDirtyTree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	source := takeSnapshot(t, f.src)

	var bundle bytes.Buffer
	m, err := Create(ctx, f.src, &bundle, Options{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if m.HandoffID == "" {
		t.Fatal("Create returned a manifest with no handoff id")
	}
	again := takeSnapshot(t, f.src)
	if diff := CompareSnapshots(source, again); len(diff) != 0 {
		t.Fatalf("bundling changed the source tree:\n%s", diffLines(diff))
	}

	far := cloneAtBase(t, f.src)
	rep, err := Apply(ctx, bytes.NewReader(bundle.Bytes()), far, ApplyOptions{ExpectID: m.HandoffID})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if rep.HandoffID != m.HandoffID {
		t.Fatalf("applied %s, bundled %s", rep.HandoffID, m.HandoffID)
	}

	// The claim: byte-identical trees, checked by walking both, not by
	// asking the manifest whether it agrees with itself. The scope is
	// everything a bundle is meant to carry, i.e. not gitignored paths.
	ignored := ignoredPaths(t, f.src)
	if diff := CompareSnapshots(pruneSnapshot(source, ignored), pruneSnapshot(takeSnapshot(t, far), ignored)); len(diff) != 0 {
		t.Fatalf("trees differ after apply:\n%s", diffLines(diff))
	}
	// And the only thing left behind is exactly the ignored content.
	if diff := CompareSnapshots(pruneSnapshot(source, ignored), takeSnapshot(t, far)); len(diff) != 0 {
		t.Fatalf("trees differ outside the ignored scope:\n%s", diffLines(diff))
	}

	// git agrees about what kind of dirty this is, so the staged/unstaged
	// split survived too.
	if got, want := gitT(t, far, "status", "--porcelain=v1", "-uall"), gitT(t, f.src, "status", "--porcelain=v1", "-uall"); got != want {
		t.Fatalf("status differs\nsource:\n%s\nfar:\n%s", want, got)
	}
	if got, want := gitT(t, far, "diff", "--cached", "--name-only"), gitT(t, f.src, "diff", "--cached", "--name-only"); got != want {
		t.Fatalf("staged set differs\nsource:\n%s\nfar:\n%s", want, got)
	}

	// Spot checks, so a bug in the comparison helper cannot quietly pass
	// the test on its own.
	if got := modeOf(t, far, ".secrets/token"); got != 0o600 {
		t.Errorf(".secrets/token mode = %04o, want 0600", got)
	}
	if got := modeOf(t, far, "tools/gen.bin"); got != 0o755 {
		t.Errorf("tools/gen.bin mode = %04o, want 0755", got)
	}
	if got := modeOf(t, far, "private"); got != 0o700 {
		t.Errorf("private mode = %04o, want 0700", got)
	}
	if _, err := os.Stat(filepath.Join(far, "src/old.go")); !os.IsNotExist(err) {
		t.Error("src/old.go was deleted in the source but survived the apply")
	}
	if _, err := os.Stat(filepath.Join(far, "src/legacy.go")); !os.IsNotExist(err) {
		t.Error("src/legacy.go was staged-deleted in the source but survived the apply")
	}
	if _, err := os.Stat(filepath.Join(far, "build/out.o")); !os.IsNotExist(err) {
		t.Error("gitignored build/out.o travelled in the bundle")
	}
	if target, err := os.Readlink(filepath.Join(far, "notes/link")); err != nil || target != "deep/scratch.md" {
		t.Errorf("symlink notes/link = %q, %v; want deep/scratch.md", target, err)
	}
	if diffs, err := VerifyTree(m, far); err != nil || len(diffs) != 0 {
		t.Errorf("VerifyTree(%s) = %v, %v", far, diffs, err)
	}
}

func TestBundleIsDeterministic(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)

	var first, second bytes.Buffer
	m1, err := Create(ctx, f.src, &first, Options{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	m2, err := Create(ctx, f.src, &second, Options{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if m1.HandoffID != m2.HandoffID {
		t.Fatalf("handoff id changed between runs: %s != %s", m1.HandoffID, m2.HandoffID)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatalf("bundle bytes changed between runs: %d != %d", first.Len(), second.Len())
	}
}

func TestRefusesCorruptBundle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	far := cloneAtBase(t, f.src)
	clean := takeSnapshot(t, far)

	cases := []struct {
		name   string
		mutate func(t *testing.T, parts []bundlePart, m *Manifest) []bundlePart
	}{
		{
			name: "pack byte flipped",
			mutate: func(t *testing.T, parts []bundlePart, m *Manifest) []bundlePart {
				return flip(t, parts, SectionPack, 12)
			},
		},
		{
			name: "untracked tar byte flipped",
			mutate: func(t *testing.T, parts []bundlePart, m *Manifest) []bundlePart {
				return flip(t, parts, SectionUntracked, 512)
			},
		},
		{
			name: "manifest edited and re-addressed",
			mutate: func(t *testing.T, parts []bundlePart, m *Manifest) []bundlePart {
				m.Untracked[0].SHA256 = strings.Repeat("0", 64)
				id, err := ComputeID(m)
				if err != nil {
					t.Fatal(err)
				}
				m.HandoffID = id
				body, err := json.MarshalIndent(m, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				return replace(t, parts, SectionManifest, body)
			},
		},
		{
			name: "path escapes the worktree",
			mutate: func(t *testing.T, parts []bundlePart, m *Manifest) []bundlePart {
				m.Untracked = append(m.Untracked, Entry{Path: "../escape", Kind: KindFile, Mode: 0o644, Size: 1, SHA256: strings.Repeat("0", 64)})
				id, err := ComputeID(m)
				if err != nil {
					t.Fatal(err)
				}
				m.HandoffID = id
				body, err := json.MarshalIndent(m, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				return replace(t, parts, SectionManifest, body)
			},
		},
		{
			name: "manifest removed",
			mutate: func(t *testing.T, parts []bundlePart, m *Manifest) []bundlePart {
				var out []bundlePart
				for _, p := range parts {
					if p.name != SectionManifest {
						out = append(out, p)
					}
				}
				return out
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts, m := bundleParts(t, f)
			parts = tc.mutate(t, parts, m)
			_, err := Apply(ctx, bytes.NewReader(joinParts(t, parts)), far, ApplyOptions{})
			if err == nil {
				t.Fatal("Apply accepted a corrupt bundle")
			}
			if !isOneOf(err, ErrCorrupt, ErrUnsupported) {
				t.Fatalf("Apply error = %v, want a corruption error", err)
			}
			if diff := CompareSnapshots(clean, takeSnapshot(t, far)); len(diff) != 0 {
				t.Fatalf("a refused bundle still changed the target:\n%s", diffLines(diff))
			}
		})
	}
}

func TestRefusesWrongID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	far := cloneAtBase(t, f.src)
	var bundle bytes.Buffer
	if _, err := Create(ctx, f.src, &bundle, Options{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, err := Apply(ctx, bytes.NewReader(bundle.Bytes()), far, ApplyOptions{ExpectID: "ho_00000000000000000000000000000000"})
	if !isOneOf(err, ErrCorrupt) {
		t.Fatalf("Apply error = %v, want ErrCorrupt", err)
	}
}

func TestRefusesDirtyTarget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	far := cloneAtBase(t, f.src)
	writeFile(t, far, "README.md", "the far side already had thoughts\n", 0o644)
	before := takeSnapshot(t, far)

	var bundle bytes.Buffer
	if _, err := Create(ctx, f.src, &bundle, Options{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, err := Apply(ctx, bytes.NewReader(bundle.Bytes()), far, ApplyOptions{})
	if !isOneOf(err, ErrTargetDirty) {
		t.Fatalf("Apply error = %v, want ErrTargetDirty", err)
	}
	if diff := CompareSnapshots(before, takeSnapshot(t, far)); len(diff) != 0 {
		t.Fatalf("a refused apply changed the target:\n%s", diffLines(diff))
	}
}

func TestRefusesWrongBase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	far := cloneAtBase(t, f.src)
	gitT(t, far, "commit", "--quiet", "--allow-empty", "-m", "cloud work")

	var bundle bytes.Buffer
	if _, err := Create(ctx, f.src, &bundle, Options{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, err := Apply(ctx, bytes.NewReader(bundle.Bytes()), far, ApplyOptions{})
	if !isOneOf(err, ErrBaseMismatch) {
		t.Fatalf("Apply error = %v, want ErrBaseMismatch", err)
	}
}

// A bundle is a one-way patch: once applied, the target is dirty, so a second
// apply is refused rather than merged.
func TestSecondApplyIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	far := cloneAtBase(t, f.src)

	var bundle bytes.Buffer
	if _, err := Create(ctx, f.src, &bundle, Options{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := Apply(ctx, bytes.NewReader(bundle.Bytes()), far, ApplyOptions{}); err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	_, err := Apply(ctx, bytes.NewReader(bundle.Bytes()), far, ApplyOptions{})
	if !isOneOf(err, ErrTargetDirty) {
		t.Fatalf("second Apply error = %v, want ErrTargetDirty", err)
	}
}

func TestDetectsConcurrentChange(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("file edited during the bundle", func(t *testing.T) {
		f := newFixture(t)
		_, err := Create(ctx, f.src, io.Discard, Options{Hook: func(s Stage) error {
			if s != StagePacked {
				return nil
			}
			return os.WriteFile(filepath.Join(f.src, "src/util.go"), []byte("edited while bundling\n"), 0o644)
		}})
		if !isOneOf(err, ErrConcurrentChange) {
			t.Fatalf("Create error = %v, want ErrConcurrentChange", err)
		}
		if !strings.Contains(err.Error(), "src/util.go") {
			t.Fatalf("error does not name the file: %v", err)
		}
	})

	t.Run("file appears during the bundle", func(t *testing.T) {
		f := newFixture(t)
		_, err := Create(ctx, f.src, io.Discard, Options{Hook: func(s Stage) error {
			if s != StageIndexed {
				return nil
			}
			return os.WriteFile(filepath.Join(f.src, "appeared.txt"), []byte("a build started mid-bundle\n"), 0o644)
		}})
		if !isOneOf(err, ErrConcurrentChange) {
			t.Fatalf("Create error = %v, want ErrConcurrentChange", err)
		}
		if !strings.Contains(err.Error(), "appeared.txt") {
			t.Fatalf("error does not name the file: %v", err)
		}
	})
}

func TestAdaptiveFormatStillRoundTrips(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	source := takeSnapshot(t, f.src)

	// A full pack needs no base commit on the far side, at the cost of
	// carrying every unchanged byte.
	var bundle bytes.Buffer
	if _, err := Create(ctx, f.src, &bundle, Options{Full: true}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	far := t.TempDir()
	gitT(t, filepath.Dir(far), "init", far)
	if _, err := Apply(ctx, bytes.NewReader(bundle.Bytes()), far, ApplyOptions{Force: true}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ignored := ignoredPaths(t, f.src)
	if diff := CompareSnapshots(pruneSnapshot(source, ignored), pruneSnapshot(takeSnapshot(t, far), ignored)); len(diff) != 0 {
		t.Fatalf("trees differ after apply:\n%s", diffLines(diff))
	}
}

// newFixture builds a source repository whose working tree exercises every
// shape a bundle has to carry.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "src worktree")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "init", "--quiet", src)
	gitT(t, src, "config", "user.name", "src-machine")
	gitT(t, src, "config", "user.email", "src@example.invalid")

	// Base: the state both machines share.
	writeFile(t, src, "README.md", "# demo\n\nbase text\n", 0o644)
	writeFile(t, src, "src/main.go", "package main\n\nfunc main() {}\n", 0o644)
	writeFile(t, src, "src/util.go", "package main\n\nfunc util() string { return \"base\" }\n", 0o644)
	writeFile(t, src, "src/old.go", "package main\n\nfunc old() {}\n", 0o644)
	writeFile(t, src, "src/legacy.go", "package main\n\nfunc legacy() {}\n", 0o644)
	writeFile(t, src, "assets/logo.png", string(binaryBlob(4096, 7)), 0o644)
	writeFile(t, src, "scripts/keep.sh", "#!/bin/sh\necho base\n", 0o644)
	writeFile(t, src, "docs/unicode.txt", "héllo — 世界\nno trailing newline", 0o644)
	writeFile(t, src, ".gitignore", "build/\n*.log\n", 0o644)
	if err := os.MkdirAll(filepath.Join(src, "deploy"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, src, "deploy/config.yml", "env: base\n", 0o644)
	gitT(t, src, "add", "-A")
	gitT(t, src, "commit", "--quiet", "-m", "base")
	base := gitT(t, src, "rev-parse", "HEAD")

	// Dirty: one of everything, because a working session is dirty.
	writeFile(t, src, "README.md", "# demo\n\nbase text\n\nan unstaged paragraph\n", 0o644)
	writeFile(t, src, "src/util.go", "package main\n\nfunc util() string { return \"staged\" }\n", 0o644)
	gitT(t, src, "add", "src/util.go")
	writeFile(t, src, "src/new.go", "package main\n\nfunc fresh() {}\n", 0o644)
	gitT(t, src, "add", "src/new.go")
	if err := os.Remove(filepath.Join(src, "src/old.go")); err != nil {
		t.Fatal(err)
	}
	gitT(t, src, "rm", "--quiet", "src/legacy.go")
	writeFile(t, src, "assets/logo.png", string(binaryBlob(6000, 11)), 0o644)
	if err := os.Chmod(filepath.Join(src, "scripts/keep.sh"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Untracked: nested, secret, executable, binary, a symlink, an empty
	// directory and a mode-restricted one.
	writeFile(t, src, "notes/deep/scratch.md", "- a scratch note\n", 0o644)
	writeFile(t, src, ".secrets/token", "s3cr3t\n", 0o600)
	writeFile(t, src, "tools/gen.bin", string(binaryBlob(64*1024, 3)), 0o755)
	if err := os.MkdirAll(filepath.Join(src, "private"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(src, "private"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, src, "private/notes.txt", "private notes\n", 0o600)
	if err := os.MkdirAll(filepath.Join(src, "tmpwork"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("deep/scratch.md", filepath.Join(src, "notes/link")); err != nil {
		t.Fatal(err)
	}

	// Ignored: belongs to the environment, not to the session.
	writeFile(t, src, "build/out.o", "compiled\n", 0o644)
	if err := os.Chmod(filepath.Join(src, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &fixture{src: src, base: base}
}

// cloneAtBase makes the far side: a different absolute path, a different
// git identity, only the base commit and nothing else.
func cloneAtBase(t *testing.T, src string) string {
	t.Helper()
	far := filepath.Join(t.TempDir(), "far side", "checkout")
	if err := os.MkdirAll(filepath.Dir(far), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, filepath.Dir(far), "clone", "--quiet", "--no-hardlinks", src, far)
	gitT(t, far, "config", "user.name", "far-machine")
	gitT(t, far, "config", "user.email", "far@example.invalid")
	gitT(t, far, "reset", "--quiet", "--hard", "HEAD")
	return far
}

// bundlePart is one entry of a bundle, for tests that need to corrupt it.
type bundlePart struct {
	name string
	data []byte
}

// bundleParts splits a fresh bundle into its entries.
func bundleParts(t *testing.T, f *fixture) ([]bundlePart, *Manifest) {
	t.Helper()
	var buf bytes.Buffer
	if _, err := Create(context.Background(), f.src, &buf, Options{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	tr := tar.NewReader(bytes.NewReader(buf.Bytes()))
	var parts []bundlePart
	var m *Manifest
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read bundle: %v", err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read %s: %v", hdr.Name, err)
		}
		parts = append(parts, bundlePart{name: hdr.Name, data: data})
		if hdr.Name == SectionManifest {
			m = &Manifest{}
			if err := json.Unmarshal(data, m); err != nil {
				t.Fatalf("parse manifest: %v", err)
			}
		}
	}
	if m == nil {
		t.Fatal("bundle has no manifest")
	}
	return parts, m
}

// joinParts writes entries back into a bundle.
func joinParts(t *testing.T, parts []bundlePart) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, p := range parts {
		hdr := &tar.Header{Typeflag: tar.TypeReg, Name: p.name, Mode: 0o644, Size: int64(len(p.data)), Format: tar.FormatGNU}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(p.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// flip inverts one byte inside a section.
func flip(t *testing.T, parts []bundlePart, name string, offset int) []bundlePart {
	t.Helper()
	for i := range parts {
		if parts[i].name != name {
			continue
		}
		data := append([]byte{}, parts[i].data...)
		if offset >= len(data) {
			offset = len(data) / 2
		}
		data[offset] ^= 0xff
		parts[i].data = data
		return parts
	}
	t.Fatalf("section %s is not in the bundle", name)
	return nil
}

// replace swaps a section's bytes.
func replace(t *testing.T, parts []bundlePart, name string, data []byte) []bundlePart {
	t.Helper()
	for i := range parts {
		if parts[i].name == name {
			parts[i].data = data
			return parts
		}
	}
	t.Fatalf("section %s is not in the bundle", name)
	return nil
}

// isOneOf reports whether err wraps any of the sentinels.
func isOneOf(err error, sentinels ...error) bool {
	for _, s := range sentinels {
		if errIs(err, s) {
			return true
		}
	}
	return false
}

// errIs is errors.Is without the import dance at every call site.
func errIs(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		unwrapper, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = unwrapper.Unwrap()
	}
	return false
}

// takeSnapshot pictures a tree for comparison.
func takeSnapshot(t *testing.T, root string) Snapshot {
	t.Helper()
	s, err := TakeSnapshot(root)
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return s
}

// ignoredPaths lists the gitignored paths of a worktree, which a bundle is
// not supposed to carry.
func ignoredPaths(t *testing.T, root string) []string {
	t.Helper()
	out := gitT(t, root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, strings.TrimSuffix(p, "/"))
		}
	}
	return paths
}

// pruneSnapshot removes ignored paths and anything under them.
func pruneSnapshot(s Snapshot, ignored []string) Snapshot {
	out := Snapshot{Entries: make(map[string]Entry, len(s.Entries))}
	for p, e := range s.Entries {
		keep := true
		for _, ig := range ignored {
			if p == ig || strings.HasPrefix(p, ig+"/") {
				keep = false
				break
			}
		}
		if keep {
			out.Entries[p] = e
		}
	}
	return out
}

// modeOf reads a path's permission bits.
func modeOf(t *testing.T, root, rel string) uint32 {
	t.Helper()
	info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("stat %s: %v", rel, err)
	}
	return uint32(info.Mode().Perm())
}

// writeFile writes a file, creating parents, and sets its mode.
func writeFile(t *testing.T, root, rel, content string, mode os.FileMode) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(abs, mode); err != nil {
		t.Fatal(err)
	}
}

// binaryBlob returns deterministic pseudo-random bytes with NULs in them.
func binaryBlob(n int, seed byte) []byte {
	out := make([]byte, n)
	x := uint32(seed)*2654435761 + 1
	for i := range out {
		x = x*1664525 + 1013904223
		out[i] = byte(x >> 24)
	}
	return out
}

// gitT runs git in dir and fails the test on error.
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=fixture",
		"GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=fixture",
		"GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return strings.TrimRight(string(out), "\n")
}

// sortedLines sorts the lines of a string, for order-insensitive compares.
func sortedLines(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}
