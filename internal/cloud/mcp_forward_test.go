package cloud

import (
	"context"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"

	"github.com/charmbracelet/crush/internal/browser"
)

// The browser entry must travel in the ACP session/new request, which is the
// only hand-off Star has to a cloud agent's tool set.
func TestCloudSessionNewForwardsBrowserMCPServer(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	gotServers := make(chan []any, 1)
	server := httptestServer(t, func(t *testing.T, conn *websocket.Conn) {
		writeRelayFrame(t, conn, map[string]any{"type": "acp_ready", "seq": 1, "epoch": "e1"})
		for {
			msg := readRelayFrame(t, conn)
			switch msg["method"] {
			case "initialize":
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 1, "seq": 2, "epoch": "e1", "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				params, _ := msg["params"].(map[string]any)
				servers, _ := params["mcpServers"].([]any)
				select {
				case gotServers <- servers:
				default:
				}
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 2, "seq": 3, "epoch": "e1", "result": map[string]any{"sessionId": "s"}})
			case "session/prompt":
				writeRelayFrame(t, conn, map[string]any{"jsonrpc": "2.0", "id": 3, "seq": 4, "epoch": "e1", "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	})

	opts := RunOptions{MCPServers: []MCPServer{{
		Name:    browser.MCPServerName,
		Type:    "stdio",
		Command: browser.MCPCommand,
		Args:    browser.MCPArgs(),
	}}}
	turn := newCloudTurn(newFakeMessages(), "session-browser", opts)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	require.NoError(t, NewClient(server.URL, "test", "").relayTurn(ctx, turn, relayURL(server.URL), PromptBlocks("open a page", nil), relayStart{}))

	select {
	case servers := <-gotServers:
		require.Len(t, servers, 1)
		entry, ok := servers[0].(map[string]any)
		require.True(t, ok)
		require.Equal(t, browser.MCPServerName, entry["name"])
		require.Equal(t, browser.MCPCommand, entry["command"])
		require.Equal(t, []any{"mcp", "--tools", "core"}, entry["args"])
	default:
		t.Fatal("session/new did not carry any MCP servers")
	}
}
