package threads

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCreateThreadSendsPrivateVisibility keeps new TUI threads private by
// default even when a team is present.
func TestCreateThreadSendsPrivateVisibility(t *testing.T) {
	t.Parallel()
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"thread":{"id":"thread-1","visibility":"private"}}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "", "key")
	thread, err := client.CreateThread(context.Background(), "github.com/genlabsai/star", "local", "")
	require.NoError(t, err)
	require.Equal(t, "private", body["visibility"])
	require.Equal(t, "thread-1", thread.ID)
}
