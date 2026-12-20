package threads

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

const testProject = "github.com/genlabsai/star"

// stubMessages is a message store that keeps messages in memory, so the
// wrapper is tested without SQLite.
type stubMessages struct {
	message.Service
	created []message.Message
}

func (s *stubMessages) Create(_ context.Context, sessionID string, params message.CreateMessageParams) (message.Message, error) {
	msg := message.Message{
		ID:        fmt.Sprintf("msg-%d", len(s.created)+1),
		SessionID: sessionID,
		Role:      params.Role,
		Parts:     params.Parts,
		CreatedAt: time.Now().UnixMilli(),
	}
	s.created = append(s.created, msg)
	return msg, nil
}

func (s *stubMessages) Update(_ context.Context, msg message.Message) error {
	for i := range s.created {
		if s.created[i].ID == msg.ID {
			s.created[i] = msg
		}
	}
	return nil
}

func newTestRecorder(t *testing.T, fake *fakeAPI) (*Recorder, *Client) {
	t.Helper()
	client := fake.start(t)
	recorder := NewRecorder(t.TempDir(), "", "box-1")
	recorder.UseClient(client, testProject)
	return recorder, client
}

// TestMessageAppendsAsTheTurnRuns is the append path: the user's message
// lands in the thread as it is created, not when the turn ends.
func TestMessageAppendsAsTheTurnRuns(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, _ := newTestRecorder(t, fake)
	service := WrapMessages(&stubMessages{}, recorder)

	_, err := service.Create(context.Background(), "sess-1", message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: "ship the retry"}},
	})
	require.NoError(t, err)
	require.NoError(t, recorder.Flush(context.Background(), "sess-1"))

	threadID := recorder.ThreadID(context.Background(), "sess-1")
	require.NotEmpty(t, threadID)
	require.Len(t, fake.events[threadID], 1, "the event exists before the turn ends")
	var payload struct {
		Role  string           `json:"role"`
		Parts []map[string]any `json:"parts"`
	}
	require.NoError(t, json.Unmarshal(fake.events[threadID][0].Payload, &payload))
	require.Equal(t, "user", payload.Role)
	require.Equal(t, "ship the retry", payload.Parts[0]["text"])

	// The turn started a run in the same thread.
	require.NotEmpty(t, recorder.RunID("sess-1"))
	require.Equal(t, RunRunning, recorder.RunState("sess-1"))
}

// TestRepeatedTerminalUpdateDoesNotDuplicate covers the "never duplicate"
// rule on the message path: the same finished message is appended once.
func TestRepeatedTerminalUpdateDoesNotDuplicate(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, _ := newTestRecorder(t, fake)
	service := WrapMessages(&stubMessages{}, recorder)

	assistant, err := service.Create(context.Background(), "sess-1", message.CreateMessageParams{
		Role: message.Assistant,
	})
	require.NoError(t, err)

	assistant.Parts = []message.ContentPart{
		message.TextContent{Text: "done"},
		message.Finish{Reason: message.FinishReasonEndTurn},
	}
	require.NoError(t, service.Update(context.Background(), assistant))
	require.NoError(t, service.Update(context.Background(), assistant))
	require.NoError(t, recorder.Flush(context.Background(), "sess-1"))

	threadID := recorder.ThreadID(context.Background(), "sess-1")
	require.Len(t, fake.events[threadID], 1, "one message, one event")
}

// TestReloadRebuildsTheTranscriptFromEvents appends messages, then reads
// them back through a fresh recorder, as a reload does.
func TestReloadRebuildsTheTranscriptFromEvents(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	dataDir := t.TempDir()
	client := fake.start(t)
	recorder := NewRecorder(dataDir, "", "box-1")
	recorder.UseClient(client, testProject)

	ctx := context.Background()
	user := message.Message{ID: "m1", SessionID: "sess-1", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "what changed?"}}}
	assistant := message.Message{ID: "m2", SessionID: "sess-1", Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "the retry"}}}
	require.NoError(t, recorder.Append(ctx, "sess-1", EventKindMessage, MessagePayload(user)))
	require.NoError(t, recorder.Append(ctx, "sess-1", EventKindMessage, MessagePayload(assistant)))

	reloaded := NewRecorder(dataDir, "", "box-1")
	reloaded.UseClient(client, testProject)
	entries, err := reloaded.Transcript(ctx, "sess-1", 0)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	require.Equal(t, "user", entries[0].Role)
	require.Equal(t, "what changed?", entries[0].Text())
	require.Equal(t, "assistant", entries[1].Role)
	require.Equal(t, "the retry", entries[1].Text())

	// The reload adopts the same account thread instead of making one.
	require.Len(t, fake.threads, 1)
	require.Equal(t, entries[1].Sequence, int64(2))
}

