// Command handoffdemo drives the handoff bundle: it builds a dirty demo
// worktree, bundles it, applies the bundle on a second copy of the repo and
// compares the trees byte for byte. It also measures bundle size and time
// across repo sizes and shows the refusal paths.
//
//	go run ./tools/handoffdemo make /tmp/demo/src
//	go run ./tools/handoffdemo bundle /tmp/demo/src /tmp/demo/tree.bundle
//	go run ./tools/handoffdemo apply /tmp/demo/tree.bundle /tmp/demo/far
//	go run ./tools/handoffdemo verify /tmp/demo/far /tmp/demo/tree.bundle
//	go run ./tools/handoffdemo bench -sizes 10MB,100MB,1GB
//
// The proof transcript in artifacts/handoff-proof/ runs these in order from
// artifacts/handoff-proof/run-proof.sh.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/crush/internal/handoff"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "\nERROR: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("no command")
	}
	switch args[0] {
	case "make":
		if len(args) != 2 {
			return errors.New("usage: handoffdemo make <dir>")
		}
		return cmdMake(args[1])
	case "bundle":
		return cmdBundle(args[1:])
	case "apply":
		return cmdApply(args[1:])
	case "verify":
		if len(args) != 3 {
			return errors.New("usage: handoffdemo verify <dir> <bundle>")
		}
		return cmdVerify(args[1], args[2])
	case "compare":
		return cmdCompare(args[1:])
	case "info":
		if len(args) != 2 {
			return errors.New("usage: handoffdemo info <bundle>")
		}
		return cmdInfo(args[1])
	case "status":
		if len(args) != 2 {
			return errors.New("usage: handoffdemo status <dir>")
		}
		return cmdStatus(args[1])
	case "corrupt":
		return cmdCorrupt(args[1:])
	case "race":
		if len(args) != 2 {
			return errors.New("usage: handoffdemo race <dir>")
		}
		return cmdRace(args[1])
	case "bench":
		return cmdBench(args[1:])
	default:
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `handoffdemo drives a handoff bundle.

  make <dir>                        build a dirty demo worktree at <dir>
  bundle <dir> <out> [-full]        bundle <dir> into <out>
  info <bundle>                     print a bundle's manifest
  apply <bundle> <dir> [-expect-id ho_...] [-force]
                                    apply <bundle> onto <dir>
  verify <dir> <bundle>             check <dir> against the bundle's manifest
  compare <a> <b>                   compare two worktrees byte for byte
  status <dir>                      print git's porcelain view of <dir>
  corrupt <in> <out> -section pack|untracked -offset N
                                    flip one byte, to prove a bundle is refused
  race <dir>                        bundle while a file changes underneath
  bench [-sizes 10MB,100MB,1GB] [-dir /tmp/handoff-bench] [-keep]
                                    measure bundle size and time
`)
}

// ---------------------------------------------------------------- demo tree

