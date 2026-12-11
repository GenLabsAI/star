package preview

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func testPreview(id string, port int) Preview {
	return Preview{
		ID:        id,
		Port:      port,
		URL:       "https://api.genlabs.dev/p/token-" + id + "/",
		Process:   "python3",
		OpenedAt:  time.Date(2026, 12, 11, 22, 0, 0, 0, time.UTC),
		ExpiresAt: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC),
	}
}

func TestStoreRecordsRoundTrip(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())

	records := []Record{
		{Preview: testPreview("abc", 4173), SessionID: "session-1"},
		{Preview: testPreview("def", 5173), SessionID: "session-1", EndedAt: time.Now()},
	}
	require.NoError(t, SaveRecords("session-1", records))

	loaded := LoadRecords("session-1")
	require.Len(t, loaded, 2)
	require.Equal(t, "abc", loaded[0].ID)
	require.True(t, loaded[0].Live())
	require.Equal(t, "def", loaded[1].ID)
	require.False(t, loaded[1].Live(), "an ended preview must stay ended after a reload")
}

func TestStoreRecordsForAnotherSessionAreSeparate(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())

	require.NoError(t, SaveRecords("session-1", []Record{{Preview: testPreview("abc", 4173)}}))
	require.Empty(t, LoadRecords("session-2"))
}

func TestStoreRecordsIgnoreUnreadableFiles(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())

	require.Empty(t, LoadRecords("missing-session"))
	require.NoError(t, ClearRecords("missing-session"))
}

func TestAliveFollowsTheEdgeStatus(t *testing.T) {
	t.Parallel()

	cases := map[int]bool{
		http.StatusOK:                 true,
		http.StatusMethodNotAllowed:   true,
		http.StatusNotFound:           false,
		http.StatusGone:               false,
		http.StatusBadGateway:         false,
		http.StatusServiceUnavailable: false,
	}
	for status, want := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		got := Alive(context.Background(), server.URL+"/p/token/")
		server.Close()
		require.Equal(t, want, got, "status %d", status)
	}
}

func TestAliveRejectsANonURL(t *testing.T) {
	t.Parallel()
	require.False(t, Alive(context.Background(), "not a url"))
}
