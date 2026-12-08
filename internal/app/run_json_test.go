package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/runjson"
	"github.com/stretchr/testify/require"
)

// TestRunNonInteractiveJSONObjectLocal guards the single JSON object of
// --json on the default, in-process path.
func TestRunNonInteractiveJSONObjectLocal(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		require.NoError(t, streamReply(w, scriptedDelta{Role: "assistant", Content: "VERDICT: OK"}, "stop"))
	}))
	t.Cleanup(provider.Close)

	app := newRunTestApp(t, provider.URL)

	var out bytes.Buffer
	w := runjson.New(&out, runjson.Options{Mode: runjson.Object})
	err := app.RunNonInteractive(t.Context(), io.Discard, "go", "", "", "", true, "", false, w)
	require.NoError(t, err)

	var got runjson.Result
	require.NoError(t, json.Unmarshal(out.Bytes(), &got), "stdout must be one JSON object: %q", out.String())
	require.True(t, got.OK)
	require.Contains(t, got.Text, "VERDICT: OK")
	require.Equal(t, 1, got.Turns)
	require.NotEmpty(t, got.SessionID)
}

// TestReconcileFinalMessages guards the race the pty proof exposed: a run
// can finish before its last tool result reaches the event loop, so a
// refusal must still be found by reading the session afterwards.
func TestReconcileFinalMessages(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(provider.Close)
	app := newRunTestApp(t, provider.URL)

	ctx := t.Context()
	sess, err := app.Sessions.Create(ctx, "proof")
	require.NoError(t, err)
	assistant, err := app.Messages.Create(ctx, sess.ID, message.CreateMessageParams{
		Role: message.Assistant,
		Parts: []message.ContentPart{
			message.TextContent{},
			message.Finish{Reason: message.FinishReasonToolUse},
		},
	})
	require.NoError(t, err)
	toolMsg, err := app.Messages.Create(ctx, sess.ID, message.CreateMessageParams{
		Role: message.Tool,
		Parts: []message.ContentPart{
			message.ToolResult{
				ToolCallID: "c1",
				Name:       "bash",
				Content:    "User denied permission",
				IsError:    true,
			},
		},
	})
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		known map[string]struct{}
		want  int
		turns int
	}{
		{"new messages are counted", map[string]struct{}{}, runjson.ExitRefused, 1},
		{"history is ignored", map[string]struct{}{assistant.ID: {}, toolMsg.ID: {}}, runjson.ExitSuccess, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			w := runjson.New(&out, runjson.Options{Mode: runjson.Object})
			w.Start(sess.ID)
			var printed bool
			reconcileFinalMessages(ctx, app, w, sess.ID, tc.known, map[string]int{}, &printed)

			_, err := w.Finish(nil)
			if tc.want == runjson.ExitSuccess {
				require.NoError(t, err)
			} else {
				require.Equal(t, tc.want, runjson.ExitCode(err))
			}
			var got runjson.Result
			require.NoError(t, json.Unmarshal(out.Bytes(), &got))
			require.Equal(t, tc.turns, got.Turns)
		})
	}
}

// TestRunNonInteractiveMaxTurnsLocal guards that the turn cap stops the
// default, in-process path and exits with code 4.
func TestRunNonInteractiveMaxTurnsLocal(t *testing.T) {
	args, marshalErr := json.Marshal(tools.LSParams{Path: "."})
	require.NoError(t, marshalErr)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		require.NoError(t, streamReply(w, toolCallReply(tools.LSToolName, args), "tool_calls"))
	}))
	t.Cleanup(provider.Close)

	app := newRunTestApp(t, provider.URL)

	var out bytes.Buffer
	w := runjson.New(&out, runjson.Options{Mode: runjson.Object, MaxTurns: 1})
	err := app.RunNonInteractive(t.Context(), io.Discard, "go", "", "", "", true, "", false, w)
	require.Error(t, err, "output: %s", out.String())
	require.Equal(t, runjson.ExitCapHit, runjson.ExitCode(err), "output: %s", out.String())

	var got runjson.Result
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	require.Equal(t, runjson.ReasonCapHit, got.ExitReason)
	require.Equal(t, runjson.LimitTurns, got.Limit.Kind)
}
