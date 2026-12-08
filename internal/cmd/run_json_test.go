package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/proto"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/runjson"
	"github.com/stretchr/testify/require"
)

// writeSSE sends one event on the fake server's event stream.
func writeSSE(t *testing.T, w http.ResponseWriter, typ pubsub.PayloadType, inner any) {
	t.Helper()
	raw, err := json.Marshal(inner)
	require.NoError(t, err)
	data, err := json.Marshal(pubsub.Payload{Type: typ, Payload: raw})
	require.NoError(t, err)
	_, _ = w.Write([]byte("data: " + string(data) + "\n\n"))
	w.(http.Flusher).Flush()
}

// runJSON runs runNonInteractive against the fake server and returns the
// writer's output.
func runJSON(t *testing.T, stream func(http.ResponseWriter, *http.Request, string), opts runjson.Options) (string, error) {
	t.Helper()
	c, _ := newRunServer(t, false, stream)
	ws := &proto.Workspace{ID: "w", Config: &config.Config{Options: &config.Options{}}}
	var out bytes.Buffer
	w := runjson.New(&out, opts)
	err := runNonInteractive(t.Context(), c, ws, "hi", "", "", "", true, "", false, w)
	return out.String(), err
}

// TestRunNonInteractiveJSONObject guards the single JSON object of --json
// on the client/server path.
func TestRunNonInteractiveJSONObject(t *testing.T) {
	t.Parallel()

	out, err := runJSON(t, runComplete(proto.RunComplete{MessageID: "m2", Text: "answer"}), runjson.Options{Mode: runjson.Object})
	require.NoError(t, err)

	var got runjson.Result
	require.NoError(t, json.Unmarshal([]byte(out), &got), "stdout must be one JSON object: %q", out)
	require.True(t, got.OK)
	require.Equal(t, "answer", got.Text)
	require.Equal(t, "s", got.SessionID)
	require.Equal(t, runjson.ExitSuccess, got.ExitCode)
	require.Equal(t, runjson.ReasonSuccess, got.ExitReason)
	require.Equal(t, 0, runjson.ExitCode(err))
}

// TestRunNonInteractiveJSONEventsOrder guards the order of the event
// stream: start, work, end.
func TestRunNonInteractiveJSONEventsOrder(t *testing.T) {
	t.Parallel()

	stream := func(w http.ResponseWriter, r *http.Request, runID string) {
		writeSSE(t, w, pubsub.PayloadTypeMessage, pubsub.Event[proto.Message]{
			Type: pubsub.UpdatedEvent,
			Payload: proto.Message{
				ID:        "m1",
				SessionID: "s",
				Role:      proto.Assistant,
				Parts: []proto.ContentPart{
					proto.TextContent{Text: "hi"},
					proto.Finish{Reason: proto.FinishReasonEndTurn},
				},
			},
		})
		runComplete(proto.RunComplete{MessageID: "m1", Text: "hi"})(w, r, runID)
	}

	out, err := runJSON(t, stream, runjson.Options{Mode: runjson.Events})
	require.NoError(t, err)

	var types []string
	var lines []map[string]any
	for _, raw := range bytes.Split(bytes.TrimSpace([]byte(out)), []byte("\n")) {
		var line map[string]any
		require.NoError(t, json.Unmarshal(raw, &line), "each line must be JSON: %q", raw)
		lines = append(lines, line)
		types = append(types, line["type"].(string))
	}
	require.Equal(t, []string{"start", "turn", "text", "end"}, types)
	require.EqualValues(t, 1, lines[1]["turn"])
	require.Equal(t, "hi", lines[2]["text"])
	require.Equal(t, true, lines[3]["result"].(map[string]any)["ok"])
}

// TestRunNonInteractiveMaxTurnsCapped guards that the turn cap stops a
// run that wants another turn, and reports exit code 4.
func TestRunNonInteractiveMaxTurnsCapped(t *testing.T) {
	t.Parallel()

	stream := func(w http.ResponseWriter, r *http.Request, runID string) {
		writeSSE(t, w, pubsub.PayloadTypeMessage, pubsub.Event[proto.Message]{
			Type: pubsub.UpdatedEvent,
			Payload: proto.Message{
				ID:        "m1",
				SessionID: "s",
				Role:      proto.Assistant,
				Parts: []proto.ContentPart{
					proto.ToolCall{ID: "c1", Name: "bash"},
					proto.Finish{Reason: proto.FinishReasonToolUse},
				},
			},
		})
		runComplete(proto.RunComplete{MessageID: "m2", Text: "partial"})(w, r, runID)
	}

	out, err := runJSON(t, stream, runjson.Options{Mode: runjson.Object, MaxTurns: 1})
	require.Error(t, err)
	require.Equal(t, runjson.ExitCapHit, runjson.ExitCode(err))

	var got runjson.Result
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.Equal(t, runjson.ExitCapHit, got.ExitCode)
	require.Equal(t, runjson.ReasonCapHit, got.ExitReason)
	require.Equal(t, runjson.LimitTurns, got.Limit.Kind)
	require.Equal(t, "partial", got.Text, "the partial answer must be kept")
}

// TestRunNonInteractiveMaxCostCapped guards that the spend cap stops the
// run and reports exit code 4.
func TestRunNonInteractiveMaxCostCapped(t *testing.T) {
	t.Parallel()

	stream := func(w http.ResponseWriter, r *http.Request, runID string) {
		writeSSE(t, w, pubsub.PayloadTypeSession, pubsub.Event[proto.Session]{
			Type:    pubsub.UpdatedEvent,
			Payload: proto.Session{ID: "s", Cost: 0.5},
		})
		runComplete(proto.RunComplete{MessageID: "m2", Text: "partial"})(w, r, runID)
	}

	out, err := runJSON(t, stream, runjson.Options{Mode: runjson.Object, MaxCostUSD: 0.1})
	require.Error(t, err)
	require.Equal(t, runjson.ExitCapHit, runjson.ExitCode(err))

	var got runjson.Result
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.Equal(t, runjson.ReasonCapHit, got.ExitReason)
	require.Equal(t, runjson.LimitCostUSD, got.Limit.Kind)
	require.InDelta(t, 0.5, got.CostUSD, 1e-9)
}

// TestRunNonInteractiveRefused guards that a denied tool call exits 2.
func TestRunNonInteractiveRefused(t *testing.T) {
	t.Parallel()

	stream := func(w http.ResponseWriter, r *http.Request, runID string) {
		writeSSE(t, w, pubsub.PayloadTypeMessage, pubsub.Event[proto.Message]{
			Type: pubsub.UpdatedEvent,
			Payload: proto.Message{
				ID:        "m1",
				SessionID: "s",
				Role:      proto.Tool,
				Parts: []proto.ContentPart{
					proto.ToolResult{
						ToolCallID: "c1",
						Name:       "edit",
						Content:    "User denied permission",
						IsError:    true,
					},
				},
			},
		})
		runComplete(proto.RunComplete{MessageID: "m2", Text: "stopped"})(w, r, runID)
	}

	out, err := runJSON(t, stream, runjson.Options{Mode: runjson.Object})
	require.Error(t, err)
	require.Equal(t, runjson.ExitRefused, runjson.ExitCode(err))

	var got runjson.Result
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.Equal(t, runjson.ReasonRefused, got.ExitReason)
}
