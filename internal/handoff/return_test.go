package handoff

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/sessionruntime"
)

// returnFixture is a laptop checkout that handed a dirty tree to a cloud
// checkout, with the cloud side's return snapshot published back on the
// origin the laptop fetches from.
type returnFixture struct {
	src       string
	origin    string
	cloud     string
	base      string
	manifest  *Manifest
	published *Published
	leases    *sessionruntime.LeaseStore
	runtime   *sessionruntime.Store
	mover     *Mover
	sessionID string
}

func newReturnFixture(t *testing.T) *returnFixture {
	t.Helper()
	ctx := context.Background()
	f := newFixture(t)

	origin := filepath.Join(t.TempDir(), "origin.git")
	gitT(t, filepath.Dir(origin), "init", "--bare", "--quiet", origin)
	gitT(t, f.src, "remote", "add", "origin", origin)
	gitT(t, f.src, "push", "--quiet", "origin", f.base+":refs/heads/main")

	var bundle bytes.Buffer
	m, err := Create(ctx, f.src, &bundle, Options{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	bundlePath := filepath.Join(t.TempDir(), "bundle.tar")
	if err := os.WriteFile(bundlePath, bundle.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	conn, err := db.Connect(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Release(dataDir) })
	leases := sessionruntime.NewLeaseStore(conn)
	runtime := sessionruntime.NewStore(conn)
	sessionID := "sess-return"

	local, err := leases.Acquire(ctx, sessionID, "laptop/test", time.Hour)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	cloudHolder := sessionruntime.CloudHolder(m.HandoffID)
	cloudLease, err := leases.Transfer(ctx, sessionID, cloudHolder, local.Epoch, time.Hour, sessionruntime.Handoff{
		HandoffID:    m.HandoffID,
		Branch:       BranchPrefix + m.HandoffID,
		Base:         m.Base,
		IndexTree:    m.IndexTree,
		WorktreeTree: m.WorktreeTree,
	})
	if err != nil {
		t.Fatalf("Transfer: %v", err)
	}
	record := LeaseRecord{
		HandoffID: m.HandoffID,
		Holder:    cloudHolder,
		Epoch:     cloudLease.Epoch,
		ExpiresAt: cloudLease.ExpiresAt,
		SessionID: sessionID,
	}
	published, err := Publish(ctx, f.src, m, bundlePath, PublishOptions{Lease: record})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// The cloud machine: a clean clone at the base, the bundle applied,
	// then its own edits.
	cloud := filepath.Join(t.TempDir(), "cloud machine")
	gitT(t, filepath.Dir(cloud), "clone", "--quiet", origin, cloud)
	gitT(t, cloud, "checkout", "--quiet", "--detach", f.base)
	gitT(t, cloud, "config", "user.name", "cloud-machine")
	gitT(t, cloud, "config", "user.email", "cloud@example.invalid")
	bf, err := os.Open(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ctx, bf, cloud, ApplyOptions{ExpectID: m.HandoffID}); err != nil {
		bf.Close()
		t.Fatalf("Apply on the cloud side: %v", err)
	}
	bf.Close()

	meta := filepath.Join(cloud, ".git", "star-handoff")
	if err := os.MkdirAll(meta, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(meta, "handoff_id"), m.HandoffID+"\n")
	mustWrite(t, filepath.Join(meta, "base"), f.base+"\n")
	mustWrite(t, filepath.Join(meta, "lease"), record.String())
	// The setup step records that this checkout holds the handoff. The
	// exporter refuses to snapshot a fresh workspace, so a machine that
	// applied the bundle (as this one did) carries the marker.
	mustWrite(t, filepath.Join(cloud, ".git", "star-handoff-applied"), m.HandoffID+"\n")

	// The cloud turn changed the tree: a tracked edit, an untracked file
	// and a deletion of a path the laptop had staged.
	main, err := os.ReadFile(filepath.Join(cloud, "src/main.go"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(cloud, "src/main.go"), string(main)+"\n// cloud edit\n")
	writeFile(t, cloud, "cloud-scratch/note.txt", "written on the cloud machine\n", 0o644)
	if err := os.Remove(filepath.Join(cloud, "src/util.go")); err != nil {
		t.Fatal(err)
	}

	// The resume hook runs this exporter; running it directly here keeps
	// the test independent of the cloud harness.
	script, err := os.ReadFile("return.sh")
	if err != nil {
		t.Fatalf("read return.sh: %v", err)
	}
	scriptPath := filepath.Join(t.TempDir(), "return.sh")
	if err := os.WriteFile(scriptPath, script, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", scriptPath, cloud, m.HandoffID)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("return.sh: %v\n%s", err, out)
	}

	mover := NewMover(MoverOptions{
		WorkingDir: func(string) string { return f.src },
		Runtime:    runtime,
		Leases:     leases,
	})
	return &returnFixture{
		src: f.src, origin: origin, cloud: cloud, base: f.base,
		manifest: m, published: published, leases: leases, runtime: runtime,
		mover: mover, sessionID: sessionID,
	}
}

func TestReturnTripAppliesTheCloudTree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnFixture(t)

	// A second handoff while the cloud machine holds the tree is refused
	// before anything is hashed or pushed.
	if _, err := f.mover.MoveToCloud(ctx, f.sessionID); !errors.Is(err, sessionruntime.ErrLeaseHeld) {
		t.Fatalf("second MoveToCloud error = %v, want ErrLeaseHeld", err)
	}

	summary, err := f.mover.MoveToLocal(ctx, f.sessionID)
	if err != nil {
		t.Fatalf("MoveToLocal: %v", err)
	}
	if summary.Mode != "direct" {
		t.Fatalf("mode = %q, want direct (the laptop tree was still the exported one)", summary.Mode)
	}
	if summary.HandoffID == "" || summary.HandoffID == f.manifest.HandoffID {
		t.Fatalf("return handoff id = %q, want a new content id", summary.HandoffID)
	}

	// Same status, byte-identical trees: the same claim slice 2 makes in
	// the other direction.
	want := gitT(t, f.cloud, "status", "--porcelain=v1", "-uall")
	got := gitT(t, f.src, "status", "--porcelain=v1", "-uall")
	if got != want {
		t.Fatalf("status differs\ncloud:\n%s\nlaptop:\n%s", want, got)
	}
	ignored := ignoredPaths(t, f.src)
	if diff := CompareSnapshots(pruneSnapshot(takeSnapshot(t, f.cloud), ignored), pruneSnapshot(takeSnapshot(t, f.src), ignored)); len(diff) != 0 {
		t.Fatalf("trees differ after the return trip:\n%s", diffLines(diff))
	}
	for _, path := range []string{"src/main.go", "cloud-scratch/note.txt", "README.md", "src/new.go"} {
		if _, err := os.Stat(filepath.Join(f.src, path)); err != nil {
			t.Errorf("%s did not come back: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.src, "src/util.go")); !os.IsNotExist(err) {
		t.Error("src/util.go was deleted on the cloud machine but survived the return trip")
	}

	// The lease is home and the session record says so.
	lease, err := f.leases.Get(ctx, f.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if lease.ReleasedAt == 0 {
		t.Error("the cloud machine's lease was not released after the tree came home")
	}
	rt, err := f.runtime.Get(ctx, f.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Where != sessionruntime.WhereLocal {
		t.Errorf("session_runtime.where = %q, want local", rt.Where)
	}
	if rt.HandoffID != summary.HandoffID {
		t.Errorf("session_runtime.handoff_id = %q, want %q", rt.HandoffID, summary.HandoffID)
	}
}

func TestReturnTripNeverOverwritesDivergedLocalEdits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnFixture(t)

	// The user kept editing the laptop tree while the cloud machine held
	// it. This is the data-loss case the lease and the side worktree exist
	// for.
	writeFile(t, f.src, "README.md", "# demo\n\nbase text\n\nan unstaged paragraph\n\nA LOCAL EDIT WHILE THE CLOUD HELD THE TREE\n", 0o644)
	writeFile(t, f.src, "local-only.txt", "mine, made during the hold\n", 0o644)
	before := takeSnapshot(t, f.src)
	beforeStatus := gitT(t, f.src, "status", "--porcelain=v1", "-uall")

	summary, err := f.mover.MoveToLocal(ctx, f.sessionID)
	if err != nil {
		t.Fatalf("MoveToLocal: %v", err)
	}
	if summary.Mode != "side" {
		t.Fatalf("mode = %q, want side", summary.Mode)
	}
	if summary.SideWorktree == "" {
		t.Fatal("no side worktree reported")
	}

	// The local tree is byte-identical and still has the same status.
	// Everything the user can see is untouched. The side worktree and its
	// diff live under .crush, which is the designed scratch location and is
	// excluded from status; compare the rest of the tree literally.
	if diff := CompareSnapshots(withoutScratch(before), withoutScratch(takeSnapshot(t, f.src))); len(diff) != 0 {
		t.Fatalf("the return trip touched the local tree:\n%s", diffLines(diff))
	}
	if got := gitT(t, f.src, "status", "--porcelain=v1", "-uall"); got != beforeStatus {
		t.Fatalf("local status changed\nwant:\n%s\ngot:\n%s", beforeStatus, got)
	}

	// The cloud tree is in the side worktree, with the cloud status.
	if got, want := gitT(t, summary.SideWorktree, "status", "--porcelain=v1", "-uall"), gitT(t, f.cloud, "status", "--porcelain=v1", "-uall"); got != want {
		t.Fatalf("side worktree status differs\ncloud:\n%s\nside:\n%s", want, got)
	}
	main, err := os.ReadFile(filepath.Join(summary.SideWorktree, "src/main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(main, []byte("// cloud edit")) {
		t.Error("the side worktree does not carry the cloud machine's edit")
	}

	// The side worktree is outside git status (it is in .git/info/exclude),
	// so it never looks like a new local change.
	if got := gitT(t, f.src, "status", "--porcelain=v1", "-uall"); bytes.Contains([]byte(got), []byte(".crush")) {
		t.Errorf("the side worktree leaked into the local status:\n%s", got)
	}
}

func TestReturnRefusesASupersededEpoch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnFixture(t)

	// Someone reclaimed the tree, then a new handoff transferred it to the
	// cloud again at a higher epoch. The old snapshot must be refused.
	reclaimed, err := f.leases.Reclaim(ctx, f.sessionID, "laptop/test")
	if err != nil {
		t.Fatal(err)
	}
	next, err := f.leases.Acquire(ctx, f.sessionID, "laptop/test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if next.Epoch <= reclaimed.Epoch {
		t.Fatalf("acquire epoch %d did not move past reclaim epoch %d", next.Epoch, reclaimed.Epoch)
	}
	if _, err := f.leases.Transfer(ctx, f.sessionID, sessionruntime.CloudHolder(f.manifest.HandoffID), next.Epoch, time.Hour, sessionruntime.Handoff{
		HandoffID: f.manifest.HandoffID,
		Branch:    BranchPrefix + f.manifest.HandoffID,
		Base:      f.manifest.Base,
	}); err != nil {
		t.Fatal(err)
	}

	_, err = f.mover.MoveToLocal(ctx, f.sessionID)
	if !errors.Is(err, sessionruntime.ErrLeaseStale) {
		t.Fatalf("MoveToLocal error = %v, want ErrLeaseStale", err)
	}
}

// withoutScratch drops the .crush handoff scratch directory, which is
// where a diverged tree is deliberately checked out.
func withoutScratch(s Snapshot) Snapshot {
	out := Snapshot{Entries: make(map[string]Entry, len(s.Entries))}
	for p, e := range s.Entries {
		if p == ".crush" || strings.HasPrefix(p, ".crush/") {
			continue
		}
		out.Entries[p] = e
	}
	return out
}

// mustWrite writes a file, failing the test on error.
func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