// TestStaleSequenceRetriesOnceAndDuplicatesNothing writes past the cursor
// from another writer, then proves the 409 is retried at the sequence the
// server named: one retry, no gap, no duplicate.
func TestStaleSequenceRetriesOnceAndDuplicatesNothing(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, client := newTestRecorder(t, fake)
	ctx := context.Background()

	first := message.Message{ID: "m1", SessionID: "sess-1", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "first"}}}
	second := message.Message{ID: "m2", SessionID: "sess-1", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "second"}}}
	require.NoError(t, recorder.Append(ctx, "sess-1", EventKindMessage, MessagePayload(first)))
	require.NoError(t, recorder.Append(ctx, "sess-1", EventKindMessage, MessagePayload(second)))

	threadID := recorder.ThreadID(ctx, "sess-1")

	// Another machine appends at sequence 3. This recorder still believes
	// the newest sequence is 2.
	other, err := client.AppendEvents(ctx, threadID, []OutgoingEvent{{
		Sequence: 3,
		Kind:     EventKindMessage,
		Payload:  map[string]any{"message_id": "cloud-1", "role": "user", "parts": []map[string]any{{"type": "text", "text": "from the cloud"}}},
	}})
	require.NoError(t, err)
	require.Equal(t, int64(3), other.LastSequence)

	third := message.Message{ID: "m3", SessionID: "sess-1", Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "local reply"}}}
	require.NoError(t, recorder.Append(ctx, "sess-1", EventKindMessage, MessagePayload(third)))
	require.Equal(t, 1, fake.stales, "the append was refused once as stale")

	sequences := []int64{}
	texts := map[string]int{}
	for _, event := range fake.events[threadID] {
		sequences = append(sequences, event.Sequence)
		var payload struct {
			Parts []map[string]any `json:"parts"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		for _, part := range payload.Parts {
			if text, ok := part["text"].(string); ok {
				texts[text]++
			}
		}
	}
	require.Equal(t, []int64{1, 2, 3, 4}, sequences, "no gap and no second copy of the retried event")
	require.Equal(t, 1, texts["local reply"], "the retried event lands exactly once")

	// The cursor recovered, so the next append continues at 5.
	fourth := message.Message{ID: "m4", SessionID: "sess-1", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "after the retry"}}}
	require.NoError(t, recorder.Append(ctx, "sess-1", EventKindMessage, MessagePayload(fourth)))
	require.Equal(t, int64(5), fake.events[threadID][len(fake.events[threadID])-1].Sequence)
	require.Equal(t, 1, fake.stales, "only the first append needed the retry")
}

// TestEveryRunStateTransition drives one run through created, running,
// waiting, running and each final state.
func TestEveryRunStateTransition(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, _ := newTestRecorder(t, fake)
	ctx := context.Background()

	recorder.TurnStarted(ctx, "done-session", "deca-2.5-pro")
	runID := recorder.RunID("done-session")
	require.NotEmpty(t, runID)
	require.Equal(t, RunRunning, recorder.RunState("done-session"))

	recorder.RunWaiting(ctx, "done-session")
	require.Equal(t, RunWaiting, recorder.RunState("done-session"))
	recorder.RunRunning(ctx, "done-session")
	require.Equal(t, RunRunning, recorder.RunState("done-session"))
	recorder.FinishRun(ctx, "done-session", "", false)
	require.Equal(t, RunDone, recorder.RunState("done-session"))

	// The next prompt is a new turn, so it is a new run in the same thread.
	recorder.TurnStarted(ctx, "done-session", "deca-2.5-pro")
	require.NotEqual(t, runID, recorder.RunID("done-session"))
	require.Equal(t, RunRunning, recorder.RunState("done-session"))
	recorder.FinishRun(ctx, "done-session", "", false)

	recorder.TurnStarted(ctx, "failed-session", "deca-2.5-pro")
	recorder.FinishRun(ctx, "failed-session", "provider exploded", false)
	require.Equal(t, RunFailed, recorder.RunState("failed-session"))

	recorder.TurnStarted(ctx, "stopped-session", "deca-2.5-pro")
	recorder.FinishRun(ctx, "stopped-session", "context canceled", true)
	require.Equal(t, RunStopped, recorder.RunState("stopped-session"))

	require.Equal(t, []string{RunCreated, RunRunning, RunWaiting, RunRunning, RunDone}, fake.history[runID])
	require.Equal(t, []string{RunCreated, RunRunning, RunDone}, fake.history[recorder.RunID("done-session")])
	for _, id := range []string{"failed-session", "stopped-session"} {
		states := fake.history[recorder.RunID(id)]
		require.Equal(t, RunCreated, states[0])
		require.Equal(t, RunRunning, states[1])
	}
}

// TestRunsViewListsTheAccountRuns is the GET /deca/v1/runs data path.
func TestRunsViewListsTheAccountRuns(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, _ := newTestRecorder(t, fake)
	ctx := context.Background()

	recorder.TurnStarted(ctx, "sess-1", "model-a")
	recorder.FinishRun(ctx, "sess-1", "", false)
	recorder.TurnStarted(ctx, "sess-2", "model-b")

	all, err := recorder.Runs(ctx, "", "")
	require.NoError(t, err)
	require.Len(t, all, 2)

	waiting, err := recorder.Runs(ctx, RunRunning, "")
	require.NoError(t, err)
	require.Len(t, waiting, 1)
	require.Equal(t, "model-b", waiting[0].Model)
	require.Equal(t, "box-1", waiting[0].Machine)
}

// TestCloudRunUsesItsMintedToken checks the cloud path: the run is created
// with the user credential and the machine gets a deca_run_ token that
// reaches only that thread.
func TestCloudRunUsesItsMintedToken(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, client := newTestRecorder(t, fake)
	ctx := context.Background()

	threadID, runID, token := recorder.StartCloudRun(ctx, "sess-1", "deca-2.5-pro")
	require.NotEmpty(t, threadID)
	require.NotEmpty(t, runID)
	require.True(t, len(token) > len(RunTokenPrefix))
	require.Equal(t, RunTokenPrefix, token[:len(RunTokenPrefix)])
	require.Equal(t, RunRunning, recorder.RunState("sess-1"))

	machine := client.WithRunToken(token, threadID)
	_, err := machine.AppendEvents(ctx, threadID, []OutgoingEvent{{
		Sequence: 1,
		Kind:     EventKindMessage,
		Payload:  map[string]any{"message_id": "cloud-1", "role": "assistant", "parts": []map[string]any{{"type": "text", "text": "from the runner"}}},
	}})
	require.NoError(t, err, "the token appends to its own thread")

	_, err = machine.ListThreads(ctx, testProject, "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "only valid for its own thread")
	_, err = machine.CreateThread(ctx, testProject, "local", "")
	require.Error(t, err, "a run token cannot create a thread")

	// The run the token belongs to keeps its final state with no client.
	recorder.FinishRun(ctx, "sess-1", "", false)
	require.Equal(t, RunDone, recorder.RunState("sess-1"))
}

// TestSignedOutKeepsTodayBehaviour: no credential means no network call,
// no error, and the local transcript is untouched.
func TestSignedOutKeepsTodayBehaviour(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("CRUSH_GLOBAL_CONFIG", filepath.Join(home, "config", "crush"))
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("DECA_API_KEY", "")

	fake := newFakeAPI(t)
	server := fake.start(t)
	_ = server

	recorder := NewRecorder(t.TempDir(), "", "box-1")
	require.NoError(t, recorder.Attach(context.Background()))
	require.False(t, recorder.SignedIn())

	ctx := context.Background()
	require.NoError(t, recorder.Append(ctx, "sess-1", EventKindMessage, map[string]any{"role": "user"}))
	recorder.AppendAsync("sess-1", EventKindMessage, nil)
	require.NoError(t, recorder.Flush(ctx, "sess-1"))
	recorder.TurnStarted(ctx, "sess-1", "m")
	recorder.RunWaiting(ctx, "sess-1")
	recorder.FinishRun(ctx, "sess-1", "", false)

	entries, err := recorder.Transcript(ctx, "sess-1", 0)
	require.NoError(t, err)
	require.Empty(t, entries)
	runs, err := recorder.Runs(ctx, "", "")
	require.NoError(t, err)
	require.Empty(t, runs)
	require.Empty(t, recorder.ThreadID(ctx, "sess-1"))
	require.Zero(t, fake.requests, "signed out touches no network")

	// A message still goes into the local store with no error.
	service := WrapMessages(&stubMessages{}, recorder)
	_, err = service.Create(ctx, "sess-1", message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: "local only"}},
	})
	require.NoError(t, err)
	require.Zero(t, fake.requests)
}

// TestOverCapEventRecordsItsCut is the honest cut: an event over the
// 256 KiB limit is shortened, the record carries the sizes before and
// after plus what was cut, and the TUI is told the same line.
func TestOverCapEventRecordsItsCut(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, _ := newTestRecorder(t, fake)
	var notes []ShortenedNote
	recorder.OnShortened(func(note ShortenedNote) {
		notes = append(notes, note)
	})

	ctx := context.Background()
	long := strings.Repeat("a long answer. ", 40_000) // 600 KiB of text
	msg := message.Message{
		ID:        "m-long",
		SessionID: "sess-1",
		Role:      message.Assistant,
		Parts:     []message.ContentPart{message.TextContent{Text: long}},
	}
	require.NoError(t, recorder.Append(ctx, "sess-1", EventKindMessage, MessagePayload(msg)))

	threadID := recorder.ThreadID(ctx, "sess-1")
	require.Len(t, fake.events[threadID], 1, "the shortened event still lands")
	var payload struct {
		Shortened *Shortening      `json:"shortened"`
		Parts     []map[string]any `json:"parts"`
	}
	require.NoError(t, json.Unmarshal(fake.events[threadID][0].Payload, &payload))
	require.NotNil(t, payload.Shortened, "the cut is recorded")
	require.Equal(t, "message", payload.Shortened.What)
	require.Equal(t, maxPayloadBytes, payload.Shortened.LimitBytes)
	require.Greater(t, payload.Shortened.EventBytesBefore, maxPayloadBytes)
	require.Less(t, payload.Shortened.EventBytesAfter, payload.Shortened.EventBytesBefore)
	require.LessOrEqual(t, payload.Shortened.EventBytesAfter, maxPayloadBytes)
	require.Len(t, payload.Shortened.Cuts, 1)
	require.Equal(t, "message", payload.Shortened.Cuts[0].What)
	require.Greater(t, payload.Shortened.Cuts[0].BytesBefore, payload.Shortened.Cuts[0].BytesAfter)
	require.Contains(t, payload.Parts[0]["text"], "[truncated]")

	require.Len(t, notes, 1)
	require.Equal(t, "sess-1", notes[0].SessionID)
	require.Equal(t, "m-long", notes[0].MessageID)
	require.Contains(t, notes[0].Note, "shortened to fit the 256 KiB event limit")
	require.Contains(t, notes[0].Note, "->")
}

// TestUnderCapEventKeepsTodayShape: a normal event carries no shortening
// record and tells the TUI nothing.
func TestUnderCapEventKeepsTodayShape(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	recorder, _ := newTestRecorder(t, fake)
	var notes []ShortenedNote
	recorder.OnShortened(func(note ShortenedNote) {
		notes = append(notes, note)
	})

	msg := message.Message{ID: "m1", SessionID: "sess-1", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "ship the retry"}}}
	require.NoError(t, recorder.Append(context.Background(), "sess-1", EventKindMessage, MessagePayload(msg)))

	threadID := recorder.ThreadID(context.Background(), "sess-1")
	require.NotContains(t, string(fake.events[threadID][0].Payload), "shortened")
	require.Empty(t, notes)
}

// TestFitPayloadNamesWhatWasCut covers the labels a reader sees: a tool
// result is tool output, a write call is file content.
func TestFitPayloadNamesWhatWasCut(t *testing.T) {
	t.Parallel()

	payload := map[string]any{"message_id": "m", "parts": []map[string]any{
		{"type": "tool_result", "name": "bash", "content": strings.Repeat("x", 300*1024)},
	}}
	fitted, cut := fitPayload(payload)
	require.NotNil(t, cut)
	require.Equal(t, "bash output", cut.What)
	require.NotEmpty(t, fitted["shortened"])

	require.Equal(t, "file content", partWhat(map[string]any{"type": "tool_call", "name": "write"}))
	require.Equal(t, "message", partWhat(map[string]any{"type": "text"}))
}

// TestThreadCursorSurvivesReloadWithoutANewThread proves the cursor file is
// what keeps one conversation on one thread.
func TestThreadCursorSurvivesReloadWithoutANewThread(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	dataDir := t.TempDir()
	client := fake.start(t)
	ctx := context.Background()

	first := NewRecorder(dataDir, "", "box-1")
	first.UseClient(client, testProject)
	threadID := first.ThreadID(ctx, "sess-1")
	require.NotEmpty(t, threadID)

	path := filepath.Join(dataDir, indexDirName, "sess-1.json")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(data), threadID)

	second := NewRecorder(dataDir, "", "box-1")
	second.UseClient(client, testProject)
	require.Equal(t, threadID, second.ThreadID(ctx, "sess-1"))
	require.Len(t, fake.threads, 1)
}
