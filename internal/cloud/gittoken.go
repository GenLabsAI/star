package cloud

// GitHub token handoff for cloud runs.
//
// A cloud agent should reach the same repositories this machine can, so
// Star looks for the token local git already uses instead of asking for a
// new one. Every source is passive and they are tried in order:
//
//  1. DECA_GIT_TOKEN, GH_TOKEN, GITHUB_TOKEN, GITHUB_PAT
//  2. gh auth token (the GitHub CLI's own keychain entry)
//  3. git credential fill for github.com, i.e. whatever helper git is
//     configured with: Git Credential Manager on Windows, osxkeychain,
//     libsecret, or a plain store file
//  4. the macOS keychain entry for github.com
//
// The token never touches disk and is never logged. It travels in the
// session config frame to the workflow run, which is how a cloud agent
// gets the same access this machine has.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	// gitHost is the host cloud runs push and pull from.
	gitHost = "github.com"
	// gitTokenTimeout bounds each discovery step, so a credential helper
	// that opens a window (or hangs) cannot stall a cloud turn.
	gitTokenTimeout = 5 * time.Second
)

// GitToken is a discovered GitHub credential and where it came from. The
// source is safe to log; the token is not.
type GitToken struct {
	Token  string
	Source string
}

// Available reports whether a token was found.
func (t GitToken) Available() bool { return strings.TrimSpace(t.Token) != "" }

// gitTokenEnvVars are checked in order. DECA_GIT_TOKEN stays first so an
// explicit value for cloud runs wins over an ambient development token.
var gitTokenEnvVars = []string{"DECA_GIT_TOKEN", "GH_TOKEN", "GITHUB_TOKEN", "GITHUB_PAT"}

var (
	gitTokenMu    sync.Mutex
	gitTokenFound GitToken
)

// FindGitHubToken returns the GitHub token a cloud run should use, or an
// empty GitToken when this machine has none. A found token is cached for
// the process: discovery shells out, and a cloud run asks once per turn.
func FindGitHubToken(ctx context.Context) GitToken {
	gitTokenMu.Lock()
	defer gitTokenMu.Unlock()
	if gitTokenFound.Available() {
		return gitTokenFound
	}

	for _, name := range gitTokenEnvVars {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			if token, ok := cleanGitToken(value); ok {
				gitTokenFound = GitToken{Token: token, Source: "the environment (" + name + ")"}
				return gitTokenFound
			}
		}
	}
	if token, ok := gitTokenFromCommand(ctx, "gh", "auth", "token", "--hostname", gitHost); ok {
		gitTokenFound = GitToken{Token: token, Source: "the gh CLI"}
		return gitTokenFound
	}
	if token, ok := gitCredentialFill(ctx); ok {
		gitTokenFound = GitToken{Token: token, Source: "the git credential helper"}
		return gitTokenFound
	}
	if runtime.GOOS == "darwin" {
		if token, ok := gitTokenFromCommand(ctx, "security", "find-internet-password", "-s", gitHost, "-w"); ok {
			gitTokenFound = GitToken{Token: token, Source: "the macOS keychain"}
			return gitTokenFound
		}
	}
	return GitToken{}
}

// resetGitTokenCache drops the process cache. Discovery is read-only, so
// tests may call this freely.
func resetGitTokenCache() {
	gitTokenMu.Lock()
	defer gitTokenMu.Unlock()
	gitTokenFound = GitToken{}
}

// gitTokenFromCommand runs one helper and takes its first line when it
// looks like a token. A missing binary or a failed call is not an error:
// discovery simply moves on to the next source.
func gitTokenFromCommand(ctx context.Context, name string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, gitTokenTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", false
	}
	return cleanGitToken(string(out))
}

// gitCredentialFill asks the configured credential helper for the token
// git itself would use for github.com. GIT_TERMINAL_PROMPT and
// GCM_INTERACTIVE are off so a helper can never stop to ask for a
// password in the middle of a cloud turn.
func gitCredentialFill(ctx context.Context) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, gitTokenTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "credential", "fill")
	cmd.Stdin = strings.NewReader("protocol=https\nhost=" + gitHost + "\n\n")
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", false
	}
	return parseCredentialFill(out.String())
}

// parseCredentialFill reads the password field of a `git credential fill`
// answer. The username is not needed: the token is the whole credential.
func parseCredentialFill(out string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		key, value, found := strings.Cut(line, "=")
		if !found || !strings.EqualFold(strings.TrimSpace(key), "password") {
			continue
		}
		if token, ok := cleanGitToken(value); ok {
			return token, true
		}
	}
	return "", false
}

// cleanGitToken accepts the shape of a token and nothing else, so a
// helper's diagnostic text or a blank line never travels to the runner as
// a credential.
func cleanGitToken(raw string) (string, bool) {
	line, _, _ := strings.Cut(strings.TrimSpace(raw), "\n")
	line = strings.TrimSpace(line)
	if line == "" || strings.ContainsAny(line, " \t") {
		return "", false
	}
	// A token is an opaque string: a URL or a sentence about a missing
	// credential is not one.
	if strings.Contains(line, "://") {
		return "", false
	}
	return line, true
}