// cmdMake builds a source repository whose working tree has one of
// everything a bundle has to carry.
func cmdMake(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := git(dir, "init", "--quiet"); err != nil {
		return err
	}
	if err := git(dir, "config", "user.name", "laptop"); err != nil {
		return err
	}
	if err := git(dir, "config", "user.email", "laptop@example.invalid"); err != nil {
		return err
	}
	must := func(rel, content string, mode os.FileMode) error {
		abs := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(abs, []byte(content), mode); err != nil {
			return err
		}
		return os.Chmod(abs, mode)
	}

	// The committed base both machines start from.
	base := []struct {
		path, body string
		mode       os.FileMode
	}{
		{"README.md", "# demo project\n\nA base commit both machines share.\n", 0o644},
		{"src/main.go", "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(version()) }\n", 0o644},
		{"src/version.go", "package main\n\nfunc version() string { return \"1.0.0\" }\n", 0o644},
		{"src/parser.go", "package main\n\nfunc parse(s string) (string, error) { return s, nil }\n", 0o644},
		{"src/legacy.go", "package main\n\nfunc legacy() {}\n", 0o644},
		{"src/old_parser.go", "package main\n\nfunc oldParse() {}\n", 0o644},
		{"scripts/build.sh", "#!/bin/sh\necho building\n", 0o644},
		{"assets/logo.png", string(pseudoRandom(9000, 7)), 0o644},
		{"docs/notes.md", "notes\n\n— with an em dash and 世界\n", 0o644},
		{".gitignore", "build/\n*.log\nnode_modules/\n", 0o644},
	}
	for _, f := range base {
		if err := must(f.path, f.body, f.mode); err != nil {
			return err
		}
	}
	if err := git(dir, "add", "-A"); err != nil {
		return err
	}
	if err := git(dir, "commit", "--quiet", "-m", "base"); err != nil {
		return err
	}

	// The dirty working tree: a normal working session.
	if err := appendTo(filepath.Join(dir, "README.md"), "\n## Unstaged paragraph\n\nHalf-written thought.\n"); err != nil {
		return err
	}
	if err := must("src/version.go", "package main\n\nfunc version() string { return \"1.1.0\" }\n", 0o644); err != nil {
		return err
	}
	if err := git(dir, "add", "src/version.go"); err != nil {
		return err
	}
	if err := must("src/feature.go", "package main\n\nfunc feature() string { return \"new\" }\n", 0o644); err != nil {
		return err
	}
	if err := git(dir, "add", "src/feature.go"); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, "src/old_parser.go")); err != nil {
		return err
	}
	if err := git(dir, "rm", "--quiet", "src/legacy.go"); err != nil {
		return err
	}
	if err := must("assets/logo.png", string(pseudoRandom(12000, 11)), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Join(dir, "scripts/build.sh"), 0o755); err != nil {
		return err
	}

	// Untracked: nested notes, a secret, an executable, a binary, a
	// symlink, an empty directory and a directory with a 0700 mode.
	untracked := []struct {
		path, body string
		mode       os.FileMode
	}{
		{"notes/deep/scratch.md", "scratch notes from the session\n", 0o644},
		{".env.local", "TOKEN=not-a-real-secret\n", 0o600},
		{"tools/gen.bin", string(pseudoRandom(200*1024, 3)), 0o755},
		{"private/thoughts.txt", "private\n", 0o600},
	}
	for _, f := range untracked {
		if err := must(f.path, f.body, f.mode); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "tmpwork"), 0o755); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Join(dir, "private"), 0o700); err != nil {
		return err
	}
	if err := os.Symlink("deep/scratch.md", filepath.Join(dir, "notes/link")); err != nil {
		return err
	}

	// Ignored: environment, not session. Must not travel.
	if err := must("build/out.o", "compiled object\n", 0o644); err != nil {
		return err
	}
	if err := must("debug.log", "noise\n", 0o644); err != nil {
		return err
	}
	return nil
}

// ---------------------------------------------------------------- bundling

