package threads

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// A transient 5xx from one bad API instance must not lose a thread or a read.
func TestThreadClientRetriesTransient500(t *testing.T) {
	t.Parallel()
	var reads, creates atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/threads/t1", func(w http.ResponseWriter, r *http.Request) {
		if reads.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"Could not read the thread"}`))
			return
		}
		_, _ = w.Write([]byte(`{"thread":{"id":"t1","project_key":"github.com/genlabsai/star","source":"local","title":""},"runs":[],"events":[]}`))
	})
	mux.HandleFunc("/deca/v1/threads", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if creates.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"Could not create the thread"}`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"thread":{"id":"t-new","project_key":"github.com/genlabsai/star","source":"local","title":""}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := NewClient(srv.URL, "session", "")

	snapshot, err := client.GetThread(context.Background(), "t1", 0)
	require.NoError(t, err)
	require.Equal(t, "t1", snapshot.Thread.ID)
	require.EqualValues(t, 2, reads.Load(), "the read retried once after the 500")

	thread, err := client.CreateThread(context.Background(), "github.com/genlabsai/star", "local", "")
	require.NoError(t, err)
	require.Equal(t, "t-new", thread.ID)
	require.EqualValues(t, 2, creates.Load(), "the create retried once after the 500")
}
