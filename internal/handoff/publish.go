package handoff

// Publishing a bundle to a branch that a cloud machine can fetch.
//
// The relay carries ACP frames, not megabytes of tree, and the harness that
// starts a cloud agent cannot apply a bundle before its first step. The one
// authenticated channel both machines already share is the repository: the
// cloud agent clones it and has a git credential. So a bundle travels as a
// single commit on `refs/heads/star/handoff/<id>`, with the bundle, the
// applier and the sidecars it needs. Nothing about the user's branch or
// history changes, and the branch is disposable.
//
// This is a transport, not the format: the payload is exactly the bundle
// handoff.Create produces, and the applier verifies it the same way
// handoff.Apply does.

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// BranchPrefix is the branch namespace a published handoff lives under.
const BranchPrefix = "star/handoff/"

// applyScript is the POSIX applier that travels with every bundle, so the
// cloud machine needs git, tar and sha256sum but not Go and not a released
// Star binary. See internal/handoff/apply.sh.
//
//go:embed apply.sh
var applyScript []byte

// restoreScript is the POSIX restorer for a return snapshot. It travels
// with the outbound bundle so a recreated orb can restore the newest tree
// instead of replaying the older outbound one. See internal/handoff/restore.sh.
//
//go:embed restore.sh
var restoreScript []byte

// CloudRef tells a cloud turn which branch to fetch and apply.
type CloudRef struct {
	// HandoffID is the content id from the bundle manifest.
	HandoffID string `json:"handoff_id"`
	// Branch is the full branch name on the repository.
	Branch string `json:"branch"`
	// Base is the commit the bundle is a delta against.
	Base string `json:"base"`
	// IndexTree is the source's staged tree.
	IndexTree string `json:"index_tree"`
	// RepoURL is the repository both machines share.
	RepoURL string `json:"repo_url"`
	// SourceHost names the machine the tree came from.
	SourceHost string `json:"source_host,omitempty"`
}

// PublishOptions tunes a publish.
type PublishOptions struct {
	// RemoteURL is the push URL. Empty pushes to the repository's origin.
	RemoteURL string
	// Token is a GitHub credential. It is passed to git through the
	// environment and never appears in argv, a file or a log.
	Token string
	// Lease is the ownership record that travels with the branch, out of
	// band from the bundle. The far side echoes it in its return snapshot,
	// and the laptop refuses a snapshot whose epoch it has superseded. A
	// zero Lease omits the sidecar.
	Lease LeaseRecord
}

// Published is the branch a bundle now lives on.
type Published struct {
	CloudRef
	// Commit is the handoff commit on the branch.
	Commit string
	// BundleBytes is the size of the bundle section.
	BundleBytes int64
}

