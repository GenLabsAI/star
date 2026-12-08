package runjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestObjectShape pins the single JSON object of --json. The field list
// is part of the contract in docs/run-json.md; adding or renaming a
// field must update both.
func TestObjectShape(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	w := New(&buf, Options{Mode: Object})
	w.Start("sess-1")
	w.Text("all good")
	w.Turn("m1", false)
	w.ToolResult("m1", "c1", "bash", false, false)

	_, err := w.Finish(nil)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))

	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	require.Equal(t, []string{
		"cost_usd", "exit_code", "exit_reason", "ok", "session_id", "text", "turns",
	}, keys)

	require.Equal(t, true, got["ok"])
	require.Equal(t, "all good", got["text"])
	require.Equal(t, "sess-1", got["session_id"])
	require.Equal(t, "success", got["exit_reason"])
	require.EqualValues(t, 0, got["exit_code"])
	require.EqualValues(t, 1, got["turns"])
}

// TestEventStreamOrder pins the order of the --json-events stream: start,
// then work, then cap when a cap is hit, then end.
func TestEventStreamOrder(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	w := New(&buf, Options{Mode: Events, MaxTurns: 1})
	w.Start("sess-1")
	w.Text("partial")
	w.Turn("m1", true)
	w.ToolResult("m1", "c1", "bash", true, true)
	require.NotNil(t, w.Limit())

	_, err := w.Finish(nil)
	require.Error(t, err)
	require.Equal(t, ExitCapHit, ExitCode(err))

	lines := decodeLines(t, buf.Bytes())
	types := make([]string, len(lines))
	for i, line := range lines {
		types[i] = line["type"].(string)
	}
	require.Equal(t, []string{"start", "text", "turn", "tool", "cap", "end"}, types)

	require.Equal(t, "sess-1", lines[0]["session_id"])
	require.Equal(t, "partial", lines[1]["text"])
	require.EqualValues(t, 1, lines[2]["turn"])
	require.Equal(t, "bash", lines[3]["name"])
	require.Equal(t, false, lines[3]["ok"])
	require.Equal(t, true, lines[3]["refused"])
	require.Equal(t, "turns", lines[4]["limit"].(map[string]any)["kind"])

	end := lines[5]["result"].(map[string]any)
	require.Equal(t, false, end["ok"])
	require.Equal(t, "cap_hit", end["exit_reason"])
	require.EqualValues(t, ExitCapHit, end["exit_code"])
}

// TestExitCodes covers each documented exit code.
func TestExitCodes(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		run    func(w *Writer)
		finish error
		want   int
		reason string
	}{
		{
			name:   "success",
			run:    func(w *Writer) { w.Text("done"); w.Turn("m1", false) },
			want:   ExitSuccess,
			reason: ReasonSuccess,
		},
		{
			name: "refused",
			run: func(w *Writer) {
				w.Turn("m1", false)
				w.ToolResult("m1", "c1", "bash", true, true)
			},
			want:   ExitRefused,
			reason: ReasonRefused,
		},
		{
			name: "tool failure without an answer",
			run: func(w *Writer) {
				w.Turn("m1", false)
				w.ToolResult("m1", "c1", "edit", true, false)
			},
			want:   ExitToolFailure,
			reason: ReasonToolFailure,
		},
		{
			name: "tool failure with an answer is success",
			run: func(w *Writer) {
				w.Text("I fixed it another way")
				w.Turn("m1", false)
				w.ToolResult("m1", "c1", "edit", true, false)
			},
			want:   ExitSuccess,
			reason: ReasonSuccess,
		},
		{
			name:   "error",
			run:    func(w *Writer) {},
			finish: errors.New("provider unreachable"),
			want:   ExitFailure,
			reason: ReasonError,
		},
		{
			name:   "cap hit",
			run:    func(w *Writer) { w.Turn("m1", true) },
			want:   ExitCapHit,
			reason: ReasonCapHit,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			opts := Options{Mode: Object}
			if tc.name == "cap hit" {
				opts.MaxTurns = 1
			}
			w := New(&buf, opts)
			w.Start("sess-1")
			tc.run(w)
			w.Limit()

			r, err := w.Finish(tc.finish)
			require.NotNil(t, r)
			require.Equal(t, tc.want, r.ExitCode)
			require.Equal(t, tc.reason, r.ExitReason)
			require.Equal(t, tc.want == ExitSuccess, r.OK)

			var got map[string]any
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			require.EqualValues(t, tc.want, got["exit_code"])
			require.Equal(t, tc.reason, got["exit_reason"])

			if tc.want == ExitSuccess {
				require.NoError(t, err)
				require.Equal(t, 0, ExitCode(err))
				return
			}
			require.Error(t, err)
			require.Equal(t, tc.want, ExitCode(err))
			require.NotEmpty(t, got["error"])
		})
	}
}

