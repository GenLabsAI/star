package cloud

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeneratedSetupScriptClonesAndInstalls(t *testing.T) {
	t.Parallel()
	repo := Repo{URL: "https://github.com/acme/widget", Host: "github.com", Owner: "acme", Name: "widget", Branch: "main"}
	script := GeneratedSetupScript(repo, []StackPlan{
		{Name: "Go", Install: []string{"go mod download"}},
		{Name: "Node", Install: []string{"bun install"}},
	})

	require.True(t, strings.HasPrefix(script, "#!/bin/sh\n"))
	require.Contains(t, script, `repo_url='https://github.com/acme/widget'`)
	require.Contains(t, script, `git clone "$repo_url" "$repo_dir"`)
	require.Contains(t, script, `star_repo_name='widget'`)
	require.Contains(t, script, `repo_dir="${STAR_WORKSPACE:-$HOME/work}/$star_repo_name"`)
	require.Contains(t, script, `git checkout 'main'`)
	require.Contains(t, script, "if command -v go >/dev/null 2>&1; then go mod download; fi")
	require.Contains(t, script, "if command -v bun >/dev/null 2>&1; then bun install; fi")
	require.Contains(t, script, "Star: environment ready")
	require.NotContains(t, script, "ghp_")
}

func TestGeneratedSetupScriptWithoutRepo(t *testing.T) {
	t.Parallel()
	require.Empty(t, GeneratedSetupScript(Repo{}, nil))

	script := GeneratedSetupScript(Repo{}, []StackPlan{{Name: "Go", Install: []string{"go mod download"}}})
	require.Contains(t, script, "go mod download")
	require.NotContains(t, script, "git clone")
}

func TestSetupHashIsStable(t *testing.T) {
	t.Parallel()
	a := GeneratedSetupScript(Repo{URL: "https://github.com/acme/widget", Name: "widget"}, nil)
	b := GeneratedSetupScript(Repo{URL: "https://github.com/acme/widget", Name: "widget"}, nil)
	require.Equal(t, SetupHash(a), SetupHash(b))
	require.NotEqual(t, SetupHash(a), SetupHash(a+"# changed"))
	require.Empty(t, SetupHash(""))
}

func TestShellQuoteEscapesSingleQuotes(t *testing.T) {
	t.Parallel()
	require.Equal(t, `'a'\''b'`, shellQuote("a'b"))
}
