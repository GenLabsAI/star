package threads

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// openDurableRecorder opens a recorder over the SQLite database in dataDir,
// as a new app process does on start.
func openDurableRecorder(t *testing.T, dataDir string, client *Client) *Recorder {
	t.Helper()
	conn, err := db.Connect(context.Background(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })
	recorder := NewRecorderWithConn(dataDir, "", "box-1", conn)
	recorder.UseClient(client, testProject)
	return recorder
}

// offlineClient answers every request with 503, so events stay queued.
func offlineClient(t *testing.T) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	return NewClient(server.URL, "sid-test", "")
}

func queuedMessage(sessionID, id, text string) map[string]any {
	return MessagePayload(message.Message{
		ID:        id,
		SessionID: sessionID,
		Role:      message.User,
		Parts:     []message.ContentPart{message.TextContent{Text: text}},
	})
}

func eventTexts(t *testing.T, events []Event) []string {
	t.Helper()
	texts := make([]string, 0, len(events))
	for _, event := range events {
		var payload struct {
			Parts []map[string]any `json:"parts"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		text, _ := payload.Parts[0]["text"].(string)
		texts = append(texts, text)
	}
	return texts
}

// TestDurableQueueSurvivesRestart queues an event while the account is
// unreachable, then starts a new recorder on the same database. The
// queued event is sent once, and the thread mapping survives as well.
func TestDurableQueueSurvivesRestart(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	good := fake.start(t)
	dataDir := t.TempDir()
	ctx := context.Background()

	first := openDurableRecorder(t, dataDir, offlineClient(t))
	require.Error(t, first.Append(ctx, "sess-1", EventKindMessage, queuedMessage("sess-1", "m1", "after restart")))

	second := openDurableRecorder(t, dataDir, good)
	require.NoError(t, second.Flush(ctx, "sess-1"))
	threadID := second.ThreadID(ctx, "sess-1")
	require.NotEmpty(t, threadID)
	require.Len(t, fake.events[threadID], 1)
	require.Equal(t, []string{"after restart"}, eventTexts(t, fake.events[threadID]))

	// The mapping is in SQLite, not the old per-machine cursor file.
	_, err := os.Stat(filepath.Join(dataDir, indexDirName, "sess-1.json"))
	require.ErrorIs(t, err, os.ErrNotExist)

	// Another restart adopts the same thread instead of creating one.
	third := openDurableRecorder(t, dataDir, good)
	require.Equal(t, threadID, third.ThreadID(ctx, "sess-1"))
	require.Len(t, fake.threads, 1)
}

// TestDurableQueueKeepsOrder queues three events offline, then starts a
// new recorder. They are sent in the order they were queued, with no gap.
func TestDurableQueueKeepsOrder(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	good := fake.start(t)
	dataDir := t.TempDir()
	ctx := context.Background()

	first := openDurableRecorder(t, dataDir, offlineClient(t))
	for i, text := range []string{"one", "two", "three"} {
		require.Error(t, first.Append(ctx, "sess-1", EventKindMessage, queuedMessage("sess-1", "m"+string(rune('1'+i)), text)))
	}

	second := openDurableRecorder(t, dataDir, good)
	require.NoError(t, second.Flush(ctx, "sess-1"))
	threadID := second.ThreadID(ctx, "sess-1")
	events := fake.events[threadID]
	require.Len(t, events, 3)
	sequences := make([]int64, 0, len(events))
	for _, event := range events {
		sequences = append(sequences, event.Sequence)
	}
	require.Equal(t, []int64{1, 2, 3}, sequences)
	require.Equal(t, []string{"one", "two", "three"}, eventTexts(t, events))
}

// TestDurableQueueNoDuplicateAfterAck sends a queued event after a
// restart, then restarts again. The acknowledged event is gone from the
// outbox and is not sent a second time.
func TestDurableQueueNoDuplicateAfterAck(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	good := fake.start(t)
	dataDir := t.TempDir()
	ctx := context.Background()

	first := openDurableRecorder(t, dataDir, offlineClient(t))
	require.Error(t, first.Append(ctx, "sess-1", EventKindMessage, queuedMessage("sess-1", "m1", "once")))

	second := openDurableRecorder(t, dataDir, good)
	require.NoError(t, second.Flush(ctx, "sess-1"))
	threadID := second.ThreadID(ctx, "sess-1")
	require.Len(t, fake.events[threadID], 1)

	third := openDurableRecorder(t, dataDir, good)
	require.NoError(t, third.Flush(ctx, "sess-1"))
	require.Len(t, fake.events[threadID], 1, "an acknowledged event is not sent again")
	require.Equal(t, []string{"once"}, eventTexts(t, fake.events[threadID]))
}

// TestDurableQueueAckBeforeRestartSendsNothing sends an event and gets
// its ack before the restart. The next start makes no network request.
func TestDurableQueueAckBeforeRestartSendsNothing(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	good := fake.start(t)
	dataDir := t.TempDir()
	ctx := context.Background()

	first := openDurableRecorder(t, dataDir, good)
	require.NoError(t, first.Append(ctx, "sess-1", EventKindMessage, queuedMessage("sess-1", "m1", "already sent")))
	threadID := first.ThreadID(ctx, "sess-1")
	require.Len(t, fake.events[threadID], 1)

	fake.mu.Lock()
	before := fake.requests
	fake.mu.Unlock()

	second := openDurableRecorder(t, dataDir, good)
	require.NoError(t, second.Flush(ctx, "sess-1"))

	fake.mu.Lock()
	after := fake.requests
	fake.mu.Unlock()
	require.Equal(t, before, after, "a session with nothing queued sends nothing on start")
	require.Len(t, fake.events[threadID], 1)
}
