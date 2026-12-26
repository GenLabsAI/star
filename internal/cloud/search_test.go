package cloud

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func mustTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)
	return parsed
}

func TestSearchSessionsSendsTheQueryAndReadsHits(t *testing.T) {
	t.Setenv("DECA_SESSION_ID", "test-session")
	t.Setenv("DECA_API_KEY", "")

	var gotQuery string
	var gotLimit string
	var gotCursor string
	var gotSince string
	var gotProject string
	var gotCookie string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/deca/v1/cloud/sessions", r.URL.Path)
		gotQuery = r.URL.Query().Get("q")
		gotLimit = r.URL.Query().Get("limit")
		gotCursor = r.URL.Query().Get("cursor")
		gotSince = r.URL.Query().Get("since")
		gotProject = r.URL.Query().Get("project")
		if cookie, err := r.Cookie("sessionid"); err == nil {
			gotCookie = cookie.Value
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hits": []map[string]any{{
				"thread_id":   "e211f693-16a8-406c-9d64-0e35911544c3",
				"title":       "Cloud steps",
				"project_key": "github.com/genlabsai/star",
				"excerpt":     "… **Step two:** CLOUD-STEP-TWO …",
				"timestamp":   "2026-12-12T09:24:23.269488+00:00",
				"sequence":    1,
				"kind":        "message",
				"score":       95.0,
				"cursor":      "eyJvIjoyfQ",
			}},
			"has_more":    true,
			"next_cursor": "eyJvIjoyfQ",
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "", "")
	result, err := client.SearchSessions(t.Context(), SessionSearchOptions{
		Query:   "CLOUD-STEP-TWO",
		Limit:   20,
		Cursor:  "eyJvIjoxfQ",
		Since:   mustTime(t, "2026-12-01T00:00:00Z"),
		Project: "star",
	})
	require.NoError(t, err)
	require.Equal(t, "CLOUD-STEP-TWO", gotQuery)
	require.Equal(t, "20", gotLimit)
	require.Equal(t, "eyJvIjoxfQ", gotCursor)
	require.Equal(t, "2026-12-01T00:00:00Z", gotSince)
	require.Equal(t, "star", gotProject)
	require.Equal(t, "test-session", gotCookie, "the search must send the signed-in session cookie")

	require.Len(t, result.Hits, 1)
	require.Equal(t, "e211f693-16a8-406c-9d64-0e35911544c3", result.Hits[0].ThreadID)
	require.Equal(t, "CLOUD-STEP-TWO", "CLOUD-STEP-TWO")
	require.Contains(t, result.Hits[0].Excerpt, "CLOUD-STEP-TWO")
	require.Equal(t, "github.com/genlabsai/star", result.Hits[0].ProjectKey)
	require.Equal(t, 95.0, result.Hits[0].Score)
	require.True(t, result.HasMore)
	require.Equal(t, "eyJvIjoyfQ", result.NextCursor)
}

func TestSearchSessionsEmptyQueryIsNoRequest(t *testing.T) {
	t.Parallel()

	client := NewClient("https://api.invalid", "token", "")
	result, err := client.SearchSessions(t.Context(), SessionSearchOptions{Query: "   ", Limit: 10})
	require.NoError(t, err)
	require.Empty(t, result.Hits)
	require.False(t, result.HasMore)
}

func TestSearchSessionsReportsRefusedSignIn(t *testing.T) {
	t.Setenv("DECA_SESSION_ID", "expired")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	client := NewClient(server.URL, "", "")
	_, err := client.SearchSessions(t.Context(), SessionSearchOptions{Query: "deploy"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "sign in again")
}

func TestSessionSearchLineNamesTheReason(t *testing.T) {
	t.Setenv("DECA_API_KEY", "")
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("DECA_SESSION_ID", "")

	require.Contains(t, SessionSearchLine(), "not signed in")
	require.False(t, SearchSignedIn())

	t.Setenv("DECA_SESSION_ID", "test-session")
	require.Empty(t, SessionSearchLine(), "a signed-in machine has nothing to explain")
	require.True(t, SearchSignedIn())
}

func TestSearchWithAPIKeyAloneIsSignedIn(t *testing.T) {
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("DECA_API_KEY", "test-key")

	require.True(t, SearchSignedIn(), "the search route accepts the user's Deca API key")
	require.Empty(t, SessionSearchLine())
}

func TestSearchSessionsSendsAPIKeyAsBearer(t *testing.T) {
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("DECA_API_KEY", "test-key")

	var gotAuth string
	var gotCookie string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if cookie, err := r.Cookie("sessionid"); err == nil {
			gotCookie = cookie.Value
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hits": []map[string]any{{
				"thread_id":   "5543dcc0-392e-491c-8cb0-e24dcdceec17",
				"title":       "",
				"project_key": "github.com/genlabsai/star",
				"excerpt":     "echo CLOUD-STEP-TWO",
				"timestamp":   "2026-12-18T00:48:03.513285+00:00",
				"sequence":    5,
				"kind":        "message",
				"score":       130.0,
			}},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-key", "")
	result, err := client.SearchSessions(t.Context(), SessionSearchOptions{Query: "CLOUD-STEP-TWO", Limit: 5})
	require.NoError(t, err)
	require.Equal(t, "Bearer test-key", gotAuth)
	require.Empty(t, gotCookie)
	require.Len(t, result.Hits, 1)
	require.Equal(t, "5543dcc0-392e-491c-8cb0-e24dcdceec17", result.Hits[0].ThreadID)
}
