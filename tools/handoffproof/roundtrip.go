package main

// The slice 3 proof: laptop -> cloud -> laptop, with the lease.
//
// A real cloud turn applies the outbound bundle, edits the tree, and runs
// the return exporter that travelled with the branch. The laptop then
// refuses a second outbound handoff (the cloud holds the lease), makes a
// local edit, and brings the cloud tree back into a side worktree. The
// verdict lines compare status and content hashes from both machines.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/handoff"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/sessionruntime"
)

// roundTripPrompt is deliberately explicit: the cloud machine has no Star
// binary, so the return snapshot happens by running the exporter that
// travelled on the handoff branch. The product's resume hook does the same
// thing without asking the model.
const roundTripPrompt = `The session's working tree was handed to this machine from a laptop. Work in the ` + "`star`" + ` checkout in your working directory. Do exactly these steps, in order, and report the exact output of each command:

1. cd star && git status --porcelain=v1 --untracked-files=all
2. printf '\ncloud edit: this line was written on the cloud machine.\n' >> NOTES.md
3. mkdir -p cloud-handoff && printf 'written on the cloud machine\n' > cloud-handoff/note.txt
4. rm -f docs/design/slice3-laptop-note.md
5. sh .git/star-handoff/return.sh
6. cat .git/star-handoff/return-commit
7. git status --porcelain=v1 --untracked-files=all
8. sha256sum NOTES.md cloud-handoff/note.txt

Do not commit, do not push any other branch, and do not change anything else.`

