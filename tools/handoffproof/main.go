// Command handoffproof drives slice 2 end to end: a dirty tree on this
// machine, a published handoff, and a real cloud turn that starts from the
// same tree.
//
//	go run ./tools/handoffproof cross -base <commit> [-keep]
//
// It is a proof harness, not a Star subcommand. It uses the product packages
// (internal/handoff, internal/cloud) and prints what each side sees so the
// recording can be checked line by line.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/handoff"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/sessionruntime"
)

const repoURL = "https://github.com/GenLabsAI/star"

func main() {
	if len(os.Args) < 2 || os.Args[1] != "cross" {
		fmt.Fprintln(os.Stderr, "usage: handoffproof cross -base <commit> [-keep]")
		os.Exit(2)
	}
	if err := cross(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "\nERROR:", err)
		os.Exit(1)
	}
}

func cross(args []string) error {
	fs := flag.NewFlagSet("cross", flag.ExitOnError)
	base := fs.String("base", "", "commit to clone the laptop checkout at")
	work := fs.String("work", "", "work directory (default: a temp dir)")
	keep := fs.Bool("keep", false, "keep the work directory")
	prompt := fs.String("prompt", "", "prompt for the cloud turn")
	branch := fs.String("branch", "main", "branch the TUI would resolve for the repo")
	gitToken := fs.Bool("git-token", false, "pass GITHUB_TOKEN to the runner like the TUI does")
	noopSetup := fs.Bool("noop-setup", false, "wrap the handoff in a project setup script, like the TUI")
	_ = fs.Parse(args)
	if *base == "" {
		return errors.New("-base is required")
	}
	if os.Getenv("DECA_API_KEY") == "" {
		return errors.New("DECA_API_KEY is not set")
	}
	key := os.Getenv("DECA_API_KEY")

	if *work == "" {
		dir, err := os.MkdirTemp("", "handoff-proof-")
		if err != nil {
			return err
		}
		*work = dir
	}
	if !*keep {
		defer os.RemoveAll(*work)
	}
	laptop := filepath.Join(*work, "laptop")
	if _, err := os.Stat(filepath.Join(laptop, ".git")); err != nil {
		step("laptop", "fetching "+repoURL+" at "+short(*base))
		if err := os.MkdirAll(laptop, 0o755); err != nil {
			return err
		}
		if err := run(laptop, "git", "init", "--quiet"); err != nil {
			return err
		}
		if err := run(laptop, "git", "remote", "add", "origin", repoURL); err != nil {
			return err
		}
	}
	if err := run(laptop, "git", "fetch", "--quiet", "--depth", "1", "origin", *base); err != nil {
		return err
	}
	if err := run(laptop, "git", "checkout", "--quiet", "--detach", "FETCH_HEAD"); err != nil {
		return err
	}
	host, _ := os.Hostname()
	fmt.Printf("[laptop] %s  %s  base %s\n", host, laptop, short(*base))

	if err := makeDirty(laptop); err != nil {
		return err
	}
	localStatus := out(laptop, "git", "status", "--porcelain=v1", "--untracked-files=all")
	fmt.Println("\n[laptop] $ git status --porcelain=v1 --untracked-files=all")
	fmt.Print(indent(localStatus))
	fmt.Println("[laptop] $ git diff --stat")
	fmt.Print(indent(out(laptop, "git", "diff", "--stat")))

	// A real session record, so the mover writes where the session runs.
	dataDir := filepath.Join(*work, "data")
	conn, err := db.Connect(context.Background(), dataDir)
	if err != nil {
		return err
	}
	defer db.Release(dataDir)
	sessions := session.NewService(db.New(conn), conn)
	sess, err := sessions.Create(context.Background(), "handoff slice 2 proof")
	if err != nil {
		return err
	}
	runtime := sessionruntime.NewStore(conn)

	mover := handoff.NewMover(handoff.MoverOptions{
		WorkingDir: func(string) string { return laptop },
		Runtime:    runtime,
		Token:      func(context.Context) string { return os.Getenv("GITHUB_TOKEN") },
	})

	fmt.Println("\n[laptop] publishing the working tree...")
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	summary, err := mover.MoveToCloud(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[laptop] handoff  %s\n", summary.HandoffID)
	fmt.Printf("[laptop] branch   %s\n", summary.Branch)
	fmt.Printf("[laptop] carries  %d tracked (%d staged, %d unstaged), %d untracked, %d deleted, %d ignored left behind, %d bytes\n",
		summary.Tracked, summary.Staged, summary.Unstaged, summary.Untracked, summary.Deleted, summary.Excluded, summary.BundleBytes)
	rec, err := runtime.Get(ctx, sess.ID)
	if err == nil {
		fmt.Printf("[laptop] runtime  where=%s state=%s handoff=%s\n", rec.Where, rec.State, rec.HandoffID)
	}

	prepared, ok := mover.Pending(sess.ID)
	if !ok {
		return errors.New("no prepared handoff")
	}
	setup := ""
	if *noopSetup {
		setup = "#!/bin/sh\n# Proof project: no install steps. The handoff applies the session's tree.\nset -eu\necho \"one-way proof: project setup is a no-op\"\n"
	}
	opts := cloud.RunOptions{
		BaseURL:         "https://api.genlabs.dev",
		UserToken:       key,
		DisplayModel:    "deca-2.6-mini",
		DisplayProvider: "deca",
		Model:           "deca-2.6-mini",
		ModelBaseURL:    "https://api.genlabs.dev/deca/v1",
		ModelAPIKey:     key,
		Repo:            cloud.Repo{URL: repoURL, Host: "github.com", Owner: "GenLabsAI", Name: "star", Branch: *branch, Commit: short(*base), Dirty: true},
		SetupScript:     cloud.WithHandoff(prepared.Ref, setup, "star", *branch),
	}
	if *gitToken {
		// PROOF_GIT_TOKEN lets a probe hand the runner a token other than
		// the one that published, to tell a bad token from any token.
		opts.GitToken = os.Getenv("PROOF_GIT_TOKEN")
		if opts.GitToken == "" {
			opts.GitToken = os.Getenv("GITHUB_TOKEN")
		}
	}
	opts.SetupHash = cloud.SetupHash(opts.SetupScript)

	msgs := message.NewService(db.New(conn))
	client := cloud.NewClient(opts.BaseURL, opts.UserToken, "")
	if *prompt == "" {
		*prompt = "The session's working tree was handed to this machine. In your working directory there is a `star/` checkout. Run these commands and report their exact output, then stop: cd star; pwd; git rev-parse HEAD; git status --porcelain=v1 --untracked-files=all; cat .git/star-handoff-applied; git diff --stat; git diff --cached --name-status; cat artifacts/handoff-proof/slice2/local-note.txt"
	}
	fmt.Println("\n[cloud]  starting a cloud turn on the handed-off tree...")
	if err := client.RunCloudSession(ctx, msgs, nil, sess.ID, *prompt, nil, opts); err != nil {
		return fmt.Errorf("cloud turn: %w", err)
	}

	list, err := msgs.List(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Println("\n[laptop] cloud transcript (authored on the cloud machine):")
	cloudStatus := ""
	for _, m := range list {
		for _, part := range m.Parts {
			switch p := part.(type) {
			case message.TextContent:
				if strings.TrimSpace(p.Text) != "" {
					fmt.Printf("  [%s] %s\n", m.Role, indentAfterFirst(p.Text, "         "))
				}
			case message.ToolCall:
				fmt.Printf("  [call] %s %s\n", p.Name, truncate(string(p.Input), 220))
			case message.ToolResult:
				fmt.Printf("  [tool] %s\n", strings.TrimSpace(indentAfterFirst(p.Content, "         ")))
				if strings.Contains(p.Content, summary.HandoffID) {
					// The applier marker readback includes the id.
					_ = p
				}
				if cloudStatus == "" && looksLikePorcelain(p.Content) {
					cloudStatus = extractPorcelain(p.Content, localStatus)
				}
			}
		}
	}

	fmt.Println("\n[laptop] ===== verdict =====")
	fmt.Printf("[laptop] local status:\n%s", indent(localStatus))
	if cloudStatus == "" {
		fmt.Println("[cloud]  could not find a porcelain status in the cloud tool output")
	} else {
		fmt.Printf("[cloud]  status read back by the cloud bash tool:\n%s", indent(cloudStatus))
	}
	same := cloudStatus != "" && normalize(cloudStatus) == normalize(localStatus)
	fmt.Printf("[proof]  cloud git status matches the laptop: %v\n", same)
	fmt.Printf("[proof]  handoff id: %s\n", prepared.Ref.HandoffID)
	if !same {
		return errors.New("cloud status does not match the laptop")
	}
	return nil
}

// makeDirty gives the checkout one of everything a session in progress has.
func makeDirty(dir string) error {
	appendFile := func(path, body string) error {
		f, err := os.OpenFile(filepath.Join(dir, path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if _, err := f.WriteString(body); err != nil {
			return err
		}
		return f.Close()
	}
	writeFile := func(path, body string, mode os.FileMode) error {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		return os.WriteFile(full, []byte(body), mode)
	}
	if err := appendFile("NOTES.md", "\nHandoff slice 2: this uncommitted line lives on the laptop.\n"); err != nil {
		return err
	}
	if err := writeFile("docs/design/slice2-laptop-note.md", "# Staged before handoff\n\nThis file is staged, not committed.\n", 0o644); err != nil {
		return err
	}
	if err := run(dir, "git", "add", "docs/design/slice2-laptop-note.md"); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, "CLA.md")); err != nil {
		return err
	}
	if err := writeFile("artifacts/handoff-proof/slice2/local-note.txt", "untracked, written on the laptop\n", 0o644); err != nil {
		return err
	}
	if err := writeFile("scripts/slice2-exec.sh", "#!/bin/sh\necho executed from the handed-off tree\n", 0o755); err != nil {
		return err
	}
	if err := writeFile("slice2-secret.txt", "mode 0600\n", 0o600); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "slice2-empty-dir"), 0o700); err != nil {
		return err
	}
	// Ignored on purpose: gitignored paths stay behind.
	if err := writeFile("bin/proof-ignored", "build output\n", 0o644); err != nil {
		return err
	}
	return nil
}

