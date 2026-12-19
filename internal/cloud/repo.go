package cloud

// Repository targeting for cloud runs.
//
// A cloud turn needs to know which repository it is working on. Star
// answers that locally: the workspace's `origin` is the default target,
// unless the user's task names another GitHub repository, in which case
// that repository wins. The cloud machine then gets a short brief with
// the URL, branch and commit, so an agent that starts in an empty
// directory knows what to clone instead of asking the user.

import (
	"context"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/handoff"
)

// repoGitTimeout bounds each git call made while describing a
// repository, so a slow filesystem cannot stall a cloud turn.
const repoGitTimeout = 3 * time.Second

// Repo describes the GitHub repository a cloud turn works on. It is
// metadata only: no credentials are ever placed in the URL.
type Repo struct {
	URL    string `json:"url,omitempty"`
	Host   string `json:"host,omitempty"`
	Owner  string `json:"owner,omitempty"`
	Name   string `json:"name,omitempty"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
	// Dirty reports that the local working tree has uncommitted
	// changes. Those changes are not sent to the cloud, so the brief
	// tells the agent to work from the committed state.
	Dirty bool `json:"dirty,omitempty"`
	// Mentioned reports that the task named this repository rather
	// than inheriting it from the workspace.
	Mentioned bool `json:"mentioned,omitempty"`
}

// Known reports whether a repository was identified.
func (r Repo) Known() bool { return r.URL != "" }

// ProjectKey returns host/owner/name, lowercased, or empty when the
// repository is unknown. It is the key memory and account threads use.
func (r Repo) ProjectKey() string { return cloudProjectKey(r) }

// FullName returns "owner/name" for a parsed repository.
func (r Repo) FullName() string {
	if r.Owner == "" || r.Name == "" {
		return ""
	}
	return r.Owner + "/" + r.Name
}

// DetectRepo describes the repository at dir, if it has one.
func DetectRepo(ctx context.Context, dir string) (Repo, bool) {
	if dir == "" {
		return Repo{}, false
	}
	remote := gitOutput(ctx, dir, "remote", "get-url", "origin")
	repo, ok := parseRemote(remote)
	if !ok {
		return Repo{}, false
	}
	repo.Branch = strings.TrimSpace(gitOutput(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD"))
	if repo.Branch == "HEAD" {
		// A detached checkout has no branch to send.
		repo.Branch = ""
	}
	repo.Commit = strings.TrimSpace(gitOutput(ctx, dir, "rev-parse", "--short", "HEAD"))
	repo.Dirty = strings.TrimSpace(gitOutput(ctx, dir, "status", "--porcelain")) != ""
	return repo, true
}

// ResolveRepo picks the repository a task works on. A GitHub repository
// named in the task wins over the workspace's own; otherwise the
// workspace repository is used. The zero Repo means no repository.
func ResolveRepo(ctx context.Context, dir, task string) Repo {
	local, localOK := DetectRepo(ctx, dir)
	if mentioned, ok := MentionedRepo(task); ok {
		if localOK && mentioned.FullName() == local.FullName() {
			return local
		}
		mentioned.Mentioned = true
		return mentioned
	}
	if localOK {
		return local
	}
	return Repo{}
}

// MentionedRepo finds a GitHub repository named in a task. URLs are
// unambiguous; a bare "owner/name" counts only with an explicit cue
// ("repo", "repository", "clone", "github") so a path like
// "internal/cloud" is never mistaken for a repository.
func MentionedRepo(task string) (Repo, bool) {
	for _, m := range repoURLRe.FindAllStringSubmatch(task, -1) {
		host := strings.ToLower(m[1])
		if host != "github.com" && host != "www.github.com" {
			continue
		}
		repo := Repo{
			URL:   "https://github.com/" + m[2] + "/" + m[3],
			Host:  "github.com",
			Owner: m[2],
			Name:  m[3],
		}
		return repo, true
	}
	for _, m := range bareRepoRe.FindAllStringSubmatch(task, -1) {
		owner, name := m[1], strings.TrimSuffix(m[2], ".git")
		if owner == "" || name == "" || strings.EqualFold(owner, "github") {
			continue
		}
		return Repo{
			URL:   "https://github.com/" + owner + "/" + name,
			Host:  "github.com",
			Owner: owner,
			Name:  name,
		}, true
	}
	return Repo{}, false
}

// RepoBrief is the instruction block prepended to a cloud prompt. It is
// deliberately short: enough for the agent to find the code, not a
// replacement for the user's request.
func RepoBrief(r Repo) string {
	if !r.Known() {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("Cloud workspace brief from Star:\n")
	if r.Mentioned {
		sb.WriteString("- The task refers to the GitHub repository " + r.URL + ".\n")
		sb.WriteString("- That is not your start directory; clone it with `git clone " + r.URL + "` and work there.\n")
	} else {
		sb.WriteString("- The user is working in the GitHub repository " + r.URL)
		if r.Branch != "" {
			sb.WriteString(" on branch `" + r.Branch + "`")
		}
		if r.Commit != "" {
			sb.WriteString(" at commit " + r.Commit)
		}
		sb.WriteString(".\n")
		sb.WriteString("- If the repository is not present in your working directory, clone it with `git clone " + r.URL + "` and check out ")
		if r.Branch != "" {
			sb.WriteString("branch `" + r.Branch + "`")
		} else {
			sb.WriteString("the default branch")
		}
		sb.WriteString(" before changing anything.\n")
	}
	sb.WriteString("- GitHub credentials are already configured on this machine. Never ask the user for a token and never print one.\n")
	if r.Dirty {
		sb.WriteString("- The user has uncommitted local changes that were not transferred here. Work from the committed state and do not assume those edits exist.\n")
	}
	sb.WriteString("- When the work is done, report the files you changed. Push or open a pull request when the user asks for it.\n")
	return sb.String()
}

// WirePrompt is what actually travels to the runner: the transcript seed
// when the thread moved from the laptop, the brief, and the user's
// request. The local transcript keeps the request alone.
//
// When a handoff was published, the brief says the tree travelled instead
// of repeating the old "your changes were not transferred" warning, and it
// tells the agent to look at `git status` before touching anything.
func WirePrompt(prompt string, opts RunOptions) string {
	var parts []string
	if opts.Transcript != "" {
		// The transcript moved from the laptop rides ahead of the brief,
		// so the cloud agent reads the whole thread before the new request.
		parts = append(parts, opts.Transcript)
	}
	repo := opts.Repo
	if opts.Handoff != nil {
		// The tree is on the cloud machine now, so the brief must not
		// claim it was dropped.
		repo.Dirty = false
	}
	brief := RepoBrief(repo)
	if opts.Handoff != nil {
		line := handoff.HandoffBrief(*opts.Handoff, RepoDirName(opts.Repo))
		if brief == "" {
			brief = "Cloud workspace brief from Star:\n" + line + "- When the work is done, report the files you changed. Do not push or open a pull request unless the user asks.\n"
		} else {
			brief = strings.Replace(brief, "Cloud workspace brief from Star:\n", "Cloud workspace brief from Star:\n"+line, 1)
		}
	}
	if brief != "" {
		parts = append(parts, brief)
	}
	parts = append(parts, previewNote)
	if memoryIndex := strings.TrimSpace(opts.Memory); memoryIndex != "" {
		parts = append(parts, "<project_memory>\nMemory notes from the user's account for this project (names and first lines only; call the memory tool to read one in full):\n"+memoryIndex+"\n</project_memory>")
	}
	return strings.Join(parts, "\n\n") + "\nUser request:\n" + prompt
}

// previewNote tells the cloud agent that what it serves on this machine is
// viewable, so an agent asked to build something to look at starts a server
// without being told about hosts, tunnels or links. The runner publishes
// every port it listens on, and Star puts the link in the thread.
const previewNote = "This turn runs on a remote cloud machine, not on the " +
	"user's computer. When the user asks to see something (a page, a site, a " +
	"built project, a demo), build it and start a server on a loopback port " +
	"in the background, for example `python3 -m http.server 4173 --directory " +
	"<dir>` or the project's own dev command bound to 127.0.0.1. Star " +
	"publishes every port this machine listens on as a link and puts it in " +
	"the thread by itself. Leave the server running when you finish, never " +
	"send the user a localhost address, and never mention tunnels, hosts or " +
	"ports unless the user asks."

// UserPromptFromWire recovers the user's own request from a cloud wire
// prompt. The detached recorder on the server stores the whole wire
// prompt as the user message, so a transcript read back from the account
// has to drop the brief, preview note, memory index, and earlier
// transcript that Star added. A plain user message is returned as is.
func UserPromptFromWire(text string) string {
	previewAt := strings.LastIndex(text, previewNote)
	if previewAt < 0 {
		return text
	}
	rest := text[previewAt+len(previewNote):]
	const marker = "\nUser request:\n"
	if at := strings.Index(rest, marker); at >= 0 {
		return rest[at+len(marker):]
	}
	return text
}

func gitOutput(ctx context.Context, dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, repoGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// parseRemote normalizes the remote forms git accepts into an https URL
// plus owner/name. Credentials embedded in an https remote are dropped.
func parseRemote(raw string) (Repo, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Repo{}, false
	}
	// scp-like syntax: git@github.com:owner/repo.git
	if m := scpRemoteRe.FindStringSubmatch(raw); m != nil {
		return buildRepo(m[1], m[2], m[3])
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return Repo{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return Repo{}, false
	}
	return buildRepo(u.Hostname(), parts[0], parts[1])
}

func buildRepo(host, owner, name string) (Repo, bool) {
	host = strings.ToLower(host)
	if host == "" || owner == "" || name == "" {
		return Repo{}, false
	}
	name = strings.TrimSuffix(name, ".git")
	if name == "" {
		return Repo{}, false
	}
	return Repo{
		URL:   "https://" + host + "/" + owner + "/" + name,
		Host:  host,
		Owner: owner,
		Name:  name,
	}, true
}

// RepoDirName is a safe directory name for a repository checkout.
func RepoDirName(r Repo) string {
	if !r.Known() {
		return ""
	}
	name := filepath.Base(r.Name)
	if name == "." || name == string(filepath.Separator) {
		return "workspace"
	}
	return name
}

var (
	// repoURLRe matches GitHub URLs and scp-style remotes in a task.
	repoURLRe = regexp.MustCompile(`(?i)(?:https?://|git@|ssh://git@)(?:www\.)?([a-z0-9][a-z0-9.-]*\.[a-z]{2,})[/:]([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?(?:[\s,.;:!?)\]}"']|$)`)
	// scpRemoteRe matches a git remote in scp syntax.
	scpRemoteRe = regexp.MustCompile(`^(?:[A-Za-z0-9_.-]+@)?([A-Za-z0-9.-]+\.[A-Za-z]{2,}):([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?$`)
	// bareRepoRe matches "owner/name" only when a repository cue
	// precedes it.
	bareRepoRe = regexp.MustCompile(`(?i)\b(?:repo|repository|github|clone)\s+([A-Za-z0-9][A-Za-z0-9-]{0,38})/([A-Za-z0-9_.-]{1,100})\b`)
)

// RepoSummary is a one-line description used in logs and tests.
func (r Repo) Summary() string {
	if !r.Known() {
		return ""
	}
	parts := []string{r.URL}
	if r.Branch != "" {
		parts = append(parts, "branch="+r.Branch)
	}
	if r.Commit != "" {
		parts = append(parts, "commit="+r.Commit)
	}
	if r.Dirty {
		parts = append(parts, "dirty")
	}
	return strings.Join(parts, " ")
}

func (r Repo) String() string { return r.Summary() }
