package watchtower

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/stretchr/testify/require"
)

func TestRefreshAppliesCloudFailureReasonToCard(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deca/v1/threads/thread-failed/state" {
			_, _ = w.Write([]byte(`{"thread_id":"thread-failed","run_id":"run-failed","state":"failed","run_state":"failed","failure_reason":"Cloud setup failed: clone error."}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	account := &fakeAccount{
		threads: []threads.Thread{{ID: "thread-failed", Title: "Failed cloud agent", Source: "cloud"}},
		runs:    []threads.Run{{ID: "run-failed", ThreadID: "thread-failed", State: "failed", Machine: "deca cloud"}},
	}
	svc := New(account, &fakeLocal{}, "here", "", "")
	svc.SetHubClient(cloud.NewClient(srv.URL, "test-key", ""))
	snap := svc.Refresh(context.Background())
	require.Len(t, snap.Sessions, 1)
	row := snap.Sessions[0]
	require.Equal(t, StateFailed, row.State)
	require.Equal(t, "Cloud setup failed: clone error.", row.FailureReason)
	require.NotEmpty(t, row.Recent)
	require.Equal(t, "failure", row.Recent[0].Kind)
	require.Equal(t, "Cloud setup failed: clone error.", row.Recent[0].Text)

	// A second refresh must not duplicate the failure line.
	snap = svc.Refresh(context.Background())
	require.Len(t, snap.Sessions, 1)
	require.Equal(t, "Cloud setup failed: clone error.", snap.Sessions[0].Recent[0].Text)
	for i := 1; i < len(snap.Sessions[0].Recent); i++ {
		require.NotEqual(t, "failure", snap.Sessions[0].Recent[i].Kind)
	}
}

func TestRunlessThreadHubStateIsCachedAcrossTicks(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deca/v1/threads/thread-idle/state" {
			calls.Add(1)
			_, _ = w.Write([]byte(`{"thread_id":"thread-idle","run_id":"","state":"unknown","live":false,"pending_question":null,"queued_prompts":[],"thread":{"id":"thread-idle","role":"owner","state":"active"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	account := &fakeAccount{
		threads: []threads.Thread{{ID: "thread-idle", Title: "Idle cloud thread", Source: "cloud", State: "active"}},
	}
	svc := New(account, &fakeLocal{}, "here", "", "")
	svc.SetHubClient(cloud.NewClient(srv.URL, "test-key", ""))
	first := svc.Refresh(context.Background())
	require.Equal(t, StateStarting, first.Sessions[0].State)
	require.EqualValues(t, 1, calls.Load())

	time.Sleep(1600 * time.Millisecond)
	second := svc.Refresh(context.Background())
	require.Equal(t, StateStarting, second.Sessions[0].State)
	require.EqualValues(t, 1, calls.Load(), "a thread with no run must not be re-read every tick")
}

func TestFailedThreadHubStateIsCachedAcrossTicks(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deca/v1/threads/thread-failed/state" {
			calls.Add(1)
			_, _ = w.Write([]byte(`{"thread_id":"thread-failed","run_id":"run-failed","state":"failed","run_state":"failed","failure_reason":"Cloud setup failed: clone error.","pending_question":null}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	account := &fakeAccount{
		threads: []threads.Thread{{ID: "thread-failed", Title: "Failed cloud agent", Source: "cloud"}},
		runs:    []threads.Run{{ID: "run-failed", ThreadID: "thread-failed", State: "failed", Machine: "deca cloud"}},
	}
	svc := New(account, &fakeLocal{}, "here", "", "")
	svc.SetHubClient(cloud.NewClient(srv.URL, "test-key", ""))
	first := svc.Refresh(context.Background())
	require.Equal(t, StateFailed, first.Sessions[0].State)
	require.Equal(t, "Cloud setup failed: clone error.", first.Sessions[0].FailureReason)
	require.EqualValues(t, 1, calls.Load())

	// Past the short active-state window, a finished failure still shows
	// its reason without asking the hub again.
	time.Sleep(1600 * time.Millisecond)
	second := svc.Refresh(context.Background())
	require.Equal(t, "Cloud setup failed: clone error.", second.Sessions[0].FailureReason)
	require.EqualValues(t, 1, calls.Load(), "a finished failure must not be fetched on every tick")
}