func step(who, line string) { fmt.Printf("[%s] %s\n", who, line) }
func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func run(dir string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, out)
	}
	return nil
}

func out(dir string, name string, args ...string) string {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	b, _ := cmd.Output()
	return string(b)
}

func indent(s string) string {
	if s == "" {
		return "  (clean)\n"
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString("  " + line + "\n")
	}
	return b.String()
}

func indentAfterFirst(s, prefix string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := 1; i < len(lines); i++ {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func looksLikePorcelain(s string) bool {
	for _, line := range strings.Split(s, "\n") {
		if len(line) > 3 && (line[0] == 'M' || line[0] == 'A' || line[0] == 'D' || line[0] == '?' || line[1] == 'M' || line[1] == 'A' || line[1] == 'D') {
			return true
		}
	}
	return false
}

// extractPorcelain pulls the contiguous porcelain block out of a tool
// result so it can be compared with the laptop's status.
func extractPorcelain(content, want string) string {
	lines := strings.Split(content, "\n")
	wantLines := strings.Split(strings.TrimRight(want, "\n"), "\n")
	wantSet := map[string]bool{}
	for _, l := range wantLines {
		wantSet[strings.TrimSpace(l)] = true
	}
	var got []string
	for _, line := range lines {
		if wantSet[strings.TrimSpace(line)] {
			got = append(got, strings.TrimSpace(line))
		}
	}
	if len(got) == 0 {
		return ""
	}
	return strings.Join(got, "\n") + "\n"
}

func normalize(s string) string {
	seen := map[string]bool{}
	lines := []string{}
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