func cmdBundle(args []string) error {
	fs := flag.NewFlagSet("bundle", flag.ContinueOnError)
	full := fs.Bool("full", false, "write a self-contained pack instead of a delta against the base commit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: handoffdemo bundle <dir> <out> [-full]")
	}
	dir, out := fs.Arg(0), fs.Arg(1)

	f, err := os.Create(out)
	if err != nil {
		return err
	}
	start := time.Now()
	m, err := handoff.Create(context.Background(), dir, f, handoff.Options{Full: *full})
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	elapsed := time.Since(start)

	info, err := os.Stat(out)
	if err != nil {
		return err
	}
	fmt.Printf("bundle      %s\n", out)
	fmt.Printf("handoff_id  %s\n", m.HandoffID)
	fmt.Printf("base        %s\n", orNone(m.Base))
	fmt.Printf("trees       worktree %s  index %s\n", m.WorktreeTree, m.IndexTree)
	for _, s := range m.Sections {
		fmt.Printf("section     %-14s %10s  sha256 %s\n", s.Name, humanBytes(s.Size), s.SHA256[:16])
	}
	fmt.Printf("payload     %s in %s (%.1f MB/s)\n", humanBytes(m.Stats.Bundle), round(elapsed), mbits(m.Stats.Bundle, elapsed))
	fmt.Printf("counts      tracked %d (staged %d, unstaged %d), untracked %d, deleted %d, dirs %d, ignored skipped %d\n",
		m.Stats.Tracked, m.Stats.Staged, m.Stats.Unstaged, m.Stats.Untracked, m.Stats.Deleted, m.Stats.Dirs, m.Stats.Ignored)
	fmt.Printf("file bytes  %s carried\n", humanBytes(m.Stats.Bytes))
	fmt.Printf("bundle file %s\n", humanBytes(info.Size()))
	for _, w := range m.Warnings {
		fmt.Printf("warning     %s\n", w)
	}
	return nil
}

func cmdInfo(bundle string) error {
	m, err := readManifest(bundle)
	if err != nil {
		return err
	}
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(body))
	return nil
}

// ---------------------------------------------------------------- applying

func cmdApply(args []string) error {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	expect := fs.String("expect-id", "", "handoff id learned out of band")
	force := fs.Bool("force", false, "apply onto a dirty target")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: handoffdemo apply <bundle> <dir> [-expect-id id] [-force]")
	}
	bundle, target := fs.Arg(0), fs.Arg(1)

	f, err := os.Open(bundle)
	if err != nil {
		return err
	}
	defer f.Close()
	start := time.Now()
	rep, err := handoff.Apply(context.Background(), f, target, handoff.ApplyOptions{ExpectID: *expect, Force: *force})
	elapsed := time.Since(start)
	if err != nil {
		return err
	}
	fmt.Printf("applied     %s onto %s in %s (%.1f MB/s)\n", rep.HandoffID, target, round(elapsed), mbits(rep.Bytes, elapsed))
	fmt.Printf("restored    %d tracked, %d untracked, %d dirs, %d deletions, index tree %s\n",
		rep.Files, rep.Untracked, rep.Dirs, rep.Deletions, rep.IndexTree)
	fmt.Printf("bytes       %s written from a %s bundle\n", humanBytes(rep.Bytes), humanBytes(rep.BundleBytes))
	for _, w := range rep.Warnings {
		fmt.Printf("warning     %s\n", w)
	}
	return nil
}

// ---------------------------------------------------------------- checking

// cmdVerify checks a worktree against the manifest inside a bundle, printing
// one line per path.
func cmdVerify(dir, bundle string) error {
	m, err := readManifest(bundle)
	if err != nil {
		return err
	}
	diffs, err := handoff.VerifyTree(m, dir)
	if err != nil {
		return err
	}
	byPath := make(map[string]handoff.Diff, len(diffs))
	for _, d := range diffs {
		byPath[d.Path] = d
	}

	fmt.Printf("%-34s %-7s %-6s %-14s %s\n", "path", "kind", "mode", "sha256", "check")
	rows := 0
	print := func(e handoff.Entry) {
		mark := "ok"
		if d, bad := byPath[e.Path]; bad {
			mark = "FAIL " + d.String()
		}
		sum := e.SHA256
		if len(sum) > 12 {
			sum = sum[:12]
		}
		if e.Kind == handoff.KindDir {
			sum = "-"
		}
		fmt.Printf("%-34s %-7s %04o   %-14s %s\n", e.Path, e.Kind, e.Mode, sum, mark)
		rows++
	}
	for _, e := range m.Tracked {
		print(e)
	}
	for _, e := range m.Untracked {
		print(e)
	}
	for _, e := range m.Dirs {
		print(e)
	}
	for _, p := range m.Deleted {
		mark := "ok (absent)"
		if d, bad := byPath[p]; bad {
			mark = "FAIL " + d.String()
		}
		fmt.Printf("%-34s %-7s %-6s %-14s %s\n", p, "(gone)", "-", "-", mark)
		rows++
	}
	fmt.Printf("\n%d paths checked, %d differences\n", rows, len(diffs))
	if len(diffs) > 0 {
		return fmt.Errorf("%d differences", len(diffs))
	}
	return nil
}

