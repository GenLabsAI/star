package client

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/charmbracelet/crush/internal/client/clienttest"
	"github.com/charmbracelet/crush/internal/proto"
	"github.com/stretchr/testify/require"
)

// TestSearchMessagesSendsQueryAndDecodes covers the client half of the
// server search call: the path, the query and limit parameters, and the
// decoded hits the search box draws.
func TestSearchMessagesSendsQueryAndDecodes(t *testing.T) {
	t.Parallel()

	var gotQuery url.Values
	srv := clienttest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/workspaces/ws1/search", r.URL.Path)
		gotQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode([]proto.SearchResult{{
			SessionID:    "s1",
			SessionTitle: "Ship the deploy pipeline",
			MessageID:    "m1",
			Role:         "user",
			Kind:         "message",
			Source:       "local",
			Snippet:      "the {{deploy}} pipeline",
			Time:         42,
			Rank:         -1,
		}}))
	}))
	defer srv.Close()

	results, err := captureClient(t, srv).SearchMessages(t.Context(), "ws1", "deploy", 5)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "s1", results[0].SessionID)
	require.Equal(t, "Ship the deploy pipeline", results[0].SessionTitle)
	require.Equal(t, "m1", results[0].MessageID)
	require.Equal(t, "message", results[0].Kind)
	require.Equal(t, int64(42), results[0].Time)

	require.Equal(t, "deploy", gotQuery.Get("q"))
	require.Equal(t, "5", gotQuery.Get("limit"))
}
