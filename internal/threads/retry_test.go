package threads

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func withFastThreadRetries(t *testing.T) {
	t.Helper()
	oldBase, oldMax := retryBaseDelay, retryMaxDelay
	retryBaseDelay = time.Millisecond
	retryMaxDelay = 2 * time.Second
	t.Cleanup(func() {
		retryBaseDelay, retryMaxDelay = oldBase, oldMax
	})
}

func TestGetThreadRetries503WithRetryAfter(t *testing.T) {
	withFastThreadRetries(t)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"Could not read the thread","code":"database_busy","retryable":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"thread":{"id":"t1","state":"active"},"events":[]}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "", "key")
	start := time.Now()
	snapshot, err := client.GetThread(context.Background(), "t1", 10)
	require.NoError(t, err)
	require.Equal(t, "t1", snapshot.Thread.ID)
	require.EqualValues(t, 2, attempts.Load())
	require.Greater(t, time.Since(start), 900*time.Millisecond)
}

func TestGetThreadDoesNotRetryNonRetryable500(t *testing.T) {
	withFastThreadRetries(t)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"code":"internal_error","error":"Could not read the thread","retryable":false}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "", "key")
	start := time.Now()
	_, err := client.UnreadThreads(context.Background(), "device-1")
	require.Error(t, err)
	require.ErrorContains(t, err, "HTTP 500")
	require.EqualValues(t, 1, attempts.Load(), "a non-retryable 500 must not be retried")
	require.Less(t, time.Since(start), 500*time.Millisecond)
}

func TestCreateThreadDoesNotRetryWrite(t *testing.T) {
	withFastThreadRetries(t)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"Could not create the thread","code":"database_busy","retryable":true}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "", "key")
	_, err := client.CreateThread(context.Background(), "github.com/genlabsai/star", "cloud", "hello")
	require.Error(t, err)
	require.EqualValues(t, 1, attempts.Load(), "a write must not be retried")
	require.ErrorContains(t, err, "HTTP 503")
}
