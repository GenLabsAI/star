package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestACPInitFrameCarriesClaudeHarnessFields(t *testing.T) {
	opts := RunOptions{
		DisplayModel:    "claude-sonnet-4-5",
		DisplayProvider: "anthropic",
		Model:           "claude-sonnet-4-5",
		ModelBaseURL:    "https://api.anthropic.com",
		ModelAPIKey:     "sk-ant-test",
	}
	frame := opts.acpInitFrame("star-session-1")
	require.Equal(t, "claude-code", frame["harness"])
	require.Equal(t, "sk-ant-test", frame["anthropic_api_key"])
	require.Equal(t, "https://api.anthropic.com", frame["anthropic_base_url"])
	require.Equal(t, "claude-sonnet-4-5", frame["anthropic_model"])
	require.False(t, opts.NeedsModel(), "a Claude turn only needs the model name; the host may hold the credential")

	// With no API key from the client, the Claude worker can still use a
	// credential on the API host; the request still selects the Claude workflow.
	noKey := RunOptions{DisplayModel: "claude-opus-4-1", DisplayProvider: "anthropic"}
	frame = noKey.acpInitFrame("star-session-3")
	require.Equal(t, "claude-code", frame["harness"])
	require.Equal(t, "claude-opus-4-1", frame["anthropic_model"])
	require.NotContains(t, frame, "anthropic_api_key")
	require.False(t, noKey.NeedsModel())

	plain := RunOptions{Model: "deca-2.6-mini", ModelBaseURL: "https://api.genlabs.dev", ModelAPIKey: "deca-key"}
	frame = plain.acpInitFrame("star-session-2")
	require.NotContains(t, frame, "harness")
	require.NotContains(t, frame, "anthropic_api_key")
}

func TestCreateACPSessionSendsClaudeHarnessTarget(t *testing.T) {
	t.Parallel()
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"session_id":"sess-claude","relay_url":"wss://relay.invalid/terminal/browser/sess-claude","reused":false,"detached":true}`))
	}))
	t.Cleanup(server.Close)

	client := NewClient(server.URL, "user-key", "")
	_, err := client.CreateACPSessionWithInfo(context.Background(), "chat-1", "github.com/genlabsai/star", ACPSessionTarget{
		Detached: true,
		ThreadID: "thread-1",
		RunID:    "run-1",
		Model:    "claude-sonnet-4-5",
		Provider: "anthropic",
	})
	require.NoError(t, err)
	require.NotContains(t, payload, "harness")
	require.Equal(t, "anthropic", payload["provider"])
	require.Equal(t, "claude-sonnet-4-5", payload["model"])
}
