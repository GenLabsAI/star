package main

// The slice 4 proof: the holes a live run leaves behind.
//
// Three things slice 3 could only unit-test, driven on a real cloud runner:
//
//  1. A recreated orb must not replay the outbound bundle over a newer return
//     snapshot. The setup step refuses the superseded bundle and restores the
//     snapshot instead.
//  2. The return snapshot can be triggered without a model call: a settle
//     attach hands the runner its resume script and never sends a prompt.
//  3. Direct in-place apply and reclaim, which the live run never reached.
//
// A real Deca runner does every cloud-side step. The "laptop" is a checkout
// on this VM, as in slice 3.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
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

// slice4TurnPrompt edits the handed-off tree and deliberately does *not* run
// the exporter: the snapshot has to come from the product's trigger, not
// from the model being told to push.
const slice4TurnPrompt = `The session's working tree was handed to this machine from a laptop. Work in the ` + "`star`" + ` checkout in your working directory. Run exactly these steps in order and report the exact output of each command:

1. cd star && git status --porcelain=v1 --untracked-files=all
2. printf '\ncloud edit: this line was written on the cloud machine.\n' >> NOTES.md
3. mkdir -p cloud-handoff && printf 'written on the cloud machine\n' > cloud-handoff/note.txt
4. rm -f docs/design/slice4-laptop-note.md
5. git status --porcelain=v1 --untracked-files=all
6. sha256sum NOTES.md cloud-handoff/note.txt
7. cat .git/star-handoff/lease

Do not commit, do not push, do not run return.sh, and do not change anything else.`

// slice4ReplayPrompt asks a recreated orb what its setup step left in the
// checkout. It changes nothing.
const slice4ReplayPrompt = `The session's working tree was handed to this machine from a laptop. Work in the ` + "`star`" + ` checkout in your working directory. Report the exact output of exactly these commands:

1. cd star && pwd && git status --porcelain=v1 --untracked-files=all
2. cat .git/star-handoff-applied
3. sha256sum NOTES.md cloud-handoff/note.txt
4. tail -3 NOTES.md
5. ls docs/design/slice4-laptop-note.md || echo "staged laptop note is absent"

Do not change any files, do not commit, do not push, and do not run return.sh.`

