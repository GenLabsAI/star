package cloud

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWirePromptIncludesMemoryBlock(t *testing.T) {
	opts := RunOptions{
		Repo:   Repo{URL: "https://github.com/acme/widget", Host: "github.com", Owner: "Acme", Name: "Widget", Branch: "main"},
		Memory: "- ci-quirk [repo]: CI runs with -count=1\n- style [global]: Prefers table tests",
	}
	wire := WirePrompt("fix the bug", opts)
	require.Contains(t, wire, "Cloud workspace brief")
	require.Contains(t, wire, "<project_memory>")
	require.Contains(t, wire, "ci-quirk")
	require.Contains(t, wire, "</project_memory>")
	require.True(t, len(wire) > 0 && wire[len(wire)-len("User request:\nfix the bug"):] == "User request:\nfix the bug")

	// Memory alone (no repository) still reaches the runner.
	onlyMemory := WirePrompt("fix the bug", RunOptions{Memory: "- ci-quirk [repo]: CI runs with -count=1"})
	require.Contains(t, onlyMemory, "<project_memory>")
	require.Contains(t, onlyMemory, "User request:\nfix the bug")
	bare := WirePrompt("fix the bug", RunOptions{})
	require.Contains(t, bare, previewNote)
	require.True(t, len(bare) > 0 && bare[len(bare)-len("User request:\nfix the bug"):] == "User request:\nfix the bug")
}

func TestACPInitFrameCarriesMemoryFields(t *testing.T) {
	opts := RunOptions{
		Model:            "deca-model",
		Memory:           "- ci-quirk [repo]: CI runs with -count=1",
		MemoryToken:      "deca_mem_token",
		MemoryProjectKey: "github.com/acme/widget",
		MemoryAPIBase:    "https://api.genlabs.dev",
	}
	frame := opts.acpInitFrame("star-session-1")
	require.Equal(t, "acp_init", frame["type"])
	require.Equal(t, "star-session-1", frame["resume_key"])
	require.Equal(t, "deca_mem_token", frame["memory_token"])
	require.Equal(t, "github.com/acme/widget", frame["memory_project_key"])
	require.Equal(t, "https://api.genlabs.dev", frame["memory_api_base"])
}

func TestCreateACPSessionSendsProjectKeyAndReadsMemoryToken(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/deca/v1/cloud/acp/session", r.URL.Path)
		data, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(data, &gotBody))
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"session_id":         "s1",
			"relay_url":          "wss://relay/example",
			"reused":             false,
			"memory_token":       "deca_mem_abc",
			"memory_expires_at":  "2026-12-18T00:00:00Z",
			"memory_project_key": "github.com/acme/widget",
		}))
	}))
	defer server.Close()

	client := NewClient(server.URL, "tok", "")
	info, err := client.CreateACPSessionWithInfo(t.Context(), "chat-1", "github.com/acme/widget")
	require.NoError(t, err)
	require.Equal(t, "chat-1", gotBody["chat_session_id"])
	require.Equal(t, "github.com/acme/widget", gotBody["project_key"])
	require.Equal(t, "deca_mem_abc", info.MemoryToken)
	require.Equal(t, "github.com/acme/widget", info.MemoryProjectKey)
	require.Equal(t, "s1", info.SessionID)
}

// TestCreateACPSessionSendsDetachedTarget pins the detached-turn fields:
// the server records the thread by id and settles the run on its own.
func TestCreateACPSessionSendsDetachedTarget(t *testing.T) {
	t.Parallel()

	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"session_id":"sess-1","relay_url":"wss://relay.invalid/terminal/browser/sess-1","reused":false,"detached":true}`))
	}))
	t.Cleanup(server.Close)

	client := NewClient(server.URL, "user-key", "")
	info, err := client.CreateACPSessionWithInfo(context.Background(), "chat-1", "github.com/genlabsai/star", ACPSessionTarget{
		Detached: true,
		ThreadID: "thread-1",
		RunID:    "run-1",
		Model:    "deca-2.6-mini",
		Provider: "deca",
	})
	require.NoError(t, err)
	require.True(t, info.Detached)
	require.Equal(t, true, payload["detached"])
	require.Equal(t, "thread-1", payload["thread_id"])
	require.Equal(t, "run-1", payload["run_id"])
	require.Equal(t, "deca-2.6-mini", payload["model"])
	require.Equal(t, "deca", payload["provider"])
}

func TestCloudProjectKeyIsLowercaseHostOwnerName(t *testing.T) {
	repo := Repo{URL: "https://github.com/Acme/Widget", Host: "github.com", Owner: "Acme", Name: "Widget"}
	require.Equal(t, "github.com/acme/widget", cloudProjectKey(repo))
	require.Equal(t, "", cloudProjectKey(Repo{}))
}
