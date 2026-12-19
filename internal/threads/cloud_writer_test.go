package threads

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// TestCloudWriterRecordsThreadTurnMessagesAndEvents covers the normal
// cloud writer path: a cloud-started thread is the owner's own thread, a
// turn is a run, messages and events land in sequence order, the helper
// routes fall back to thread events while missing, and a heartbeat only
// calls the lease route without writing a thread event.
func TestCloudWriterRecordsThreadTurnMessagesAndEvents(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	owner := fake.start(t)
	writer := NewCloudWriter(owner, "cloud-box", "deca-2.6-mini")
	writer.SetLease(20*time.Millisecond, 120*time.Millisecond)
	ctx := context.Background()

	thread, minted, err := writer.StartTurn(ctx, testProject, "Fix the deploy", "")
	require.NoError(t, err)
	require.NotEmpty(t, thread.ID)
	require.Equal(t, "cloud", thread.Source)
	require.Equal(t, "Fix the deploy", thread.Title)
	require.Equal(t, testProject, thread.ProjectKey)
	require.NotEmpty(t, minted.Run.ID)
	require.Equal(t, RunTokenPrefix, minted.RunToken[:len(RunTokenPrefix)])
	require.Equal(t, RunRunning, minted.Run.State)

	user := message.Message{
		ID:        "m1",
		SessionID: "sess-cloud",
		Role:      message.User,
		Parts:     []message.ContentPart{message.TextContent{Text: "Run the deploy"}},
	}
	assistant := message.Message{
		ID:        "m2",
		SessionID: "sess-cloud",
		Role:      message.Assistant,
		Parts:     []message.ContentPart{message.TextContent{Text: "Deploy finished"}},
	}
	require.NoError(t, writer.AppendMessage(ctx, user))
	require.NoError(t, writer.AppendMessage(ctx, assistant))
	require.NoError(t, writer.AppendEvent(ctx, EventKindAction, map[string]any{
		"action": "prompt",
		"run_id": writer.RunID(),
	}))

	// The deployed API has no helper routes: the writer reports the missing
	// route and still records helpers as helper_run events.
	_, err = owner.CreateHelperRun(ctx, writer.RunID(), "researcher")
	require.ErrorIs(t, err, ErrRouteMissing)
	_, err = owner.UpdateHelperRun(ctx, "helper-x", RunRunning)
	require.ErrorIs(t, err, ErrRouteMissing)
	_, err = owner.ListHelperRuns(ctx, writer.RunID())
	require.ErrorIs(t, err, ErrRouteMissing)
	err = owner.HeartbeatRun(ctx, writer.RunID(), 30)
	require.ErrorIs(t, err, ErrRouteMissing)

	helper, err := writer.CreateHelper(ctx, "researcher")
	require.NoError(t, err)
	require.NotEmpty(t, helper.ID)
	require.Equal(t, "researcher", helper.Name)
	_, err = writer.UpdateHelper(ctx, helper.ID, RunRunning)
	require.NoError(t, err)
	_, err = writer.UpdateHelper(ctx, helper.ID, RunDone)
	require.NoError(t, err)
	require.NoError(t, writer.Heartbeat(ctx))

	require.NoError(t, writer.Settle(ctx, RunDone))

	snapshot, err := owner.GetThread(ctx, thread.ID, 0)
	require.NoError(t, err)
	require.Equal(t, thread.ID, snapshot.Thread.ID)
	require.Equal(t, "cloud", snapshot.Thread.Source)
	require.Len(t, snapshot.Runs, 1)
	require.Equal(t, RunDone, snapshot.Runs[0].State)
	require.NotEmpty(t, snapshot.Runs[0].EndedAt)

	require.Len(t, fake.events[thread.ID], 6)
	var kinds []string
	for i, event := range fake.events[thread.ID] {
		require.Equal(t, int64(i+1), event.Sequence)
		kinds = append(kinds, event.Kind)
	}
	require.Equal(t, []string{
		EventKindMessage,
		EventKindMessage,
		EventKindAction,
		EventKindHelper,
		EventKindHelper,
		EventKindHelper,
	}, kinds)

	var firstPayload struct {
		Role  string           `json:"role"`
		Parts []map[string]any `json:"parts"`
	}
	require.NoError(t, json.Unmarshal(fake.events[thread.ID][0].Payload, &firstPayload))
	require.Equal(t, "user", firstPayload.Role)
	require.Equal(t, "Run the deploy", firstPayload.Parts[0]["text"])
}