// TestMaxTurnsCap checks that the turn cap stops a run that wants more
// turns, and reports it.
func TestMaxTurnsCap(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	w := New(&buf, Options{Mode: Events, MaxTurns: 2})
	w.Start("s")
	w.Turn("m1", true)
	require.Nil(t, w.Limit(), "one turn is below the cap")
	w.Turn("m2", true)
	require.Equal(t, &Limit{Kind: LimitTurns, Value: 2}, w.Limit())

	_, err := w.Finish(nil)
	require.Error(t, err)
	require.Equal(t, ExitCapHit, ExitCode(err))
	require.Contains(t, err.Error(), "turn cap reached")
	require.True(t, strings.Contains(buf.String(), `"type":"cap"`))
}

// TestMaxTurnsNotHitWhenTheRunEnds checks that a run which ends on its
// last allowed turn is not reported as capped.
func TestMaxTurnsNotHitWhenTheRunEnds(t *testing.T) {
	t.Parallel()

	w := New(&bytes.Buffer{}, Options{MaxTurns: 1})
	w.Start("s")
	w.Turn("m1", false)
	require.Nil(t, w.Limit(), "the turn ended the run, so no cap was hit")
	_, err := w.Finish(nil)
	require.NoError(t, err)
}

// TestTurnMoreOnLaterUpdate covers streamed messages: the first update of
// an assistant message arrives before its finish part, so the turn cap
// must still see the tool_use finish on a later update.
func TestTurnMoreOnLaterUpdate(t *testing.T) {
	t.Parallel()

	w := New(&bytes.Buffer{}, Options{MaxTurns: 1})
	w.Turn("m1", false)
	require.Nil(t, w.Limit())
	w.Turn("m1", true)
	require.NotNil(t, w.Limit(), "the finish update must arm the turn cap")
	require.Equal(t, 1, w.turns, "one message is one turn")
}

// TestCountTurnDoesNotArmCap covers reconciliation after the run: a turn
// read from the session must be counted without arming a cap that could
// no longer stop anything.
func TestCountTurnDoesNotArmCap(t *testing.T) {
	t.Parallel()

	w := New(&bytes.Buffer{}, Options{MaxTurns: 1})
	w.Start("s")
	w.CountTurn("m1")
	w.CountTurn("m1")
	require.Equal(t, 1, w.turns)
	require.Nil(t, w.Limit())
}

// TestMaxCostCap checks that the spend cap stops the run and reports the
// spend of this run only.
func TestMaxCostCap(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	w := New(&buf, Options{Mode: Object, MaxCostUSD: 0.02})
	w.Start("s")
	w.SetCostBaseline(1.00)
	w.SetCostUSD(1.01)
	require.Nil(t, w.Limit())
	w.SetCostUSD(1.03)
	require.Equal(t, &Limit{Kind: LimitCostUSD, Value: 0.02}, w.Limit())
	require.InDelta(t, 0.03, w.CostUSD(), 1e-9)

	r, err := w.Finish(nil)
	require.Error(t, err)
	require.Equal(t, ExitCapHit, ExitCode(err))
	require.Equal(t, LimitCostUSD, r.Limit.Kind)
	require.InDelta(t, 0.03, r.CostUSD, 1e-9)
	require.Contains(t, err.Error(), "cost cap reached")
}

// TestToolResultCountedOnce covers the server sending the same tool
// result message more than once.
func TestToolResultCountedOnce(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	w := New(&buf, Options{Mode: Events})
	w.Start("s")
	w.ToolResult("m1", "c1", "bash", false, false)
	w.ToolResult("m1", "c1", "bash", false, false)
	w.ToolResult("m1", "c2", "bash", false, false)

	require.Equal(t, 2, strings.Count(buf.String(), `"type":"tool"`))
}

// TestTextModeWritesPlainText checks that the default mode stays plain
// text.
func TestTextModeWritesPlainText(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	w := New(&buf, Options{})
	require.False(t, w.JSON())
	w.Start("s")
	w.Text("hello ")
	w.Text("world")
	w.Turn("m1", false)
	_, err := w.Finish(nil)
	require.NoError(t, err)
	require.Equal(t, "hello world", buf.String())
}

// TestIsRefusal pins the messages Star uses to refuse a tool.
func TestIsRefusal(t *testing.T) {
	t.Parallel()

	require.True(t, IsRefusal("User denied permission"))
	require.True(t, IsRefusal("Permission denied by hook: no writes"))
	require.False(t, IsRefusal("bash: /root/x: permission denied"))
	require.False(t, IsRefusal("file not found"))
}

func decodeLines(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, raw := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var line map[string]any
		require.NoError(t, json.Unmarshal(raw, &line))
		lines = append(lines, line)
	}
	return lines
}
