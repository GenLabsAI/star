package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/charmbracelet/crush/internal/agent/tools"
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
