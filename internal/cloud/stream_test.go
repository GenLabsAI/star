package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

// fakeMessages is just enough of the message service to observe what a cloud
// turn writes. Embedded interface methods panic only if the turn calls
// something beyond create/update.
type fakeMessages struct {
	message.Service
	mu    sync.Mutex
	byID  map[string]message.Message
	order []string
	next  int
}

func newFakeMessages() *fakeMessages {
	return &fakeMessages{byID: map[string]message.Message{}}
}

func (f *fakeMessages) Create(_ context.Context, sessionID string, params message.CreateMessageParams) (message.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	id := fmt.Sprintf("m%d", f.next)
	msg := message.Message{ID: id, SessionID: sessionID, Role: params.Role, Parts: params.Parts, Model: params.Model, Provider: params.Provider}
	f.byID[id] = msg
	f.order = append(f.order, id)
	return msg, nil
}

func (f *fakeMessages) Update(_ context.Context, msg message.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byID[msg.ID] = msg
	return nil
}

func (f *fakeMessages) assistantText() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var sb strings.Builder
	for _, id := range f.order {
		msg := f.byID[id]
		if msg.Role != message.Assistant {
			continue
		}
		for _, part := range msg.Parts {
			if text, ok := part.(message.TextContent); ok {
				sb.WriteString(text.Text)
			}
		}
	}
	return sb.String()
}

func writeRelayFrame(t *testing.T, conn *websocket.Conn, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	require.NoError(t, conn.Write(context.Background(), websocket.MessageBinary, append([]byte{0x00}, data...)))
}

func readRelayFrame(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for {
		typ, data, err := conn.Read(ctx)
		require.NoError(t, err)
		if len(data) == 0 {
			continue
		}
		if typ == websocket.MessageBinary {
			if data[0] > 0x03 {
				continue
			}
			data = data[1:]
		}
		var msg map[string]any
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		return msg
	}
}

func textChunk(seq int, text string) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0", "method": "session/update", "seq": seq, "epoch": "e1",
		"params": map[string]any{
			"sessionId": "s",
			"update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": text},
			},
		},
	}
}

// A dropped viewer connection must not end or duplicate the turn: the
// reconnecting client resumes from its last sequence and the transcript
// continues exactly where it stopped.
func TestCloudTurnResumesAfterConnectionDrop(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	var (
		mu        sync.Mutex
		resumedAt int64 = -1
		connects  int
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")

		mu.Lock()
		connects++
		mu.Unlock()

		writeRelayFrame(t, conn, map[string]any{"type": "acp_ready", "seq": 1, "epoch": "e1"})

		for {
			msg := readRelayFrame(t, conn)
			if msg["type"] == "acp_resume" {
				mu.Lock()
				resumedAt = int64(msg["since"].(float64))
				mu.Unlock()
				// Replay everything after the last frame the viewer applied,
				// then finish the turn.
				writeRelayFrame(t, conn, textChunk(6, "from "))
				writeRelayFrame(t, conn, textChunk(7, "the other side"))
				writeRelayFrame(t, conn, map[string]any{
					"jsonrpc": "2.0", "id": 3, "seq": 8, "epoch": "e1",
					"result": map[string]any{"stopReason": "end_turn", "usage": map[string]any{
						"inputTokens": 150, "outputTokens": 30, "totalTokens": 180,
					}},
				})
				return
			}
			if msg["method"] == "initialize" {
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 1, "seq": 2, "epoch": "e1", "result": map[string]any{"protocolVersion": 1}})
				continue
			}
			if msg["method"] == "session/new" {
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 2, "seq": 3, "epoch": "e1", "result": map[string]any{"sessionId": "s"}})
				continue
			}
			if msg["method"] == "session/prompt" {
				// Two chunks reach the viewer, then the socket dies mid-turn.
				writeRelayFrame(t, conn, textChunk(4, "Hello "))
				writeRelayFrame(t, conn, textChunk(5, "world "))
				time.Sleep(150 * time.Millisecond)
				_ = conn.Close(websocket.StatusAbnormalClosure, "network drop")
				return
			}
		}
	}))
	defer server.Close()

	msgs := newFakeMessages()
	turn := newCloudTurn(msgs, "session-1", RunOptions{DisplayModel: "deca-2.6-mini", DisplayProvider: "Deca"})
	var gotUsage Usage
	var gotCost float64
	turn.opts.ReportUsage = func(u Usage, cost float64) { gotUsage, gotCost = u, cost }

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relayURL := "ws" + strings.TrimPrefix(server.URL, "http")
	require.NoError(t, NewClient(server.URL, "test", "").relayTurn(ctx, turn, relayURL, PromptBlocks("do the thing", nil)))

	require.Equal(t, "Hello world from the other side", msgs.assistantText())
	require.Equal(t, int64(5), resumedAt, "resume must ask for frames after the last applied seq")
	require.Equal(t, Usage{InputTokens: 150, OutputTokens: 30}, gotUsage)
	require.Zero(t, gotCost, "no pricing available in this test")
}

