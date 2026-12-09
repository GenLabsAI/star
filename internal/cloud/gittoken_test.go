package cloud

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// stubCommand writes an executable stand-in for a CLI into a temp dir and
// puts only that dir on PATH, so discovery sees the stub and nothing else.
func stubCommand(t *testing.T, name, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stubs need a POSIX shell")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755))
	t.Setenv("PATH", dir)
	resetGitTokenCache()
	t.Cleanup(resetGitTokenCache)
}

// clearGitTokenEnv makes sure an ambient token on the test machine cannot
// decide what a test sees.
func clearGitTokenEnv(t *testing.T) {
	t.Helper()
	for _, name := range append(gitTokenEnvVars, "GIT_ASKPASS") {
		t.Setenv(name, "")
	}
	resetGitTokenCache()
	t.Cleanup(resetGitTokenCache)
}

func TestCleanGitToken(t *testing.T) {
	t.Parallel()

	token, ok := cleanGitToken("  ghp_example123\n")
	require.True(t, ok)
	require.Equal(t, "ghp_example123", token)

	for _, bad := range []string{"", "   ", "no credential found", "https://github.com/x"} {
		_, ok := cleanGitToken(bad)
		require.False(t, ok, "%q must not be treated as a token", bad)
	}
}

func TestParseCredentialFill(t *testing.T) {
	t.Parallel()

	out := "protocol=https\nhost=github.com\nusername=octocat\npassword=ghp_fromhelper\n\n"
	token, ok := parseCredentialFill(out)
	require.True(t, ok)
	require.Equal(t, "ghp_fromhelper", token)

	_, ok = parseCredentialFill("protocol=https\nhost=github.com\n")
	require.False(t, ok)
}

// TestFindGitHubTokenPrefersExplicitEnv keeps an explicit cloud token ahead
// of an ambient dev token the machine may already export.
func TestFindGitHubTokenPrefersExplicitEnv(t *testing.T) {
	clearGitTokenEnv(t)
	stubCommand(t, "git", "exit 1\n")
	t.Setenv("GITHUB_TOKEN", "ghp_ambient")
	t.Setenv("DECA_GIT_TOKEN", "ghp_explicit")

	token := FindGitHubToken(t.Context())
	require.Equal(t, "ghp_explicit", token.Token)
	require.Contains(t, token.Source, "DECA_GIT_TOKEN")
}

// TestFindGitHubTokenUsesGitCredentialHelper proves the credential manager
// path: the token git would use is the token the cloud runner gets.
func TestFindGitHubTokenUsesGitCredentialHelper(t *testing.T) {
	clearGitTokenEnv(t)
	stubCommand(t, "git", "cat >/dev/null\nprintf 'protocol=https\\nhost=github.com\\nusername=x\\npassword=ghp_fromhelper\\n'\n")

	token := FindGitHubToken(t.Context())
	require.Equal(t, "ghp_fromhelper", token.Token)
	require.Contains(t, token.Source, "git credential")
}

// TestFindGitHubTokenUsesGHCLI covers the GitHub CLI's keychain entry,
// which is what most signed-in developers have.
func TestFindGitHubTokenUsesGHCLI(t *testing.T) {
	clearGitTokenEnv(t)
	stubCommand(t, "gh", "printf 'ghp_fromgh\\n'\n")

	token := FindGitHubToken(t.Context())
	require.Equal(t, "ghp_fromgh", token.Token)
	require.Contains(t, token.Source, "gh CLI")
}

// TestFindGitHubTokenWithoutAnySource is the honest empty case: no source
// answers, and a cloud turn still starts without a token.
func TestFindGitHubTokenWithoutAnySource(t *testing.T) {
	clearGitTokenEnv(t)
	stubCommand(t, "git", "exit 1\n")

	require.False(t, FindGitHubToken(t.Context()).Available())
}

// TestRunOptionsFromEnvCarriesDiscoveredToken proves the discovery reaches
// the options that travel to the runner.
func TestRunOptionsFromEnvCarriesDiscoveredToken(t *testing.T) {
	clearGitTokenEnv(t)
	stubCommand(t, "git", "cat >/dev/null\nprintf 'password=ghp_forrun\\n'\n")
	t.Setenv("DECA_API_KEY", "user-key")

	opts, err := RunOptionsFromEnv("model", "provider")
	require.NoError(t, err)
	require.Equal(t, "ghp_forrun", opts.GitToken)
}
