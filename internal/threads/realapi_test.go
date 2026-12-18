package threads

// TestRealAPI runs the Go client against the real thread and run handlers
// from GenLabsAI/GenlabsAPI, served locally by
// artifacts/account-threads/serve_real_api.py. Only the database is a
// stand-in; the routes, auth, 409 body and run rules are the branch's own.
//
//	GENLABSAPI_ROOT=/path/to/GenlabsAPI python3 artifacts/account-threads/serve_real_api.py --port 8811 &
//	STAR_THREADS_API_URL=http://127.0.0.1:8811 go test ./internal/threads -run TestRealAPI -v
//
// Without STAR_THREADS_API_URL the test skips, so the normal suite stays
// offline.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

func realAPIClient(t *testing.T) *Client {
	t.Helper()
	base := os.Getenv("STAR_THREADS_API_URL")
	if base == "" {
		t.Skip("set STAR_THREADS_API_URL to the locally served GenlabsAPI branch")
	}
	return NewClient(base, "sid-real", "")
}

// TestRealAPIStaleRetryIsReal forces the 409 the way two machines do:
// another writer takes sequence 2, then this one appends at 2 and is
// refused. The recorder must re-read the named sequence and finish the
// transcript with no gap and no duplicate.
func TestRealAPIStaleRetryIsReal(t *testing.T) {
	client := realAPIClient(t)
	ctx := context.Background()
	project := "github.com/genlabsai/star"

	thread, err := client.CreateThread(ctx, project, "local", "real api proof")
	require.NoError(t, err)
	require.NotEmpty(t, thread.ID)

	first := message.Message{ID: "real-1", SessionID: "sess-real", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "first"}}}
	second := message.Message{ID: "real-2", SessionID: "sess-real", Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "second"}}}
	_, err = client.AppendEvents(ctx, thread.ID, []OutgoingEvent{{
		Sequence: 1, Kind: EventKindMessage, Payload: MessagePayload(first),
	}})
	require.NoError(t, err)

	// A second writer takes the next sequence, as a cloud machine would.
	_, err = client.AppendEvents(ctx, thread.ID, []OutgoingEvent{{
		Sequence: 2, Kind: EventKindMessage, Payload: MessagePayload(message.Message{ID: "cloud-1", SessionID: "sess-real", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "from the cloud"}}}),
	}})
	require.NoError(t, err)

	// A direct stale append is refused with the real 409 body.
	_, err = client.AppendEvents(ctx, thread.ID, []OutgoingEvent{{
		Sequence: 2, Kind: EventKindMessage, Payload: MessagePayload(first),
	}})
	var stale *StaleError
	require.ErrorAs(t, err, &stale)
	require.Equal(t, int64(2), stale.LastSequence)

	// Now the recorder, with a cursor that is one behind, appends and is
	// retried once by the real handler's 409.
	dataDir := t.TempDir()
	recorder := NewRecorder(dataDir, "", "real-box")
	recorder.UseClient(client, project)
	require.NoError(t, recorder.writeIndex("sess-real", index{
		ThreadID:     thread.ID,
		ProjectKey:   project,
		Source:       "local",
		LastSequence: 1,
	}))
	require.NoError(t, recorder.Append(ctx, "sess-real", EventKindMessage, MessagePayload(second)))

	snapshot, err := client.GetThread(ctx, thread.ID, 100)
	require.NoError(t, err)
	require.Equal(t, int64(3), snapshot.LastSequence)

	sequences := make([]int64, 0, len(snapshot.Events))
	texts := map[string]int{}
	for _, event := range snapshot.Events {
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
	require.Equal(t, []int64{1, 2, 3}, sequences)
	require.Equal(t, 1, texts["second"], "the retried event is written once")
}

// TestRealAPIRunsAndRunToken covers the run routes and the minted token
// against the same real handlers.
func TestRealAPIRunsAndRunToken(t *testing.T) {
	client := realAPIClient(t)
	ctx := context.Background()
	project := "github.com/genlabsai/star"

	thread, err := client.CreateThread(ctx, project, "cloud", "real run proof")
	require.NoError(t, err)

	minted, err := client.CreateRun(ctx, thread.ID, "real-box", "deca-2.5-pro")
	require.NoError(t, err)
	require.Equal(t, RunCreated, minted.Run.State)
	require.NotEmpty(t, minted.RunToken)
	require.Equal(t, RunTokenPrefix, minted.RunToken[:len(RunTokenPrefix)])
	require.NotEmpty(t, minted.RunExpiresAt)

	for _, state := range []string{RunRunning, RunWaiting, RunRunning, RunDone} {
		run, err := client.PatchRun(ctx, minted.Run.ID, state)
		require.NoError(t, err)
		require.Equal(t, state, run.State)
	}

	runs, err := client.ListRuns(ctx, RunDone, "real-box")
	require.NoError(t, err)
	require.NotEmpty(t, runs)

	// The minted token appends to its own thread and is refused elsewhere.
	machine := client.WithRunToken(minted.RunToken, thread.ID)
	_, err = machine.AppendEvents(ctx, thread.ID, []OutgoingEvent{{
		Sequence: 1, Kind: EventKindMessage, Payload: map[string]any{"message_id": "m1", "role": "assistant", "parts": []map[string]any{{"type": "text", "text": "from the runner"}}},
	}})
	require.NoError(t, err)

	other, err := client.CreateThread(ctx, project, "local", "other thread")
	require.NoError(t, err)
	_, err = machine.AppendEvents(ctx, other.ID, []OutgoingEvent{{
		Sequence: 1, Kind: EventKindMessage, Payload: map[string]any{"message_id": "m2"},
	}})
	require.Error(t, err)

	// The server refuses the token on the account list, and the client
	// refuses it before any request leaves.
	_, err = machine.ListThreads(ctx, project, "")
	require.Error(t, err)

	resp, err := http.Get(os.Getenv("STAR_THREADS_API_URL") + "/deca/v1/runs")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}