// Canceling the turn must tell the runner to stop: a plain socket close
// would leave the agent running and the machine hot.
func TestCloudTurnPauseSendsCancelToRunner(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	cancelSeen := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		writeRelayFrame(t, conn, map[string]any{"type": "acp_ready", "seq": 1, "epoch": "e1"})
		for {
			msg := readRelayFrame(t, conn)
			if msg["method"] == "initialize" {
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 1, "seq": 2, "epoch": "e1", "result": map[string]any{"protocolVersion": 1}})
				continue
			}
			if msg["method"] == "session/new" {
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 2, "seq": 3, "epoch": "e1", "result": map[string]any{"sessionId": "s"}})
				continue
			}
			if msg["method"] == "session/cancel" {
				cancelSeen <- "session/cancel"
				continue
			}
			if msg["type"] == "acp_pause" {
				cancelSeen <- "acp_pause"
				return
			}
			if msg["method"] == "session/prompt" {
				continue // never answer: the user cancels instead
			}
		}
	}))
	defer server.Close()

	msgs := newFakeMessages()
	turn := newCloudTurn(msgs, "session-2", RunOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	relayURL := "ws" + strings.TrimPrefix(server.URL, "http")
	go func() {
		done <- NewClient(server.URL, "test", "").relayTurn(ctx, turn, relayURL, PromptBlocks("work forever", nil))
	}()

	time.Sleep(700 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(10 * time.Second):
		t.Fatal("relayTurn did not return after cancel")
	}
	require.Equal(t, "session/cancel", <-cancelSeen)
	require.Equal(t, "acp_pause", <-cancelSeen)
}

// Replayed frames must never be written twice, even when the bridge replays
// further back than strictly necessary.
func TestCloudTurnIgnoresDuplicateSequenceNumbers(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		writeRelayFrame(t, conn, map[string]any{"type": "acp_ready", "seq": 1, "epoch": "e1"})
		for {
			msg := readRelayFrame(t, conn)
			switch msg["method"] {
			case "initialize":
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 1, "seq": 2, "epoch": "e1", "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 2, "seq": 3, "epoch": "e1", "result": map[string]any{"sessionId": "s"}})
			case "session/prompt":
				writeRelayFrame(t, conn, textChunk(4, "once"))
				writeRelayFrame(t, conn, textChunk(4, "once")) // stale duplicate
				writeRelayFrame(t, conn, textChunk(5, " only"))
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 3, "seq": 6, "epoch": "e1", "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}))
	defer server.Close()

	msgs := newFakeMessages()
	turn := newCloudTurn(msgs, "session-3", RunOptions{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	relayURL := "ws" + strings.TrimPrefix(server.URL, "http")
	require.NoError(t, NewClient(server.URL, "test", "").relayTurn(ctx, turn, relayURL, PromptBlocks("x", nil)))
	require.Equal(t, "once only", msgs.assistantText())
}

// TestCloudTurnKeepsAutomatedSource pins the transcript source on the cloud
// path: Star marks the turn's context when a wakeup sends the prompt, and the
// stored user message must carry that marking into the transcript. A typed
// prompt must not gain it.
func TestCloudTurnKeepsAutomatedSource(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		ctx  context.Context
		want bool
	}{
		{"automated wakeup", message.WithAutomatedPrompt(t.Context()), true},
		{"typed prompt", t.Context(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msgs := newFakeMessages()
			client := NewClient("http://127.0.0.1:1", "test-token", "")
			err := client.RunCloudSession(tc.ctx, msgs, nil, "sess-1", "Check the build.", nil, RunOptions{})
			require.Error(t, err, "the dead base URL must fail the relay")

			msgs.mu.Lock()
			defer msgs.mu.Unlock()
			require.Len(t, msgs.order, 1, "the prompt is stored before the relay opens")
			stored := msgs.byID[msgs.order[0]]
			require.Equal(t, message.User, stored.Role)
			require.Equal(t, tc.want, stored.IsAutomated(),
				"the saved transcript must keep the prompt's source")
		})
	}
}