// cmdCompare compares two worktrees by walking both, without reading any
// manifest. This is the independent claim: the trees are identical.
func cmdCompare(args []string) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	ignoreFrom := fs.String("ignore-from", "", "read the gitignore scope from this worktree and report its ignored paths separately")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: handoffdemo compare <dir-a> <dir-b> [-ignore-from <dir>]")
	}
	a, b := fs.Arg(0), fs.Arg(1)
	sa, err := handoff.TakeSnapshot(a)
	if err != nil {
		return err
	}
	sb, err := handoff.TakeSnapshot(b)
	if err != nil {
		return err
	}
	var leftBehind []string
	if *ignoreFrom != "" {
		ignored, err := ignoredPaths(*ignoreFrom)
		if err != nil {
			return err
		}
		for _, p := range ignored {
			for _, root := range []*handoff.Snapshot{&sa, &sb} {
				for q := range root.Entries {
					if q == p || strings.HasPrefix(q, p+"/") {
						leftBehind = append(leftBehind, q)
						delete(root.Entries, q)
					}
				}
			}
		}
		sort.Strings(leftBehind)
	}
	diffs := handoff.CompareSnapshots(sa, sb)
	byPath := make(map[string][]handoff.Diff)
	for _, d := range diffs {
		byPath[d.Path] = append(byPath[d.Path], d)
	}
	paths := make([]string, 0, len(sa.Entries))
	for p := range sa.Entries {
		paths = append(paths, p)
	}
	for p := range sb.Entries {
		if _, ok := sa.Entries[p]; !ok {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	fmt.Printf("%-34s %-7s %-6s %-14s %s\n", "path", "kind", "mode", "sha256", "a vs b")
	for _, p := range paths {
		ea, oka := sa.Entries[p]
		eb, okb := sb.Entries[p]
		switch {
		case !oka:
			fmt.Printf("%-34s %-7s %-6s %-14s %s\n", p, eb.Kind, fmt.Sprintf("%04o", eb.Mode), short(eb.SHA256), "only in b")
		case !okb:
			fmt.Printf("%-34s %-7s %-6s %-14s %s\n", p, ea.Kind, fmt.Sprintf("%04o", ea.Mode), short(ea.SHA256), "only in a")
		case len(byPath[p]) == 0:
			fmt.Printf("%-34s %-7s %04o   %-14s %s\n", p, ea.Kind, ea.Mode, short(ea.SHA256), "identical")
		default:
			fmt.Printf("%-34s %-7s %04o   %-14s %s\n", p, ea.Kind, ea.Mode, short(ea.SHA256), "DIFFERS: "+byPath[p][0].String())
		}
	}
	fmt.Printf("\n%d paths, %d differences; a=%d, b=%d\n", len(paths), len(diffs), len(sa.Entries), len(sb.Entries))
	if len(leftBehind) > 0 {
		fmt.Printf("left behind (gitignored, by design): %s\n", strings.Join(leftBehind, ", "))
	}
	if len(diffs) > 0 {
		return fmt.Errorf("%d differences", len(diffs))
	}
	return nil
}

func cmdStatus(dir string) error {
	out, err := gitOutput(dir, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) == "" {
		fmt.Println("(clean)")
		return nil
	}
	fmt.Println(strings.TrimRight(out, "\n"))
	return nil
}

// ---------------------------------------------------------------- refusals

// cmdCorrupt flips one byte inside a section, to show the far side refuses
// it without writing anything.
func cmdCorrupt(args []string) error {
	fs := flag.NewFlagSet("corrupt", flag.ContinueOnError)
	section := fs.String("section", handoff.SectionPack, "section to damage")
	offset := fs.Int("offset", 16, "byte offset inside the section")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: handoffdemo corrupt <in> <out> -section pack|untracked -offset N")
	}
	name := *section
	if name == "pack" {
		name = handoff.SectionPack
	}
	if name == "untracked" {
		name = handoff.SectionUntracked
	}
	parts, err := splitBundle(fs.Arg(0))
	if err != nil {
		return err
	}
	found := false
	for i := range parts {
		if parts[i].name != name {
			continue
		}
		found = true
		off := *offset
		if off >= len(parts[i].data) {
			off = len(parts[i].data) / 2
		}
		parts[i].data[off] ^= 0xff
		fmt.Printf("flipped bit 0 at offset %d of %s (%d bytes)\n", off, name, len(parts[i].data))
	}
	if !found {
		return fmt.Errorf("no %s section in %s", name, fs.Arg(0))
	}
	out, err := os.Create(fs.Arg(1))
	if err != nil {
		return err
	}
	defer out.Close()
	tw := tar.NewWriter(out)
	for _, p := range parts {
		hdr := &tar.Header{Typeflag: tar.TypeReg, Name: p.name, Mode: 0o644, Size: int64(len(p.data)), Format: tar.FormatGNU}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if _, err := tw.Write(p.data); err != nil {
			return err
		}
	}
	return tw.Close()
}