func slice4(args []string) error {
	fs := flag.NewFlagSet("slice4", flag.ExitOnError)
	base := fs.String("base", "", "commit to clone both checkouts at")
	work := fs.String("work", "", "work directory (default: a temp dir)")
	keep := fs.Bool("keep", false, "keep the work directory")
	_ = fs.Parse(args)
	if *base == "" {
		return errors.New("-base is required")
	}
	key := os.Getenv("DECA_API_KEY")
	if key == "" {
		return errors.New("DECA_API_KEY is not set")
	}
	if *work == "" {
		dir, err := os.MkdirTemp("", "handoff-slice4-")
		if err != nil {
			return err
		}
		*work = dir
	}
	if !*keep {
		defer os.RemoveAll(*work)
	}
	fmt.Printf("[proof]  work directory %s\n", *work)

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
	if err := run(laptop, "git", "config", "user.name", "slice4-laptop"); err != nil {
		return err
	}
	if err := run(laptop, "git", "config", "user.email", "laptop@example.invalid"); err != nil {
		return err
	}
	host, _ := os.Hostname()
	fmt.Printf("[laptop] %s  %s  base %s\n", host, laptop, short(*base))

	if err := makeDirtySlice4(laptop); err != nil {
		return err
	}
	fmt.Println("\n[laptop] $ git status --porcelain=v1 --untracked-files=all")
	fmt.Print(indent(out(laptop, "git", "status", "--porcelain=v1", "--untracked-files=all")))

	dataDir := filepath.Join(*work, "data")
	conn, err := db.Connect(context.Background(), dataDir)
	if err != nil {
		return err
	}
	defer db.Release(dataDir)
	sessions := session.NewService(db.New(conn), conn)
	sess, err := sessions.Create(context.Background(), "handoff slice 4 proof")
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

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()

	// ---------------------------------------------------------------- publish
	fmt.Println("\n[laptop] publishing the working tree...")
	summary, err := mover.MoveToCloud(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[laptop] handoff  %s\n", summary.HandoffID)
	fmt.Printf("[laptop] branch   %s\n", summary.Branch)
	fmt.Printf("[laptop] carries  %d tracked (%d staged, %d unstaged), %d untracked, %d deleted, %d ignored left behind, %d bytes\n",
		summary.Tracked, summary.Staged, summary.Unstaged, summary.Untracked, summary.Deleted, summary.Excluded, summary.BundleBytes)
	fmt.Printf("[laptop] lease    holder=%s epoch=%d\n", summary.Holder, summary.Epoch)

	fmt.Println("\n[laptop] attempting a second handoff while the cloud holds the tree...")
	_, refusal := mover.MoveToCloud(ctx, sess.ID)
	fmt.Printf("[proof]  second handoff refused: %v\n", errors.Is(refusal, sessionruntime.ErrLeaseHeld))
	if refusal != nil {
		fmt.Printf("[laptop] reason: %v\n", refusal)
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
		GitToken:        os.Getenv("GITHUB_TOKEN"),
		Repo:            cloud.Repo{URL: repoURL, Host: "github.com", Owner: "GenLabsAI", Name: "star", Branch: "main", Commit: short(*base), Dirty: true},
		SetupScript:     cloud.WithHandoff(prepared.Ref, "", "star", "main"),
		ResumeScript:    cloud.WithHandoffResume(prepared.Ref, "", "star"),
	}
	opts.SetupHash = cloud.SetupHash(opts.SetupScript)

	msgs := message.NewService(db.New(conn))
	client := cloud.NewClient(opts.BaseURL, opts.UserToken, "")
	var cloudSessionA string
	opts.OnCloudSession = func(id string) { cloudSessionA = id }

	// ------------------------------------------------------- cloud turn 1
	var tokens cloud.Usage
	opts.ReportUsage = func(u cloud.Usage, _ float64) {
		tokens.InputTokens += u.InputTokens
		tokens.OutputTokens += u.OutputTokens
	}
	fmt.Println("\n[cloud]  turn 1: apply the handoff, edit the tree, do not export...")
	if err := client.RunCloudSession(ctx, msgs, nil, sess.ID, slice4TurnPrompt, nil, opts); err != nil {
		return fmt.Errorf("cloud turn 1: %w", err)
	}
	fmt.Printf("[proof]  turn 1 used %d input and %d output tokens\n", tokens.InputTokens, tokens.OutputTokens)
	transcript, cloudStatus, hashes := cloudReport(ctx, msgs.List, sess.ID)
	fmt.Println("\n[laptop] cloud turn 1 transcript:")
	fmt.Print(transcript)
	if cloudStatus == "" {
		return errors.New("the cloud turn did not report a porcelain status")
	}

	// ------------------------------------------------- settle, then wake
	fmt.Println("\n[laptop] asking for a snapshot without a model step (settle attach)...")
	before := mover.ReturnCommit(ctx, sess.ID)
	settleErr := client.SettleCloudSession(ctx, opts, sess.ID)
	after := mover.ReturnCommit(ctx, sess.ID)
	settled := settleErr == nil && after != "" && after != before
	fmt.Printf("[proof]  settle attach error: %v\n", settleErr)
	fmt.Printf("[proof]  snapshot before=%q after=%q\n", short(before), short(after))
	fmt.Printf("[proof]  promptless settle produced the snapshot: %v\n", settled)

	if !settled {
		fmt.Println("\n[cloud]  falling back to a wake turn (this is the model call the settle was meant to avoid)...")
		wakePrompt := "Reply with OK. Do not run any tools and do not change any files."
		tokens = cloud.Usage{}
		if werr := client.RunCloudSession(ctx, msgs, nil, sess.ID, wakePrompt, nil, opts); werr != nil {
			return fmt.Errorf("wake turn: %w", werr)
		}
		fmt.Printf("[proof]  wake turn used %d input and %d output tokens to export one snapshot\n", tokens.InputTokens, tokens.OutputTokens)
		wakeTranscript, _, _ := cloudReport(ctx, msgs.List, sess.ID)
		if !strings.Contains(wakeTranscript, "return snapshot") {
			fmt.Println("[proof]  the wake transcript did not echo the snapshot line; reading the snapshot branch instead")
		}
		after = mover.ReturnCommit(ctx, sess.ID)
		if after == "" || after == before {
			return errors.New("no return snapshot after the wake turn")
		}
	}

	commit := mover.ReturnCommit(ctx, sess.ID)
	snap, err := handoff.ReadReturnSnapshot(ctx, laptop, commit)
	if err != nil {
		return err
	}
	fmt.Printf("\n[laptop] return snapshot %s on %s\n", short(commit), snap.Branch)
	fmt.Printf("[laptop] snapshot  base=%s index=%s worktree=%s\n", short(snap.Base), short(snap.IndexTree), short(snap.WorktreeTree))
	fmt.Printf("[laptop] snapshot  lease holder=%s epoch=%d (outbound epoch %d)\n", snap.Lease.Holder, snap.Lease.Epoch, summary.Epoch)
	snapshotStatus := strings.TrimRight(snap.Status, "\n")

	// ------------------------------------------------------ direct apply
	fmt.Println("\n[laptop] bringing the tree back with no local divergence...")
	ret, err := mover.MoveToLocal(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[proof]  return mode: %s (handoff %s)\n", ret.Mode, ret.HandoffID)
	if ret.Mode != "direct" {
		return fmt.Errorf("expected a direct in-place apply, got %q", ret.Mode)
	}
	directHashes := hashFiles(laptop, []string{"NOTES.md", "cloud-handoff/note.txt"})
	fmt.Printf("[proof]  laptop tree after the direct apply:\n%s", indent(out(laptop, "git", "status", "--porcelain=v1", "--untracked-files=all")))
	fmt.Printf("[proof]  direct apply reproduced the cloud status: %v\n", normalize(out(laptop, "git", "status", "--porcelain=v1", "--untracked-files=all")) == normalize(cloudStatus))
	fmt.Printf("[proof]  direct apply carried the cloud bytes: %v\n", sameHashes(hashes, directHashes))
	leaseAfterReturn, err := leases.Get(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[proof]  lease released after the direct apply: %v (epoch %d)\n", leaseAfterReturn.ReleasedAt != 0, leaseAfterReturn.Epoch)

	// ------------------------------------------------------ recreated orb
	// The laptop publishes again first: a recreated orb for the *same*
	// handoff id is the interesting case, and the id is content-derived, so
	// re-publishing the same tree keeps the same branch and snapshot.
	fmt.Println("\n[laptop] editing locally so the next handoff has something to carry...")
	if err := appendFile(laptop, "NOTES.md", "\nlocal edit after the direct apply\n"); err != nil {
		return err
	}
	second, err := mover.MoveToCloud(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[laptop] second handoff %s (epoch %d)\n", second.HandoffID, second.Epoch)

	// Kill the machine that held the tree, so the next turn cannot reuse a
	// checkout with an applied marker: this is the orb that died.
	if cloudSessionA != "" {
		fmt.Printf("\n[cloud]  deleting the old cloud session %s so its orb cannot be reused...\n", cloudSessionA)
		if derr := client.DeleteSession(ctx, cloudSessionA); derr != nil {
			fmt.Printf("[cloud]  delete failed (the next turn may reuse the orb): %v\n", derr)
		}
	}
	fmt.Println("\n[cloud]  turn 2 on a fresh session id, so the orb is recreated and has no applied marker...")
	replaySess, err := sessions.Create(context.Background(), "handoff slice 4 replay")
	if err != nil {
		return err
	}
	replayOpts := opts
	replayOpts.SetupScript = cloud.WithHandoff(prepared.Ref, "", "star", "main")
	replayOpts.SetupHash = cloud.SetupHash(replayOpts.SetupScript)
	replayOpts.ResumeScript = cloud.WithHandoffResume(prepared.Ref, "", "star")
	if err := client.RunCloudSession(ctx, msgs, nil, replaySess.ID, slice4ReplayPrompt, nil, replayOpts); err != nil {
		return fmt.Errorf("replay turn: %w", err)
	}
	replayTranscript, replayStatus, _ := cloudReport(ctx, msgs.List, replaySess.ID)
	fmt.Println("\n[laptop] recreated orb transcript:")
	fmt.Print(replayTranscript)
	fmt.Printf("[proof]  recreated orb refused the superseded outbound tree: %v\n", strings.Contains(replayTranscript, "refusing to replay it"))
	fmt.Printf("[proof]  recreated orb restored the snapshot: %v\n", strings.Contains(replayTranscript, "restored snapshot"))
	fmt.Printf("[proof]  recreated orb status matches the snapshot: %v\n", replayStatus != "" && normalize(replayStatus) == normalize(snapshotStatus))

	// ------------------------------------------------------------- reclaim
	fmt.Println("\n[laptop] reclaiming the tree while the cloud still holds it...")
	before2, err := leases.Get(ctx, sess.ID)
	if err != nil {
		return err
	}
	reclaimed, err := mover.Reclaim(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[proof]  reclaim moved epoch %d -> %d, holder %s\n", before2.Epoch, reclaimed.Epoch, reclaimed.Holder)
	_, bringErr := mover.MoveToLocal(ctx, sess.ID)
	fmt.Printf("[proof]  a bring-back after the reclaim is refused: %v (%v)\n", bringErr != nil, bringErr)
	third, err := mover.MoveToCloud(ctx, sess.ID)
	if err != nil {
		return fmt.Errorf("publishing after the reclaim: %w", err)
	}
	fmt.Printf("[proof]  publishing after the reclaim works: %s (epoch %d)\n", third.HandoffID, third.Epoch)
	rt, err := runtime.Get(ctx, sess.ID)
	if err != nil {
		return err
	}
	fmt.Printf("[proof]  session_runtime where=%s state=%s handoff=%s\n", rt.Where, rt.State, rt.HandoffID)

	fmt.Println("\n[laptop] ===== verdict =====")
	if !settled {
		fmt.Println("[proof]  the settle attach did not produce a snapshot on this platform build; the wake turn did")
	}
	return nil
}

// makeDirtySlice4 gives the laptop one of everything a session in progress
// has, plus a file the cloud turn deletes and a staged note it removes.
func makeDirtySlice4(dir string) error {
	if err := appendFile(dir, "NOTES.md", "\nHandoff slice 4: this uncommitted line lives on the laptop.\n"); err != nil {
		return err
	}
	if err := writeFile(dir, "docs/design/slice4-laptop-note.md", "# Staged before handoff\n\nThis file is staged, not committed, and the cloud turn deletes it.\n", 0o644); err != nil {
		return err
	}
	if err := run(dir, "git", "add", "docs/design/slice4-laptop-note.md"); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, "CLA.md")); err != nil {
		return err
	}
	if err := writeFile(dir, "slice4-laptop.txt", "untracked, written on the laptop\n", 0o644); err != nil {
		return err
	}
	if err := writeFile(dir, "scripts/slice4-exec.sh", "#!/bin/sh\necho executed from the handed-off tree\n", 0o755); err != nil {
		return err
	}
	if err := writeFile(dir, "slice4-secret.txt", "mode 0600\n", 0o600); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "slice4-empty-dir"), 0o700); err != nil {
		return err
	}
	return writeFile(dir, "bin/slice4-ignored", "build output\n", 0o644)
}
