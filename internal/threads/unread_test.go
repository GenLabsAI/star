package threads

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMarkThreadSeenSendsDeviceAndSeenPoint(t *testing.T) {
	t.Parallel()
	var gotPath, gotMethod, gotDevice string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		gotDevice = r.Header.Get(DeviceHeader)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test-session", "")
	err := client.MarkThreadSeen(t.Context(), "device-1", "thread-1", "2026-12-27T04:00:00Z")
	require.NoError(t, err)
	require.Equal(t, http.MethodPost, gotMethod)
	require.Equal(t, "/deca/v1/threads/thread-1/seen", gotPath)
	require.Equal(t, "device-1", gotDevice)
	require.Equal(t, "device-1", gotBody["device_id"])
	require.Equal(t, "2026-12-27T04:00:00Z", gotBody["seen_at"])
}

func TestUnreadThreadsReadsCountAndThreads(t *testing.T) {
	t.Parallel()
	var gotPath, gotDevice string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotDevice = r.Header.Get(DeviceHeader)
		_, _ = w.Write([]byte(`{"count":2,"threads":[{"thread_id":"t1"},{"thread_id":"t2"}]}`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test-session", "")
	unread, err := client.UnreadThreads(t.Context(), "device-1")
	require.NoError(t, err)
	require.Equal(t, "/deca/v1/threads/unread", gotPath)
	require.Equal(t, "device-1", gotDevice)
	require.Equal(t, 2, unread.Count)
	require.Len(t, unread.Threads, 2)
	require.Equal(t, "t1", unread.Threads[0].ThreadID)
}

func TestUnreadAndSeenRoutesReportMissing(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test-session", "")
	_, err := client.UnreadThreads(t.Context(), "device-1")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrRouteMissing))
	var missing *RouteMissingError
	require.ErrorAs(t, err, &missing)
	require.Equal(t, "/deca/v1/threads/unread", missing.Path)

	err = client.MarkThreadSeen(t.Context(), "device-1", "thread-1", "2026-12-27T04:00:00Z")
	require.ErrorAs(t, err, &missing)
	require.Equal(t, "/deca/v1/threads/thread-1/seen", missing.Path)
}
