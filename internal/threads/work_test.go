package threads

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// memStore is the smallest message store an import needs.
type memStore struct {
	mu        sync.Mutex
	bySession map[string][]message.Message
	next      int
}

func newMemStore() *memStore {
	return &memStore{bySession: map[string][]message.Message{}}
}

func (s *memStore) List(_ context.Context, sessionID string) ([]message.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]message.Message{}, s.bySession[sessionID]...), nil
}

func (s *memStore) Create(_ context.Context, sessionID string, params message.CreateMessageParams) (message.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	msg := message.Message{ID: fmt.Sprintf("local-%d", s.next), SessionID: sessionID, Role: params.Role, Parts: params.Parts, Model: params.Model, Provider: params.Provider}
	s.bySession[sessionID] = append(s.bySession[sessionID], msg)
	return msg, nil
}

func (s *memStore) count(sessionID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bySession[sessionID])
}

// TestCloudWorkListsRunsWithStateAndActivity checks the list a reopened
// app shows: every cloud run, its state, and the time of its last event,
// with local threads left out.
func TestCloudWorkListsRunsWithStateAndActivity(t *testing.T) {
	t.Parallel()
	f := newFakeAPI(t)
	client := f.start(t)
	ctx := context.Background()
	project := "github.com/genlabsai/star"

	cloud, err := client.CreateThread(ctx, project, "cloud", "Fix the build on the cloud")
	require.NoError(t, err)
	local, err := client.CreateThread(ctx, project, "local", "Local work")
	require.NoError(t, err)

	running, err := client.CreateRun(ctx, cloud.ID, "box", "deca-2.6-mini")
	require.NoError(t, err)
	_, err = client.PatchRun(ctx, running.Run.ID, RunRunning)
	require.NoError(t, err)
	finished, err := client.CreateRun(ctx, cloud.ID, "box", "deca-2.6-mini")
	require.NoError(t, err)
	_, err = client.PatchRun(ctx, finished.Run.ID, RunDone)
	require.NoError(t, err)
	// A local turn is in the account too, but it is not cloud work.
	other, err := client.CreateRun(ctx, local.ID, "box", "deca-2.6-mini")
	require.NoError(t, err)
	_, err = client.PatchRun(ctx, other.Run.ID, RunDone)
	require.NoError(t, err)

	// The thread carries when it last changed, and the run carries the
	// lease fields the backend returns on reads.
	heartbeat := "2026-12-11T09:59:30+00:00"
	expires := "2026-12-11T10:00:30+00:00"
	f.mu.Lock()
	stored := f.threads[cloud.ID]
	stored.LastEventAt = "2026-12-11T10:00:00+00:00"
	f.threads[cloud.ID] = stored
	leaseRun := f.runs[running.Run.ID]
	leaseRun.LastHeartbeatAt = heartbeat
	leaseRun.LeaseExpiresAt = expires
	leaseRun.LeaseSeconds = 60
	f.runs[running.Run.ID] = leaseRun
	f.mu.Unlock()

	recorder := NewRecorder(t.TempDir(), "", "box")
	recorder.UseClient(client, project)
	work, err := recorder.CloudWork(ctx)
	require.NoError(t, err)
	require.Len(t, work, 2)

	states := map[string]bool{}
	for _, item := range work {
		require.Equal(t, cloud.ID, item.ThreadID)
		require.Equal(t, "Fix the build on the cloud", item.Title)
		require.False(t, item.LastActiveTime().IsZero())
		states[item.State] = true
	}
	require.True(t, states[RunRunning])
	require.True(t, states[RunDone])

	for _, item := range work {
		if item.State == RunRunning {
			require.True(t, item.Active())
			require.Equal(t, "running", item.StateLabel())
			require.Equal(t, heartbeat, item.LastHeartbeatAt)
			require.Equal(t, expires, item.LeaseExpiresAt)
			require.Equal(t, 60, item.LeaseSeconds)
		} else {
			require.False(t, item.Active())
			require.Equal(t, "finished", item.StateLabel())
		}
	}
}

