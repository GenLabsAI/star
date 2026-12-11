package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/preview/edge"
	"github.com/stretchr/testify/require"
)

// TestPreviewsAgainstReferenceEdge drives the Star client against the
// reference edge over the production prefix, so the two halves of the
// protocol are checked against each other rather than separately.
func TestPreviewsAgainstReferenceEdge(t *testing.T) {
	t.Parallel()

	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "hello from the app")
	}))
	t.Cleanup(app.Close)
	var appPort int
	_, err := fmt.Sscanf(app.URL[strings.LastIndex(app.URL, ":")+1:], "%d", &appPort)
	require.NoError(t, err)

	const admin = "edge-admin"
	e := edge.New(edge.Config{PublicBase: "https://preview.example", AdminToken: admin})
	srv := httptest.NewServer(e.Handler())
	t.Cleanup(srv.Close)

	// Publish the app the way the environment's publisher would.
	body, _ := json.Marshal(map[string]any{
		"chat_session_id": "chat-1",
		"port":            appPort,
		"process":         "node",
	})
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/deca/v1/preview/session", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+admin)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	c := NewClient(srv.URL, admin, "")
	got, err := c.ListPreviews(context.Background(), "chat-1")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, appPort, got[0].Port)
	require.NoError(t, got[0].Validate())

	// The URL the client hands the UI really serves the app.
	path := strings.TrimPrefix(got[0].URL, "https://preview.example")
	appResp, err := http.Get(srv.URL + path)
	require.NoError(t, err)
	defer appResp.Body.Close()
	served, err := io.ReadAll(appResp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, appResp.StatusCode)
	require.Equal(t, "hello from the app", string(served))

	// Sessions are isolated: another chat sees nothing.
	other, err := c.ListPreviews(context.Background(), "chat-2")
	require.NoError(t, err)
	require.Empty(t, other)

	// Revoking through the client kills the URL.
	require.NoError(t, c.RevokePreview(context.Background(), got[0].ID))
	after, err := c.ListPreviews(context.Background(), "chat-1")
	require.NoError(t, err)
	require.Empty(t, after)
	gone, err := http.Get(srv.URL + path)
	require.NoError(t, err)
	defer gone.Body.Close()
	require.Equal(t, http.StatusNotFound, gone.StatusCode)
}