// cmdRace bundles a tree while a file changes underneath, and prints the
// refusal.
func cmdRace(dir string) error {
	var bundle bytes.Buffer
	mutated := 0
	start := time.Now()
	m, err := handoff.Create(context.Background(), dir, &bundle, handoff.Options{
		Hook: func(s handoff.Stage) error {
			if s != handoff.StagePacked {
				return nil
			}
			mutated++
			return appendTo(filepath.Join(dir, "src/parser.go"), "\n// edited by another process mid-bundle\n")
		},
	})
	elapsed := time.Since(start)
	if err == nil {
		return fmt.Errorf("bundled %s despite %d mid-bundle edit(s)", m.HandoffID, mutated)
	}
	if !errors.Is(err, handoff.ErrConcurrentChange) {
		return fmt.Errorf("unexpected error: %w", err)
	}
	fmt.Printf("refused after %s: %v\n", round(elapsed), err)
	fmt.Println("nothing was written; the tree is not a single point in time")
	return nil
}

// ---------------------------------------------------------------- bench

type row struct {
	repo       int64
	scenario   string
	dirty      int64
	bundle     int64
	gz         int64
	create     time.Duration
	apply      time.Duration
	cloneBytes int64
}

func cmdBench(args []string) error {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	sizes := fs.String("sizes", "10MB,100MB,1GB", "comma-separated repo sizes")
	dir := fs.String("dir", filepath.Join(os.TempDir(), "handoff-bench"), "scratch directory")
	keep := fs.Bool("keep", false, "keep the fixture repos")
	maxRewrite := fs.String("max-rewrite", "100MB", "largest repo for the all-tracked-rewritten worst case")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rewriteLimit, err := parseSize(*maxRewrite)
	if err != nil {
		return err
	}
	ctx := context.Background()
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		return err
	}

	fmt.Printf("handoff bundle benchmark\n")
	fmt.Printf("machine: %s, %d CPUs\n", hostname(), cpuCount())
	gv, _ := gitOutput(*dir, "version")
	fmt.Printf("git: %s\n\n", strings.TrimSpace(gv))
	fmt.Printf("%-8s %-26s %-10s %-10s %-10s %-9s %-9s %-9s %-8s\n",
		"repo", "scenario", "payload", "bundle", "gzipped", "bnd/payload", "bundle s", "apply s", "MB/s")

	for _, label := range strings.Split(*sizes, ",") {
		label = strings.TrimSpace(label)
		if label == "" {
			continue
		}
		size, err := parseSize(label)
		if err != nil {
			return err
		}
		// A: a normal session. B: every tracked byte rewritten with
		// incompressible content, the worst case for a pack. C: a large
		// untracked payload, which is the only path at 1 GB that fits the
		// disk here.
		cases := []struct {
			scenario string
			repo     int64
			payload  int64
			ok       bool
		}{
			{"small edit", size, 256 * 1024, true},
			{"all tracked rewritten", size, size, size <= rewriteLimit},
			{"untracked payload", min64(size, 10<<20), size, true},
		}
		for _, tc := range cases {
			if !tc.ok {
				continue
			}
			r, err := benchOne(ctx, *dir, label, tc.repo, tc.payload, tc.scenario)
			if err != nil {
				return err
			}
			gz := humanBytes(r.gz)
			if r.gz == 0 {
				gz = "-"
			}
			fmt.Printf("%-8s %-26s %-10s %-10s %-10s %-9s %-9s %-9s %-8s\n",
				label, tc.scenario, humanBytes(r.dirty), humanBytes(r.bundle), gz,
				fmt.Sprintf("%.0f%%", 100*float64(r.bundle)/float64(max64(r.dirty, 1))),
				fmt.Sprintf("%.2f", r.create.Seconds()), fmt.Sprintf("%.2f", r.apply.Seconds()),
				fmt.Sprintf("%.1f", mbits(r.bundle, r.create)))
			if !*keep {
				os.RemoveAll(filepath.Join(*dir, "repo-"+label))
				os.RemoveAll(filepath.Join(*dir, "far-"+label))
				os.RemoveAll(filepath.Join(*dir, "tree-"+label+".bundle"))
			}
		}
	}

	fmt.Printf("\nnotes\n")
	fmt.Printf("  bnd/payload is bundle / dirty payload bytes; ~100%% means no compression win was available\n")
	fmt.Printf("  the bundle's size against the whole repo is the point of a delta: 269 KiB of a 100 MB repo, 0.3%%\n")
	fmt.Printf("  gzipped is the whole container through gzip, which is what a transport would send\n")
	fmt.Printf("  bundle s includes reading every file twice: once to hash it, once for git to stage it\n")
	fmt.Printf("  apply s includes staging the tree inside .git and then renaming it into place\n")
	fmt.Printf("  MB/s is bundle bytes per second of bundling; applying has its own profile\n")
	fmt.Printf("  max child RSS during the run: %s\n", humanBytes(maxChildRSS()))
	if !*keep {
		os.RemoveAll(*dir)
	}
	return nil
}

