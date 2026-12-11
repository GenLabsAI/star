package edge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const adminToken = "test-admin-token"

type fixture struct {
	edge    *Edge
	edgeURL string
	app     *httptest.Server
	client  *http.Client
	now     time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{client: &http.Client{Timeout: 5 * time.Second}, now: time.Unix(1_700_000_000, 0)}
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Echo-Path", r.URL.Path)
		w.Header().Set("X-Echo-Auth", r.Header.Get("Authorization"))
		fmt.Fprintf(w, "app:%s", r.URL.Path)
	}))
	t.Cleanup(app.Close)
	f.app = app

	e := New(Config{
		PublicBase: "https://preview.example",
		AdminToken: adminToken,
		TTL:        time.Hour,
		Now:        func() time.Time { return f.now },
	})
	srv := httptest.NewServer(e.Handler())
	t.Cleanup(srv.Close)
	f.edge = e
	f.edgeURL = srv.URL
	return f
}

func (f *fixture) do(t *testing.T, method, path string, body any, auth bool) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, f.edgeURL+path, reader)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+adminToken)
	}
	resp, err := f.client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, data
}

func (f *fixture) expose(t *testing.T, session string, port int) map[string]any {
	t.Helper()
	resp, body := f.do(t, http.MethodPost, "/v1/preview/session", map[string]any{
		"chat_session_id": session,
		"port":            port,
		"process":         "node",
	}, true)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var out struct {
		Preview map[string]any `json:"preview"`
	}
	require.NoError(t, json.Unmarshal(body, &out))
	return out.Preview
}

func TestControlRequiresAdminToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	resp, _ := f.do(t, http.MethodPost, "/v1/preview/session", map[string]any{"chat_session_id": "s", "port": 3000}, false)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	resp, _ = f.do(t, http.MethodGet, "/v1/preview/session?chat_session_id=s", nil, false)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestExposeProxiesAndRevokes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	port := listenerPort(t, f.app.URL)
	got := f.expose(t, "session-1", port)

	require.Equal(t, "node", got["process"])
	require.Equal(t, float64(port), got["port"])
	rawURL, _ := got["url"].(string)
	require.True(t, strings.HasPrefix(rawURL, "https://preview.example/p/"), rawURL)
	require.NotContains(t, rawURL, "session-1", "the URL must not carry the session id")

	// The public path needs no bearer token: the capability is the token.
	path := strings.TrimPrefix(rawURL, "https://preview.example")
	resp, body := f.do(t, http.MethodGet, path, nil, false)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	require.Equal(t, "app:/", string(body))
	require.Empty(t, resp.Header.Get("X-Echo-Auth"), "the platform credential must not reach the app")

	// Sub-paths and query strings survive the proxy.
	resp, body = f.do(t, http.MethodGet, path+"assets/app.js?v=2", nil, false)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "app:/assets/app.js", string(body))
	require.Equal(t, "/assets/app.js", resp.Header.Get("X-Echo-Path"))

	// Exposing the same session and port twice returns the same URL.
	again := f.expose(t, "session-1", port)
	require.Equal(t, rawURL, again["url"])

	// Revoking kills the URL immediately.
	id, _ := got["id"].(string)
	resp, _ = f.do(t, http.MethodDelete, "/v1/preview/session/"+id, nil, true)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	resp, _ = f.do(t, http.MethodGet, path, nil, false)
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestSessionListAndTeardown(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	portA := listenerPort(t, f.app.URL)
	portB := listenerPort(t, f.app.URL)
	f.expose(t, "one", portA)
	f.expose(t, "two", portB)

	resp, body := f.do(t, http.MethodGet, "/v1/preview/session?chat_session_id=one", nil, true)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var list struct {
		Previews []map[string]any `json:"previews"`
	}
	require.NoError(t, json.Unmarshal(body, &list))
	require.Len(t, list.Previews, 1)
	require.Equal(t, float64(portA), list.Previews[0]["port"])

	resp, _ = f.do(t, http.MethodDelete, "/v1/preview/session?chat_session_id=one", nil, true)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	_, body = f.do(t, http.MethodGet, "/v1/preview/session?chat_session_id=one", nil, true)
	require.NoError(t, json.Unmarshal(body, &list))
	require.Empty(t, list.Previews, "disposing a session drops its URLs")

	// The other session is untouched.
	_, body = f.do(t, http.MethodGet, "/v1/preview/session?chat_session_id=two", nil, true)
	require.NoError(t, json.Unmarshal(body, &list))
	require.Len(t, list.Previews, 1)
}

func TestPreviewExpiresWithoutRevocation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	got := f.expose(t, "s", listenerPort(t, f.app.URL))
	path := strings.TrimPrefix(got["url"].(string), "https://preview.example")

	resp, _ := f.do(t, http.MethodGet, path, nil, false)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	f.now = f.now.Add(2 * time.Hour)
	resp, _ = f.do(t, http.MethodGet, path, nil, false)
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestCreateRejectsBadInput(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, body := range []map[string]any{
		{"port": 3000},
		{"chat_session_id": "s", "port": 0},
		{"chat_session_id": "s", "port": 70000},
	} {
		resp, _ := f.do(t, http.MethodPost, "/v1/preview/session", body, true)
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	}
}

func listenerPort(t *testing.T, rawURL string) int {
	t.Helper()
	var port int
	_, err := fmt.Sscanf(rawURL[strings.LastIndex(rawURL, ":")+1:], "%d", &port)
	require.NoError(t, err)
	return port
}
