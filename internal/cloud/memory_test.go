package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCreateACPSessionSendsProjectKeyAndReadsMemoryToken pins the session
// create contract from the API branch: project_key goes in, and the memory
// credential comes back for the runner.
func TestCreateACPSessionSendsProjectKeyAndReadsMemoryToken(t *testing.T) {
	t.Parallel()

	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/deca/v1/cloud/acp/session", r.URL.Path)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"session_id": "sess-1",
			"relay_url": "wss://relay.invalid/terminal/browser/sess-1",
			"reused": false,
			"memory_token": "deca_mem_abc.def",
			"memory_expires_at": "2026-12-09T10:00:00+00:00",
			"memory_project_key": "github.com/genlabsai/star"
		}`))
	}))
	t.Cleanup(server.Close)

	client := NewClient(server.URL, "user-key", "")
	session, err := client.CreateACPSession(context.Background(), "chat-1", "github.com/genlabsai/star")
	require.NoError(t, err)

	require.Equal(t, "github.com/genlabsai/star", payload["project_key"])
	require.Equal(t, "chat-1", payload["chat_session_id"])
	require.Equal(t, "sess-1", session.ID)
	require.Equal(t, "deca_mem_abc.def", session.MemoryToken)
	require.Equal(t, "2026-12-09T10:00:00+00:00", session.MemoryExpiresAt)
	require.Equal(t, "github.com/genlabsai/star", session.MemoryProjectKey)
}

// TestACPInitFrameCarriesMemoryTokenNextToGitToken checks the runner frame:
// the memory credential travels the same way the git credential does.
func TestACPInitFrameCarriesMemoryTokenNextToGitToken(t *testing.T) {
	t.Parallel()

	turn := &cloudTurn{
		sessionID: "chat-1",
		opts: RunOptions{
			Model:            "model",
			GitToken:         "gh-token",
			MemoryToken:      "deca_mem_abc.def",
			MemoryProjectKey: "github.com/genlabsai/star",
			MemoryExpiresAt:  "2026-12-09T10:00:00+00:00",
			Repo: Repo{
				URL:   "https://github.com/GenLabsAI/star",
				Host:  "github.com",
				Owner: "GenLabsAI",
				Name:  "star",
			},
		},
	}

	frame := turn.initFrame()
	require.Equal(t, "acp_init", frame["type"])
	require.Equal(t, "gh-token", frame["git_token"])
	require.Equal(t, "deca_mem_abc.def", frame["memory_token"])
	require.Equal(t, "github.com/genlabsai/star", frame["memory_project_key"])
	require.Equal(t, "2026-12-09T10:00:00+00:00", frame["memory_expires_at"])
}

// TestProjectKeyIsTheGitRemote pins the key both the laptop and a cloud
// machine derive: host/owner/name, lowercased.
func TestProjectKeyIsTheGitRemote(t *testing.T) {
	t.Parallel()

	repo := Repo{URL: "https://github.com/GenLabsAI/Star", Host: "GitHub.com", Owner: "GenLabsAI", Name: "Star"}
	require.Equal(t, "github.com/genlabsai/star", repo.ProjectKey())
	require.Empty(t, Repo{}.ProjectKey(), "a known repo is required for a key")
}
