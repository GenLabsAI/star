package cloud

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseRemote(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		raw   string
		url   string
		owner string
		repo  string
		ok    bool
	}{
		{"scp", "git@github.com:acme/widget.git", "https://github.com/acme/widget", "acme", "widget", true},
		{"https", "https://github.com/acme/widget.git", "https://github.com/acme/widget", "acme", "widget", true},
		{"https without git", "https://github.com/acme/widget", "https://github.com/acme/widget", "acme", "widget", true},
		{"credentials dropped", "https://user:secret@github.com/acme/widget.git", "https://github.com/acme/widget", "acme", "widget", true},
		{"ssh url", "ssh://git@github.com/acme/widget.git", "https://github.com/acme/widget", "acme", "widget", true},
		{"empty", "", "", "", "", false},
		{"not a repo", "https://github.com/acme", "", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo, ok := parseRemote(tc.raw)
			require.Equal(t, tc.ok, ok)
			if !tc.ok {
				return
			}
			require.Equal(t, tc.url, repo.URL)
			require.Equal(t, tc.owner, repo.Owner)
			require.Equal(t, tc.repo, repo.Name)
			require.NotContains(t, repo.URL, "secret")
		})
	}
}

func TestMentionedRepo(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		task string
		full string
		ok   bool
	}{
		{"https url", "fix the flaky test in https://github.com/acme/widget", "acme/widget", true},
		{"scp url", "look at git@github.com:acme/widget.git please", "acme/widget", true},
		{"cue then bare", "clone acme/widget and fix it", "acme/widget", true},
		{"repository cue", "work on repository acme/widget", "acme/widget", true},
		{"path is not a repo", "refactor internal/cloud today", "", false},
		{"conjunction is not a repo", "fix the parser and/or the writer", "", false},
		{"no mention", "make the tests pass", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo, ok := MentionedRepo(tc.task)
			require.Equal(t, tc.ok, ok, "task %q", tc.task)
			if tc.ok {
				require.Equal(t, tc.full, repo.FullName())
			}
		})
	}
}

func TestRepoBriefTellsTheAgentWhereToWork(t *testing.T) {
	t.Parallel()
	repo := Repo{URL: "https://github.com/acme/widget", Branch: "main", Commit: "abc1234", Dirty: true}
	brief := RepoBrief(repo)
	require.Contains(t, brief, "https://github.com/acme/widget")
	require.Contains(t, brief, "branch `main`")
	require.Contains(t, brief, "abc1234")
	require.Contains(t, brief, "git clone")
	require.Contains(t, brief, "uncommitted local changes")
	require.Contains(t, brief, "Never ask the user for a token")

	require.Empty(t, RepoBrief(Repo{}))
}

func TestMentionedRepoPreparesTheOtherRepository(t *testing.T) {
	t.Parallel()
	brief := RepoBrief(Repo{
		URL:       "https://github.com/acme/other",
		Owner:     "acme",
		Name:      "other",
		Mentioned: true,
	})
	require.Contains(t, brief, "task refers to the GitHub repository https://github.com/acme/other")
	require.Contains(t, brief, "clone it")
}

func TestWirePromptKeepsTheUserRequest(t *testing.T) {
	t.Parallel()
	opts := RunOptions{Repo: Repo{URL: "https://github.com/acme/widget", Branch: "main"}}
	wire := WirePrompt("fix the bug", opts)
	require.Contains(t, wire, "Cloud workspace brief")
	require.True(t, strings.HasSuffix(wire, "User request:\nfix the bug"))
	bare := WirePrompt("fix the bug", RunOptions{})
	require.Contains(t, bare, "remote cloud machine")
	require.True(t, strings.HasSuffix(bare, "User request:\nfix the bug"))
}

func TestDetectRepoReadsOrigin(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	run("init")
	run("remote", "add", "origin", "git@github.com:acme/widget.git")

	repo, ok := DetectRepo(t.Context(), dir)
	require.True(t, ok)
	require.Equal(t, "https://github.com/acme/widget", repo.URL)
	require.Equal(t, "acme/widget", repo.FullName())
	require.Equal(t, "widget", RepoDirName(repo))
}
