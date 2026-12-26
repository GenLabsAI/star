package cloud

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func withFastRetries(t *testing.T) {
	t.Helper()
	oldBase, oldMax := retryBaseDelay, retryMaxDelay
	retryBaseDelay = time.Millisecond
	retryMaxDelay = 5 * time.Millisecond
	t.Cleanup(func() {
		retryBaseDelay, retryMaxDelay = oldBase, oldMax
	})
}

func TestClientRetriesRetryableStatus(t *testing.T) {
	withFastRetries(t)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client := NewClient(server.URL, "token", "")
	body, status, err := client.do(t.Context(), http.MethodPost, "/deca/v1/cloud/acp/session", false, map[string]any{"chat_session_id": "s"})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "ok", string(body))
	require.EqualValues(t, 3, attempts.Load())
}

func TestClientDoesNotRetryClientError(t *testing.T) {
	withFastRetries(t)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("bad"))
	}))
	defer server.Close()

	client := NewClient(server.URL, "token", "")
	body, status, err := client.do(t.Context(), http.MethodGet, "/deca/v1/profile", false, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, status)
	require.Equal(t, "bad", string(body))
	require.EqualValues(t, 1, attempts.Load())
}

func TestClientHonorsRetryAfter(t *testing.T) {
	withFastRetries(t)
	// Keep the clamp above one second so the header's delay is visible.
	retryMaxDelay = 2 * time.Second
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client := NewClient(server.URL, "token", "")
	start := time.Now()
	_, status, err := client.do(t.Context(), http.MethodGet, "/deca/v1/profile", false, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Greater(t, time.Since(start), 900*time.Millisecond)
}

func TestRetryAfterParsing(t *testing.T) {
	t.Parallel()
	require.Equal(t, 2*time.Second, retryAfter("2"))
	require.Equal(t, time.Duration(0), retryAfter("not-a-time"))
	require.Equal(t, retryMaxDelay, retryAfter("99999"))
}

func TestClientRetriesDatabase503WithRetryAfter(t *testing.T) {
	withFastRetries(t)
	retryMaxDelay = 2 * time.Second
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"Could not read the thread","code":"database_busy","retryable":true,"hint":"Retry the request in a moment."}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client := NewClient(server.URL, "token", "")
	start := time.Now()
	body, status, err := client.do(t.Context(), http.MethodGet, "/deca/v1/threads/t1/state", false, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "ok", string(body))
	require.EqualValues(t, 2, attempts.Load())
	require.Greater(t, time.Since(start), 900*time.Millisecond)
}