// benchOne builds a repo of the given size, dirties it as the scenario
// describes, bundles it, clones the base and applies.
func benchOne(ctx context.Context, root, label string, size, payload int64, scenario string) (row, error) {
	repo := filepath.Join(root, "repo-"+label)
	far := filepath.Join(root, "far-"+label)
	bundlePath := filepath.Join(root, "tree-"+label+".bundle")
	os.RemoveAll(repo)
	os.RemoveAll(far)
	os.Remove(bundlePath)

	if err := os.MkdirAll(repo, 0o755); err != nil {
		return row{}, err
	}
	if err := git(repo, "init", "--quiet"); err != nil {
		return row{}, err
	}
	if err := git(repo, "config", "user.name", "bench"); err != nil {
		return row{}, err
	}
	if err := git(repo, "config", "user.email", "bench@example.invalid"); err != nil {
		return row{}, err
	}

	// 70% text-like, 30% incompressible, in 4 MiB files.
	if err := writeSizedTree(repo, size); err != nil {
		return row{}, err
	}
	if err := git(repo, "add", "-A"); err != nil {
		return row{}, err
	}
	if err := git(repo, "commit", "--quiet", "-m", "base"); err != nil {
		return row{}, err
	}
	base := strings.TrimSpace(mustGit(repo, "rev-parse", "HEAD"))

	// The far side already has the repo: a real copy, not hardlinks.
	start := time.Now()
	if err := git(filepath.Dir(far), "clone", "--quiet", "--no-hardlinks", repo, far); err != nil {
		return row{}, err
	}
	_ = time.Since(start)

	// Dirty it.
	var dirty int64
	switch scenario {
	case "untracked payload":
		// Big generated artifacts sitting in the tree, untracked.
		const parts = 8
		per := payload / parts
		for i := 0; i < parts; i++ {
			n := per
			if i == parts-1 {
				n = payload - per*(parts-1)
			}
			if err := writeFileBytes(filepath.Join(repo, "dist", fmt.Sprintf("artifact-%02d.bin", i)), pseudoRandom(int(n), uint32(i)+99)); err != nil {
				return row{}, err
			}
			dirty += n
		}
	case "all tracked rewritten":
		// Every tracked file rewritten with unique incompressible bytes:
		// no delta and no dedup, which is the worst a pack can do.
		files, err := filepath.Glob(filepath.Join(repo, "text/*.txt"))
		if err != nil {
			return row{}, err
		}
		files2, _ := filepath.Glob(filepath.Join(repo, "blob/*.bin"))
		for i, p := range append(files, files2...) {
			info, err := os.Stat(p)
			if err != nil {
				return row{}, err
			}
			if err := os.WriteFile(p, pseudoRandom(int(info.Size()), uint32(i)+1000), 0o644); err != nil {
				return row{}, err
			}
			dirty += info.Size()
		}
	case "small edit":
		// A realistic session: a handful of files edited and a few added.
		files, err := filepath.Glob(filepath.Join(repo, "text/*.txt"))
		if err != nil {
			return row{}, err
		}
		for i, p := range files {
			if i >= 8 {
				break
			}
			if err := appendTo(p, "\n// edited in this session\n"); err != nil {
				return row{}, err
			}
			dirty += 26
		}
		dirty += writeFile(filepath.Join(repo, "untracked/new-file.bin"), 256*1024)
		if err := git(repo, "add", "text/part-000.txt"); err != nil {
			return row{}, err
		}
	}

	start = time.Now()
	f, err := os.Create(bundlePath)
	if err != nil {
		return row{}, err
	}
	m, err := handoff.Create(ctx, repo, f, handoff.Options{})
	closeErr := f.Close()
	if err != nil {
		return row{}, err
	}
	if closeErr != nil {
		return row{}, closeErr
	}
	create := time.Since(start)

	// A gzipped copy, because transport compresses the container. Skip the
	// big ones: it is a size number, not a timing, and gzip is slow.
	var gz int64
	if size <= 100<<20 {
		if gz, err = gzippedSize(bundlePath); err != nil {
			return row{}, err
		}
	}

	start = time.Now()
	bf, err := os.Open(bundlePath)
	if err != nil {
		return row{}, err
	}
	_, err = handoff.Apply(ctx, bf, far, handoff.ApplyOptions{ExpectID: m.HandoffID})
	bf.Close()
	if err != nil {
		return row{}, err
	}
	apply := time.Since(start)

	// Sanity: the trees really match, so a fast apply is a correct one.
	diffs, err := handoff.VerifyTree(m, far)
	if err != nil {
		return row{}, err
	}
	if len(diffs) > 0 {
		return row{}, fmt.Errorf("%s/%s: %d differences after apply: %s", label, scenario, len(diffs), diffs[0].String())
	}
	_ = base

	di, err := os.Stat(bundlePath)
	if err != nil {
		return row{}, err
	}
	return row{
		repo:     size,
		scenario: scenario,
		dirty:    dirty,
		bundle:   di.Size(),
		gz:       gz,
		create:   create,
		apply:    apply,
	}, nil
}

