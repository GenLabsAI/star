package cloud

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// startTestLogin starts a flow without touching the user's real config.
func startTestLogin(t *testing.T) *LoginFlow {
	t.Helper()
	flow, err := StartLogin()
	require.NoError(t, err)
	t.Cleanup(flow.Close)
	return flow
}

func TestStartLoginBuildsAuthURLForTheAPIBackend(t *testing.T) {
	t.Setenv("DECA_AGENT_API_BASE_URL", "https://api.example.test")
	t.Setenv("DECA_AUTH_URL", "")

	flow := startTestLogin(t)

	parsed, err := url.Parse(flow.URL())
	require.NoError(t, err)
	require.Equal(t, "api.example.test", parsed.Host)
	require.Equal(t, authPath, parsed.Path)
	require.Equal(t, flow.RedirectURI(), parsed.Query().Get("redirect_uri"))
	require.NotEmpty(t, parsed.Query().Get("state"))

	redirect, err := url.Parse(flow.RedirectURI())
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", redirect.Hostname())
	require.Equal(t, loginCallbackPath, redirect.Path)
}

func TestStartLoginHonorsAuthURLOverride(t *testing.T) {
	t.Setenv("DECA_AUTH_URL", "https://staging.example.test/deca/v1/auth/cli")

	flow := startTestLogin(t)

	require.True(t, strings.HasPrefix(flow.URL(), "https://staging.example.test/deca/v1/auth/cli?"), flow.URL())
}

func TestLoginFlowReturnsSessionFromCallback(t *testing.T) {
	t.Setenv("DECA_AGENT_API_BASE_URL", "https://api.example.test")
	flow := startTestLogin(t)

	parsed, err := url.Parse(flow.URL())
	require.NoError(t, err)

	target := flow.RedirectURI() + "?session_id=" + url.QueryEscape("sess-abc-123") +
		"&state=" + url.QueryEscape(parsed.Query().Get("state"))
	resp, err := http.Get(target) //nolint:noctx
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	sessionID, err := flow.Wait(t.Context())
	require.NoError(t, err)
	require.Equal(t, "sess-abc-123", sessionID)
}

func TestLoginFlowRejectsWrongState(t *testing.T) {
	t.Setenv("DECA_AGENT_API_BASE_URL", "https://api.example.test")
	flow := startTestLogin(t)

	resp, err := http.Get(flow.RedirectURI() + "?session_id=sess-abc-123&state=not-the-state") //nolint:noctx
	require.NoError(t, err)
	resp.Body.Close()

	_, err = flow.Wait(t.Context())
	require.ErrorContains(t, err, "wrong state")
}

func TestLoginFlowReportsPageError(t *testing.T) {
	t.Setenv("DECA_AGENT_API_BASE_URL", "https://api.example.test")
	flow := startTestLogin(t)

	parsed, err := url.Parse(flow.URL())
	require.NoError(t, err)
	target := flow.RedirectURI() + "?error=access_denied&error_description=" +
		url.QueryEscape("The user cancelled") +
		"&state=" + url.QueryEscape(parsed.Query().Get("state"))
	resp, err := http.Get(target) //nolint:noctx
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)

	_, err = flow.Wait(t.Context())
	require.ErrorContains(t, err, "access_denied")
}

func TestLoginFlowWaitStopsWhenContextEnds(t *testing.T) {
	t.Setenv("DECA_AGENT_API_BASE_URL", "https://api.example.test")
	flow := startTestLogin(t)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := flow.Wait(ctx)
	require.ErrorIs(t, err, context.Canceled)
}

func TestSaveStoredSessionIDRoundTrip(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	t.Setenv("DECA_SESSION_ID", "")

	require.Empty(t, StoredSessionID())

	require.NoError(t, SaveSessionID("  sess-round-trip  "))
	require.Equal(t, "sess-round-trip", StoredSessionID())
	require.Equal(t, "sess-round-trip", sessionID())

	path, err := sessionStorePath()
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	require.NoError(t, ClearSessionID())
	require.Empty(t, StoredSessionID())
	// Signing out twice is still signing out.
	require.NoError(t, ClearSessionID())
}

func TestEmptySessionIDIsNotSaved(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	require.Error(t, SaveSessionID("   "))
}

func TestSessionIDPrefersEnvironment(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("DECA_SESSION_ID", "")
	require.NoError(t, SaveSessionID("stored-session"))

	t.Setenv("DECA_SESSION_ID", "env-session")
	require.Equal(t, "env-session", sessionID())
}

// TestClientSendsSavedSessionCookie proves a cloud call authenticates with
// the session saved at login, with no DECA_SESSION_ID in the environment.
func TestClientSendsSavedSessionCookie(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("DECA_API_KEY", "")
	require.NoError(t, SaveSessionID("saved-session-cookie"))

	var gotCookie string
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("sessionid"); err == nil {
			gotCookie = c.Value
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"jobs":[]}`))
	})}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	client := NewClient("http://"+listener.Addr().String(), "", "")
	_, err = client.Ping(t.Context())
	require.NoError(t, err)
	require.Equal(t, "saved-session-cookie", gotCookie)
}