// TestSweepStaleRunsSettlesDeadCloudRun proves the fallback sweep settles a
// dead run on a backend that does not return lease fields, while a live run
// stays running.
func TestSweepStaleRunsSettlesDeadCloudRun(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	owner := fake.start(t)
	writer := NewCloudWriter(owner, "cloud-box", "deca-2.6-mini")
	writer.SetLease(20*time.Millisecond, 50*time.Millisecond)
	ctx := context.Background()
	thread, minted, err := writer.StartTurn(ctx, testProject, "Long deploy", "")
	require.NoError(t, err)
	require.NoError(t, writer.Heartbeat(ctx))

	// A live run with a fresh lease is left alone.
	settled, err := SweepStaleRuns(ctx, owner, testProject, time.Minute, time.Now())
	require.NoError(t, err)
	require.Empty(t, settled)

	snapshot, err := owner.GetThread(ctx, thread.ID, 0)
	require.NoError(t, err)
	require.Equal(t, RunRunning, snapshot.Runs[0].State)

	// No further heartbeats: after the lease expires the sweep fails it.
	settled, err = SweepStaleRuns(ctx, owner, testProject, 50*time.Millisecond, time.Now().Add(time.Second))
	require.NoError(t, err)
	require.Len(t, settled, 1)
	require.Equal(t, minted.Run.ID, settled[0].RunID)
	require.Equal(t, RunFailed, settled[0].State)

	snapshot, err = owner.GetThread(ctx, thread.ID, 0)
	require.NoError(t, err)
	require.Equal(t, RunFailed, snapshot.Runs[0].State)
	require.NotEmpty(t, snapshot.Runs[0].EndedAt)
}

// TestCloudWriterKilledMidRunIsSwept starts a real child process that
// writes a cloud run and heartbeats, kills it while the run is active, and
// proves the run does not stay stuck as running after the lease expires.
// A lease-aware backend fails it on a plain read; a fallback backend is
// settled by SweepStaleRuns. It uses the in-memory stand-in by default, or
// a local backend when STAR_CLOUD_WRITER_BACKEND_URL is set.
func TestCloudWriterKilledMidRunIsSwept(t *testing.T) {
	t.Parallel()

	baseURL := envOr("STAR_CLOUD_WRITER_BACKEND_URL", "")
	session := envOr("STAR_CLOUD_WRITER_SESSION", "")
	apiKey := envOr("STAR_CLOUD_WRITER_API_KEY", "")
	if baseURL == "" {
		fake := newFakeAPI(t)
		server := httptest.NewServer(fake)
		t.Cleanup(server.Close)
		baseURL, session, apiKey = server.URL, fake.session, fake.apiKey
	}
	owner := NewClient(baseURL, session, apiKey)
	ctx := context.Background()

	cmd, stdout, stderr := startCloudWriterChild(t, baseURL, session, apiKey)
	line := readChildReady(t, stdout, stderr, cmd)
	threadID, runID := parseChildReady(t, line)
	title := parseChildReadyTitle(line)

	// The child wrote the thread, run, message and at least one heartbeat.
	before, err := owner.GetThread(ctx, threadID, 100)
	require.NoError(t, err)
	require.Equal(t, "cloud", before.Thread.Source)
	require.Equal(t, testProject, before.Thread.ProjectKey)
	require.Equal(t, title, before.Thread.Title)
	require.Len(t, before.Runs, 1)
	require.Equal(t, runID, before.Runs[0].ID)
	require.Equal(t, RunRunning, before.Runs[0].State)
	require.NotEmpty(t, before.Events)
	var sawMessage bool
	for _, event := range before.Events {
		if event.Kind == EventKindMessage {
			sawMessage = true
		}
		require.NotEqual(t, EventKindHeartbeat, event.Kind, "a heartbeat writes no thread event")
	}
	require.True(t, sawMessage, "the killed run wrote its message event")
	leaseAware := before.Runs[0].HasLease()

	require.NoError(t, cmd.Process.Kill())
	_ = cmd.Wait()

	// The lease in the child is 400ms; wait past it.
	time.Sleep(700 * time.Millisecond)

	var after Snapshot
	if leaseAware {
		// The heartbeat route takes whole seconds, so a 400ms test lease
		// becomes a 1 second server lease. Wait past that.
		time.Sleep(1200 * time.Millisecond)
		// The backend returns the lease fields and sweeps the dead run on
		// a plain read. No client sweep runs first.
		after, err = owner.GetThread(ctx, threadID, 100)
		require.NoError(t, err)
		require.Len(t, after.Runs, 1)
		require.Equal(t, RunFailed, after.Runs[0].State)
		require.NotEmpty(t, after.Runs[0].EndedAt)
		// A later fallback sweep leaves it alone: the backend owns it.
		settled, err := SweepStaleRuns(ctx, owner, testProject, 250*time.Millisecond, time.Now())
		require.NoError(t, err)
		for _, item := range settled {
			require.NotEqual(t, runID, item.RunID)
		}
	} else {
		settled, err := SweepStaleRuns(ctx, owner, testProject, 250*time.Millisecond, time.Now())
		require.NoError(t, err)
		found := false
		for _, item := range settled {
			if item.RunID == runID {
				found = true
				require.Equal(t, RunFailed, item.State)
			}
		}
		require.True(t, found, "the dead run was settled by the stale sweep")

		after, err = owner.GetThread(ctx, threadID, 100)
		require.NoError(t, err)
		require.Len(t, after.Runs, 1)
		require.Equal(t, RunFailed, after.Runs[0].State)
		require.NotEmpty(t, after.Runs[0].EndedAt)
	}

	// Star reads the same failed run and does not treat it as active.
	recorder := NewRecorder(t.TempDir(), "", "cloud-box")
	recorder.UseClient(owner, testProject)
	work, active, err := recorder.ActiveRun(ctx, threadID)
	require.NoError(t, err)
	require.False(t, active)
	require.Equal(t, runID, work.RunID)
	require.Equal(t, RunFailed, work.State)
	require.NotEmpty(t, work.EndedAt)
}