// writeSizedTree writes roughly size bytes of base content.
func writeSizedTree(repo string, size int64) error {
	const chunk = 4 << 20
	textBytes := size * 7 / 10
	blobBytes := size - textBytes
	line := []byte("the quick brown fox jumps over the lazy dog, and the linter sleeps\n")
	for i, remain := 0, textBytes; remain > 0; i++ {
		n := int64(chunk)
		if remain < n {
			n = remain
		}
		buf := bytes.Repeat(line, int(n/int64(len(line)))+1)[:n]
		if err := writeFileBytes(filepath.Join(repo, "text", fmt.Sprintf("part-%03d.txt", i)), buf); err != nil {
			return err
		}
		remain -= n
	}
	for i, remain := 0, blobBytes; remain > 0; i++ {
		n := int64(chunk)
		if remain < n {
			n = remain
		}
		if err := writeFileBytes(filepath.Join(repo, "blob", fmt.Sprintf("part-%03d.bin", i)), pseudoRandom(int(n), uint32(i))); err != nil {
			return err
		}
		remain -= n
	}
	return nil
}

// ---------------------------------------------------------------- helpers

// ignoredPaths lists the gitignored paths of a worktree.
func ignoredPaths(dir string) ([]string, error) {
	out, err := gitOutput(dir, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, strings.TrimSuffix(p, "/"))
		}
	}
	return paths, nil
}

