package memory

import (
	"context"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

func TestDetectSecret(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		body  string
		want  SecretKind
		found bool
	}{
		{"provider key", "The staging API token is sk-live-9f2c41ab7.", SecretProviderKey, true},
		{"github token", "Use ghp_4rT8mK2pL9wX7cV5nB3qZ1sD6hJ0fG8a as the token.", SecretProviderKey, true},
		{"aws key", "The access key is AKIAIOSFODNN7EXAMPLE.", SecretProviderKey, true},
		{"assignment", "Set DEPLOY_KEY=ak9d83kfj20fmx73hf in staging.", SecretAssignment, true},
		{"assignment from variable", "Set DEPLOY_KEY=$DEPLOY_KEY in staging.", "", false},
		{"placeholder", "Set API_TOKEN=<your token> before running.", "", false},
		{"private key", "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----", SecretPrivateKey, true},
		{"connection string", "Use postgres://app:8f3kQz1pLm@db:5432/app.", SecretConnString, true},
		{"connection string variable", "Use postgres://app:$DB_PASSWORD@db:5432/app.", "", false},
		{"base64 assignment", "Set API_TOKEN=QWxhZGRpbjpvcGVuIHNlc2FtZQ==9f2c in staging.", SecretAssignment, true},
		{"bearer", "Send Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9 to the API.", SecretBearerToken, true},
		{"high entropy", "The staging API token is q8Zr4tNv0LmXpS2bYc7Hd1Ke9Wf3Ug6Ta5Rj8Bn.", SecretEntropy, true},
		{"commit hash is not a secret", "The commit hash is 3f2a9c8b1e4d7f6a5c3b2e1d0f9a8b7c6d5e4f3a.", "", false},
		{"pointer survives", "The staging deploy key lives in 1Password; never commit it.", "", false},
		{"variable name survives", "Deploys read DEPLOY_KEY from the environment.", "", false},
		{"truncated shape survives", "Tokens look like `sk-live-…`; never paste one into a note.", "", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, found := DetectSecret(c.body)
			require.Equal(t, c.found, found, "found for %q", c.body)
			require.Equal(t, c.want, got, "kind for %q", c.body)
		})
	}
}

func TestIsNarration(t *testing.T) {
	t.Parallel()

	narrating := []string{
		"Updated the Makefile test target while investigating slow CI.",
		"I ran the migration and the tests passed.",
		"Then I fixed the failing test in auth.go.",
		"The tests passed after the fix.",
		"Ran gofmt and formatted report.go.",
		"Added a retries field to the metrics struct.",
		"## Fixed the typo in the README",
	}
	for _, body := range narrating {
		got, why := IsNarration(body)
		require.True(t, got, "should be narration: %q", body)
		require.NotEmpty(t, why)
	}

	facts := []string{
		"Go tests must run with `-count=1`; cached results hide failures.",
		"Running `go test ./...` with `-p 1` avoids the OOM kill.",
		"The staging deploy key lives in 1Password; never commit it.",
		"Staging deploys need `DEPLOY_KEY` in the environment.",
		"Added `-count=1` to CI because cached results hide failures.",
		"The release box has no C toolchain, so the SQLite driver must stay pure Go.",
		"Run `make db-seed` before the first migration or it fails.",
		"The compose Postgres publishes 5433, not 5432.",
	}
	for _, body := range facts {
		got, why := IsNarration(body)
		require.False(t, got, "should be a fact, not narration: %q (%s)", body, why)
	}
}

func TestSaveRefusesSecretsAndKeepsPointers(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "staging-token", "The staging token is sk-live-9f2c41ab7.")
	require.ErrorIs(t, err, ErrSecret)
	require.False(t, stores.Has(ScopeRepo, "staging-token"), "a refused note must not reach the store")

	_, err = stores.Save(ScopeRepo, "staging-key-location", "The staging deploy key lives in 1Password; never commit it.")
	require.NoError(t, err, "a pointer to a credential is exactly what memory should keep")
}

func TestToolRefusalNamesTheShapeAndNotTheValue(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	secret := "ghp_4rT8mK2pL9wX7cV5nB3qZ1sD6hJ0fG8a"
	resp := runTool(t, stores, ToolParams{Action: "save", Name: "token", Body: "The token is " + secret + "."})
	require.True(t, resp.IsError, "the refusal must be visible to the caller")
	require.Contains(t, resp.Content, "provider API key")
	require.Contains(t, resp.Content, "nothing was stored")
	require.NotContains(t, resp.Content, secret, "the refusal must never echo the secret")
}

func TestConsiderRefusesSecretsAndNarration(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	msgs := fakeMessages{msgs: []message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "set up staging"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{
			message.ToolCall{Name: "bash", Input: `{}`},
			message.ToolCall{Name: "view", Input: `{}`},
			message.ToolCall{Name: "edit", Input: `{}`},
		}},
	}}

	e := NewExtractor(stores, msgs, nil)
	e.call = func(context.Context, string) (string, error) {
		return `{"notes":[
			{"name":"staging-token","body":"The staging token is sk-live-9f2c41ab7."},
			{"name":"fixed-deploy","body":"Fixed the deploy script and the tests passed."},
			{"name":"db-port","body":"Local Postgres listens on 5433 because 5432 is taken."}
		]}`, nil
	}

	result, err := e.Consider(context.Background(), Trigger{SessionID: "s1", MessageID: "m1"})
	require.NoError(t, err)
	require.Equal(t, []string{"db-port"}, result.Saved)
	require.Contains(t, result.Refused, "staging-token")
	require.Contains(t, result.Filtered, "fixed-deploy")
	require.NotContains(t, result.Refused, "fixed-deploy", "narration is dropped, not a security refusal")
	require.Len(t, result.Dropped, 2)
}
