package cloud

import (
	"context"
	"encoding/json"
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

// FlushAll is a no-op here: the fake store keeps every write in memory.
func (f *fakeMessages) FlushAll(context.Context) error { return nil }

// List returns the stored messages in creation order, like the real store.
func (f *fakeMessages) List(_ context.Context, sessionID string) ([]message.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []message.Message
	for _, id := range f.order {
		msg := f.byID[id]
		if msg.SessionID == sessionID {
			out = append(out, msg)
		}
	}
	return out, nil
}

// TestRenderTranscriptCarriesEveryTurn is the issue #41 test in its pure
// form: a thread with N local turns yields a seed with all N turns, in
// order, including the tool call and its result between them.
func TestRenderTranscriptCarriesEveryTurn(t *testing.T) {
	t.Parallel()

	list := []message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "first question"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{
			message.TextContent{Text: "first answer"},
			message.ToolCall{ID: "t1", Name: "bash", Input: `{"command":"ls"}`},
		}},
		{Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "t1", Name: "bash", Content: "main.go"},
		}},
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "second question"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "second answer"}}},
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "third question"}}},
	}

	seed, turns := RenderTranscript(list)
	require.Equal(t, 3, turns, "the seed must carry every user turn, not just the last")
	for _, want := range []string{
		"first question", "first answer", `[tool call] bash {"command":"ls"}`, "[tool result] bash: main.go",
		"second question", "second answer", "third question",
	} {
		require.Contains(t, seed, want)
	}
	require.Less(t, strings.Index(seed, "first question"), strings.Index(seed, "second question"))
	require.Less(t, strings.Index(seed, "second question"), strings.Index(seed, "third question"))
	require.Contains(t, seed, "3 user turn(s)")
}

// TestWirePromptCarriesTheTranscriptBeforeTheRequest proves the seed is
// what actually travels: the brief and the new request both follow it.
func TestWirePromptCarriesTheTranscriptBeforeTheRequest(t *testing.T) {
	t.Parallel()

	seed, _ := RenderTranscript([]message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "earlier turn"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "earlier reply"}}},
	})
	wire := WirePrompt("new request", RunOptions{Transcript: seed, Repo: Repo{URL: "https://github.com/o/r"}})

	require.Less(t, strings.Index(wire, "earlier turn"), strings.Index(wire, "Cloud workspace brief"))
	require.Less(t, strings.Index(wire, "earlier reply"), strings.Index(wire, "new request"))
	require.Contains(t, wire, "User request:\nnew request")
}

func TestRenderTranscriptEmpty(t *testing.T) {
	t.Parallel()

	seed, turns := RenderTranscript(nil)
	require.Empty(t, seed)
	require.Zero(t, turns)
}

// TestTranscriptSeedRefusesOversizedThread proves a thread over the cap is
// refused with its exact size and nothing is dropped silently.
func TestTranscriptSeedRefusesOversizedThread(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	msgs := newFakeMessages()
	big := strings.Repeat("x", TranscriptLimit)
	_, err := msgs.Create(context.Background(), "session-big", message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: big}},
	})
	require.NoError(t, err)

	_, turns, err := TranscriptSeed(context.Background(), msgs, "session-big")
	require.ErrorIs(t, err, ErrTranscriptTooLarge)
	require.Equal(t, 1, turns)
	require.Contains(t, err.Error(), "nothing was moved")
	require.Contains(t, err.Error(), "MiB")
}

func TestTranscriptSeededMarker(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	require.False(t, TranscriptSeeded("session-marker"))
	require.NoError(t, MarkTranscriptSeeded("session-marker"))
	require.True(t, TranscriptSeeded("session-marker"))
	require.False(t, TranscriptSeeded("another-session"))
}

// TestCloudTurnCarriesWholeLocalTranscript is the issue #41 end-to-end test:
// a local thread with several turns is seeded, the session switches to cloud,
// and the prompt the cloud runner receives carries all N turns, not the last
// one.
func TestCloudTurnCarriesWholeLocalTranscript(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	msgs := newFakeMessages()
	sessionID := "session-local"
	for _, msg := range []struct {
		role  message.MessageRole
		parts []message.ContentPart
	}{
		{message.User, []message.ContentPart{message.TextContent{Text: "first local question"}}},
		{message.Assistant, []message.ContentPart{
			message.TextContent{Text: "first local answer"},
			message.ToolCall{ID: "t1", Name: "bash", Input: `{"command":"ls"}`},
		}},
		{message.Tool, []message.ContentPart{
			message.ToolResult{ToolCallID: "t1", Name: "bash", Content: "main.go"},
		}},
		{message.User, []message.ContentPart{message.TextContent{Text: "second local question"}}},
		{message.Assistant, []message.ContentPart{message.TextContent{Text: "second local answer"}}},
		{message.User, []message.ContentPart{message.TextContent{Text: "third local question"}}},
		{message.Assistant, []message.ContentPart{message.TextContent{Text: "third local answer"}}},
	} {
		_, err := msgs.Create(context.Background(), sessionID, message.CreateMessageParams{Role: msg.role, Parts: msg.parts})
		require.NoError(t, err)
	}
	seed, turns, err := TranscriptSeed(context.Background(), msgs, sessionID)
	require.NoError(t, err)
	require.Equal(t, 3, turns)

	var (
		mu       sync.Mutex
		gotWire  string
		relayURL string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deca/v1/cloud/acp/session" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "cloud-1",
				"relay_url":  relayURL,
			})
			return
		}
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
				params, _ := msg["params"].(map[string]any)
				blocks, _ := params["prompt"].([]any)
				for _, raw := range blocks {
					block, _ := raw.(map[string]any)
					if text, ok := block["text"].(string); ok {
						mu.Lock()
						gotWire += text
						mu.Unlock()
					}
				}
				writeRelayFrame(t, conn, textChunk(4, "cloud reply"))
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 3, "seq": 5, "epoch": "e1", "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}))
	defer server.Close()
	relayURL = "ws" + strings.TrimPrefix(server.URL, "http")

	var seededSession string
	opts := RunOptions{
		BaseURL:         server.URL,
		UserToken:       "test",
		DisplayModel:    "deca-2.6-mini",
		DisplayProvider: "Deca",
		Transcript:      seed,
		OnCloudSession:  func(id string) { seededSession = id },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	require.NoError(t, NewClient(server.URL, "test", "").RunCloudSession(ctx, msgs, nil, sessionID, "now carry on in the cloud", nil, opts))

	mu.Lock()
	wire := gotWire
	mu.Unlock()
	require.Equal(t, "cloud-1", seededSession)
	require.Contains(t, wire, "3 user turn(s)")
	for _, want := range []string{
		"first local question", "first local answer",
		`[tool call] bash {"command":"ls"}`, "[tool result] bash: main.go",
		"second local question", "second local answer", "third local question", "third local answer",
	} {
		require.Contains(t, wire, want)
	}
	require.Less(t, strings.Index(wire, "first local question"), strings.Index(wire, "second local question"))
	require.Less(t, strings.Index(wire, "second local question"), strings.Index(wire, "third local question"))
	require.True(t, strings.HasSuffix(wire, "User request:\nnow carry on in the cloud"))
	require.NotEqual(t, "now carry on in the cloud", strings.TrimSpace(wire))

	// The cloud reply still lands in the local transcript as usual.
	require.Contains(t, msgs.assistantText(), "cloud reply")
}