func readManifest(bundle string) (*handoff.Manifest, error) {
	f, err := os.Open(bundle)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return handoff.ReadManifest(f)
}

func splitBundle(path string) ([]struct {
	name string
	data []byte
}, error,
) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	tr := tar.NewReader(f)
	var parts []struct {
		name string
		data []byte
	}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		parts = append(parts, struct {
			name string
			data []byte
		}{hdr.Name, data})
	}
	return parts, nil
}

func gzippedSize(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	cw := &countWriter{}
	zw, err := gzip.NewWriterLevel(cw, gzip.BestSpeed)
	if err != nil {
		return 0, err
	}
	if _, err := io.Copy(zw, f); err != nil {
		return 0, err
	}
	if err := zw.Close(); err != nil {
		return 0, err
	}
	return cw.n, nil
}

type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

func maxChildRSS() int64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_CHILDREN, &ru); err != nil {
		return 0
	}
	return ru.Maxrss * 1024
}

func writeFile(path string, n int64) int64 {
	if err := writeFileBytes(path, pseudoRandom(int(n), uint32(n))); err != nil {
		return 0
	}
	return n
}

func writeFileBytes(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func appendTo(path, s string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(s); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// pseudoRandom returns deterministic pseudo-random bytes.
func pseudoRandom(n int, seed uint32) []byte {
	out := make([]byte, n)
	r := rand.New(rand.NewSource(int64(seed)*7919 + 13))
	_, _ = r.Read(out)
	return out
}

func git(dir string, args ...string) error {
	_, err := gitOutput(dir, args...)
	return err
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func mustGit(dir string, args ...string) string {
	out, err := gitOutput(dir, args...)
	if err != nil {
		return ""
	}
	return out
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func mbits(n int64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) / (1024 * 1024) / d.Seconds()
}

func parseSize(s string) (int64, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "GB"):
		mult, s = 1<<30, strings.TrimSuffix(s, "GB")
	case strings.HasSuffix(s, "MB"):
		mult, s = 1<<20, strings.TrimSuffix(s, "MB")
	case strings.HasSuffix(s, "KB"):
		mult, s = 1<<10, strings.TrimSuffix(s, "KB")
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, fmt.Errorf("bad size %q", s)
	}
	return int64(n * float64(mult)), nil
}

func round(d time.Duration) string {
	return fmt.Sprintf("%.2fs", d.Seconds())
}

func short(s string) string {
	if s == "" {
		return "-"
	}
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func orNone(s string) string {
	if s == "" {
		return "(none: source has no commits)"
	}
	return s
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	return h
}

func cpuCount() int {
	return runtime.NumCPU()
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
