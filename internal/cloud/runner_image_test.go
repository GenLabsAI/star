package cloud

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

// Flush is a no-op here: the fake store keeps every write in memory.
func (f *fakeMessages) Flush(context.Context, string) error { return nil }

// toolResult returns the stored tool message, which is where a screenshot has
// to land for the transcript to draw it.
func (f *fakeMessages) toolResult(t *testing.T) message.ToolResult {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range f.order {
		msg := f.byID[id]
		if msg.Role != message.Tool {
			continue
		}
		for _, part := range msg.Parts {
			if result, ok := part.(message.ToolResult); ok {
				return result
			}
		}
	}
	require.FailNow(t, "no tool message was recorded")
	return message.ToolResult{}
}

// A screenshot the cloud agent takes comes back as an ACP image block beside
// the tool's text. It has to reach the tool result as image data, because that
// is what the laptop draws: the text alone would be a path string.
func TestCloudToolImageLandsOnTheToolResult(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	png := []byte("\x89PNG\r\n\x1a\nnot-a-real-png-but-a-real-payload")
	encoded := base64.StdEncoding.EncodeToString(png)

	server := httptestServer(t, func(t *testing.T, conn *websocket.Conn) {
		writeRelayFrame(t, conn, map[string]any{"type": "acp_ready", "seq": 1, "epoch": "e1"})
		for {
			msg := readRelayFrame(t, conn)
			switch {
			case msg["method"] == "initialize":
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 1, "seq": 2, "epoch": "e1", "result": map[string]any{"protocolVersion": 1}})
			case msg["method"] == "session/new":
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 2, "seq": 3, "epoch": "e1", "result": map[string]any{"sessionId": "s"}})
			case msg["method"] == "session/prompt":
				writeRelayFrame(t, conn, toolFrame(4, map[string]any{
					"sessionUpdate": "tool_call",
					"toolCallId":    "call_1",
					"title":         "screenshot",
					"status":        "in_progress",
					"rawInput":      map[string]any{"action": "screenshot"},
					"_meta":         map[string]any{"starToolName": "browser"},
				}))
				writeRelayFrame(t, conn, toolFrame(5, map[string]any{
					"sessionUpdate": "tool_call_update",
					"toolCallId":    "call_1",
					"status":        "completed",
					"content": []any{
						map[string]any{"type": "content", "content": map[string]any{
							"type": "text", "text": "Screenshot saved: /tmp/screenshots/shot-1.png",
						}},
						map[string]any{"type": "content", "content": map[string]any{
							"type": "image", "mimeType": "image/png", "data": encoded,
						}},
					},
					"_meta": map[string]any{"starToolName": "browser"},
				}))
				writeRelayFrame(t, conn, map[string]any{
					"jsonrpc": "2.0", "id": 3, "seq": 6, "epoch": "e1",
					"result": map[string]any{"stopReason": "end_turn"},
				})
				return
			}
		}
	})

	msgs := newFakeMessages()
	turn := newCloudTurn(msgs, "session-image", RunOptions{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	require.NoError(t, NewClient(server.URL, "test", "").relayTurn(ctx, turn, relayURL(server.URL), PromptBlocks("screenshot the page", nil)))

	result := msgs.toolResult(t)
	require.Equal(t, "browser", result.Name)
	require.Equal(t, "image/png", result.MIMEType, "the picture is on the result the TUI draws")
	require.Equal(t, encoded, result.Data)
	require.Contains(t, result.Content, "Screenshot saved", "the text result is kept beside the picture")

	// The picture is claimed by the tool result it was drawn on, so the turn
	// does not also append a stray link for it at the end.
	require.Empty(t, strings.TrimSpace(msgs.assistantText()))
}

// toolFrame wraps one session/update in the relay envelope the runner reads.
func toolFrame(seq int, update map[string]any) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0", "method": "session/update", "seq": seq, "epoch": "e1",
		"params": map[string]any{"sessionId": "s", "update": update},
	}
}

// httptestServer starts a relay stand-in and hands the handler its socket.
func httptestServer(t *testing.T, serve func(*testing.T, *websocket.Conn)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		serve(t, conn)
	}))
	t.Cleanup(server.Close)
	return server
}

func relayURL(serverURL string) string {
	return "ws" + strings.TrimPrefix(serverURL, "http")
}