// TestImportThreadReadsATurnTheStoreMisses is the reopen case: the cloud
// recorded a turn while the app was closed, and opening it once writes
// every step into the local transcript, once.
func TestImportThreadReadsATurnTheStoreMisses(t *testing.T) {
	t.Parallel()
	f := newFakeAPI(t)
	client := f.start(t)
	ctx := context.Background()
	project := "github.com/genlabsai/star"

	thread, err := client.CreateThread(ctx, project, "cloud", "Cloud turn")
	require.NoError(t, err)
	user := message.Message{ID: "cloud-user", SessionID: "local-session", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "build the thing"}}}
	step := message.Message{ID: "cloud-step-1", SessionID: "local-session", Role: message.Assistant, Parts: []message.ContentPart{
		message.TextContent{Text: "I will run the tests."},
		message.ToolCall{ID: "call-1", Name: "bash", Input: `{"command":"go test ./..."}`, Finished: true},
	}}
	result := message.Message{ID: "cloud-result-1", SessionID: "local-session", Role: message.Tool, Parts: []message.ContentPart{
		message.ToolResult{ToolCallID: "call-1", Name: "bash", Content: "ok"},
	}}
	final := message.Message{ID: "cloud-step-2", SessionID: "local-session", Role: message.Assistant, Parts: []message.ContentPart{
		message.TextContent{Text: "The tests pass."},
	}}
	_, err = client.AppendEvents(ctx, thread.ID, []OutgoingEvent{
		{Sequence: 1, Kind: EventKindMessage, Payload: MessagePayload(user)},
		{Sequence: 2, Kind: EventKindMessage, Payload: MessagePayload(step)},
		{Sequence: 3, Kind: EventKindMessage, Payload: MessagePayload(result)},
		{Sequence: 4, Kind: EventKindMessage, Payload: MessagePayload(final)},
	})
	require.NoError(t, err)

	dataDir := t.TempDir()
	recorder := NewRecorder(dataDir, "", "box")
	recorder.UseClient(client, project)
	store := newMemStore()

	imported, err := recorder.ImportThread(ctx, store, "local-session", thread.ID)
	require.NoError(t, err)
	require.Equal(t, 4, imported)
	require.Equal(t, 4, store.count("local-session"))

	// Reading the record again changes nothing.
	imported, err = recorder.ImportThread(ctx, store, "local-session", thread.ID)
	require.NoError(t, err)
	require.Zero(t, imported)
	require.Equal(t, 4, store.count("local-session"))

	// The cursor points at the record's newest sequence, so a step that
	// arrives later is the only thing the next read imports.
	_, err = client.AppendEvents(ctx, thread.ID, []OutgoingEvent{
		{Sequence: 5, Kind: EventKindMessage, Payload: MessagePayload(message.Message{ID: "cloud-step-3", SessionID: "local-session", Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "Pushed it."}}})},
	})
	require.NoError(t, err)

	imported, err = recorder.ImportThread(ctx, store, "local-session", thread.ID)
	require.NoError(t, err)
	require.Equal(t, 1, imported)
	require.Equal(t, 5, store.count("local-session"))

	messages, err := store.List(ctx, "local-session")
	require.NoError(t, err)
	require.Equal(t, message.User, messages[0].Role)
	require.Equal(t, "build the thing", messages[0].Parts[0].(message.TextContent).Text)
	require.IsType(t, message.ToolResult{}, messages[2].Parts[0])
	require.Equal(t, "The tests pass.", messages[3].Parts[0].(message.TextContent).Text)
}

// TestImportThreadUsesRunModelWhenMessageHasNone covers older account
// records: the message payload carries no model, but the thread's run
// record names it, so the imported turn shows the real model.
func TestImportThreadUsesRunModelWhenMessageHasNone(t *testing.T) {
	t.Parallel()
	f := newFakeAPI(t)
	client := f.start(t)
	ctx := context.Background()
	project := "github.com/genlabsai/star"

	thread, err := client.CreateThread(ctx, project, "cloud", "Cloud turn")
	require.NoError(t, err)
	_, err = client.CreateRun(ctx, thread.ID, "box", "deca-2.6-mini")
	require.NoError(t, err)
	step := message.Message{ID: "cloud-step", SessionID: "sess", Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "Done."}}}
	_, err = client.AppendEvents(ctx, thread.ID, []OutgoingEvent{{Sequence: 1, Kind: EventKindMessage, Payload: MessagePayload(step)}})
	require.NoError(t, err)
	snap, err := client.GetThread(ctx, thread.ID, 10)
	require.NoError(t, err)
	require.Len(t, snap.Runs, 1)
	require.Equal(t, "deca-2.6-mini", snap.Runs[0].Model)

	store := newMemStore()
	recorder := NewRecorder(t.TempDir(), "", "box")
	recorder.UseClient(client, project)
	imported, err := recorder.ImportThread(ctx, store, "sess", thread.ID)
	require.NoError(t, err)
	require.Equal(t, 1, imported)
	messages, err := store.List(ctx, "sess")
	require.NoError(t, err)
	require.Len(t, messages, 1)
	require.Equal(t, "deca-2.6-mini", messages[0].Model)
}

// TestImportThreadSkipsAStepTheLocalStoreAlreadyHas keeps a live-watched
// turn from appearing twice: the local copy of a step is the same
// message the record holds.
func TestImportThreadSkipsAStepTheLocalStoreAlreadyHas(t *testing.T) {
	t.Parallel()
	f := newFakeAPI(t)
	client := f.start(t)
	ctx := context.Background()
	project := "github.com/genlabsai/star"

	thread, err := client.CreateThread(ctx, project, "cloud", "Cloud turn")
	require.NoError(t, err)
	step := message.Message{ID: "cloud-step", SessionID: "sess", Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "Already on this laptop."}}}
	_, err = client.AppendEvents(ctx, thread.ID, []OutgoingEvent{{Sequence: 1, Kind: EventKindMessage, Payload: MessagePayload(step)}})
	require.NoError(t, err)

	store := newMemStore()
	// The live stream already wrote this step locally, under a local id.
	_, err = store.Create(ctx, "sess", message.CreateMessageParams{
		Role:  message.Assistant,
		Parts: []message.ContentPart{message.TextContent{Text: "Already on this laptop."}, message.Finish{Reason: message.FinishReasonEndTurn}},
	})
	require.NoError(t, err)

	recorder := NewRecorder(t.TempDir(), "", "box")
	recorder.UseClient(client, project)
	imported, err := recorder.ImportThread(ctx, store, "sess", thread.ID)
	require.NoError(t, err)
	require.Zero(t, imported)
	require.Equal(t, 1, store.count("sess"))
}

// TestSessionForThreadFindsTheCursor is how a cloud run, listed from the
// account, finds the session that shows it.
func TestSessionForThreadFindsTheCursor(t *testing.T) {
	t.Parallel()
	recorder := NewRecorder(t.TempDir(), "", "box")
	require.NoError(t, recorder.BindThread("session-abc", "thread-123", "cloud"))
	require.Equal(t, "session-abc", recorder.SessionForThread("thread-123"))
	require.Equal(t, "thread-123", recorder.ThreadIDFor("session-abc"))
	require.Empty(t, recorder.SessionForThread("thread-other"))
}