func roundtrip(args []string) error {
	fs := flag.NewFlagSet("roundtrip", flag.ExitOnError)
	base := fs.String("base", "", "commit to clone both checkouts at")
	work := fs.String("work", "", "work directory (default: a temp dir)")
	keep := fs.Bool("keep", false, "keep the work directory")
	prompt := fs.String("prompt", roundTripPrompt, "prompt for the cloud turn")
	_ = fs.Parse(args)
	if *base == "" {
		return errors.New("-base is required")
	}
	key := os.Getenv("DECA_API_KEY")
	if key == "" {
		return errors.New("DECA_API_KEY is not set")
	}
	if *work == "" {
		dir, err := os.MkdirTemp("", "handoff-slice3-")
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
	if err := run(laptop, "git", "config", "user.name", "slice3-laptop"); err != nil {
		return err
	}
	if err := run(laptop, "git", "config", "user.email", "laptop@example.invalid"); err != nil {
		return err
	}
	host, _ := os.Hostname()
	fmt.Printf("[laptop] %s  %s  base %s\n", host, laptop, short(*base))

	if err := makeDirtySlice3(laptop); err != nil {
		return err
	}
	localStatus := out(laptop, "git", "status", "--porcelain=v1", "--untracked-files=all")
	fmt.Println("\n[laptop] $ git status --porcelain=v1 --untracked-files=all")
	fmt.Print(indent(localStatus))

	dataDir := filepath.Join(*work, "data")
	conn, err := db.Connect(context.Background(), dataDir)
	if err != nil {
		return err
	}
	defer db.Release(dataDir)
	sessions := session.NewService(db.New(conn), conn)
	sess, err := sessions.Create(context.Background(), "handoff slice 3 proof")
	if err != nil {
		return err
	}
	runtime := sessionruntime.NewStore(conn)
	leases := sessionruntime.NewLeaseStore(conn)

	mover := handoff.NewMover(handoff.MoverOptions{
		WorkingDir: func(string) string { return laptop },
		Runtime:    runtime,
		Leases:     leases,
		Token:      func(context.Context) string { return os.Getenv("GITHUB_TOKEN") },
		Note: func(_ context.Context, _, text string) {
			fmt.Printf("[laptop] transcript note: %s\n", text)
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	fmt.Println("\n[laptop] publishing the working tree...")
	summary, err := mover.MoveToCloud(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[laptop] handoff  %s\n", summary.HandoffID)
	fmt.Printf("[laptop] branch   %s\n", summary.Branch)
	fmt.Printf("[laptop] carries  %d tracked (%d staged, %d unstaged), %d untracked, %d deleted, %d ignored left behind, %d bytes\n",
		summary.Tracked, summary.Staged, summary.Unstaged, summary.Untracked, summary.Deleted, summary.Excluded, summary.BundleBytes)
	fmt.Printf("[laptop] lease    holder=%s epoch=%d expires=%s\n",
		summary.Holder, summary.Epoch, time.Unix(summary.ExpiresAt, 0).Format(time.RFC3339))

	// The refusal: the cloud machine now holds the tree, so a second
	// outbound handoff must fail rather than overwrite whatever the far
	// side has not returned.
	fmt.Println("\n[laptop] attempting a second handoff while the cloud holds the tree...")
	_, refusal := mover.MoveToCloud(ctx, sess.ID)
	refused := errors.Is(refusal, sessionruntime.ErrLeaseHeld)
	fmt.Printf("[laptop] second handoff refused: %v\n", refused)
	if refusal != nil {
		fmt.Printf("[laptop] reason: %v\n", refusal)
	}
	if !refused {
		return fmt.Errorf("a second handoff was not refused: %v", refusal)
	}

	prepared, ok := mover.Pending(sess.ID)
	if !ok {
		return errors.New("no prepared handoff")
	}
	opts := cloud.RunOptions{
		BaseURL:         "https://api.genlabs.dev",
		UserToken:       key,
		DisplayModel:    "deca-2.6-mini",
		DisplayProvider: "deca",
		Model:           "deca-2.6-mini",
		ModelBaseURL:    "https://api.genlabs.dev/deca/v1",
		ModelAPIKey:     key,
		// The return trip pushes a snapshot branch, so the cloud machine
		// needs a write-scoped credential. Star sends its own git token
		// in the session config; without one the runner keeps its
		// read-only CI token and the push is refused with 403.
		GitToken:     os.Getenv("GITHUB_TOKEN"),
		Repo:         cloud.Repo{URL: repoURL, Host: "github.com", Owner: "GenLabsAI", Name: "star", Branch: "main", Commit: short(*base), Dirty: true},
		SetupScript:  cloud.WithHandoff(prepared.Ref, "", "star", "main"),
		ResumeScript: cloud.WithHandoffResume(prepared.Ref, "", "star"),
	}
	opts.SetupHash = cloud.SetupHash(opts.SetupScript)

	msgs := message.NewService(db.New(conn))
	client := cloud.NewClient(opts.BaseURL, opts.UserToken, "")
	fmt.Println("\n[cloud]  starting the turn on the handed-off tree...")
	if err := client.RunCloudSession(ctx, msgs, nil, sess.ID, *prompt, nil, opts); err != nil {
		return fmt.Errorf("cloud turn: %w", err)
	}

	transcript, cloudStatus, hashes := cloudReport(ctx, msgs.List, sess.ID)
	fmt.Println("\n[laptop] cloud transcript:")
	fmt.Print(transcript)
	if cloudStatus == "" {
		return errors.New("the cloud turn did not report a porcelain status")
	}

	// The product's return trip wakes the session and lets the resume hook
	// snapshot the tree before the model step. Exercise that path too, so
	// the proof does not depend only on the model running the exporter.
	fmt.Println("\n[cloud]  waking the session so its resume hook snapshots the tree...")
	wakePrompt := "Reply with OK. Do not run any tools and do not change any files."
	wakeErr := client.RunCloudSession(ctx, msgs, nil, sess.ID, wakePrompt, nil, opts)
	wakeTranscript, _, _ := cloudReport(ctx, msgs.List, sess.ID)
	resumeSnapshotted := strings.Contains(wakeTranscript, "return snapshot") && strings.Contains(wakeTranscript, summary.HandoffID)
	fmt.Printf("[proof]  wake turn ok: %v; resume hook published the snapshot: %v\n", wakeErr == nil, resumeSnapshotted)
	if wakeErr != nil {
		fmt.Printf("[cloud]  wake turn error: %v\n", wakeErr)
	}

	// The user kept editing the laptop tree while the cloud machine held
	// it. This is the divergence the return trip must not overwrite.
	fmt.Println("\n[laptop] editing the local tree during the cloud hold...")
	if err := appendFile(laptop, "README.md", "\nA local edit while the cloud machine held the tree.\n"); err != nil {
		return err
	}
	if err := writeFile(laptop, "slice3-local-during-hold.txt", "made on the laptop during the hold\n", 0o644); err != nil {
		return err
	}
	localDuringHold := out(laptop, "git", "status", "--porcelain=v1", "--untracked-files=all")
	localHashes := hashFiles(laptop, []string{"README.md", "slice3-local-during-hold.txt"})

	commit, err := handoff.FetchReturn(ctx, laptop, summary.HandoffID)
	if err != nil {
		return err
	}
	snap, err := handoff.ReadReturnSnapshot(ctx, laptop, commit)
	if err != nil {
		return err
	}
	fmt.Printf("\n[laptop] return snapshot %s on %s\n", short(commit), snap.Branch)
	fmt.Printf("[laptop] snapshot lease holder=%s epoch=%d expires=%s\n",
		snap.Lease.Holder, snap.Lease.Epoch, time.Unix(snap.Lease.ExpiresAt, 0).Format(time.RFC3339))

	fmt.Println("\n[laptop] bringing the working tree back...")
	ret, err := mover.MoveToLocal(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[laptop] return bundle %s (mode %s)\n", ret.HandoffID, ret.Mode)
	if ret.SideWorktree != "" {
		fmt.Printf("[laptop] side worktree %s\n", ret.SideWorktree)
		fmt.Printf("[laptop] diff written to %s (%d bytes)\n", ret.DiffPath, len(ret.Diff))
	}

	// The local tree must be exactly what it was before the return.
	laptopUntouched := normalize(out(laptop, "git", "status", "--porcelain=v1", "--untracked-files=all")) == normalize(localDuringHold)
	afterHashes := hashFiles(laptop, []string{"README.md", "slice3-local-during-hold.txt"})
	fmt.Printf("[proof]  laptop tree untouched by the return: %v\n", laptopUntouched && sameHashes(localHashes, afterHashes))

	sideStatus := ""
	if ret.SideWorktree != "" {
		sideStatus = out(ret.SideWorktree, "git", "status", "--porcelain=v1", "--untracked-files=all")
	}
	fmt.Printf("[proof]  side worktree status matches the cloud: %v\n", normalize(sideStatus) != "" && normalize(sideStatus) == normalize(cloudStatus))

	sideHashes := hashFiles(ret.SideWorktree, []string{"NOTES.md", "cloud-handoff/note.txt"})
	fmt.Printf("[proof]  carried file hashes identical: %v\n", len(hashes) > 0 && sameHashes(hashes, sideHashes))
	fmt.Printf("[proof]  second handoff refused while the cloud held the tree: %v\n", refused)
	fmt.Printf("[proof]  resume-hook snapshot path exercised: %v\n", resumeSnapshotted)

	lease, err := leases.Get(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[proof]  lease released after the return: %v (epoch %d)\n", lease.ReleasedAt != 0, lease.Epoch)
	rt, err := runtime.Get(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[proof]  session_runtime where=%s state=%s handoff=%s (same session %s)\n", rt.Where, rt.State, rt.HandoffID, sess.ID)

	if !laptopUntouched {
		return errors.New("the return trip changed the local tree")
	}
	if normalize(sideStatus) != normalize(cloudStatus) {
		return errors.New("the side worktree does not match the cloud status")
	}
	if !sameHashes(hashes, sideHashes) {
		return errors.New("carried files do not hash identically")
	}
	if rt.Where != sessionruntime.WhereLocal {
		return errors.New("session_runtime did not move back to local")
	}
	return nil
}

// cloudReport prints the turn's messages and extracts the porcelain status
// and the sha256 list the agent reported.
func cloudReport(ctx context.Context, list func(context.Context, string) ([]message.Message, error), sessionID string) (string, string, map[string]string) {
	msgs, err := list(ctx, sessionID)
	if err != nil {
		return "  (failed to read the transcript)\n", "", nil
	}
	var b strings.Builder
	var cloudStatus string
	hashes := make(map[string]string)
	for _, m := range msgs {
		for _, part := range m.Parts {
			switch p := part.(type) {
			case message.TextContent:
				if strings.TrimSpace(p.Text) != "" {
					fmt.Fprintf(&b, "  [%s] %s\n", m.Role, indentAfterFirst(p.Text, "         "))
				}
			case message.ToolCall:
				fmt.Fprintf(&b, "  [call] %s %s\n", p.Name, truncate(string(p.Input), 200))
			case message.ToolResult:
				fmt.Fprintf(&b, "  [tool] %s\n", strings.TrimSpace(indentAfterFirst(p.Content, "         ")))
				if looksLikePorcelain(p.Content) {
					cloudStatus = porcelainBlock(p.Content)
				}
				for path, sum := range parseSHA256(p.Content) {
					hashes[path] = sum
				}
			}
		}
	}
	return b.String(), cloudStatus, hashes
}

// porcelainBlock returns the contiguous porcelain lines in a tool result.
func porcelainBlock(s string) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) > 2 && (trimmed[0] == 'M' || trimmed[0] == 'A' || trimmed[0] == 'D' ||
			trimmed[0] == '?' || trimmed[0] == 'R' || trimmed[1] == 'M' || trimmed[1] == 'A' || trimmed[1] == 'D') {
			out = append(out, trimmed)
		}
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

// parseSHA256 reads "hash  path" lines.
func parseSHA256(s string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(s, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || len(fields[0]) != 64 {
			continue
		}
		if _, err := hex.DecodeString(fields[0]); err != nil {
			continue
		}
		out[strings.TrimPrefix(fields[1], "*")] = fields[0]
	}
	return out
}

// hashFiles hashes paths relative to root, skipping missing ones.
func hashFiles(root string, paths []string) map[string]string {
	out := make(map[string]string, len(paths))
	for _, p := range paths {
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			continue
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			continue
		}
		out[p] = hex.EncodeToString(h.Sum(nil))
	}
	return out
}

func sameHashes(a, b map[string]string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	for path, sum := range a {
		if b[path] != sum {
			return false
		}
	}
	return true
}

// makeDirtySlice3 gives the laptop a dirty tree with the same shapes as
// slice 2 plus a file the cloud turn will delete.
func makeDirtySlice3(dir string) error {
	if err := appendFile(dir, "NOTES.md", "\nHandoff slice 3: this uncommitted line lives on the laptop.\n"); err != nil {
		return err
	}
	if err := writeFile(dir, "docs/design/slice3-laptop-note.md", "# Staged before handoff\n\nThis file is staged, not committed, and the cloud turn deletes it.\n", 0o644); err != nil {
		return err
	}
	if err := run(dir, "git", "add", "docs/design/slice3-laptop-note.md"); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, "CLA.md")); err != nil {
		return err
	}
	if err := writeFile(dir, "slice3-laptop.txt", "untracked, written on the laptop\n", 0o644); err != nil {
		return err
	}
	if err := writeFile(dir, "scripts/slice3-exec.sh", "#!/bin/sh\necho executed from the handed-off tree\n", 0o755); err != nil {
		return err
	}
	if err := writeFile(dir, "slice3-secret.txt", "mode 0600\n", 0o600); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "slice3-empty-dir"), 0o700); err != nil {
		return err
	}
	return writeFile(dir, "bin/slice3-ignored", "build output\n", 0o644)
}

func appendFile(dir, path, body string) error {
	f, err := os.OpenFile(filepath.Join(dir, path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(body); err != nil {
		return err
	}
	return f.Close()
}

func writeFile(dir, path, body string, mode os.FileMode) error {
	full := filepath.Join(dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, []byte(body), mode)
}