// Publish writes bundlePath and its sidecars into one commit on
// star/handoff/<id> and pushes it. The bundle itself is the payload; the
// sidecars exist so the cloud applier does not need a JSON parser.
func Publish(ctx context.Context, worktree string, m *Manifest, bundlePath string, opts PublishOptions) (*Published, error) {
	r, err := openRepo(ctx, worktree)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(m.Base) == "" {
		return nil, fmt.Errorf("handoff: cannot publish a bundle with no base commit")
	}
	if err := checkTransportPaths(m); err != nil {
		return nil, err
	}

	// status.txt is the porcelain of the tree this bundle carries. Create
	// captured it while it was reading that tree, and the stability check
	// proved nothing had moved since, so the applier compares its result
	// with the state the bundle describes instead of whatever the source
	// looks like now. A manifest from before that field existed has no
	// status; read it here rather than ship an empty expectation.
	status := m.Status
	if strings.TrimSpace(status) == "" {
		// Same text form Create captures, which is what apply.sh parses.
		status, err = r.git(ctx, nil, "status", "--porcelain=v1", "--untracked-files=all")
		if err != nil {
			return nil, fmt.Errorf("handoff: read status: %w", err)
		}
	}
	repoURL := strings.TrimSpace(opts.RemoteURL)
	if repoURL == "" {
		repoURL, _ = r.git(ctx, nil, "remote", "get-url", "origin")
	}
	if repoURL == "" {
		return nil, fmt.Errorf("handoff: %s has no origin remote to publish the bundle to", r.dir)
	}

	bundleBytes, err := os.ReadFile(bundlePath)
	if err != nil {
		return nil, fmt.Errorf("handoff: read bundle: %w", err)
	}

	ref := CloudRef{
		HandoffID:  m.HandoffID,
		Branch:     BranchPrefix + m.HandoffID,
		Base:       m.Base,
		IndexTree:  m.IndexTree,
		RepoURL:    repoURL,
		SourceHost: m.Source.Hostname,
	}

	scratch, err := os.MkdirTemp("", "handoff-publish-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)

	files := map[string][]byte{
		".star/handoff/bundle.tar":    bundleBytes,
		".star/handoff/apply.sh":      applyScript,
		".star/handoff/return.sh":     returnScript,
		".star/handoff/restore.sh":    restoreScript,
		".star/handoff/sections.tsv":  sectionLines(m),
		".star/handoff/tracked.tsv":   entryLines(m.Tracked, true),
		".star/handoff/untracked.tsv": entryLines(m.Untracked, false),
		".star/handoff/dirs.tsv":      dirLines(m.Dirs),
		".star/handoff/deleted.txt":   lineFile(m.Deleted),
		".star/handoff/base":          []byte(m.Base + "\n"),
		".star/handoff/index_tree":    []byte(m.IndexTree + "\n"),
		".star/handoff/worktree_tree": []byte(m.WorktreeTree + "\n"),
		".star/handoff/handoff_id":    []byte(m.HandoffID + "\n"),
		".star/handoff/status.txt":    []byte(status),
		".star/handoff/README.md":     []byte(publishReadme(ref, m)),
	}
	if opts.Lease.HandoffID != "" {
		files[".star/handoff/lease"] = []byte(opts.Lease.String())
	}

	indexPath := filepath.Join(scratch, "index")
	indexEnv := []string{"GIT_INDEX_FILE=" + indexPath}
	if _, err := r.git(ctx, indexEnv, "read-tree", "--empty"); err != nil {
		return nil, fmt.Errorf("handoff: prepare publish index: %w", err)
	}
	for name, body := range files {
		oid, err := hashBlob(ctx, r, indexEnv, body)
		if err != nil {
			return nil, fmt.Errorf("handoff: write %s: %w", name, err)
		}
		if _, err := r.git(ctx, indexEnv, "update-index", "--add", "--cacheinfo", "100644,"+oid+","+name); err != nil {
			return nil, fmt.Errorf("handoff: index %s: %w", name, err)
		}
	}
	tree, err := r.git(ctx, indexEnv, "write-tree")
	if err != nil {
		return nil, fmt.Errorf("handoff: write publish tree: %w", err)
	}
	// The branch is content-addressed: the same dirty tree must produce
	// the same commit, so republishing is a no-op instead of a
	// non-fast-forward rejection. Fixed dates and identity make the
	// commit hash a function of the payload and its parent.
	commit, err := r.git(ctx, []string{
		"GIT_AUTHOR_DATE=2000-01-01T00:00:00 +0000",
		"GIT_COMMITTER_DATE=2000-01-01T00:00:00 +0000",
	}, "-c", "user.name=Star Handoff",
		"-c", "user.email=handoff@star.invalid",
		"-c", "commit.gpgsign=false",
		"commit-tree", tree, "-p", m.Base,
		"-m", "Star handoff "+m.HandoffID,
	)
	if err != nil {
		return nil, fmt.Errorf("handoff: create handoff commit: %w", err)
	}

	// --force is safe here and only here: the branch name is the
	// content id, so the only thing a force can replace is the same
	// payload (or a bundle that hashed to this id and was damaged). The
	// branch carries no user history and is deleted after the handoff.
	pushPrefix := []string{"push", "--quiet", "--force", "--no-verify"}
	env := []string{}
	if opts.Token != "" {
		// The helper reads the token from the child's environment. The
		// token is not in argv, not in .git/config and not on disk.
		pushPrefix = append([]string{"-c", `credential.helper=!f() { echo "username=x-access-token"; echo "password=$STAR_GIT_TOKEN"; }; f`}, pushPrefix...)
		env = append(env, "STAR_GIT_TOKEN="+opts.Token)
	}
	remote := strings.TrimSpace(opts.RemoteURL)
	if remote == "" {
		remote = "origin"
	}
	// A publish is a new hold, so any snapshot already on the return branch
	// belongs to a previous hold of the same content (a handoff of a
	// byte-identical tree, republished later) and must not be restored by a
	// recreated orb. The delete must carry the same credential prefix as the
	// branch push: when the token is the only credential, a literal push
	// silently fails and leaves the old snapshot behind. Best-effort: the
	// branch usually does not exist, but a failure here is loud.
	deleteArgs := append(append([]string{}, pushPrefix...), remote, ":refs/heads/"+ReturnBranch(m.HandoffID))
	if _, err := r.git(ctx, env, deleteArgs...); err != nil {
		slog.Warn("Could not clear the stale return branch; a recreated orb may replay an earlier hold's tree", "branch", ReturnBranch(m.HandoffID), "error", err)
	}
	args := append(append([]string{}, pushPrefix...), remote, commit+":refs/heads/"+ref.Branch)
	if _, err := r.git(ctx, env, args...); err != nil {
		return nil, fmt.Errorf("handoff: push %s: %w", ref.Branch, err)
	}

	return &Published{CloudRef: ref, Commit: commit, BundleBytes: int64(len(bundleBytes))}, nil
}

// hashBlob writes one file's bytes into the repository's object store.
func hashBlob(ctx context.Context, r *gitRepo, env []string, body []byte) (string, error) {
	out, err := runGit(ctx, r.dir, env, bytes.NewReader(body), nil, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// checkTransportPaths refuses what the tab-separated sidecars cannot carry.
// A tab or newline in a path is rare enough that refusing is better than
// shipping a sidecar the applier would misread. The bundle format itself
// still carries such paths for the Go applier.
func checkTransportPaths(m *Manifest) error {
	check := func(path string) error {
		if strings.ContainsAny(path, "\t\n\r") {
			return fmt.Errorf("handoff: cannot hand off %q over a branch: the path contains a tab or newline", path)
		}
		return nil
	}
	for _, group := range [][]Entry{m.Tracked, m.Untracked, m.Dirs} {
		for _, e := range group {
			if err := check(e.Path); err != nil {
				return err
			}
		}
	}
	for _, path := range m.Deleted {
		if err := check(path); err != nil {
			return err
		}
	}
	return nil
}

func sectionLines(m *Manifest) []byte {
	var b strings.Builder
	for _, s := range m.Sections {
		fmt.Fprintf(&b, "%s\t%d\t%s\n", s.Name, s.Size, s.SHA256)
	}
	return []byte(b.String())
}

func entryLines(entries []Entry, tracked bool) []byte {
	var b strings.Builder
	for _, e := range entries {
		oid := e.OID
		if !tracked || oid == "" {
			oid = "-"
		}
		fmt.Fprintf(&b, "%s\t%o\t%d\t%s\t%s\t%s\n", e.Kind, e.Mode, e.Size, e.SHA256, oid, e.Path)
	}
	return []byte(b.String())
}

func dirLines(dirs []Entry) []byte {
	var b strings.Builder
	for _, e := range dirs {
		fmt.Fprintf(&b, "%o\t%s\n", e.Mode, e.Path)
	}
	return []byte(b.String())
}

func lineFile(lines []string) []byte {
	if len(lines) == 0 {
		return nil
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func publishReadme(ref CloudRef, m *Manifest) string {
	var b strings.Builder
	b.WriteString("# Star handoff " + ref.HandoffID + "\n\n")
	b.WriteString("A dirty working tree from " + ref.SourceHost + " parked for a cloud machine.\n\n")
	b.WriteString("This branch is a transport. It is not the user's branch and carries no history.\n\n")
	fmt.Fprintf(&b, "- base commit: `%s`\n", ref.Base)
	fmt.Fprintf(&b, "- staged tree: `%s`\n", ref.IndexTree)
	fmt.Fprintf(&b, "- tracked entries: %d\n", len(m.Tracked))
	fmt.Fprintf(&b, "- untracked entries: %d\n", len(m.Untracked))
	fmt.Fprintf(&b, "- deleted paths: %d\n", len(m.Deleted))
	fmt.Fprintf(&b, "- gitignored paths left behind: %d\n", len(m.IgnoredSkipped))
	b.WriteString("\nApply with `sh .star/handoff/apply.sh .star/handoff/bundle.tar <repo>`\n")
	b.WriteString("on a clean checkout at the base commit. Delete the branch when done.\n")
	b.WriteString("\nThe setup step also copies this directory into the checkout's\n")
	b.WriteString("`.git/star-handoff/`, where `return.sh` snapshots the tree back for the\n")
	b.WriteString("laptop. That directory is inside `.git`, so it never shows in status.\n")
	return b.String()
}

// ApplySetupBlock is the shell that fetches and applies the branch. It runs
// as part of the setup script, which the cloud harness runs before the first
// model step, and is safe to run again on a warm orb: the marker in .git
// makes a second run a no-op.
//
// The cloud agent starts in an empty directory, not in the checkout, so the
// block makes the repository appear in the agent's start directory: it
// reuses a checkout the project setup already made, or clones into
// $start/<repoName>, and links it there when the real path differs.
//
// A recreated orb has no applied marker, so it would otherwise replay the
// outbound bundle and lose everything written after the last return
// snapshot. The block therefore checks for a snapshot first: if one exists
// at a later lease epoch, it restores that tree and refuses to replay the
// outbound one. A handoff whose snapshot is not newer is a refusal, not a
// guess.
//
// repoName is the checkout directory name. branch is the source branch to
// re-create on the cloud side; empty leaves the checkout detached at base.
func ApplySetupBlock(ref CloudRef, repoName, branch string) string {
	if repoName == "" {
		repoName = "workspace"
	}
	quote := shellQuote
	checkout := "git checkout --detach " + quote(ref.Base)
	if branch != "" {
		checkout = "git checkout -B " + quote(branch) + " " + quote(ref.Base)
	}
	return `
# --- Star handoff ` + ref.HandoffID + `: apply the session's working tree before the first step.
star_handoff_apply() {
  set -eu
  start_dir=${star_handoff_start:-$PWD}
  # The checkout name is data, not script: quote it once and only ever
  # expand the variable, so a name with a space, a quote or $(...) cannot
  # change what this function runs.
  star_handoff_repo=` + quote(repoName) + `
  repo_dir=
  for candidate in "$start_dir/$star_handoff_repo" "${STAR_WORKSPACE:-$HOME/work}/$star_handoff_repo"; do
    if [ -d "$candidate/.git" ]; then repo_dir=$candidate; break; fi
  done
  if [ -z "$repo_dir" ]; then
    if candidate=$(git -C "$start_dir" rev-parse --show-toplevel 2>/dev/null) && [ -d "$candidate/.git" ]; then
      repo_dir=$candidate
    else
      repo_dir="$start_dir/$star_handoff_repo"
    fi
  fi
  if [ ! -d "$repo_dir/.git" ]; then
    mkdir -p "$(dirname "$repo_dir")"
    git clone ` + quote(ref.RepoURL) + ` "$repo_dir"
  fi
  link="$start_dir/$star_handoff_repo"
  if [ "$repo_dir" != "$link" ] && [ ! -e "$link" ]; then
    ln -s "$repo_dir" "$link"
  fi
  cd "$repo_dir"
  git fetch --quiet origin "refs/heads/` + ref.Branch + `:refs/remotes/origin/` + ref.Branch + `"
  star_handoff_tmp=$(mktemp -d)
  git archive --format=tar refs/remotes/origin/` + ref.Branch + ` .star/handoff | tar -x -C "$star_handoff_tmp"
  # The return snapshotters live inside .git so they never pollute status.
  mkdir -p "$repo_dir/.git/star-handoff"
  cp -R "$star_handoff_tmp/.star/handoff/." "$repo_dir/.git/star-handoff/"
  applied=$(cat .git/star-handoff-applied 2>/dev/null || true)
  case "$applied" in
    ` + quote(ref.HandoffID) + `*)
      echo "Star handoff ` + ref.HandoffID + ` already applied at $repo_dir ($applied)"
      rm -rf "$star_handoff_tmp"
      return 0
      ;;
  esac
  ` + checkout + `
  # A recreated orb starts from the outbound branch, but the handoff may
  # have moved on: the machine that held the tree publishes a return
  # snapshot after every turn. Replaying the outbound bundle over that
  # snapshot is how a recreated orb silently drops the work written after
  # the last handoff, so compare the two before touching the worktree.
  snapshot=
  snapshot_dir=
  if git fetch --quiet origin "refs/heads/star/return/` + ref.HandoffID + `:refs/remotes/origin/star/return/` + ref.HandoffID + `" 2>/dev/null; then
    snapshot=$(git rev-parse --verify "refs/remotes/origin/star/return/` + ref.HandoffID + `^{commit}" 2>/dev/null || true)
  fi
  if [ -n "$snapshot" ]; then
    snapshot_dir="$star_handoff_tmp/snapshot"
    mkdir -p "$snapshot_dir"
    git archive --format=tar "$snapshot" .star/handoff | tar -x -C "$snapshot_dir"
  fi
  if [ -n "$snapshot_dir" ] && [ -f "$snapshot_dir/.star/handoff/worktree_tree" ]; then
    out_tree=$(cat "$star_handoff_tmp/.star/handoff/worktree_tree" 2>/dev/null || true)
    out_index=$(cat "$star_handoff_tmp/.star/handoff/index_tree" 2>/dev/null || true)
    snap_tree=$(cat "$snapshot_dir/.star/handoff/worktree_tree" 2>/dev/null || true)
    snap_index=$(cat "$snapshot_dir/.star/handoff/index_tree" 2>/dev/null || true)
    if [ "$snap_tree" != "$out_tree" ] || [ "$snap_index" != "$out_index" ]; then
      out_epoch=$(sed -n 3p "$star_handoff_tmp/.star/handoff/lease" 2>/dev/null || echo 0)
      snap_epoch=$(sed -n 3p "$snapshot_dir/.star/handoff/lease" 2>/dev/null || echo 0)
      if [ "${snap_epoch:-0}" -gt "${out_epoch:-0}" ]; then
        echo "Star handoff ` + ref.HandoffID + `: the outbound tree is stale (this bundle is epoch ${out_epoch:-0}, the handoff reached epoch ${snap_epoch:-0} with snapshot $snapshot), refusing to replay it. Restoring the newer snapshot instead."
        sh "$star_handoff_tmp/.star/handoff/restore.sh" "$snapshot_dir/.star/handoff" "$repo_dir"
        printf '%s\n' "` + ref.HandoffID + `@$snapshot" > .git/star-handoff-applied
        rm -rf "$star_handoff_tmp"
        return 0
      fi
      		      echo "Star handoff ` + ref.HandoffID + `: snapshot $snapshot disagrees with the outbound tree but is not newer (epoch ${snap_epoch:-0} <= ${out_epoch:-0}); it belongs to an earlier hold of the same content, so the outbound bundle is applied" >&2
    fi
  fi
  sh "$star_handoff_tmp/.star/handoff/apply.sh" "$star_handoff_tmp/.star/handoff/bundle.tar" "$repo_dir"
  # This checkout was created for this wake-up: until something is written
  # here, its tree is only the outbound bundle. The snapshotter refuses to
  # publish that tree, so a reaped orb that came back under the same session
  # id cannot look like a machine that did the session's work.
  printf '1\n' > "$repo_dir/.git/star-handoff/fresh-wake"
  rm -rf "$star_handoff_tmp"
  echo "Star handoff ` + ref.HandoffID + ` applied at $repo_dir"
}
star_handoff_apply
`
}

// SnapshotBlock is the shell that refreshes the return snapshot. It runs
// from the resume hook, which every wake-up runs before the model step, so
// the tree the previous turn left is captured without asking the model to
// run anything. It is best-effort: a snapshot failure must not fail the
// turn, because the tree itself is still correct and the user can retry.
func SnapshotBlock(ref CloudRef, repoName string) string {
	if repoName == "" {
		repoName = "workspace"
	}
	quote := shellQuote
	return `
# --- Star handoff ` + ref.HandoffID + `: snapshot this tree before the next step.
star_handoff_snapshot() {
  set -eu
  start_dir=${star_handoff_start:-$PWD}
  # Quote the checkout name once; every use expands the variable.
  star_handoff_repo=` + quote(repoName) + `
  repo_dir=
  for candidate in "$start_dir/$star_handoff_repo" "${STAR_WORKSPACE:-$HOME/work}/$star_handoff_repo" "$start_dir"; do
    if [ -d "$candidate/.git" ]; then repo_dir=$candidate; break; fi
  done
  if [ -z "$repo_dir" ] || [ ! -f "$repo_dir/.git/star-handoff/return.sh" ]; then
    return 0
  fi
  # return.sh writes its real reasons (a fresh workspace, a moved HEAD, an
  # unwritable credential) to stderr. Keeping that stderr and reporting a
  # bounded tail of it is the difference between an actionable log line and
  # "the working tree is unchanged" for every possible cause.
  if star_handoff_snapshot_log=$(sh "$repo_dir/.git/star-handoff/return.sh" "$repo_dir" 2>&1 >/dev/null); then
    if [ -f "$repo_dir/.git/star-handoff/return-commit" ]; then
      echo "Star handoff ` + ref.HandoffID + ` return snapshot $(cat "$repo_dir/.git/star-handoff/return-commit")"
    fi
  else
    star_handoff_snapshot_reason=$(printf '%s\n' "${star_handoff_snapshot_log:-}" | tail -n 4 | cut -c1-400)
    echo "Star handoff: return snapshot failed: ${star_handoff_snapshot_reason:-no reason reported}" >&2
  fi
  return 0
}
star_handoff_snapshot || true
`
}

// HandoffBrief is the sentence the cloud agent reads before the user's
// request. It replaces the old "your local changes were dropped" warning
// with the truth: the tree is already there.
func HandoffBrief(ref CloudRef, repoName string) string {
	if repoName == "" {
		repoName = "the workspace"
	}
	host := ref.SourceHost
	if host == "" {
		host = "the laptop"
	}
	return "- This turn continues a session that started on " + host + ". Its uncommitted working tree (staged, unstaged and untracked files) was applied in `" + repoName + "/` in your working directory before your first step, handoff " + ref.HandoffID + ". Run `git status` there before changing anything: those changes are the session's, not mistakes to revert.\n"
}

// shellQuote wraps a value in single quotes for POSIX shells.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