// TestSweepStaleRunsTrustsBackendLeaseFields proves the fallback sweep
// skips a run whose backend returns lease fields, even when its lease is
// long expired: the backend's own read-time sweep decides that run.
func TestSweepStaleRunsTrustsBackendLeaseFields(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	owner := fake.start(t)
	ctx := context.Background()
	thread, err := owner.CreateThread(ctx, testProject, "cloud", "Backend sweeps")
	require.NoError(t, err)
	minted, err := owner.CreateRun(ctx, thread.ID, "cloud-box", "deca-2.6-mini")
	require.NoError(t, err)
	expired := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339Nano)
	fake.mu.Lock()
	run := fake.runs[minted.Run.ID]
	run.State = RunRunning
	run.LastHeartbeatAt = expired
	run.LeaseExpiresAt = expired
	run.LeaseSeconds = 60
	fake.runs[run.ID] = run
	fake.mu.Unlock()

	settled, err := SweepStaleRuns(ctx, owner, testProject, time.Minute, time.Now())
	require.NoError(t, err)
	require.Empty(t, settled, "a lease-aware run is left to the backend sweep")

	snapshot, err := owner.GetThread(ctx, thread.ID, 0)
	require.NoError(t, err)
	require.Len(t, snapshot.Runs, 1)
	require.Equal(t, RunRunning, snapshot.Runs[0].State)
	require.Equal(t, expired, snapshot.Runs[0].LastHeartbeatAt)
	require.Equal(t, expired, snapshot.Runs[0].LeaseExpiresAt)
	require.Equal(t, 60, snapshot.Runs[0].LeaseSeconds)
}

// TestLastActivityForRunUsesLeaseFields covers a backend that returns the
// run lease on reads: a fresh heartbeat keeps a run alive even when its last
// event is older than the sweep ttl.
func TestLastActivityForRunUsesLeaseFields(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	old := now.Add(-2 * time.Minute)
	recent := now.Add(-5 * time.Second)
	run := Run{
		StartedAt:       old.Format(time.RFC3339Nano),
		LastHeartbeatAt: recent.Format(time.RFC3339Nano),
		LeaseExpiresAt:  recent.Add(time.Minute).Format(time.RFC3339Nano),
		LeaseSeconds:    60,
	}
	got, ok := lastActivityForRun(run, Snapshot{})
	require.True(t, ok)
	require.WithinDuration(t, recent, got, time.Second)
}

func envOr(name, fallback string) string {
	if value := getenv(name); value != "" {
		return value
	}
	return fallback
}
